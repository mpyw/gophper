//declscope:namespace socket

package hostnet

import (
	"context"
	"net"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

// Where the harness puts things in guest memory.
const (
	socketAddrOff  = 0
	socketToOff    = 512
	socketOutOff   = 1024
	socketLenOff   = 2000
	socketValueOff = 2048
	socketBufOff   = 4096
	socketBufCap   = 32 << 10
	socketDataOff  = socketBufOff + socketBufCap
)

// socketHarness calls the socket host functions as the guest would.
type socketHarness struct {
	t   *testing.T
	m   wasi.Module
	run *guestRun
	tab *Sockets
	x   socketExports
	ctx context.Context
}

func newSocketHarness(t *testing.T) *socketHarness {
	t.Helper()
	run := newGuestRun(t)
	tab := NewSockets(run, func(path string) (string, bool, bool) { return path, true, true }, true)
	t.Cleanup(tab.Close)
	return &socketHarness{
		t:   t,
		m:   newGuest(t),
		run: run,
		tab: tab,
		x:   socketExports{from: func(context.Context) *Sockets { return tab }},
		ctx: context.Background(),
	}
}

// socketKindTest is what a test opens.
type socketKindTest struct{ family, typ int32 }

var (
	socketTestTCP      = socketKindTest{socketFamilyInet, socketTypeStream}
	socketTestTCP6     = socketKindTest{socketFamilyInet6, socketTypeStream}
	socketTestUDP      = socketKindTest{socketFamilyInet, socketTypeDgram}
	socketTestUDP6     = socketKindTest{socketFamilyInet6, socketTypeDgram}
	socketTestUnix     = socketKindTest{socketFamilyUnix, socketTypeStream}
	socketTestUnixgram = socketKindTest{socketFamilyUnix, socketTypeDgram}
)

func (h *socketHarness) open(fd int32, k socketKindTest) {
	h.t.Helper()
	if errno := h.x.open(h.ctx, fd, k.family, k.typ, 0); errno != 0 {
		h.t.Fatalf("open(%d, %v) = %d", fd, k, errno)
	}
}

// fork returns the harness of a forked instance, with a guest and a run of
// its own.
func (h *socketHarness) fork() *socketHarness {
	h.t.Helper()
	run := newGuestRun(h.t)
	tab := h.tab.Fork(run)
	h.t.Cleanup(tab.Close)
	return &socketHarness{
		t: h.t, m: newGuest(h.t), run: run, tab: tab,
		x:   socketExports{from: func(context.Context) *Sockets { return tab }},
		ctx: h.ctx,
	}
}

func (h *socketHarness) setoptBytes(fd, level, opt int32, v []byte) int32 {
	h.m.Memory().Write(socketValueOff, v)
	return h.x.setopt(h.ctx, h.m, fd, level, opt, socketValueOff, int32(len(v)))
}

func (h *socketHarness) setoptInt(fd, level, opt, v int32) int32 {
	return h.setoptBytes(fd, level, opt, socketIntValue(v))
}

func (h *socketHarness) getoptBytes(fd, level, opt int32) ([]byte, int32) {
	errno := h.x.getopt(h.ctx, h.m, fd, level, opt, socketValueOff, 256, socketLenOff)
	if errno != 0 {
		return nil, errno
	}
	n, _ := h.m.Memory().ReadUint32Le(socketLenOff)
	return []byte(guestRead(h.t, h.m, socketValueOff, n)), 0
}

func (h *socketHarness) getoptInt(fd, level, opt int32) (int32, int32) {
	v, errno := h.getoptBytes(fd, level, opt)
	n, _ := socketInt(v)
	return n, errno
}

func (h *socketHarness) connect(fd int32, addr string, nonblock int32) int32 {
	p, n := guestString(h.t, h.m, socketAddrOff, addr)
	return h.x.connect(h.ctx, h.m, fd, p, n, nonblock)
}

func (h *socketHarness) bind(fd int32, addr string) int32 {
	p, n := guestString(h.t, h.m, socketAddrOff, addr)
	return h.x.bind(h.ctx, h.m, fd, p, n)
}

func (h *socketHarness) send(fd int32, data, to string, flags int32) int32 {
	bp, bn := guestString(h.t, h.m, socketDataOff, data)
	var tp, tn uint32
	if to != "" {
		tp, tn = guestString(h.t, h.m, socketToOff, to)
	}
	return h.x.send(h.ctx, h.m, fd, bp, int32(bn), flags, tp, tn)
}

// recv returns what it read, the sender, and the result.
func (h *socketHarness) recv(fd, n, flags int32) (string, string, int32) {
	h.m.Memory().WriteUint32Le(socketLenOff, 0)
	r := h.x.recv(h.ctx, h.m, fd, socketBufOff, n, flags, socketOutOff, 256, socketLenOff)
	if r <= 0 {
		return "", "", r
	}
	fromLen, _ := h.m.Memory().ReadUint32Le(socketLenOff)
	return guestRead(h.t, h.m, socketBufOff, uint32(r)), guestRead(h.t, h.m, socketOutOff, fromLen), r
}

// recvAll reads until n bytes have arrived.
func (h *socketHarness) recvAll(fd int32, n int) string {
	h.t.Helper()
	var b strings.Builder
	for b.Len() < n {
		data, _, r := h.recv(fd, socketBufCap, 0)
		if r <= 0 {
			h.t.Fatalf("recv = %d after %d bytes", r, b.Len())
		}
		_, _ = b.WriteString(data)
	}
	return b.String()
}

func (h *socketHarness) name(fd, peer int32, capacity uint32) (string, int32) {
	h.m.Memory().WriteUint32Le(socketLenOff, 0)
	errno := h.x.name(h.ctx, h.m, fd, peer, socketOutOff, capacity, socketLenOff)
	n, _ := h.m.Memory().ReadUint32Le(socketLenOff)
	return guestRead(h.t, h.m, socketOutOff, n), errno
}

// socketClosedPort returns a local TCP address nothing listens on.
func socketClosedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// socketShortTempDir returns a directory for a Unix socket. macOS limits
// socket paths to 104 bytes, so not under t.TempDir(). Windows has no /tmp,
// and its temporary directory is short enough.
func socketShortTempDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return t.TempDir()
	}
	dir, err := os.MkdirTemp("/tmp", "gophper")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// socketPoll calls sock_poll and returns the revents and the result.
func socketPoll(h *socketHarness, fds, events []int32, timeoutMs int32) ([]int32, int32) {
	h.t.Helper()
	const fdsOff, eventsOff, reventsOff = socketBufOff, socketBufOff + 256, socketBufOff + 512
	for i := range fds {
		h.m.Memory().WriteUint32Le(fdsOff+uint32(i)*4, uint32(fds[i]))
		h.m.Memory().WriteUint32Le(eventsOff+uint32(i)*4, uint32(events[i]))
		h.m.Memory().WriteUint32Le(reventsOff+uint32(i)*4, 0)
	}
	r := h.x.poll(h.ctx, h.m, fdsOff, eventsOff, reventsOff, int32(len(fds)), timeoutMs)
	got := make([]int32, len(fds))
	for i := range got {
		v, _ := h.m.Memory().ReadUint32Le(reventsOff + uint32(i)*4)
		got[i] = int32(v)
	}
	return got, r
}
