//go:build (linux || darwin || freebsd) && !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mpyw/gophper/internal/wasi"
)

func (h *socketHarness) pair(a, b, typ int32) {
	h.t.Helper()
	if errno := h.x.pair(h.ctx, a, b, typ, 0); errno != 0 {
		h.t.Fatalf("sock_pair = %d", errno)
	}
}

// Every call says EBADF for an fd that is not open.
func TestSocketNativeClosedFD(t *testing.T) {
	h := newSocketHarness(t)
	_, nameErr := h.name(9, 0, 64)
	_, _, recvErr := h.recv(9, 10, 0)
	for name, got := range map[string]int32{
		"connect": h.connect(9, "127.0.0.1:1", 0), "bind": h.bind(9, "127.0.0.1:0"),
		"listen": h.x.listen(h.ctx, 9, 1), "accept": h.x.accept(h.ctx, 9, 10, 1),
		"recv": -recvErr, "send": -h.send(9, "x", "", 0), "shutdown": h.x.shutdown(h.ctx, 9, 3),
		"name": nameErr, "available": -h.x.available(h.ctx, 9), "atmark": -h.x.atmark(h.ctx, 9),
	} {
		if got != wasi.EBADF {
			t.Errorf("%s = %d, want EBADF", name, got)
		}
	}
	if errno := h.x.close(h.ctx, 9); errno != 0 {
		t.Errorf("close = %d", errno)
	}
	if _, _, err := h.tab.ChildFile(9); !errors.Is(err, os.ErrClosed) {
		t.Errorf("ChildFile: %v", err)
	}
	if got, n := socketPoll(h, []int32{9}, []int32{socketPollIn}, 1000); n != 1 || got[0] != socketPollErr {
		t.Errorf("poll = %v, %d", got, n)
	}
}

func TestSocketNativeOutsideMemory(t *testing.T) {
	h := newSocketHarness(t)
	h.pair(1, 2, socketTypeStream)
	const far = 1 << 31
	for name, got := range map[string]int32{
		"recv":            h.x.recv(h.ctx, h.m, 1, far, 1, 0, 0, 0, 0),
		"send":            h.x.send(h.ctx, h.m, 1, far, 1, 0, 0, 0),
		"sendmsg control": h.x.sendmsg(h.ctx, h.m, 1, 0, 1, 0, 0, 0, far, 12),
		"recvmsg":         h.x.recvmsg(h.ctx, h.m, 1, far, 1, 0, 0, 0, 0, 0, 0, 0, 0),
	} {
		if got != -errnoEFAULT {
			t.Errorf("%s = %d, want -EFAULT", name, got)
		}
	}
	h.send(1, "x", "", 0)
	if got := h.x.recvmsg(h.ctx, h.m, 2, 0, 1, 0, 0, 0, 0, 0, 0, far, 0); got != -errnoEFAULT {
		t.Errorf("recvmsg with a length outside = %d", got)
	}
}

// Every option in the tables can be read and set, except those that need a
// privilege, another state or a newer kernel.
func TestSocketNativeOptionTables(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestTCP)
	h.open(2, socketTestTCP6)
	h.open(3, socketTestUDP)
	h.open(4, socketTestUDP6)
	excused := map[int32]bool{
		wasi.EPERM: true, wasi.EACCES: true, wasi.ENOTCONN: true, wasi.ENOTSUP: true, errnoENOPROTOOPT: true, wasi.EINVAL: true,
		wasi.EADDRNOTAVAIL: true, errnoENODEV: true,
	}
	for _, table := range []map[socketOptionKey]socketOption{socketOptions, socketHostOptions} {
		for k, o := range table {
			fds := []int32{1, 3}
			if k.level == socketLevelIPv6 {
				fds = []int32{2, 4}
			}
			worked := false
			var errnos []int32
			for _, fd := range fds {
				v, errno := h.getoptBytes(fd, k.level, k.opt)
				if errno == 0 {
					worked = true
					if len(v) > 0 {
						errno = h.setoptBytes(fd, k.level, k.opt, v)
					}
				}
				errnos = append(errnos, errno)
				if !excused[errno] && errno != 0 {
					t.Errorf("option %v: errno %d", k, errno)
				}
			}
			setOnly := o.kind == socketOptionMreq || o.kind == socketOptionGroup || o.kind == socketOptionHost ||
				k == socketOptionKey{socketLevelIPv6, 20} || k == socketOptionKey{socketLevelIPv6, 21}
			if !worked && !setOnly {
				t.Logf("option %v: no socket has it here: %v", k, errnos)
			}
		}
	}
}

// The options that PHP code sets most reach the host.
func TestSocketNativeOptions(t *testing.T) {
	h := newSocketHarness(t)
	h.connected(1, 2, 3)
	h.open(4, socketTestUDP)
	h.open(5, socketTestUDP6)
	for _, tt := range []struct {
		name               string
		fd, level, opt, v  int32
		wantAtLeast, exact int32
	}{
		{"SO_KEEPALIVE", 1, socketLevelSocket, socketOptKeepalive, 7, 1, 1},
		{"SO_REUSEADDR", 1, socketLevelSocket, socketOptReuseaddr, 1, 1, 1},
		{"SO_REUSEPORT", 4, socketLevelSocket, socketOptReuseport, 1, 1, 1},
		{"SO_BROADCAST", 4, socketLevelSocket, socketOptBroadcast, 1, 1, 1},
		{"SO_OOBINLINE", 1, socketLevelSocket, socketOptOobinline, 1, 1, 1},
		{"SO_RCVBUF", 4, socketLevelSocket, socketOptRcvbuf, 20000, 20000, -1},
		{"SO_SNDBUF", 4, socketLevelSocket, socketOptSndbuf, 20000, 20000, -1},
		{"SO_ACCEPTCONN", 3, socketLevelSocket, socketOptAccept, -1, 1, 1},
		{"TCP_NODELAY", 1, socketLevelTCP, socketOptNodelay, 1, 1, 1},
		{"TCP_KEEPIDLE", 1, socketLevelTCP, 4, 77, 77, 77},
		{"TCP_KEEPINTVL", 1, socketLevelTCP, 5, 7, 7, 7},
		{"TCP_KEEPCNT", 1, socketLevelTCP, 6, 6, 6, 6},
		{"IP_TTL", 1, socketLevelIP, 2, 33, 33, 33},
		{"IP_TOS", 1, socketLevelIP, 1, 0x10, 0x10, 0x10},
		{"IP_MULTICAST_TTL", 4, socketLevelIP, 33, 9, 9, 9},
		{"IP_MULTICAST_LOOP", 4, socketLevelIP, 34, 0, 0, 0},
		{"IPV6_V6ONLY", 5, socketLevelIPv6, 26, 1, 1, 1},
		{"IPV6_UNICAST_HOPS", 5, socketLevelIPv6, 16, 44, 44, 44},
		{"IPV6_MULTICAST_HOPS", 5, socketLevelIPv6, 18, 5, 5, 5},
		{"IPV6_MULTICAST_LOOP", 5, socketLevelIPv6, 19, 0, 0, 0},
	} {
		if tt.v >= 0 {
			if errno := h.setoptInt(tt.fd, tt.level, tt.opt, tt.v); errno != 0 {
				t.Errorf("set %s = %d", tt.name, errno)
			}
		}
		v, errno := h.getoptInt(tt.fd, tt.level, tt.opt)
		if errno != 0 || v < tt.wantAtLeast || (tt.exact >= 0 && v != tt.exact) {
			t.Errorf("get %s = %d, errno %d", tt.name, v, errno)
		}
	}
	// A u_char, as PHP passes it.
	if errno := h.setoptBytes(4, socketLevelIP, 33, []byte{200}); errno != 0 {
		t.Errorf("IP_MULTICAST_TTL as a byte = %d", errno)
	}
	if v, _ := h.getoptInt(4, socketLevelIP, 33); v != 200 {
		t.Errorf("IP_MULTICAST_TTL = %d, want 200", v)
	}
	if errno := h.setoptInt(4, socketLevelIP, 33, 256); errno != wasi.EINVAL {
		t.Errorf("IP_MULTICAST_TTL 256 = %d, want EINVAL", errno)
	}
	h.pipe(6, 7)
	if errno := h.setoptInt(6, socketLevelSocket, socketOptKeepalive, 1); errno != errnoENOTSOCK {
		t.Errorf("setopt on a pipe = %d, want ENOTSOCK", errno)
	}
	for _, opt := range []int32{socketOptType, 9999} {
		if _, errno := h.getoptInt(6, socketLevelSocket, opt); errno != errnoENOTSOCK {
			t.Errorf("getopt %d on a pipe = %d, want ENOTSOCK", opt, errno)
		}
	}
}

// socketLoopback returns the index of the loopback interface.
func socketLoopback(t *testing.T) uint32 {
	t.Helper()
	ifs, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 {
			return uint32(i.Index)
		}
	}
	t.Skip("no loopback interface")
	return 0
}

// A socket that joins a group on the loopback interface gets what is sent
// there, until it leaves.
func TestSocketNativeMulticast(t *testing.T) {
	lo := socketLoopback(t)
	for _, tt := range []struct {
		name        string
		kind        socketKindTest
		level       int32
		group, bind string
		ifOpt       int32
		ifValue     []byte
	}{
		{"IPv4", socketTestUDP, socketLevelIP, "239.1.2.3", "0.0.0.0:0", 32, []byte{127, 0, 0, 1}},
		{"IPv6", socketTestUDP6, socketLevelIPv6, "ff02::1:2345", "[::]:0", 17, socketIntValue(int32(lo))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newSocketHarness(t)
			h.open(1, tt.kind)
			if errno := h.bind(1, tt.bind); errno != 0 {
				t.Skipf("bind = %d", errno)
			}
			if errno := h.setoptBytes(1, tt.level, tt.ifOpt, tt.ifValue); errno != 0 {
				t.Skipf("multicast interface = %d", errno)
			}
			if v, errno := h.getoptBytes(1, tt.level, tt.ifOpt); errno != 0 || !bytes.Equal(v, tt.ifValue) {
				t.Errorf("multicast interface = %v, %d", v, errno)
			}
			ip := net.ParseIP(tt.group)
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			req := append(binary.LittleEndian.AppendUint32(nil, lo), ip...)
			name, _ := h.name(1, 0, 64)
			_, port, err := net.SplitHostPort(name)
			if err != nil {
				t.Fatal(err)
			}
			to := net.JoinHostPort(tt.group, port)
			if tt.level == socketLevelIPv6 {
				to = net.JoinHostPort(tt.group+"%"+strconv.Itoa(int(lo)), port)
			}
			for _, join := range []struct {
				name        string
				join, leave int32
				value       []byte
			}{
				{"MCAST_JOIN_GROUP", 42, 45, req},
				{"membership", map[int32]int32{socketLevelIP: 35, socketLevelIPv6: 20}[tt.level],
					map[int32]int32{socketLevelIP: 36, socketLevelIPv6: 21}[tt.level], nil},
			} {
				value := join.value
				if value == nil {
					if tt.level == socketLevelIP {
						value = append(append([]byte{}, ip...), 127, 0, 0, 1)
					} else {
						value = binary.LittleEndian.AppendUint32(append([]byte{}, ip...), lo)
					}
				}
				if errno := h.setoptBytes(1, tt.level, join.join, value); errno != 0 {
					if errno == errnoENODEV || errno == wasi.EADDRNOTAVAIL {
						t.Skipf("the loopback interface has no multicast: %d", errno)
					}
					t.Fatalf("%s = %d", join.name, errno)
				}
				if errno := h.setoptBytes(1, socketLevelSocket, socketOptRcvtimeo, socketTimeval(2*time.Second)); errno != 0 {
					t.Fatal(errno)
				}
				if n := h.send(1, "group", to, 0); n != 5 {
					t.Logf("no route to the group: %d", n)
				} else if s, _, r := h.recv(1, 10, 0); s != "group" {
					t.Errorf("%s: recv = %q, %d", join.name, s, r)
				}
				if errno := h.setoptBytes(1, tt.level, join.leave, value); errno != 0 {
					t.Errorf("leave %s = %d", join.name, errno)
				}
				if errno := h.setoptBytes(1, tt.level, join.leave, value); errno == 0 {
					t.Errorf("leaving %s twice succeeded", join.name)
				}
			}
			if tt.level == socketLevelIP {
				source := append(append([]byte{}, req...), 127, 0, 0, 1)
				if errno := h.setoptBytes(1, tt.level, 46, source); errno != 0 {
					t.Errorf("MCAST_JOIN_SOURCE_GROUP = %d", errno)
				}
				if errno := h.setoptBytes(1, tt.level, 47, source); errno != 0 {
					t.Errorf("MCAST_LEAVE_SOURCE_GROUP = %d", errno)
				}
			}
			for _, bad := range [][]byte{nil, req[:5], append(req, 0)} {
				if errno := h.setoptBytes(1, tt.level, 42, bad); errno != wasi.EINVAL {
					t.Errorf("join with %d bytes = %d, want EINVAL", len(bad), errno)
				}
			}
			h.tab.network = false
			if errno := h.setoptBytes(1, tt.level, 42, req); errno != wasi.EACCES {
				t.Errorf("join without the network = %d, want EACCES", errno)
			}
			if errno := h.setoptBytes(1, tt.level, map[int32]int32{socketLevelIP: 35, socketLevelIPv6: 20}[tt.level], req); errno != wasi.EACCES {
				t.Errorf("membership without the network = %d, want EACCES", errno)
			}
		})
	}
}

// Out-of-band data arrives apart, poll tells of it, and the mark is where
// it was sent.
func TestSocketNativeOOB(t *testing.T) {
	h := newSocketHarness(t)
	h.connected(1, 2, 3)
	if _, _, r := h.recv(2, 1, socketMsgOOB); r != -wasi.EINVAL {
		t.Errorf("recv of no out-of-band data = %d, want -EINVAL", r)
	}
	h.send(1, "ab", "", 0)
	if n := h.send(1, "!", "", socketMsgOOB); n != 1 {
		t.Fatalf("send = %d", n)
	}
	if got, n := socketPoll(h, []int32{2}, []int32{socketPollPri}, 2000); n != 1 || got[0] != socketPollPri {
		t.Errorf("poll = %v, %d", got, n)
	}
	if n := h.x.atmark(h.ctx, 2); n != 0 {
		t.Errorf("atmark = %d before the mark", n)
	}
	if s, _, r := h.recv(2, 1, socketMsgOOB); s != "!" {
		t.Errorf("recv out of band = %q, %d", s, r)
	}
	if s := h.recvAll(2, 2); s != "ab" {
		t.Errorf("recv = %q", s)
	}
	if n := h.x.atmark(h.ctx, 2); n != 1 {
		t.Errorf("atmark = %d at the mark", n)
	}
	h.pipe(4, 5)
	if n := h.x.atmark(h.ctx, 4); n >= 0 {
		t.Errorf("atmark on a pipe = %d", n)
	}
}

// A stream that is full takes a part of a non-blocking send, and a blocking
// one waits for room, its timeout or an interrupt.
func TestSocketNativeSendFull(t *testing.T) {
	big := strings.Repeat("x", 16<<10)
	for _, tt := range []struct {
		name string
		open func(h *socketHarness)
	}{
		{"socket", func(h *socketHarness) { h.pair(1, 2, socketTypeStream) }},
		{"pipe", func(h *socketHarness) { h.pipe(2, 1) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newSocketHarness(t)
			tt.open(h)
			total := 0
			for {
				n := h.send(1, big, "", socketMsgDontwait)
				if n == -wasi.EAGAIN {
					break
				}
				if n <= 0 {
					t.Fatalf("send = %d", n)
				}
				total += int(n)
			}
			if got, n := socketPoll(h, []int32{1}, []int32{socketPollOut}, 0); n != 0 {
				t.Errorf("poll a full stream = %v, %d", got, n)
			}
			if n := h.x.available(h.ctx, 2); n <= 0 {
				t.Errorf("available = %d", n)
			}
			f := h.fork()
			sent := socketGo(func() int32 { return h.send(1, big, "", 0) })
			socketStillBlocked(t, "send", sent)
			for got := 0; got < total+len(big); {
				_, _, r := f.recv(2, socketBufCap, 0)
				if r <= 0 {
					t.Fatalf("recv = %d", r)
				}
				got += int(r)
			}
			if n := socketResult(t, "send", sent); n != int32(len(big)) {
				t.Errorf("send = %d, want %d", n, len(big))
			}
			for h.send(1, big, "", socketMsgDontwait) > 0 {
			}
			sent = socketGo(func() int32 { return h.send(1, big, "", 0) })
			socketStillBlocked(t, "send", sent)
			close(h.run.intr)
			if n := socketResult(t, "send", sent); n != -wasi.EINTR {
				t.Errorf("interrupted send = %d", n)
			}
			h.run.intr = make(chan struct{})
			if tt.name == "socket" {
				h.setoptBytes(1, socketLevelSocket, socketOptSndtimeo, socketTimeval(socketSoon))
				if n := h.send(1, big, "", 0); n != -wasi.EAGAIN {
					t.Errorf("send after SO_SNDTIMEO = %d", n)
				}
			}
			h.x.close(h.ctx, 2)
			f.x.close(f.ctx, 2)
			n := h.send(1, "x", "", 0)
			if n == -wasi.ECONNRESET && runtime.GOOS == "linux" {
				// Once, as the reader left data unread.
				n = h.send(1, "x", "", 0)
			}
			if n != -wasi.EPIPE {
				t.Errorf("send with no reader = %d, want -EPIPE", n)
			}
		})
	}
}

// Another process has the same open file, and expects it to block. The
// guest's calls still time out, and its interrupts still end them.
func TestSocketNativeBlockingFile(t *testing.T) {
	for _, tt := range []struct {
		name string
		open func(h *socketHarness)
	}{
		{"socket", func(h *socketHarness) { h.pair(1, 2, socketTypeStream) }},
		{"pipe", func(h *socketHarness) { h.pipe(2, 1) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newSocketHarness(t)
			tt.open(h)
			for _, fd := range []int32{1, 2} {
				f, done, err := h.tab.ChildFile(fd)
				if err != nil {
					t.Fatal(err)
				}
				if fl, err := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0); err != nil || fl&unix.O_NONBLOCK != 0 {
					t.Errorf("flags %#x, %v: the child's fd does not block", fl, err)
				}
				done()
			}
			if _, _, r := h.recv(2, 1, socketMsgDontwait); r != -wasi.EAGAIN {
				t.Errorf("recv = %d, want -EAGAIN", r)
			}
			f := h.fork()
			big := strings.Repeat("0123456789abcdef", 1024)
			sent := socketGo(func() int32 {
				for range 20 {
					if n := f.send(1, big, "", 0); n != int32(len(big)) {
						return n
					}
				}
				return 0
			})
			socketStillBlocked(t, "send", sent)
			if got := h.recvAll(2, 20*len(big)); got != strings.Repeat(big, 20) {
				t.Error("the data changed on the way")
			}
			if n := socketResult(t, "send", sent); n != 0 {
				t.Errorf("send = %d", n)
			}
			got := socketGo(func() int32 { _, _, r := h.recv(2, 1, 0); return r })
			socketStillBlocked(t, "recv", got)
			close(h.run.intr)
			if r := socketResult(t, "recv", got); r != -wasi.EINTR {
				t.Errorf("recv = %d, want -EINTR", r)
			}
		})
	}
}

func TestSocketNativePipeEnds(t *testing.T) {
	h := newSocketHarness(t)
	h.pipe(1, 2)
	if _, _, r := h.recv(2, 1, 0); r != -wasi.EBADF {
		t.Errorf("recv on the write end = %d", r)
	}
	if n := h.send(1, "x", "", 0); n != -wasi.EBADF {
		t.Errorf("send on the read end = %d", n)
	}
	if n := h.send(2, "", "", 0); n != 0 {
		t.Errorf("send nothing = %d", n)
	}
	for _, peer := range []int32{0, 1} {
		if name, errno := h.name(1, peer, 64); name != "" || errno != 0 {
			t.Errorf("name = %q, %d", name, errno)
		}
	}
	if errno := h.x.shutdown(h.ctx, 1, 3); errno != 0 {
		t.Errorf("shutdown = %d", errno)
	}
	if errno := h.x.listen(h.ctx, 1, 3); errno != errnoENOTSOCK {
		t.Errorf("listen = %d, want ENOTSOCK", errno)
	}
}

func TestSocketNativeShutdown(t *testing.T) {
	h := newSocketHarness(t)
	h.open(4, socketTestTCP)
	if errno := h.x.shutdown(h.ctx, 4, 3); errno != wasi.ENOTCONN {
		t.Errorf("shutdown unconnected = %d", errno)
	}
	h.connected(1, 2, 3)
	for _, how := range []int32{0, 4} {
		if errno := h.x.shutdown(h.ctx, 1, how); errno != wasi.EINVAL {
			t.Errorf("shutdown(%d) = %d", how, errno)
		}
	}
	if errno := h.x.shutdown(h.ctx, 1, 2); errno != 0 {
		t.Errorf("shutdown(SHUT_WR) = %d", errno)
	}
	if _, _, r := h.recv(2, 1, 0); r != 0 {
		t.Errorf("recv = %d, want the end", r)
	}
	if n := h.send(2, "x", "", 0); n != 1 {
		t.Errorf("send the other way = %d", n)
	}
	if s := h.recvAll(1, 1); s != "x" {
		t.Errorf("recv = %q", s)
	}
}

func TestSocketNativeConnect(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestTCP)
	if errno := h.connect(1, socketClosedPort(t), 0); errno != wasi.ECONNREFUSED {
		t.Errorf("connect = %d, want ECONNREFUSED", errno)
	}
	h.open(2, socketTestTCP)
	if errno := h.connect(2, socketClosedPort(t), 1); errno != wasi.EINPROGRESS && errno != wasi.ECONNREFUSED {
		t.Errorf("connect = %d, want EINPROGRESS", errno)
	} else if errno == wasi.EINPROGRESS {
		if _, n := socketPoll(h, []int32{2}, []int32{socketPollOut}, 5000); n != 1 {
			t.Errorf("poll = %d", n)
		}
		if v, _ := h.getoptInt(2, socketLevelSocket, socketOptError); v != wasi.ECONNREFUSED {
			t.Errorf("SO_ERROR = %d, want ECONNREFUSED", v)
		}
	}
	for _, addr := range []string{"nowhere", "1.2.3.4", "[::1%eth0]:1", "/a/path"} {
		h.open(3, socketTestTCP6)
		if errno := h.connect(3, addr, 0); errno != wasi.EINVAL {
			t.Errorf("connect to %q = %d, want EINVAL", addr, errno)
		}
		h.x.close(h.ctx, 3)
	}
	h.connected(4, 5, 6)
	name, _ := h.name(4, 1, 64)
	if errno := h.connect(4, name, 0); errno != wasi.EISCONN {
		t.Errorf("connect twice = %d, want EISCONN", errno)
	}
	// The other process's view of the file is as before after a connect.
	h.open(7, socketTestTCP)
	f, done, err := h.tab.ChildFile(7)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	listener, _ := h.name(6, 0, 64)
	if errno := h.connect(7, listener, 0); errno != 0 {
		t.Errorf("connect a blocking file = %d", errno)
	}
	if fl, err := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0); err != nil || fl&unix.O_NONBLOCK != 0 {
		t.Errorf("flags %#x, %v", fl, err)
	}
}

// A connect that nobody answers ends with SO_SNDTIMEO, or an interrupt.
func TestSocketNativeConnectWaits(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestTCP)
	// TEST-NET-1 is nobody's.
	const nobody = "192.0.2.1:9"
	if errno := h.connect(1, nobody, 1); errno != wasi.EINPROGRESS {
		t.Skipf("connect to %s = %d", nobody, errno)
	}
	if got, n := socketPoll(h, []int32{1}, []int32{socketPollOut}, 100); n != 0 {
		t.Skipf("%s answers: %v", nobody, got)
	}
	h.open(2, socketTestTCP)
	h.setoptBytes(2, socketLevelSocket, socketOptSndtimeo, socketTimeval(socketSoon))
	if errno := h.connect(2, nobody, 0); errno != wasi.EINPROGRESS {
		t.Errorf("connect after SO_SNDTIMEO = %d, want EINPROGRESS", errno)
	}
	h.open(3, socketTestTCP)
	got := socketGo(func() int32 { return h.connect(3, nobody, 0) })
	socketStillBlocked(t, "connect", got)
	close(h.run.intr)
	if errno := socketResult(t, "connect", got); errno != wasi.EINTR {
		t.Errorf("connect = %d, want EINTR", errno)
	}
}

func TestSocketNativeUnix(t *testing.T) {
	dir := socketShortTempDir(t)
	h := newSocketHarness(t)
	// What the guest calls /g is dir.
	h.tab.hostPath = func(p string) (string, bool, bool) {
		rest, ok := strings.CutPrefix(p, "/g/")
		return dir + "/" + rest, !strings.HasPrefix(rest, "ro"), ok
	}
	h.open(1, socketTestUnix)
	for path, want := range map[string]int32{"/x": wasi.ENOENT, "/g/ro": wasi.EROFS, "/g/" + strings.Repeat("a", 200): errnoENAMETOOLONG} {
		if errno := h.bind(1, path); errno != want {
			t.Errorf("bind %q = %d, want %d", path, errno, want)
		}
	}
	if errno := h.bind(1, "/g/s"); errno != 0 {
		t.Fatalf("bind = %d", errno)
	}
	if errno := h.x.listen(h.ctx, 1, 4); errno != 0 {
		t.Fatalf("listen = %d", errno)
	}
	h.open(2, socketTestUnix)
	if errno := h.connect(2, "/g/s", 0); errno != 0 {
		t.Fatalf("connect = %d", errno)
	}
	if errno := h.x.accept(h.ctx, 1, 3, 0); errno != 0 {
		t.Fatalf("accept = %d", errno)
	}
	for _, tt := range []struct {
		fd, peer int32
		want     string
	}{{1, 0, "/g/s"}, {2, 1, "/g/s"}, {3, 0, "/g/s"}, {2, 0, ""}, {3, 1, ""}} {
		if name, errno := h.name(tt.fd, tt.peer, 256); errno != 0 || name != tt.want {
			t.Errorf("name(%d, %d) = %q, %d, want %q", tt.fd, tt.peer, name, errno, tt.want)
		}
	}
	h.open(4, socketTestUnixgram)
	h.open(5, socketTestUnixgram)
	if errno := h.bind(4, "/g/d"); errno != 0 {
		t.Fatalf("bind = %d", errno)
	}
	if n := h.send(5, "one", "/g/d", 0); n != 3 {
		t.Errorf("sendto from an unbound socket = %d", n)
	}
	if s, from, _ := h.recv(4, 10, 0); s != "one" || from != "" {
		t.Errorf("recv = %q from %q", s, from)
	}
	if errno := h.bind(5, "/g/e"); errno != 0 {
		t.Fatalf("bind = %d", errno)
	}
	h.send(5, "two", "/g/d", 0)
	if s, from, _ := h.recv(4, 10, 0); s != "two" || from != "/g/e" {
		t.Errorf("recv = %q from %q", s, from)
	}
	// An empty datagram is one too.
	h.send(5, "", "/g/d", 0)
	if n := h.x.available(h.ctx, 4); n != 0 {
		t.Errorf("available = %d", n)
	}
	if _, _, r := h.recv(4, 10, socketMsgDontwait); r != 0 {
		t.Errorf("recv = %d", r)
	}
	if n := h.send(5, "x", "/elsewhere", 0); n != -wasi.ENOENT {
		t.Errorf("sendto outside = %d", n)
	}
}

// The names of Linux that are no files need the network.
func TestSocketNativeAbstract(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestUnix)
	name := "\x00gophper/" + t.TempDir()
	errno := h.bind(1, name[:40])
	if !socketAbstract {
		if errno != wasi.ENOENT {
			t.Errorf("bind = %d, want ENOENT", errno)
		}
		return
	}
	if errno != 0 {
		t.Fatalf("bind = %d", errno)
	}
	if got, _ := h.name(1, 0, 256); got != name[:40] {
		t.Errorf("name = %q", got)
	}
	h.open(2, socketTestUnix)
	if errno := h.bind(2, ""); errno != 0 {
		t.Errorf("bind to any name = %d", errno)
	}
	if got, _ := h.name(2, 0, 256); len(got) != 6 || got[0] != 0 {
		t.Errorf("name = %q", got)
	}
	h.tab.network = false
	h.open(3, socketTestUnix)
	for _, n := range []string{name[:40], ""} {
		if errno := h.bind(3, n); errno != wasi.EACCES {
			t.Errorf("bind %q without the network = %d, want EACCES", n, errno)
		}
	}
}

func TestSocketNativePairTypes(t *testing.T) {
	h := newSocketHarness(t)
	h.pair(1, 2, socketTypeDgram)
	h.send(1, "one", "", 0)
	h.send(1, "two", "", 0)
	if n := h.x.available(h.ctx, 2); n != 3 {
		t.Errorf("available = %d", n)
	}
	if s, _, _ := h.recv(2, 10, 0); s != "one" {
		t.Errorf("recv = %q", s)
	}
	if errno := h.x.pair(h.ctx, 3, 4, 99, 0); errno == 0 {
		t.Error("a pair of an unknown type")
	}
}

// Without the network, a socket opens and takes options, and reaches nothing.
func TestSocketNativeNoNetwork(t *testing.T) {
	h := newSocketHarness(t)
	h.connected(8, 9, 7)
	h.tab.network = false
	if errno := h.x.open(h.ctx, 1, socketFamilyInet, socketTypeRaw, 1); errno != wasi.EACCES {
		t.Errorf("open a raw socket = %d", errno)
	}
	h.open(1, socketTestTCP)
	h.open(2, socketTestUDP)
	for name, got := range map[string]int32{
		"connect TCP": h.connect(1, "127.0.0.1:1", 0), "connect UDP": h.connect(2, "127.0.0.1:1", 0),
		"bind TCP": h.bind(1, "127.0.0.1:0"), "bind UDP": h.bind(2, "127.0.0.1:0"),
		"listen": h.x.listen(h.ctx, 1, 1), "sendto": -h.send(2, "x", "127.0.0.1:1", 0),
		"sendmsg": -h.sendmsg(2, "x", "127.0.0.1:1", nil, 0),
	} {
		if got != wasi.EACCES {
			t.Errorf("%s = %d, want EACCES", name, got)
		}
	}
	if errno := h.setoptInt(1, socketLevelTCP, socketOptNodelay, 1); errno != 0 {
		t.Errorf("TCP_NODELAY = %d", errno)
	}
	h.pair(3, 4, socketTypeStream)
	if n := h.send(3, "x", "", 0); n != 1 {
		t.Errorf("send on a pair = %d", n)
	}
	if h.tab.Network() {
		t.Error("Network() says yes")
	}
}

// socketControlBytes is one control message in the ABI.
func socketControlBytes(level, typ int32, data ...int32) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(socketControlHeader+4*len(data)))
	for _, v := range append([]int32{level, typ}, data...) {
		b = binary.LittleEndian.AppendUint32(b, uint32(v))
	}
	return b
}

// socketControlInts splits control messages into level, type and data.
func socketControlInts(t *testing.T, b []byte) (msgs [][]int32) {
	t.Helper()
	for len(b) > 0 {
		n := int(binary.LittleEndian.Uint32(b))
		if n < socketControlHeader || n > len(b) {
			t.Fatalf("control message of %d bytes in %d", n, len(b))
		}
		var m []int32
		for i := 4; i+4 <= n; i += 4 {
			m = append(m, int32(binary.LittleEndian.Uint32(b[i:])))
		}
		msgs = append(msgs, m)
		b = b[min((n+3)&^3, len(b)):]
	}
	return msgs
}

// A socket and a pipe go over a Unix socket, and work under a new fd.
func TestSocketNativeRights(t *testing.T) {
	h := newSocketHarness(t)
	h.pair(1, 2, socketTypeStream)
	h.connected(3, 4, 5)
	h.pipe(6, 7)
	rights := socketControlBytes(socketLevelSocket, 1, 3, -1, 6, -1, 7, -1)
	if n := h.sendmsg(1, "x", "", rights, 0); n != 1 {
		t.Fatalf("sendmsg = %d", n)
	}
	r := h.recvmsg(2, 10, 256, 0)
	msgs := socketControlInts(t, r.control)
	if r.data != "x" || r.flags != 0 || len(msgs) != 1 || len(msgs[0]) != 8 || msgs[0][0] != socketLevelSocket || msgs[0][1] != 1 {
		t.Fatalf("recvmsg = %+v, %v", r, msgs)
	}
	for i, tt := range []struct{ fd, want int32 }{{13, socketFamilyInet<<8 | socketTypeStream}, {16, 0}, {17, 0}} {
		handle, keep := msgs[0][2+2*i], msgs[0][3+2*i]
		if handle < 0 || keep != -1 {
			t.Fatalf("right %d = %d, %d", i, handle, keep)
		}
		if got := h.x.adopt(h.ctx, handle, tt.fd); got != tt.want {
			t.Errorf("adopt = %#x, want %#x", got, tt.want)
		}
	}
	for _, fd := range []int32{3, 6, 7} {
		h.x.close(h.ctx, fd)
	}
	h.send(4, "tcp", "", 0)
	if s := h.recvAll(13, 3); s != "tcp" {
		t.Errorf("recv = %q", s)
	}
	h.send(17, "pipe", "", 0)
	if s := h.recvAll(16, 4); s != "pipe" {
		t.Errorf("recv = %q", s)
	}
	if v, errno := h.getoptInt(13, socketLevelSocket, socketOptDomain); errno != 0 || v != socketFamilyInet {
		t.Errorf("SO_DOMAIN = %d, %d", v, errno)
	}
	h.x.close(h.ctx, 17)
	if _, _, r := h.recv(16, 1, 0); r != 0 {
		t.Errorf("recv = %d, want the end", r)
	}
}

// Descriptors that do not fit are closed, and so are those the guest does
// not take.
func TestSocketNativeRightsCut(t *testing.T) {
	h := newSocketHarness(t)
	h.pair(1, 2, socketTypeStream)
	h.pipe(6, 7)
	rights := socketControlBytes(socketLevelSocket, 1, 7, -1, 7, -1)
	for _, room := range []uint32{socketControlHeader + 8, socketControlHeader, 0} {
		h.sendmsg(1, "x", "", rights, 0)
		r := h.recvmsg(2, 1, room, 0)
		if r.n != 1 || r.flags != socketMsgCtrunc || len(r.control) > int(room) {
			t.Errorf("recvmsg with room for %d = %+v", room, r)
		}
		for _, m := range socketControlInts(t, r.control) {
			if got := h.x.adopt(h.ctx, m[2], -1); got != 0 {
				t.Errorf("adopt as nothing = %d", got)
			}
		}
	}
	h.sendmsg(1, "x", "", rights, 0)
	h.recvmsg(2, 1, 256, 0)
	h.x.close(h.ctx, 7)
	got := socketGo(func() int32 { _, _, r := h.recv(6, 1, 0); return r })
	socketStillBlocked(t, "recv with descriptors not taken", got)
	h.tab.Close()
	if r := socketResult(t, "recv", got); r != -wasi.EBADF && r != 0 {
		t.Errorf("recv = %d", r)
	}
}

// A file that only the guest has comes back as the duplicate it kept, and
// one with a host file can go to another process.
func TestSocketNativeRightsFile(t *testing.T) {
	h := newSocketHarness(t)
	f, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	h.tab.Descriptor = func(fd int32) (uintptr, bool) { return f.Fd(), fd == 50 }
	h.pair(1, 2, socketTypeDgram)
	const none = -1
	h.sendmsg(1, "x", "", socketControlBytes(socketLevelSocket, 1, 0, 60, 50, 61), 0)
	child := h.fork()
	for _, in := range []*socketHarness{h, child} {
		if in == child {
			// The child has the parent's fds from before the fork.
			h.sendmsg(1, "x", "", socketControlBytes(socketLevelSocket, 1, 50, 62), 0)
		}
		m := socketControlInts(t, in.recvmsg(2, 1, 256, 0).control)
		if in == h && (len(m) != 1 || len(m[0]) != 6 || m[0][2] != none || m[0][3] != 60 || m[0][4] != none || m[0][5] != 61) {
			t.Fatalf("control = %v", m)
		}
		if in == child && (len(m) != 1 || len(m[0]) != 4 || m[0][2] != none || m[0][3] != 61) {
			t.Fatalf("control in the child = %v", m)
		}
	}
	// Another instance gets the host's file.
	h.sendmsg(1, "x", "", socketControlBytes(socketLevelSocket, 1, 50, 63), 0)
	m := socketControlInts(t, child.recvmsg(2, 1, 256, 0).control)
	if len(m) != 1 || m[0][2] < 0 {
		t.Fatalf("control = %v", m)
	}
	if got := child.x.adopt(child.ctx, m[0][2], 70); got != 0 {
		t.Errorf("adopt = %d", got)
	}
	if n := child.send(70, "written", "", 0); n != 7 {
		t.Errorf("send = %d", n)
	}
	if b, err := os.ReadFile(f.Name()); err != nil || string(b) != "written" {
		t.Errorf("the file holds %q, %v", b, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if s, _, _ := child.recv(70, 20, 0); s != "written" {
		t.Errorf("recv = %q", s)
	}
	// Given up, it is not found again.
	h.x.close(h.ctx, 62)
	h.x.close(h.ctx, 63)
	if len(h.tab.sent) != 0 {
		t.Errorf("%d files kept", len(h.tab.sent))
	}
	if n := h.sendmsg(1, "x", "", socketControlBytes(socketLevelSocket, 1, 0, none), 0); n != -wasi.EBADF {
		t.Errorf("sendmsg of no fd = %d, want -EBADF", n)
	}
}

func TestSocketNativeControlErrors(t *testing.T) {
	h := newSocketHarness(t)
	h.pair(1, 2, socketTypeStream)
	for name, ctl := range map[string][]byte{
		"unknown":   socketControlBytes(99, 1, 1),
		"too long":  append(binary.LittleEndian.AppendUint32(nil, 100), make([]byte, 8)...),
		"too short": append(binary.LittleEndian.AppendUint32(nil, 4), make([]byte, 8)...),
		"timestamp": socketControlBytes(socketLevelSocket, 29, 1, 1),
	} {
		if n := h.sendmsg(1, "x", "", ctl, 0); n != -wasi.EINVAL {
			t.Errorf("%s = %d, want -EINVAL", name, n)
		}
	}
}

// The control messages of a datagram, as IPV6_RECVPKTINFO and others ask.
func TestSocketNativeIPv6Control(t *testing.T) {
	lo := socketLoopback(t)
	h := newSocketHarness(t)
	h.open(1, socketTestUDP6)
	if errno := h.bind(1, "[::1]:0"); errno != 0 {
		t.Skipf("no IPv6 here: %d", errno)
	}
	self, _ := h.name(1, 0, 64)
	for _, opt := range []int32{49, 51, 66} {
		if errno := h.setoptInt(1, socketLevelIPv6, opt, 1); errno != 0 {
			t.Errorf("option %d = %d", opt, errno)
		}
	}
	if errno := h.setoptInt(1, socketLevelSocket, 29, 1); errno != 0 {
		t.Errorf("SO_TIMESTAMP = %d", errno)
	}
	ctl := append(socketControlBytes(socketLevelIPv6, 52, 40), socketControlBytes(socketLevelIPv6, 67, 0x20)...)
	ctl = append(ctl, socketControlBytes(socketLevelIPv6, 50, 0, 0, 0, 1<<24, int32(lo))...)
	if n := h.sendmsg(1, "x", self, ctl, 0); n != 1 {
		t.Fatalf("sendmsg = %d", n)
	}
	seen := map[[2]int32][]int32{}
	for _, m := range socketControlInts(t, h.recvmsg(1, 1, 256, 0).control) {
		seen[[2]int32{m[0], m[1]}] = m[2:]
	}
	if v := seen[[2]int32{socketLevelIPv6, 52}]; len(v) != 1 || v[0] != 40 {
		t.Errorf("hop limit = %v", v)
	}
	if v := seen[[2]int32{socketLevelIPv6, 67}]; len(v) != 1 || v[0] != 0x20 {
		t.Errorf("traffic class = %v", v)
	}
	if v := seen[[2]int32{socketLevelIPv6, 50}]; len(v) != 5 || v[3] != 1<<24 || v[4] != int32(lo) {
		t.Errorf("packet info = %v", v)
	}
	if v := seen[[2]int32{socketLevelSocket, 29}]; len(v) != 4 || time.Since(time.Unix(int64(v[0]), 0)).Abs() > time.Minute {
		t.Errorf("timestamp = %v", v)
	}
}

func TestSocketNativeIPv4Control(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestUDP)
	h.bind(1, "127.0.0.1:0")
	self, _ := h.name(1, 0, 64)
	h.setoptInt(1, socketLevelIP, 12, 1)
	h.setoptInt(1, socketLevelIP, 2, 21)
	h.send(1, "x", self, 0)
	found := false
	for _, m := range socketControlInts(t, h.recvmsg(1, 1, 256, 0).control) {
		if m[0] == socketLevelIP && m[1] == 2 {
			found = len(m) == 3 && m[2] == 21
		}
	}
	if !found {
		t.Error("no IP_TTL")
	}
}

// Nothing is left open, and every wait is over.
func TestSocketNativeNoLeaks(t *testing.T) {
	count := func() int {
		n := 0
		for fd := range 1024 {
			if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
				n++
			}
		}
		return n
	}
	before := count()
	h := newSocketHarness(t)
	h.connected(1, 2, 3)
	h.pipe(4, 5)
	h.pair(6, 7, socketTypeStream)
	h.sendmsg(6, "x", "", socketControlBytes(socketLevelSocket, 1, 1, -1, 0, 60), 0)
	h.recvmsg(7, 1, 256, 0)
	h.sendmsg(6, "x", "", socketControlBytes(socketLevelSocket, 1, 1, -1, 0, 61), 0)
	h.recv(7, 1, 0)
	h.setoptBytes(1, socketLevelSocket, socketOptRcvtimeo, socketTimeval(time.Millisecond))
	h.recv(1, 1, 0)
	f := h.fork()
	h.tab.Close()
	f.tab.Close()
	if after := count(); after != before {
		t.Errorf("%d descriptors open, were %d", after, before)
	}
}

// On a connected datagram socket, sendto may name the peer, as on Linux.
func TestSocketNativeSendtoPeer(t *testing.T) {
	h := newSocketHarness(t)
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }() // The test is over.
	peer := server.LocalAddr().String()
	h.open(1, socketTestUDP)
	if errno := h.connect(1, peer, 0); errno != 0 {
		t.Fatalf("connect = %d", errno)
	}
	if n := h.send(1, "x", peer, 0); n != 1 {
		t.Errorf("sendto the peer = %d, want 1", n)
	}
}

// A poll takes files of WASI's too, such as stdin, and an interrupt ends it.
func TestSocketNativePollFile(t *testing.T) {
	h := newSocketHarness(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = errors.Join(r.Close(), w.Close()) }() // The test is over.
	h.tab.Descriptor = func(fd int32) (uintptr, bool) { return r.Fd(), fd == 0 }
	h.pair(3, 4, 1)
	poll := func(fds []int32, timeout int32) (int32, []int32) {
		mem := h.m.Memory()
		for i, fd := range fds {
			want := socketPollIn
			if fd < 3 {
				want |= socketPollFile
			}
			mem.WriteUint32Le(1024+uint32(i)*4, uint32(fd))
			mem.WriteUint32Le(1088+uint32(i)*4, uint32(want))
		}
		n := h.x.poll(h.ctx, h.m, 1024, 1088, 1152, int32(len(fds)), timeout)
		got := make([]int32, len(fds))
		for i := range got {
			v, _ := mem.ReadUint32Le(1152 + uint32(i)*4)
			got[i] = int32(v)
		}
		return n, got
	}
	if n, _ := poll([]int32{0, 3}, 1); n != 0 {
		t.Errorf("nothing to read: %d", n)
	}
	if n, _ := poll([]int32{1}, 1); n != -wasi.ENOTSUP {
		t.Errorf("a file that is none of the host's: %d", n)
	}
	waiting := socketGo(func() int32 { n, _ := poll([]int32{0}, -1); return n })
	time.Sleep(20 * time.Millisecond)
	close(h.run.intr)
	if n := <-waiting; n != -wasi.EINTR {
		t.Errorf("interrupted: %d", n)
	}
	h.run.intr = make(chan struct{})
	waiting = socketGo(func() int32 { n, _ := poll([]int32{3, 0}, -1); return n })
	time.Sleep(20 * time.Millisecond)
	if _, err := w.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	if n := <-waiting; n != 1 {
		t.Errorf("input on the file: %d", n)
	}
	if n, got := poll([]int32{3, 0}, 0); n != 1 || got[0] != 0 || got[1] != socketPollIn {
		t.Errorf("input on the file: %d %v", n, got)
	}
}

// A socket keeps the relative name it was bound to, as in the kernel.
func TestSocketNativeRelativeName(t *testing.T) {
	h := newSocketHarness(t)
	dir, err := os.MkdirTemp("/tmp", "gophper") // A short path: a socket's has 104 bytes.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) }) // Only a leftover.
	h.open(3, socketKindTest{socketFamilyUnix, socketTypeStream})
	if errno := h.bind(3, dir+"\x00s.sock"); errno != 0 {
		t.Fatalf("bind: %d", errno)
	}
	if errno := h.x.listen(h.ctx, 3, 1); errno != 0 {
		t.Fatalf("listen: %d", errno)
	}
	if _, err := os.Stat(dir + "/s.sock"); err != nil {
		t.Error(err)
	}
	h.open(4, socketKindTest{socketFamilyUnix, socketTypeStream})
	if errno := h.connect(4, dir+"/s.sock", 0); errno != 0 {
		t.Fatalf("connect: %d", errno)
	}
	for _, tt := range []struct{ fd, peer int32 }{{3, 0}, {4, 1}} {
		if name, errno := h.name(tt.fd, tt.peer, 200); name != "s.sock" || errno != 0 {
			t.Errorf("name of %v: %q, %d", tt, name, errno)
		}
	}
}

// A longer poll(2) can keep the Go runtime from stopping the world.
func TestSocketPollTimeout(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		name     string
		until    time.Time
		min, max int
	}{
		{"no end", time.Time{}, 100, 100},
		{"far", now.Add(time.Hour), 100, 100},
		{"near", now.Add(50 * time.Millisecond), 1, 50},
		{"past", now.Add(-time.Second), 0, 0},
	} {
		if got := socketPollTimeout(tt.until); got < tt.min || got > tt.max {
			t.Errorf("%s: %d ms, want %d to %d", tt.name, got, tt.min, tt.max)
		}
	}
}

// PHP reads each FastCGI request with several small calls, so none may make a
// buffer as large as the control messages need.
func TestSocketRecvMemory(t *testing.T) {
	h := newSocketHarness(t)
	h.pair(1, 2, socketTypeStream)
	const calls = 200
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range calls {
		h.send(1, "12345678", "", 0)
		if s := h.recvAll(2, 8); s != "12345678" {
			t.Fatalf("recv = %q", s)
		}
	}
	runtime.ReadMemStats(&after)
	if n := (after.TotalAlloc - before.TotalAlloc) / calls; n > socketMaxControl/4 {
		t.Errorf("%d bytes for each call", n)
	}
}
