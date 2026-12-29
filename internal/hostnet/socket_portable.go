//go:build hostnet_portable || !(linux || darwin || freebsd)

//declscope:namespace socket

package hostnet

import (
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"sync"
	"time"

	"github.com/mpyw/gophper/internal/hostpath"
	"github.com/mpyw/gophper/internal/wasi"
)

// Sockets on package net, for the hosts without socket_native.go.
//
// A goroutine per socket reads ahead into a buffer, so recv and poll only
// look at buffered state. Every change to any socket of an instance or of
// its forks closes socketShared.changed, which is what poll and blocking
// calls wait on, along with the instance's interrupts.

// Kinds of sockets that package net has.
const (
	socketTCP      int32 = 1
	socketUDP      int32 = 2
	socketUnix     int32 = 3
	socketUnixgram int32 = 4
)

// socketShared is what an instance and its forks have in common.
type socketShared struct {
	// mu guards every entry, and the table of every instance.
	mu sync.Mutex
	// changed is closed on any change to any socket, then replaced.
	changed chan struct{}
}

// socketWaiters is the portable part of Sockets.
type socketWaiters struct{ shared *socketShared }

func newSocketWaiters() socketWaiters {
	return socketWaiters{&socketShared{changed: make(chan struct{})}}
}

// Fork returns the table of a forked instance, which runs as run. It has
// the same fds, on the same sockets: each closes once every table has
// closed it. Descriptor is not copied, as the child has files of its own.
//
// It must not run during another call of t's guest.
func (t *Sockets) Fork(run wasi.Run) *Sockets {
	c := NewSockets(run, t.hostPath, t.network)
	c.shared = t.shared
	t.namesMu.Lock()
	c.names = maps.Clone(t.names)
	t.namesMu.Unlock()
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	for fd, e := range t.entries {
		e.forks++
		c.entries[fd] = e
	}
	return c
}

// drop takes fd out of the table, and returns what releases the socket
// once no table has it. t.shared.mu must be held.
func (t *Sockets) drop(fd int32) func() {
	e := t.entries[fd]
	delete(t.entries, fd)
	if e.forks > 0 {
		e.forks--
		return func() {}
	}
	return e.close()
}

// socketMaxBuffered is how much a stream reads ahead before it waits for PHP.
const socketMaxBuffered = 1 << 20

// addrText formats an address as gophper-wasm's compat/gophper_net.c
// parses it. A Unix socket's name is the path PHP gave.
func (t *Sockets) addrText(a net.Addr) string {
	if ua, ok := a.(*net.UnixAddr); ok && ua.Name != "" {
		return t.guestPath(ua.Name)
	}
	return socketAddrText(a)
}

// Close closes every socket the script left open.
func (t *Sockets) Close() {
	t.shared.mu.Lock()
	var release []func()
	for fd := range t.entries {
		release = append(release, t.drop(fd))
	}
	t.notify()
	t.shared.mu.Unlock()
	for _, r := range release {
		r()
	}
}

// notify wakes everything waiting on t.shared.changed. t.shared.mu must be held.
func (t *Sockets) notify() {
	close(t.shared.changed)
	t.shared.changed = make(chan struct{})
}

// wait blocks until ready holds, an interrupt, or the timeout. A negative
// timeout waits forever. t.shared.mu must be held, and is released while waiting.
//
// It returns 0, EAGAIN for the timeout, EINTR for an interrupt, or EIO once
// the run's context is done. PHP retries a call that fails with EINTR, as it
// would after a signal. After the context is done, retrying would spin
// forever, so EIO makes PHP give up and return to the VM, which then stops.
func (t *Sockets) wait(ready func() bool, timeout time.Duration) int32 {
	var timer <-chan time.Time
	if timeout >= 0 {
		tm := time.NewTimer(timeout)
		defer tm.Stop()
		timer = tm.C
	}
	intr := t.run.Interruption()
	for !ready() {
		changed := t.shared.changed
		t.shared.mu.Unlock()
		select {
		case <-changed:
			t.shared.mu.Lock()
		case <-intr:
			t.shared.mu.Lock()
			return wasi.EINTR
		case <-t.run.Context().Done():
			t.shared.mu.Lock()
			return wasi.EIO
		case <-timer:
			t.shared.mu.Lock()
			if ready() {
				return 0
			}
			return wasi.EAGAIN
		}
	}
	return 0
}

func (t *Sockets) readStream(e *socketEntry, conn net.Conn) {
	buf := make([]byte, 64<<10)
	for {
		n, err := conn.Read(buf)
		t.shared.mu.Lock()
		e.recvBuf = append(e.recvBuf, buf[:n]...)
		if err != nil && !e.closed {
			e.recvErr = err
		}
		t.notify()
		for err == nil && !e.closed && len(e.recvBuf) >= socketMaxBuffered {
			changed := t.shared.changed
			t.shared.mu.Unlock()
			<-changed
			t.shared.mu.Lock()
		}
		stop := err != nil || e.closed
		t.shared.mu.Unlock()
		if stop {
			return
		}
	}
}

// readPackets queues datagrams. A connected datagram socket reads through
// conn, and its sender is always the peer.
func (t *Sockets) readPackets(e *socketEntry, pc net.PacketConn, conn net.Conn) {
	buf := make([]byte, 64<<10)
	for {
		var n int
		var from net.Addr
		var err error
		if pc != nil {
			n, from, err = pc.ReadFrom(buf)
		} else {
			n, err = conn.Read(buf)
			from = conn.RemoteAddr()
		}
		t.shared.mu.Lock()
		if err == nil {
			e.packets = append(e.packets, socketPacket{data: append([]byte(nil), buf[:n]...), from: t.addrText(from)})
			// Like a full socket buffer, drop the oldest rather than block.
			if len(e.packets) > 256 {
				e.packets = e.packets[1:]
			}
		}
		t.notify()
		stop := err != nil || e.closed
		t.shared.mu.Unlock()
		if stop {
			return
		}
	}
}

func (t *Sockets) acceptLoop(e *socketEntry, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		t.shared.mu.Lock()
		if err != nil {
			if !e.closed {
				e.acceptErr = err
			}
		} else if e.closed {
			// Nobody will accept it. The peer sees the close, and there is
			// nobody to tell about a failure.
			_ = conn.Close()
		} else {
			e.pending = append(e.pending, conn)
		}
		t.notify()
		stop := err != nil || e.closed
		t.shared.mu.Unlock()
		if stop {
			return
		}
	}
}

// attach makes conn the socket's stream connection. t.shared.mu must be held.
func (t *Sockets) attach(e *socketEntry, conn net.Conn) {
	if e.closed {
		// The guest closed the socket already, so nobody can see a failure.
		_ = conn.Close()
		return
	}
	e.conn = conn
	e.reading = true
	if tc, ok := conn.(*net.TCPConn); ok {
		// Native sockets start with Nagle on. Go turns it off by default.
		// The connect or accept itself succeeded, and a non-blocking connect
		// has nobody to report to, so a failure here is ignored. It means the
		// socket is broken, which its next read or write reports.
		_ = tc.SetNoDelay(e.on(socketLevelTCP, socketOptNodelay))
		if e.on(socketLevelSocket, socketOptKeepalive) {
			_ = tc.SetKeepAlive(true)
		}
	}
	go t.readStream(e, conn)
}

// socketEntry is one socket. All fields are guarded by socketShared.mu.
type socketEntry struct {
	kind int32
	// family, typ and protocol are the ABI's numbers.
	family, typ, protocol int32
	// forks counts the other tables that have the entry.
	forks int
	// stop ends a connect in the background.
	stop context.CancelFunc
	// bound is the address given to bind(2).
	bound string

	// conn is a connected stream, or a connected datagram socket.
	conn       net.Conn
	connecting bool
	shutWrite  bool
	recvBuf    []byte
	// recvErr is why the stream ended. io.EOF means an orderly close.
	recvErr error

	listener  net.Listener
	pending   []net.Conn
	acceptErr error

	// packet is a bound, or implicitly bound, datagram socket.
	packet  net.PacketConn
	packets []socketPacket

	// soError is SO_ERROR: a failed non-blocking connect, cleared once read.
	soError int32

	// pipe is set for an end of a pipe(2).
	pipe socketPipeEnd
	// lazy is set for a pipe or socketpair(2) end. Nothing reads it ahead
	// until PHP reads or polls it: the end may be for a child process, and
	// reading ahead would take its input.
	lazy    bool
	reading bool
	// readDone is closed once the read ahead of a pipe's read end ends.
	readDone chan struct{}

	// options holds what PHP set, for getsockopt(2) and for a host socket
	// that is yet to be made.
	options map[socketOptionKey][]byte

	closed bool
}

func (e *socketEntry) datagram() bool {
	return e.kind == socketUDP || e.kind == socketUnixgram
}

func (e *socketEntry) network() string {
	switch e.kind {
	case socketTCP:
		return "tcp"
	case socketUDP:
		return "udp"
	case socketUnix:
		return "unix"
	}
	return "unixgram"
}

// close marks the entry closed, and returns what releases its host
// resources. t.shared.mu must be held, and the release runs after it is let go:
// on Windows, closing a pipe waits for a read in progress, whose goroutine
// waits for t.mu to store what it read. The release's Close errors are
// ignored: like close(2) on a socket, they report nothing the guest can
// act on, and the fd is gone either way.
func (e *socketEntry) close() func() {
	e.closed = true
	if e.stop != nil {
		e.stop()
	}
	var closers []io.Closer
	if p, ok := e.conn.(socketPipeConn); ok && e.readDone != nil {
		closers = append(closers, socketPipeReader{p.File, e.readDone})
	} else if e.conn != nil {
		closers = append(closers, e.conn)
	}
	if e.listener != nil {
		closers = append(closers, e.listener)
	}
	if e.packet != nil {
		closers = append(closers, e.packet)
	}
	for _, c := range e.pending {
		closers = append(closers, c)
	}
	e.pending = nil
	return func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}
}

// events reports which of the poll bits in want are ready.
func (e *socketEntry) events(want int32) int32 {
	var in, out bool
	var r int32
	switch {
	case e.listener != nil:
		in = len(e.pending) > 0 || e.acceptErr != nil
	case e.datagram():
		in = len(e.packets) > 0
		out = true
	case e.pipe == socketPipeWrite:
		out = !e.closed
	default:
		failed := !e.connecting && e.conn == nil && e.soError != 0
		in = len(e.recvBuf) > 0 || e.recvErr != nil || failed
		out = (e.conn != nil && !e.shutWrite) || failed
		if errors.Is(e.recvErr, io.EOF) || (!e.connecting && e.conn == nil) {
			r |= socketPollHup
		}
		if e.soError != 0 || (e.recvErr != nil && !errors.Is(e.recvErr, io.EOF)) {
			r |= socketPollErr
		}
	}
	if in && want&socketPollIn != 0 {
		r |= socketPollIn
	}
	if out && want&socketPollOut != 0 {
		r |= socketPollOut
	}
	return r
}

type socketPacket struct {
	data []byte
	from string
}

// socketAddrText formats an address that no path PHP gave names.
func socketAddrText(a net.Addr) string {
	if a == nil {
		return ""
	}
	if ua, ok := a.(*net.UnixAddr); ok && ua.Name != "" {
		// A peer's path, as the default mapping would name it.
		return hostpath.Guest(ua.Name)
	}
	return a.String()
}

func (x socketExports) open(ctx context.Context, fd, family, typ, protocol int32) int32 {
	t := x.from(ctx)
	kinds := map[int32]int32{socketTypeStream: socketTCP, socketTypeDgram: socketUDP}
	switch family {
	case socketFamilyInet, socketFamilyInet6:
	case socketFamilyUnix:
		kinds = map[int32]int32{socketTypeStream: socketUnix, socketTypeDgram: socketUnixgram}
	default:
		return wasi.EAFNOSUPPORT
	}
	kind, ok := kinds[typ]
	number := map[int32]int32{socketTCP: socketLevelTCP, socketUDP: socketLevelUDP}[kind]
	if !ok || (protocol != 0 && protocol != number) {
		return wasi.EPROTONOSUPPORT
	}
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	t.entries[fd] = &socketEntry{kind: kind, family: family, typ: typ, protocol: number}
	return 0
}

// any is the address that stands for no address of its own.
func (e *socketEntry) any() string {
	if e.family == socketFamilyInet6 {
		return "[::]:0"
	}
	return "0.0.0.0:0"
}

func (x socketExports) close(ctx context.Context, fd int32) int32 {
	t := x.from(ctx)
	t.shared.mu.Lock()
	if t.entries[fd] == nil {
		t.shared.mu.Unlock()
		return 0
	}
	release := t.drop(fd)
	t.notify()
	t.shared.mu.Unlock()
	release()
	return 0
}

func (x socketExports) connect(ctx context.Context, m wasi.Module, fd int32, addrPtr, addrLen uint32, nonblock int32) int32 {
	t := x.from(ctx)
	addr := socketString(m, addrPtr, addrLen)
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	switch {
	case e == nil:
		return wasi.EBADF
	case e.conn != nil:
		return wasi.EISCONN
	case e.connecting:
		return wasi.EALREADY
	case e.listener != nil:
		return wasi.EINVAL
	}
	if e.kind == socketUnix || e.kind == socketUnixgram {
		host, errno := t.unixHost(addr, false)
		if errno != 0 {
			return errno
		}
		addr = host
	} else if !t.network {
		return wasi.EACCES
	}

	if e.datagram() {
		// No handshake: connecting only fixes the peer.
		conn, err := (&net.Dialer{Control: e.control()}).DialContext(t.run.Context(), e.network(), addr)
		if err != nil {
			return errnoFrom(err)
		}
		e.conn = conn
		go t.readPackets(e, nil, conn)
		return 0
	}

	d := net.Dialer{Control: e.control(), KeepAlive: -1}
	if e.bound != "" && e.kind == socketTCP {
		if la, err := net.ResolveTCPAddr("tcp", e.bound); err == nil {
			d.LocalAddr = la
		}
	}
	network := e.network()
	e.connecting = true

	if nonblock != 0 {
		// It goes on for as long as an instance has the socket, however
		// this one ends.
		dctx, stop := context.WithCancel(context.WithoutCancel(t.run.Context()))
		e.stop = stop
		go func() {
			defer stop()
			conn, err := d.DialContext(dctx, network, addr)
			t.shared.mu.Lock()
			defer t.shared.mu.Unlock()
			e.connecting = false
			if err != nil {
				e.soError = errnoFrom(err)
			} else {
				t.attach(e, conn)
			}
			t.notify()
		}()
		return wasi.EINPROGRESS
	}

	dctx, cancel := interruptibleRunContext(t.run)
	t.shared.mu.Unlock()
	conn, err := d.DialContext(dctx, network, addr)
	interrupted := dctx.Err() != nil
	cancel()
	t.shared.mu.Lock()
	e.connecting = false
	t.notify()
	if err != nil {
		if interrupted {
			return wasi.EINTR
		}
		return errnoFrom(err)
	}
	t.attach(e, conn)
	return 0
}

func (x socketExports) bind(ctx context.Context, m wasi.Module, fd int32, addrPtr, addrLen uint32) int32 {
	t := x.from(ctx)
	addr := socketString(m, addrPtr, addrLen)
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	if e == nil {
		return wasi.EBADF
	}
	if e.bound != "" || e.conn != nil {
		return wasi.EINVAL
	}
	if e.kind == socketUnix || e.kind == socketUnixgram {
		host, errno := t.unixHost(addr, true)
		if errno != 0 {
			return errno
		}
		addr = host
	} else if !t.network {
		return wasi.EACCES
	}
	if e.datagram() {
		pc, err := (&net.ListenConfig{Control: e.control()}).ListenPacket(t.run.Context(), e.network(), addr)
		if err != nil {
			return errnoFrom(err)
		}
		e.packet = pc
		e.bound = pc.LocalAddr().String()
		go t.readPackets(e, pc, nil)
		return 0
	}
	e.bound = addr
	return 0
}

func (x socketExports) listen(ctx context.Context, fd, backlog int32) int32 {
	t := x.from(ctx)
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	switch {
	case e == nil:
		return wasi.EBADF
	case e.datagram():
		return wasi.ENOTSUP
	case e.listener != nil:
		return 0
	}
	addr := e.bound
	if addr == "" {
		if e.kind == socketUnix {
			return wasi.EINVAL
		}
		addr = e.any()
	}
	if e.kind != socketUnix && !t.network {
		return wasi.EACCES
	}
	ln, err := (&net.ListenConfig{Control: e.control(), KeepAlive: -1}).Listen(t.run.Context(), e.network(), addr)
	if err != nil {
		return errnoFrom(err)
	}
	e.listener = ln
	go t.acceptLoop(e, ln)
	return 0
}

func (x socketExports) accept(ctx context.Context, fd, newFD, nonblock int32) int32 {
	t := x.from(ctx)
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	switch {
	case e == nil:
		return wasi.EBADF
	case e.listener == nil:
		return wasi.EINVAL
	}
	timeout := e.timeout(socketOptRcvtimeo, nonblock != 0)
	gone := t.gone(fd, e)
	if errno := t.wait(func() bool { return len(e.pending) > 0 || e.acceptErr != nil || gone() }, timeout); errno != 0 {
		return errno
	}
	if len(e.pending) == 0 || gone() {
		if e.acceptErr != nil && !gone() {
			return errnoFrom(e.acceptErr)
		}
		return wasi.EBADF
	}
	conn := e.pending[0]
	e.pending = e.pending[1:]
	ne := &socketEntry{kind: e.kind, family: e.family, typ: e.typ, protocol: e.protocol, options: maps.Clone(e.options)}
	t.entries[newFD] = ne
	t.attach(ne, conn)
	return 0
}

// gone returns a function that tells whether t has closed e, its fd. Another
// instance may still have it. t.shared.mu must be held for the call.
func (t *Sockets) gone(fd int32, e *socketEntry) func() bool {
	return func() bool { return e.closed || t.entries[fd] != e }
}

func (x socketExports) recv(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, fromPtr, fromCap, fromLenPtr uint32) int32 {
	r, _ := x.receive(ctx, m, fd, bufPtr, n, flags, fromPtr, fromCap, fromLenPtr)
	return r
}

// receive also reports whether it cut a datagram.
func (x socketExports) receive(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, fromPtr, fromCap, fromLenPtr uint32) (r int32, cut bool) {
	t := x.from(ctx)
	if n < 0 {
		return -wasi.EINVAL, false
	}
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	if e == nil {
		return -wasi.EBADF, false
	}
	if flags&(socketMsgOOB|socketMsgErrqueue) != 0 {
		return -wasi.ENOTSUP, false // package net has no way to them
	}
	gone := t.gone(fd, e)
	timeout := e.timeout(socketOptRcvtimeo, flags&socketMsgDontwait != 0)
	peek := flags&socketMsgPeek != 0

	if e.datagram() {
		if e.conn == nil && e.packet == nil {
			return -wasi.ENOTCONN, false
		}
		if errno := t.wait(func() bool { return len(e.packets) > 0 || gone() }, timeout); errno != 0 {
			return -errno, false
		}
		if len(e.packets) == 0 || gone() {
			return -wasi.EBADF, false
		}
		p := e.packets[0]
		if !peek {
			e.packets = e.packets[1:]
		}
		size := min(len(p.data), int(n))
		m.Memory().Write(bufPtr, p.data[:size])
		socketWriteText(m, p.from, fromPtr, fromCap, fromLenPtr)
		if flags&socketMsgTrunc != 0 {
			return int32(len(p.data)), size < len(p.data)
		}
		return int32(size), size < len(p.data)
	}

	if e.conn == nil && !e.connecting {
		if e.soError != 0 {
			return -e.soError, false
		}
		return -wasi.ENOTCONN, false
	}
	if e.pipe == socketPipeWrite {
		return -wasi.EBADF, false
	}
	t.startReading(e)
	enough := 1
	if flags&socketMsgWaitall != 0 {
		// More than this is never buffered.
		enough = min(max(int(n), 1), socketMaxBuffered)
	}
	ready := func() bool {
		return len(e.recvBuf) >= enough || e.recvErr != nil || gone() || (!e.connecting && e.conn == nil)
	}
	if errno := t.wait(ready, timeout); errno != 0 && len(e.recvBuf) == 0 {
		return -errno, false
	}
	if len(e.recvBuf) > 0 {
		size := min(len(e.recvBuf), int(n))
		m.Memory().Write(bufPtr, e.recvBuf[:size])
		if !peek {
			e.recvBuf = append(e.recvBuf[:0:0], e.recvBuf[size:]...)
			t.notify()
		}
		if e.conn != nil {
			socketWriteText(m, t.addrText(e.conn.RemoteAddr()), fromPtr, fromCap, fromLenPtr)
		}
		return int32(size), false
	}
	switch {
	case e.recvErr == nil:
		return -wasi.ENOTCONN, false
	case errors.Is(e.recvErr, io.EOF):
		return 0, false
	}
	return -errnoFrom(e.recvErr), false
}

func (x socketExports) send(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, toPtr, toLen uint32) int32 {
	t := x.from(ctx)
	data, ok := m.Memory().Read(bufPtr, uint32(n))
	if !ok {
		return -wasi.EINVAL
	}
	data = append([]byte(nil), data...)
	to := ""
	if toLen > 0 {
		to = socketString(m, toPtr, toLen)
	}

	t.shared.mu.Lock()
	e := t.entries[fd]
	if e == nil {
		t.shared.mu.Unlock()
		return -wasi.EBADF
	}

	if flags&socketMsgOOB != 0 {
		t.shared.mu.Unlock()
		return -wasi.ENOTSUP
	}
	if e.datagram() {
		if e.conn != nil && to != "" && to != t.addrText(e.conn.RemoteAddr()) {
			// As on BSD, a connected socket sends only to its peer. Sending
			// through e.packet would come from another port.
			t.shared.mu.Unlock()
			return -wasi.EISCONN
		}
		if to == "" || e.conn != nil {
			conn := e.conn
			t.shared.mu.Unlock()
			if conn == nil {
				return -wasi.EDESTADDRREQ
			}
			written, err := conn.Write(data)
			if err != nil {
				return -errnoFrom(err)
			}
			return int32(written)
		}
		if e.packet == nil {
			if e.kind != socketUDP {
				t.shared.mu.Unlock()
				return -wasi.ENOTSUP
			}
			if !t.network {
				t.shared.mu.Unlock()
				return -wasi.EACCES
			}
			// sendto(2) on an unbound socket binds it to an ephemeral port.
			pc, err := (&net.ListenConfig{Control: e.control()}).ListenPacket(t.run.Context(), "udp", e.any())
			if err != nil {
				t.shared.mu.Unlock()
				return -errnoFrom(err)
			}
			e.packet = pc
			go t.readPackets(e, pc, nil)
		}
		pc, kind := e.packet, e.kind
		t.shared.mu.Unlock()
		var raddr net.Addr
		if kind == socketUDP {
			ua, err := net.ResolveUDPAddr("udp", to)
			if err != nil {
				return -errnoFrom(err)
			}
			raddr = ua
		} else {
			host, errno := t.unixHost(to, false)
			if errno != 0 {
				return -errno
			}
			raddr = &net.UnixAddr{Name: host, Net: "unixgram"}
		}
		written, err := pc.WriteTo(data, raddr)
		if err != nil {
			return -errnoFrom(err)
		}
		return int32(written)
	}

	if e.connecting {
		if flags&socketMsgDontwait != 0 {
			t.shared.mu.Unlock()
			return -wasi.EAGAIN
		}
		if errno := t.wait(func() bool { return !e.connecting || e.closed }, e.timeout(socketOptSndtimeo, false)); errno != 0 {
			t.shared.mu.Unlock()
			return -errno
		}
	}
	conn, shut, soErr := e.conn, e.shutWrite, e.soError
	t.shared.mu.Unlock()
	switch {
	case conn == nil && soErr != 0:
		return -soErr
	case conn == nil:
		return -wasi.ENOTCONN
	case shut:
		return -wasi.EPIPE
	}
	written, err := conn.Write(data)
	if err != nil {
		if errors.Is(err, net.ErrClosed) {
			return -wasi.EPIPE
		}
		return -errnoFrom(err)
	}
	return int32(written)
}

func (x socketExports) shutdown(ctx context.Context, fd, how int32) int32 {
	t := x.from(ctx)
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	if e == nil {
		return wasi.EBADF
	}
	if e.conn == nil {
		return wasi.ENOTCONN
	}
	half, ok := e.conn.(interface {
		CloseRead() error
		CloseWrite() error
	})
	if !ok {
		return 0
	}
	if how&1 != 0 {
		if err := half.CloseRead(); err != nil {
			return errnoFrom(err)
		}
	}
	if how&2 != 0 {
		if err := half.CloseWrite(); err != nil {
			return errnoFrom(err)
		}
		e.shutWrite = true
	}
	t.notify()
	return 0
}

func (x socketExports) name(ctx context.Context, m wasi.Module, fd, peer int32, outPtr, outCap, outLenPtr uint32) int32 {
	t := x.from(ctx)
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	if e == nil {
		return wasi.EBADF
	}
	var text string
	switch {
	case peer != 0 && e.conn == nil:
		return wasi.ENOTCONN
	case peer != 0:
		text = t.addrText(e.conn.RemoteAddr())
	case e.conn != nil:
		text = t.addrText(e.conn.LocalAddr())
	case e.listener != nil:
		text = t.addrText(e.listener.Addr())
	case e.packet != nil:
		text = t.addrText(e.packet.LocalAddr())
	case e.bound != "":
		text = e.bound
	case e.kind == socketTCP || e.kind == socketUDP:
		text = e.any()
	}
	socketWriteText(m, text, outPtr, outCap, outLenPtr)
	return 0
}

func (x socketExports) poll(ctx context.Context, m wasi.Module, fdsPtr, eventsPtr, reventsPtr uint32, n, timeoutMs int32) int32 {
	t := x.from(ctx)
	mem := m.Memory()
	fds := make([]int32, n)
	want := make([]int32, n)
	for i := range n {
		f, _ := mem.ReadUint32Le(fdsPtr + uint32(i)*4)
		w, _ := mem.ReadUint32Le(eventsPtr + uint32(i)*4)
		fds[i], want[i] = int32(f), int32(w)
		if want[i]&socketPollFile != 0 {
			return -wasi.ENOTSUP
		}
	}
	got := make([]int32, n)

	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	count := int32(0)
	scan := func() bool {
		count = 0
		for i, fd := range fds {
			if e := t.entries[fd]; e != nil {
				if want[i]&socketPollIn != 0 {
					t.startReading(e)
				}
				got[i] = e.events(want[i])
			} else {
				got[i] = socketPollErr
			}
			if got[i] != 0 {
				count++
			}
		}
		return count > 0
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond
	if timeoutMs < 0 {
		timeout = -1
	}
	if errno := t.wait(scan, timeout); errno == wasi.EINTR || errno == wasi.EIO {
		return -errno
	}
	for i := range got {
		mem.WriteUint32Le(reventsPtr+uint32(i)*4, uint32(got[i]))
	}
	return count
}

func (x socketExports) available(ctx context.Context, fd int32) int32 {
	t := x.from(ctx)
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	if e == nil {
		return -wasi.EBADF
	}
	if e.datagram() {
		if len(e.packets) > 0 {
			return int32(len(e.packets[0].data))
		}
		return 0
	}
	t.startReading(e)
	return int32(len(e.recvBuf))
}

// Package net has no control messages that work on every host.

func (x socketExports) sendmsg(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, toPtr, toLen, _, ctlLen uint32) int32 {
	if ctlLen > 0 {
		return -wasi.ENOTSUP
	}
	return x.send(ctx, m, fd, bufPtr, n, flags, toPtr, toLen)
}

func (x socketExports) recvmsg(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, fromPtr, fromCap, fromLenPtr, _, _, ctlLenPtr, flagsPtr uint32) int32 {
	r, cut := x.receive(ctx, m, fd, bufPtr, n, flags, fromPtr, fromCap, fromLenPtr)
	if r < 0 {
		return r
	}
	got := int32(0)
	if cut {
		got = socketMsgTrunc
	}
	if !m.Memory().WriteUint32Le(ctlLenPtr, 0) || !m.Memory().WriteUint32Le(flagsPtr, uint32(got)) {
		return -errnoEFAULT
	}
	return r
}

func (x socketExports) adopt(context.Context, int32, int32) int32 { return -wasi.EBADF }

func (x socketExports) atmark(context.Context, int32) int32 { return -wasi.ENOTSUP }
