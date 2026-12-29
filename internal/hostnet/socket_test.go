package hostnet

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// The tests here hold for both kinds of sockets, on every host.

// socketSoon is long enough for another goroutine to block in a call.
const socketSoon = 50 * time.Millisecond

// socketLate is long enough for anything that is to happen at all.
const socketLate = 10 * time.Second

// socketGo runs f in a goroutine and returns where its result arrives.
func socketGo[T any](f func() T) <-chan T {
	c := make(chan T, 1)
	go func() { c <- f() }()
	return c
}

func socketResult[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(socketLate):
		t.Fatalf("%s did not end", what)
	}
	panic("unreachable")
}

func socketStillBlocked[T any](t *testing.T, what string, c <-chan T) {
	t.Helper()
	select {
	case v := <-c:
		t.Fatalf("%s ended with %v", what, v)
	case <-time.After(socketSoon):
	}
}

// listen opens a listener at fd on a free port, and returns its address.
func (h *socketHarness) listen(fd int32) string {
	h.t.Helper()
	h.open(fd, socketTestTCP)
	if errno := h.bind(fd, "127.0.0.1:0"); errno != 0 {
		h.t.Fatalf("bind = %d", errno)
	}
	if errno := h.x.listen(h.ctx, fd, 16); errno != 0 {
		h.t.Fatalf("listen = %d", errno)
	}
	addr, errno := h.name(fd, 0, 64)
	if errno != 0 {
		h.t.Fatalf("name = %d", errno)
	}
	return addr
}

// dial connects a new socket at fd.
func (h *socketHarness) dial(fd int32, addr string) {
	h.t.Helper()
	h.open(fd, socketTestTCP)
	if errno := h.connect(fd, addr, 0); errno != 0 {
		h.t.Fatalf("connect = %d", errno)
	}
}

// connected makes fds a and b the ends of a TCP connection. listener is a
// free fd.
func (h *socketHarness) connected(a, b, listener int32) {
	h.t.Helper()
	h.dial(a, h.listen(listener))
	if errno := h.x.accept(h.ctx, listener, b, 0); errno != 0 {
		h.t.Fatalf("accept = %d", errno)
	}
}

func (h *socketHarness) pipe(r, w int32) {
	h.t.Helper()
	if errno := h.x.pipeOpen(h.ctx, r, w); errno != 0 {
		h.t.Fatalf("pipe_open = %d", errno)
	}
}

func socketTimeval(d time.Duration) []byte {
	b := binary.LittleEndian.AppendUint64(nil, uint64(d/time.Second))
	return binary.LittleEndian.AppendUint64(b, uint64(d%time.Second/time.Microsecond))
}

// Every host function is exported under the name gophper-wasm imports.
func TestSocketExports(t *testing.T) {
	defs := wasi.Exports{}
	ExportSockets(defs, func(context.Context) *Sockets { return nil })
	var names []string
	for name := range defs {
		names = append(names, name)
	}
	slices.Sort(names)
	want := "net_interfaces pipe_open pty_open sock_accept sock_adopt sock_atmark sock_available sock_bind sock_close " +
		"sock_connect sock_getopt sock_listen sock_name sock_open sock_pair sock_poll sock_recv sock_recvmsg " +
		"sock_send sock_sendmsg sock_setopt sock_shutdown"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("exports:\n%s\nwant:\n%s", got, want)
	}
}

func TestSocketOpenRefused(t *testing.T) {
	h := newSocketHarness(t)
	if errno := h.x.open(h.ctx, 1, 99, socketTypeStream, 0); errno != wasi.EAFNOSUPPORT {
		t.Errorf("open an unknown family = %d, want EAFNOSUPPORT", errno)
	}
	for _, typ := range []int32{0, 6, 99} {
		if errno := h.x.open(h.ctx, 1, socketFamilyInet, typ, 0); errno != wasi.EPROTONOSUPPORT {
			t.Errorf("open type %d = %d, want EPROTONOSUPPORT", typ, errno)
		}
	}
	if errno := h.x.open(h.ctx, 1, socketFamilyInet, socketTypeStream, socketLevelUDP); errno == 0 {
		t.Error("a stream of UDP opened")
	}
}

// A socket tells what it was opened as, in the ABI's numbers.
func TestSocketIdentity(t *testing.T) {
	h := newSocketHarness(t)
	for _, tt := range []struct {
		kind     socketKindTest
		protocol int32
	}{
		{socketTestTCP, socketLevelTCP},
		{socketTestTCP6, socketLevelTCP},
		{socketTestUDP, socketLevelUDP},
		{socketTestUDP6, socketLevelUDP},
		{socketTestUnix, 0},
		{socketTestUnixgram, 0},
	} {
		h.open(1, tt.kind)
		for opt, want := range map[int32]int32{
			socketOptDomain: tt.kind.family, socketOptType: tt.kind.typ, socketOptProtocol: tt.protocol, socketOptError: 0,
		} {
			if v, errno := h.getoptInt(1, socketLevelSocket, opt); errno != 0 || v != want {
				t.Errorf("%v: option %d = %d, errno %d, want %d", tt.kind, opt, v, errno, want)
			}
		}
		h.x.close(h.ctx, 1)
	}
}

func TestSocketIPv6(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestTCP6)
	if name, _ := h.name(1, 0, 64); name != "[::]:0" {
		t.Errorf("name = %q", name)
	}
	if errno := h.bind(1, "[::1]:0"); errno != 0 {
		t.Skipf("no IPv6 here: bind = %d", errno)
	}
	if errno := h.x.listen(h.ctx, 1, 1); errno != 0 {
		t.Fatalf("listen = %d", errno)
	}
	addr, _ := h.name(1, 0, 64)
	h.open(2, socketTestTCP6)
	if errno := h.connect(2, addr, 0); errno != 0 {
		t.Fatalf("connect to %s = %d", addr, errno)
	}
	if peer, _ := h.name(2, 1, 64); peer != addr {
		t.Errorf("peer = %q, want %q", peer, addr)
	}
}

// getsockopt cuts a value to the room there is, and setsockopt refuses one
// that is too short, too long or outside the memory.
func TestSocketOptionValues(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestTCP)
	linger := append(socketIntValue(1), socketIntValue(7)...)
	if errno := h.setoptBytes(1, socketLevelSocket, socketOptLinger, linger); errno != 0 {
		t.Fatalf("SO_LINGER = %d", errno)
	}
	if v, errno := h.getoptBytes(1, socketLevelSocket, socketOptLinger); errno != 0 || !bytes.Equal(v, linger) {
		t.Errorf("SO_LINGER = %v, %d", v, errno)
	}
	if errno := h.x.getopt(h.ctx, h.m, 1, socketLevelSocket, socketOptLinger, socketValueOff, 4, socketLenOff); errno != 0 {
		t.Errorf("getopt with 4 bytes = %d", errno)
	}
	if n, _ := h.m.Memory().ReadUint32Le(socketLenOff); n != 4 {
		t.Errorf("wrote %d bytes, want 4", n)
	}
	for _, opt := range []int32{socketOptRcvtimeo, socketOptSndtimeo} {
		want := socketTimeval(1500 * time.Millisecond)
		if errno := h.setoptBytes(1, socketLevelSocket, opt, want); errno != 0 {
			t.Errorf("setopt(%d) = %d", opt, errno)
		}
		if v, errno := h.getoptBytes(1, socketLevelSocket, opt); errno != 0 || !bytes.Equal(v, want) {
			t.Errorf("getopt(%d) = %v, %d", opt, v, errno)
		}
		bad := binary.LittleEndian.AppendUint64(make([]byte, 8), 1e6)
		if errno := h.setoptBytes(1, socketLevelSocket, opt, bad); errno != errnoEDOM {
			t.Errorf("a million microseconds = %d, want EDOM", errno)
		}
	}
	for _, tt := range []struct {
		name string
		got  int32
		want int32
	}{
		{"short linger", h.setoptBytes(1, socketLevelSocket, socketOptLinger, linger[:4]), wasi.EINVAL},
		{"short timeout", h.setoptBytes(1, socketLevelSocket, socketOptRcvtimeo, linger), wasi.EINVAL},
		{"no value", h.setoptBytes(1, socketLevelSocket, socketOptKeepalive, nil), wasi.EINVAL},
		{"too long", h.x.setopt(h.ctx, h.m, 1, socketLevelSocket, socketOptKeepalive, 0, socketOptMax+1), wasi.EINVAL},
		{"negative length", h.x.setopt(h.ctx, h.m, 1, socketLevelSocket, socketOptKeepalive, 0, -1), wasi.EINVAL},
		{"outside memory", h.x.setopt(h.ctx, h.m, 1, socketLevelSocket, socketOptKeepalive, 1<<31, 4), errnoEFAULT},
		{"unknown option", h.setoptInt(1, socketLevelSocket, 9999, 1), errnoENOPROTOOPT},
		{"unknown level", h.setoptInt(1, 9999, 1, 1), errnoENOPROTOOPT},
		{"closed fd", h.setoptInt(9, socketLevelSocket, socketOptKeepalive, 1), wasi.EBADF},
		{"get negative room", h.x.getopt(h.ctx, h.m, 1, socketLevelSocket, socketOptLinger, 0, -1, socketLenOff), wasi.EINVAL},
		{"get outside memory", h.x.getopt(h.ctx, h.m, 1, socketLevelSocket, socketOptLinger, 1<<31, 8, socketLenOff), errnoEFAULT},
	} {
		if tt.got != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, tt.got, tt.want)
		}
	}
	if _, errno := h.getoptBytes(1, socketLevelSocket, 9999); errno != errnoENOPROTOOPT {
		t.Errorf("get an unknown option = %d", errno)
	}
	if _, errno := h.getoptBytes(9, socketLevelSocket, socketOptLinger); errno != wasi.EBADF {
		t.Errorf("get of a closed fd = %d", errno)
	}
}

// SO_RCVTIMEO ends a blocking recv and accept with EAGAIN.
func TestSocketReceiveTimeout(t *testing.T) {
	h := newSocketHarness(t)
	h.connected(1, 2, 3)
	for _, fd := range []int32{1, 3} {
		if errno := h.setoptBytes(fd, socketLevelSocket, socketOptRcvtimeo, socketTimeval(socketSoon)); errno != 0 {
			t.Fatalf("SO_RCVTIMEO = %d", errno)
		}
	}
	start := time.Now()
	if _, _, r := h.recv(1, 10, 0); r != -wasi.EAGAIN {
		t.Errorf("recv = %d, want -EAGAIN", r)
	}
	if d := time.Since(start); d < socketSoon/2 {
		t.Errorf("recv gave up after %v", d)
	}
	if errno := h.x.accept(h.ctx, 3, 4, 0); errno != wasi.EAGAIN {
		t.Errorf("accept = %d, want EAGAIN", errno)
	}
}

func TestSocketWaitall(t *testing.T) {
	h := newSocketHarness(t)
	h.connected(1, 2, 3)
	for _, flags := range []int32{socketMsgWaitall | socketMsgPeek, socketMsgWaitall} {
		if flags&socketMsgPeek != 0 {
			h.send(1, "abc", "", 0)
			f := h.fork()
			go func() {
				time.Sleep(socketSoon)
				f.send(1, "def", "", 0)
			}()
		}
		if got, _, _ := h.recv(2, 6, flags); got != "abcdef" {
			t.Errorf("recv with flags %#x = %q", flags, got)
		}
	}
	// The end of the stream cuts it short.
	h.send(1, "gh", "", 0)
	if errno := h.x.shutdown(h.ctx, 1, 2); errno != 0 {
		t.Fatalf("shutdown = %d", errno)
	}
	for _, flags := range []int32{socketMsgWaitall | socketMsgPeek, socketMsgWaitall} {
		if got, _, _ := h.recv(2, 6, flags); got != "gh" {
			t.Errorf("recv at the end with flags %#x = %q", flags, got)
		}
	}
}

// recvmsg tells of a datagram that did not fit, and MSG_TRUNC its length.
func TestSocketDatagramTruncated(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestUDP)
	if errno := h.bind(1, "127.0.0.1:0"); errno != 0 {
		t.Fatalf("bind = %d", errno)
	}
	self, _ := h.name(1, 0, 64)
	for _, tt := range []struct{ flags, want int32 }{{0, 4}, {socketMsgTrunc, 10}} {
		if n := h.send(1, "0123456789", self, 0); n != 10 {
			t.Fatalf("send = %d", n)
		}
		r := h.recvmsg(1, 4, 0, tt.flags)
		if r.n != tt.want || r.data != "0123" || r.flags&socketMsgTrunc == 0 || r.from != self {
			t.Errorf("recvmsg with flags %#x = %+v", tt.flags, r)
		}
	}
	if n := h.send(1, "0123", self, 0); n != 4 {
		t.Fatalf("send = %d", n)
	}
	if r := h.recvmsg(1, 4, 0, 0); r.n != 4 || r.flags != 0 {
		t.Errorf("recvmsg of all = %+v", r)
	}
}

// socketMessage is what recvmsg returned.
type socketMessage struct {
	n       int32
	data    string
	from    string
	control []byte
	flags   int32
}

const socketControlOff, socketFlagsOff = socketBufOff + socketBufCap/2, 2004

// recvmsg receives up to n bytes, and up to room bytes of control messages.
func (h *socketHarness) recvmsg(fd, n int32, room uint32, flags int32) socketMessage {
	mem := h.m.Memory()
	mem.WriteUint32Le(socketLenOff, 0)
	const ctlLenOff = socketFlagsOff + 4
	r := h.x.recvmsg(h.ctx, h.m, fd, socketBufOff, n, flags, socketOutOff, 256, socketLenOff, socketControlOff, room, ctlLenOff, socketFlagsOff)
	if r < 0 {
		return socketMessage{n: r}
	}
	fromLen, _ := mem.ReadUint32Le(socketLenOff)
	ctlLen, _ := mem.ReadUint32Le(ctlLenOff)
	got, _ := mem.ReadUint32Le(socketFlagsOff)
	return socketMessage{
		n: r, data: guestRead(h.t, h.m, socketBufOff, uint32(min(r, n))), from: guestRead(h.t, h.m, socketOutOff, fromLen),
		control: []byte(guestRead(h.t, h.m, socketControlOff, ctlLen)), flags: int32(got),
	}
}

// sendmsg sends data with control messages.
func (h *socketHarness) sendmsg(fd int32, data, to string, ctl []byte, flags int32) int32 {
	bp, bn := guestString(h.t, h.m, socketDataOff, data)
	tp, tn := guestString(h.t, h.m, socketToOff, to)
	h.m.Memory().Write(socketControlOff, ctl)
	return h.x.sendmsg(h.ctx, h.m, fd, bp, int32(bn), flags, tp, tn, socketControlOff, uint32(len(ctl)))
}

func TestSocketMessageErrors(t *testing.T) {
	h := newSocketHarness(t)
	if n := h.sendmsg(9, "x", "", nil, 0); n != -wasi.EBADF {
		t.Errorf("sendmsg on a closed fd = %d", n)
	}
	if r := h.recvmsg(9, 1, 0, 0); r.n != -wasi.EBADF {
		t.Errorf("recvmsg on a closed fd = %d", r.n)
	}
	if r := h.x.adopt(h.ctx, 1234, 5); r != -wasi.EBADF {
		t.Errorf("adopt nothing = %d", r)
	}
}

func TestSocketInterfaces(t *testing.T) {
	h := newSocketHarness(t)
	n := h.x.interfaces(h.ctx, h.m, socketBufOff, socketBufCap)
	if n <= 0 {
		t.Fatalf("interfaces = %d", n)
	}
	loopback := false
	for line := range strings.Lines(guestRead(t, h.m, socketBufOff, uint32(min(n, socketBufCap)))) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(f) != 6 {
			t.Fatalf("line %q", line)
		}
		loopback = loopback || slices.Contains(strings.Fields(f[5]), "127.0.0.1/8")
	}
	if !loopback {
		t.Error("no loopback interface")
	}
	if got := h.x.interfaces(h.ctx, h.m, socketBufOff, 1); got != n {
		t.Errorf("with little room = %d, want %d", got, n)
	}
	if got := h.x.interfaces(h.ctx, h.m, 1<<31, 1); got != -errnoEFAULT {
		t.Errorf("outside memory = %d", got)
	}
	h.tab.network = false
	if got := h.x.interfaces(h.ctx, h.m, socketBufOff, socketBufCap); got != 0 {
		t.Errorf("without the network = %d", got)
	}
}

// A pipe reports its end only after every instance closed the write end.
func TestSocketForkPipeEOF(t *testing.T) {
	parent := newSocketHarness(t)
	parent.pipe(1, 2)
	child := parent.fork()
	grandchild := child.fork()
	parent.x.close(parent.ctx, 2)
	got := socketGo(func() int32 { _, _, r := parent.recv(1, 10, 0); return r })
	socketStillBlocked(t, "recv with two writers", got)
	child.x.close(child.ctx, 2)
	socketStillBlocked(t, "recv with one writer", got)
	// The end of an instance closes what it has.
	grandchild.tab.Close()
	if r := socketResult(t, "recv", got); r != 0 {
		t.Errorf("recv = %d, want the end", r)
	}
	// The other instances still have the read end.
	if _, _, r := child.recv(1, 10, 0); r != 0 {
		t.Errorf("recv in the child = %d", r)
	}
}

// Closing in one instance leaves a call blocked in another alone. Both read
// what the other has not.
func TestSocketForkCloseWhileBlocked(t *testing.T) {
	parent := newSocketHarness(t)
	parent.connected(1, 2, 3)
	child := parent.fork()
	got := socketGo(func() string { s, _, _ := parent.recv(1, 10, 0); return s })
	polled := socketGo(func() int32 { _, n := socketPoll(child, []int32{1}, []int32{socketPollIn}, -1); return n })
	third := child.fork()
	third.x.close(third.ctx, 1)
	third.x.close(third.ctx, 2)
	socketStillBlocked(t, "recv", got)
	if n := parent.fork().send(2, "hello", "", 0); n != 5 {
		t.Fatalf("send = %d", n)
	}
	if s := socketResult(t, "recv", got); s != "hello" {
		t.Errorf("recv = %q", s)
	}
	parent.fork().send(2, "again", "", 0)
	if n := socketResult(t, "poll", polled); n != 1 {
		t.Errorf("poll = %d", n)
	}
}

// Closing a socket ends the call of the same instance on it.
func TestSocketForkOwnClose(t *testing.T) {
	parent := newSocketHarness(t)
	parent.connected(1, 2, 3)
	child := parent.fork()
	parentRecv := socketGo(func() int32 { _, _, r := parent.recv(1, 10, 0); return r })
	childAccept := socketGo(func() int32 { return child.x.accept(child.ctx, 3, 4, 0) })
	socketStillBlocked(t, "accept", childAccept)
	child.tab.Close()
	if r := socketResult(t, "accept", childAccept); r != wasi.EBADF {
		t.Errorf("accept = %d, want EBADF", r)
	}
	socketStillBlocked(t, "recv in the parent", parentRecv)
	parent.tab.Close()
	if r := socketResult(t, "recv", parentRecv); r >= 0 {
		t.Errorf("recv = %d, want an error", r)
	}
}

// An interrupt or the end of a run ends the calls of that instance only.
func TestSocketForkInterrupts(t *testing.T) {
	parent := newSocketHarness(t)
	parent.pipe(1, 2)
	a, b := parent.fork(), parent.fork()
	recv := func(h *socketHarness) <-chan int32 {
		return socketGo(func() int32 { _, _, r := h.recv(1, 10, 0); return r })
	}
	gotParent, gotA, gotB := recv(parent), recv(a), recv(b)
	socketStillBlocked(t, "recv", gotA)
	close(a.run.intr)
	if r := socketResult(t, "recv", gotA); r != -wasi.EINTR {
		t.Errorf("interrupted recv = %d, want -EINTR", r)
	}
	b.run.cancel()
	if r := socketResult(t, "recv", gotB); r != -wasi.EIO {
		t.Errorf("recv at the end of the run = %d, want -EIO", r)
	}
	socketStillBlocked(t, "recv in the parent", gotParent)
	parent.fork().send(2, "x", "", 0)
	if r := socketResult(t, "recv", gotParent); r != 1 {
		t.Errorf("recv = %d", r)
	}
}

// Options and shutdown belong to the socket, and names to the instance.
func TestSocketForkSharesState(t *testing.T) {
	parent := newSocketHarness(t)
	parent.connected(1, 2, 3)
	parent.send(2, "before", "", 0)
	if n := parent.x.available(parent.ctx, 1); n < 0 {
		t.Fatalf("available = %d", n)
	}
	child := parent.fork()
	if got := child.recvAll(1, 6); got != "before" {
		t.Errorf("data from before the fork = %q", got)
	}
	if errno := child.setoptBytes(1, socketLevelSocket, socketOptRcvtimeo, socketTimeval(socketSoon)); errno != 0 {
		t.Fatalf("SO_RCVTIMEO = %d", errno)
	}
	if _, _, r := parent.recv(1, 10, 0); r != -wasi.EAGAIN {
		t.Errorf("recv with the child's timeout = %d", r)
	}
	if errno := child.x.shutdown(child.ctx, 1, 2); errno != 0 {
		t.Fatalf("shutdown = %d", errno)
	}
	if n := parent.send(1, "x", "", 0); n != -wasi.EPIPE {
		t.Errorf("send after the child's shutdown = %d, want -EPIPE", n)
	}
	// The same fd is another socket in each.
	child.x.close(child.ctx, 1)
	child.open(1, socketTestUDP)
	if v, _ := parent.getoptInt(1, socketLevelSocket, socketOptType); v != socketTypeStream {
		t.Errorf("type in the parent = %d", v)
	}
	if child.tab.Run() != child.run || child.tab.Descriptor != nil {
		t.Error("the child has the parent's run or files")
	}
}

// A connect under way at the fork ends for both.
func TestSocketForkWhileConnecting(t *testing.T) {
	parent := newSocketHarness(t)
	addr := parent.listen(3)
	parent.open(1, socketTestTCP)
	if errno := parent.connect(1, addr, 1); errno != 0 && errno != wasi.EINPROGRESS {
		t.Fatalf("connect = %d", errno)
	}
	child := parent.fork()
	parent.run.cancel()
	if got, n := socketPoll(child, []int32{1}, []int32{socketPollOut}, 5000); n != 1 || got[0] != socketPollOut {
		t.Errorf("poll = %v, %d", got, n)
	}
	if v, _ := child.getoptInt(1, socketLevelSocket, socketOptError); v != 0 {
		t.Errorf("SO_ERROR = %d", v)
	}
}

// Workers forked with a listener share its connections: each is accepted
// once, and a worker that ends leaves the listener to the others.
func TestSocketForkPrefork(t *testing.T) {
	parent := newSocketHarness(t)
	addr := parent.listen(3)
	const workers, requests = 4, 40
	done := make(chan int, workers)
	var children []*socketHarness
	for range workers {
		h := parent.fork()
		children = append(children, h)
		go func() {
			served := 0
			defer func() { done <- served }()
			for {
				if errno := h.x.accept(h.ctx, 3, 4, 0); errno != 0 {
					// The end of a worker interrupts it, and closes the listener.
					if errno != wasi.EINTR && errno != wasi.EBADF {
						t.Errorf("accept = %d", errno)
					}
					return
				}
				if s, _, _ := h.recv(4, 100, 0); s != "" {
					h.send(4, "re: "+s, "", 0)
				}
				h.x.close(h.ctx, 4)
				served++
			}
		}()
	}
	// As a master does, which only waits.
	parent.x.close(parent.ctx, 3)
	client := newSocketHarness(t)
	for i := range requests {
		if i == requests/2 {
			close(children[0].run.intr)
			children[0].tab.Close()
		}
		client.dial(1, addr)
		client.send(1, "hi", "", 0)
		if s := client.recvAll(1, 6); s != "re: hi" {
			t.Fatalf("answer %q", s)
		}
		if _, _, r := client.recv(1, 10, 0); r != 0 {
			t.Fatalf("recv after the answer = %d", r)
		}
		client.x.close(client.ctx, 1)
	}
	for _, h := range children[1:] {
		close(h.run.intr)
	}
	total := 0
	for range workers {
		total += socketResult(t, "a worker", done)
	}
	if total != requests {
		t.Errorf("%d connections served, want %d", total, requests)
	}
	for _, h := range children {
		h.tab.Close()
	}
	// The last one closed the listener.
	client.open(1, socketTestTCP)
	if errno := client.connect(1, addr, 0); errno == 0 {
		t.Error("the listener is still open")
	}
}

// proc_open gives a child process an fd that the forks have too.
func TestSocketForkChildFile(t *testing.T) {
	parent := newSocketHarness(t)
	parent.pipe(1, 2)
	child := parent.fork()
	f, done, err := child.tab.ChildFile(2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("from the process"); err != nil {
		t.Fatal(err)
	}
	done()
	child.tab.Close()
	if s := parent.recvAll(1, 16); s != "from the process" {
		t.Errorf("recv = %q", s)
	}
	if n := parent.send(2, "still open", "", 0); n != 10 {
		t.Errorf("send in the parent = %d", n)
	}
}

// Two tables close the same sockets at the same time.
func TestSocketForkCloseRace(t *testing.T) {
	for range 20 {
		parent := newSocketHarness(t)
		parent.connected(1, 2, 3)
		parent.pipe(4, 5)
		child := parent.fork()
		blocked := socketGo(func() int32 { _, _, r := child.recv(1, 10, 0); return r })
		ended := socketGo(func() int32 { parent.tab.Close(); return 0 })
		runtime.Gosched()
		child.tab.Close()
		socketResult(t, "Close", ended)
		socketResult(t, "recv", blocked)
	}
}

func TestSocketPlaceholderFS(t *testing.T) {
	b, err := fs.ReadFile(SocketPlaceholderFS, "socket")
	if err != nil || len(b) != 0 {
		t.Errorf("ReadFile = %q, %v", b, err)
	}
	fi, err := fs.Stat(SocketPlaceholderFS, "socket")
	if err != nil || fi.Name() != "socket" || fi.IsDir() || fi.Mode() != 0o444 || fi.Size() != 0 || !fi.ModTime().IsZero() || fi.Sys() != nil {
		t.Errorf("Stat(socket) = %v, %v", fi, err)
	}
	di, err := fs.Stat(SocketPlaceholderFS, ".")
	if err != nil || di.Name() != "." || !di.IsDir() || !di.Mode().IsDir() {
		t.Errorf("Stat(.) = %v, %v", di, err)
	}
	if entries, err := fs.ReadDir(SocketPlaceholderFS, "."); err != nil || len(entries) != 0 {
		t.Errorf("ReadDir = %v, %v", entries, err)
	}
	if _, err := SocketPlaceholderFS.Open("other"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Open(other) = %v", err)
	}
}
