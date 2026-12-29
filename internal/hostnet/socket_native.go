//go:build (linux || darwin || freebsd) && !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mpyw/gophper/internal/wasi"
)

// Sockets on the host's own descriptors. Package net hides too much for
// them: options, control messages, out-of-band data, raw sockets.
//
// Every descriptor is non-blocking. A blocking call tries first, and then
// waits in poll(2), together with a pipe that the instance's interrupts
// write to. So a call holds no lock while it waits, and nothing is read
// before PHP asks for it: a child process or a fork finds all of it.

// socketEntry is a socket or a pipe end in one instance's table.
type socketEntry struct {
	file *socketFile
	// family, typ and protocol are the ABI's numbers.
	family, typ, protocol int32
	pipe                  socketPipeEnd
	// closed is set once this table let go of the entry.
	closed atomic.Bool
}

// socketFile is a host descriptor. The tables of forked instances share it,
// and each call in progress holds it. It closes when the last one lets go.
type socketFile struct {
	fd   int
	refs atomic.Int32
	// blocking is set once another process has the same open file, and
	// expects it to block. A call then polls before it reads or writes.
	blocking atomic.Bool
	// listening is SO_ACCEPTCONN, which macOS does not tell.
	listening atomic.Bool
}

func newSocketFile(fd int) *socketFile {
	f := &socketFile{fd: fd}
	f.refs.Store(1)
	return f
}

func (f *socketFile) release() {
	if f.refs.Add(-1) == 0 {
		// Like close(2) on a socket, it reports nothing the guest can act on.
		_ = unix.Close(f.fd)
	}
}

// socketPipeEnd tells which end of a pipe an entry is, if any.
type socketPipeEnd int8

const (
	socketPipeNone socketPipeEnd = iota
	socketPipeRead
	socketPipeWrite
	// socketPipeBoth is a file or a terminal, received over a Unix socket.
	socketPipeBoth
)

// socketWaiters is what blocks and wakes the calls of one instance.
type socketWaiters struct {
	// mu guards the other fields, and Sockets.entries.
	mu     sync.Mutex
	idle   []*socketWaker
	active map[*socketWaker]struct{}
	// received holds the descriptors taken out of a Unix socket until the
	// guest has a number for them.
	received map[int32]*socketEntry
	// sent holds what stands for the guest's own files in a Unix socket.
	sent []socketSent
}

func newSocketWaiters() socketWaiters {
	return socketWaiters{active: map[*socketWaker]struct{}{}, received: map[int32]*socketEntry{}}
}

// socketWaker is a pipe that ends a poll(2) once written to.
type socketWaker struct{ r, w int }

func (w *socketWaker) wake() {
	// Full means that it wakes already.
	_, _ = unix.Write(w.w, []byte{0})
}

func (w *socketWaker) drain() {
	var buf [16]byte
	for {
		if n, err := unix.Read(w.r, buf[:]); n <= 0 && !errors.Is(err, unix.EINTR) {
			return
		}
	}
}

func (w *socketWaker) close() {
	_ = unix.Close(w.r) // our own pipe, with nothing in it
	_ = unix.Close(w.w)
}

// takeWaker returns a waker that also wakes when this instance closes a
// socket, or nil when one of es is closed already.
func (t *Sockets) takeWaker(es []*socketEntry) (*socketWaker, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, e := range es {
		if e != nil && e.closed.Load() {
			return nil, nil
		}
	}
	var w *socketWaker
	if n := len(t.idle); n > 0 {
		w = t.idle[n-1]
		t.idle = t.idle[:n-1]
	} else {
		var p [2]int
		if err := socketHostPipe(&p); err != nil {
			return nil, err
		}
		w = &socketWaker{r: p[0], w: p[1]}
	}
	t.active[w] = struct{}{}
	return w, nil
}

func (t *Sockets) returnWaker(w *socketWaker) {
	w.drain()
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.active, w)
	t.idle = append(t.idle, w)
}

// block waits in poll(2) for one of fds, which belong to es. It returns 0,
// EAGAIN once until has passed, EINTR for an interrupt, or EIO once the
// run's context is done. PHP retries a call that fails with EINTR, as it
// would after a signal. After the context is done, retrying would spin
// forever, so EIO makes PHP give up and return to the VM, which then stops.
//
// 0 may also mean that this instance closed a socket: the caller looks again.
func (t *Sockets) block(intr <-chan struct{}, es []*socketEntry, fds []unix.PollFd, until time.Time) int32 {
	w, err := t.takeWaker(es)
	if err != nil {
		return errnoFrom(err)
	}
	if w == nil {
		return 0
	}
	defer t.returnWaker(w)
	stop, done := make(chan struct{}), make(chan struct{})
	over := t.run.Context().Done()
	go func() {
		defer close(done)
		select {
		case <-intr:
			w.wake()
		case <-over:
			w.wake()
		case <-stop:
		}
	}()
	defer func() { close(stop); <-done }()

	all := append(fds[:len(fds):len(fds)], unix.PollFd{Fd: int32(w.r), Events: unix.POLLIN})
	for {
		n, err := unix.Poll(all, socketPollTimeout(until))
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case err != nil:
			return errnoFrom(err)
		case n == 0 && !until.IsZero() && !time.Now().Before(until):
			return wasi.EAGAIN
		case n == 0:
			continue
		}
		if all[len(fds)].Revents == 0 || n > 1 {
			return 0
		}
		select {
		case <-over:
			return wasi.EIO
		default:
		}
		select {
		case <-intr:
			return wasi.EINTR
		default:
		}
		return 0
	}
}

// socketPollMax limits one poll(2). The Go runtime can miss a thread in a
// system call when it stops the world, and looks again only after a minute.
// Every goroutine waits until then, unless the call returns. It is rare, but
// a busy server meets it within minutes, with Go 1.26.8 and 1.27.5 at least.
const socketPollMax = 100 * time.Millisecond

// socketPollTimeout is the timeout of one poll(2), in milliseconds, of a wait
// that ends at until, or never if that is zero.
func socketPollTimeout(until time.Time) int {
	d := socketPollMax
	if !until.IsZero() {
		d = min(max(time.Until(until), 0), d)
	}
	// Rounded up, so that it does not spin through the last one.
	return int((d + time.Millisecond - 1) / time.Millisecond)
}

// socketRetry says how attempt waits between two tries.
type socketRetry struct {
	// events is what poll(2) waits for.
	events int16
	// tick tries again every few milliseconds instead, for what poll(2)
	// cannot tell.
	tick     bool
	nonblock bool
	// direct skips the poll before the first try on a blocking descriptor.
	direct bool
	// timeout is the host's option that limits a blocking call.
	timeout int
}

const socketTick = 5 * time.Millisecond

// attempt calls op until it returns something other than EAGAIN.
func (t *Sockets) attempt(e *socketEntry, r socketRetry, op func() error) int32 {
	intr := t.run.Interruption()
	pfd := []unix.PollFd{{Fd: int32(e.file.fd), Events: r.events}}
	var until time.Time
	for waited := false; ; {
		err := error(unix.EAGAIN)
		if r.direct || !e.file.blocking.Load() || socketReady(e.file.fd, r.events) {
			err = op()
		}
		switch {
		case err == nil:
			return 0
		case errors.Is(err, unix.EINTR):
			continue
		case !errors.Is(err, unix.EAGAIN):
			return errnoFrom(err)
		case r.nonblock:
			return wasi.EAGAIN
		case !waited:
			waited = true
			if tv, err := unix.GetsockoptTimeval(e.file.fd, unix.SOL_SOCKET, r.timeout); err == nil && tv.Nano() > 0 {
				until = time.Now().Add(time.Duration(tv.Nano()))
			}
		}
		var errno int32
		if r.tick {
			next := time.Now().Add(socketTick)
			if until.IsZero() || next.Before(until) {
				if errno = t.block(intr, []*socketEntry{e}, nil, next); errno == wasi.EAGAIN {
					errno = 0
				}
			} else {
				errno = t.block(intr, []*socketEntry{e}, nil, until)
			}
		} else {
			errno = t.block(intr, []*socketEntry{e}, pfd, until)
		}
		if errno != 0 {
			return errno
		}
		if e.closed.Load() {
			return wasi.EBADF
		}
	}
}

// socketReady reports whether one of events is ready on fd now, or a call
// would fail at once.
func socketReady(fd int, events int16) bool {
	fds := []unix.PollFd{{Fd: int32(fd), Events: events}}
	for {
		n, err := unix.Poll(fds, 0)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return n > 0 || err != nil
	}
}

// hold returns the entry of fd, whose descriptor stays open until the
// caller releases its file. It returns nil for a closed fd.
func (t *Sockets) hold(fd int32) *socketEntry {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.entries[fd]
	if e != nil {
		e.file.refs.Add(1)
	}
	return e
}

// drop takes fd out of the table. t.mu must be held. The caller releases
// the file afterwards, as closing a socket that lingers takes time.
func (t *Sockets) drop(fd int32) *socketFile {
	e := t.entries[fd]
	delete(t.entries, fd)
	e.closed.Store(true)
	for w := range t.active {
		w.wake()
	}
	return e.file
}

// add puts a new entry at fd.
func (t *Sockets) add(fd int32, e *socketEntry) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.entries[fd] = e
}

// Close closes every socket the script left open.
func (t *Sockets) Close() {
	t.mu.Lock()
	var files []*socketFile
	for fd := range t.entries {
		files = append(files, t.drop(fd))
	}
	for h, e := range t.received {
		files = append(files, e.file)
		delete(t.received, h)
	}
	for _, s := range t.sent {
		files = append(files, s.file)
	}
	t.sent = nil
	for _, w := range t.idle {
		w.close()
	}
	t.idle = nil
	t.mu.Unlock()
	for _, f := range files {
		f.release()
	}
}

// Fork returns the table of a forked instance, which runs as run. It has
// the same fds, on the same open files: each closes once every table has
// closed it. Descriptor is not copied, as the child has files of its own.
//
// It must not run during another call of t's guest.
func (t *Sockets) Fork(run wasi.Run) *Sockets {
	c := NewSockets(run, t.hostPath, t.network)
	t.namesMu.Lock()
	c.names = maps.Clone(t.names)
	t.namesMu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	for fd, e := range t.entries {
		e.file.refs.Add(1)
		c.entries[fd] = &socketEntry{file: e.file, family: e.family, typ: e.typ, protocol: e.protocol, pipe: e.pipe}
	}
	for _, s := range t.sent {
		s.file.refs.Add(1)
		c.sent = append(c.sent, s)
	}
	return c
}

// socketHostFamily maps an address family to the host's.
func socketHostFamily(family int32) (int, bool) {
	switch family {
	case socketFamilyUnix:
		return unix.AF_UNIX, true
	case socketFamilyInet:
		return unix.AF_INET, true
	case socketFamilyInet6:
		return unix.AF_INET6, true
	}
	return 0, false
}

// address parses the text of an address for e. create says that bind(2)
// makes a file there. An address outside the host needs the network.
func (t *Sockets) address(e *socketEntry, text string, create bool) (unix.Sockaddr, int32) {
	if e.family == socketFamilyUnix {
		// The abstract names of Linux are no files, and an empty one asks
		// bind(2) to choose. No mount limits them.
		if text == "" || text[0] == 0 {
			switch {
			case !socketAbstract:
				return nil, wasi.ENOENT
			case !t.network:
				return nil, wasi.EACCES
			}
			return socketUnixAddr(text)
		}
		host, errno := t.unixHost(text, create)
		if errno != 0 {
			return nil, errno
		}
		return socketUnixAddr(host)
	}
	if !t.network {
		return nil, wasi.EACCES
	}
	ap, err := netip.ParseAddrPort(text)
	if err != nil {
		return nil, wasi.EINVAL
	}
	if ap.Addr().Is4() {
		return &unix.SockaddrInet4{Port: int(ap.Port()), Addr: ap.Addr().As4()}, 0
	}
	sa := &unix.SockaddrInet6{Port: int(ap.Port()), Addr: ap.Addr().As16()}
	if zone := ap.Addr().Zone(); zone != "" {
		id, err := strconv.ParseUint(zone, 10, 32)
		if err != nil {
			return nil, wasi.EINVAL
		}
		sa.ZoneId = uint32(id)
	}
	return sa, 0
}

func socketUnixAddr(name string) (unix.Sockaddr, int32) {
	if len(name) >= len(unix.RawSockaddrUnix{}.Path) {
		return nil, errnoENAMETOOLONG
	}
	return &unix.SockaddrUnix{Name: name}, 0
}

// addrText formats an address as gophper-wasm's compat/gophper_net.c
// parses it. A Unix socket's name is the path PHP gave.
func (t *Sockets) addrText(sa unix.Sockaddr) string {
	switch sa := sa.(type) {
	case *unix.SockaddrInet4:
		return netip.AddrPortFrom(netip.AddrFrom4(sa.Addr), uint16(sa.Port)).String()
	case *unix.SockaddrInet6:
		a := netip.AddrFrom16(sa.Addr)
		if sa.ZoneId != 0 {
			a = a.WithZone(strconv.FormatUint(uint64(sa.ZoneId), 10))
		}
		return netip.AddrPortFrom(a, uint16(sa.Port)).String()
	case *unix.SockaddrUnix:
		switch {
		case sa.Name == "", socketAbstract && sa.Name == "@":
			return "" // it has none
		case socketAbstract && sa.Name[0] == '@':
			return "\x00" + sa.Name[1:]
		}
		return t.guestPath(sa.Name)
	}
	return ""
}

func (x socketExports) open(ctx context.Context, fd, family, typ, protocol int32) int32 {
	t := x.from(ctx)
	host, ok := socketHostFamily(family)
	switch {
	case !ok:
		return wasi.EAFNOSUPPORT
	case typ < socketTypeStream || typ > socketTypeSeqpacket:
		return wasi.EPROTONOSUPPORT
	case typ == socketTypeRaw && !t.network:
		return wasi.EACCES
	}
	// Without the network, a socket still opens, as behind a firewall. It
	// reaches nothing: address refuses every one.
	hfd, err := socketHostSocket(host, int(typ), int(protocol))
	if err != nil {
		return errnoFrom(err)
	}
	t.add(fd, &socketEntry{file: newSocketFile(hfd), family: family, typ: typ, protocol: protocol})
	return 0
}

func (x socketExports) pair(ctx context.Context, a, b, typ, protocol int32) int32 {
	t := x.from(ctx)
	var fds [2]int
	if err := socketHostPair(int(typ), int(protocol), &fds); err != nil {
		return errnoFrom(err)
	}
	for i, fd := range []int32{a, b} {
		t.add(fd, &socketEntry{file: newSocketFile(fds[i]), family: socketFamilyUnix, typ: typ, protocol: protocol})
	}
	return 0
}

// pipeOpen makes the guest fds readFD and writeFD the two ends of a new pipe.
func (x socketExports) pipeOpen(ctx context.Context, readFD, writeFD int32) int32 {
	t := x.from(ctx)
	var p [2]int
	if err := socketHostPipe(&p); err != nil {
		return errnoFrom(err)
	}
	t.add(readFD, &socketEntry{file: newSocketFile(p[0]), pipe: socketPipeRead})
	t.add(writeFD, &socketEntry{file: newSocketFile(p[1]), pipe: socketPipeWrite})
	return 0
}

func (x socketExports) close(ctx context.Context, fd int32) int32 {
	t := x.from(ctx)
	t.mu.Lock()
	var f *socketFile
	if t.entries[fd] != nil {
		f = t.drop(fd)
	} else {
		// The guest gives up a file that it passed over a Unix socket.
		f = t.forgetSent(fd)
	}
	t.mu.Unlock()
	if f != nil {
		f.release()
	}
	return 0
}

func (x socketExports) connect(ctx context.Context, m wasi.Module, fd int32, addrPtr, addrLen uint32, nonblock int32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return wasi.EBADF
	}
	defer e.file.release()
	sa, errno := t.address(e, socketString(m, addrPtr, addrLen), false)
	if errno != 0 {
		return errno
	}
	if e.file.blocking.Load() {
		// connect(2) has no flag of its own for this call. Another process
		// sees the change until it is done.
		if err := unix.SetNonblock(e.file.fd, true); err != nil {
			return errnoFrom(err)
		}
		defer func() { _ = unix.SetNonblock(e.file.fd, false) }() // as before
	}
	started := false
	r := socketRetry{events: unix.POLLOUT, nonblock: nonblock != 0, direct: true, timeout: unix.SO_SNDTIMEO}
	// A Unix listener with a full backlog says EAGAIN on Linux, and poll(2)
	// does not tell when it has room.
	r.tick = e.family == socketFamilyUnix
	errno = t.attempt(e, r, func() error {
		if started {
			if !socketReady(e.file.fd, unix.POLLOUT) {
				return unix.EAGAIN
			}
			v, err := unix.GetsockoptInt(e.file.fd, unix.SOL_SOCKET, unix.SO_ERROR)
			if err == nil && v != 0 {
				err = unix.Errno(v)
			}
			if err == nil {
				// Linux takes the socket for connected only after this.
				err = unix.Connect(e.file.fd, sa)
			}
			if errors.Is(err, unix.EISCONN) {
				err = nil
			}
			return err
		}
		err := unix.Connect(e.file.fd, sa)
		// Interrupted, it goes on in the background too.
		if (errors.Is(err, unix.EINPROGRESS) || errors.Is(err, unix.EINTR)) && nonblock == 0 {
			started = true
			return unix.EAGAIN
		}
		return err
	})
	if started && errno == wasi.EAGAIN {
		// What Linux reports once SO_SNDTIMEO has passed.
		return wasi.EINPROGRESS
	}
	return errno
}

func (x socketExports) bind(ctx context.Context, m wasi.Module, fd int32, addrPtr, addrLen uint32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return wasi.EBADF
	}
	defer e.file.release()
	sa, errno := t.address(e, socketString(m, addrPtr, addrLen), true)
	if errno != 0 {
		return errno
	}
	return errnoFrom(unix.Bind(e.file.fd, sa))
}

func (x socketExports) listen(ctx context.Context, fd, backlog int32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return wasi.EBADF
	}
	defer e.file.release()
	if e.family != socketFamilyUnix && e.pipe == socketPipeNone && !t.network {
		// It would bind the socket to a port of its own.
		return wasi.EACCES
	}
	if err := unix.Listen(e.file.fd, int(backlog)); err != nil {
		return errnoFrom(err)
	}
	e.file.listening.Store(true)
	return 0
}

func (x socketExports) accept(ctx context.Context, fd, newFD, nonblock int32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return wasi.EBADF
	}
	defer e.file.release()
	var hfd int
	r := socketRetry{events: unix.POLLIN, nonblock: nonblock != 0, timeout: unix.SO_RCVTIMEO}
	errno := t.attempt(e, r, func() (err error) {
		hfd, err = socketHostAccept(e.file.fd)
		return err
	})
	if errno == 0 {
		t.add(newFD, &socketEntry{file: newSocketFile(hfd), family: e.family, typ: e.typ, protocol: e.protocol})
	}
	return errno
}

// socketReceived is what one receive returned.
type socketReceived struct {
	n int
	// control is the part of the buffer for control messages in use.
	control []byte
	flags   int
	from    string
}

// socketMaxDatagram is more than any datagram can be over IP.
const socketMaxDatagram = 64 << 10

// receive reads into buf, and control messages into oob.
func (t *Sockets) receive(e *socketEntry, buf, oob []byte, flags int32) (r socketReceived, errno int32) {
	retry := socketRetry{events: unix.POLLIN, nonblock: flags&socketMsgDontwait != 0, timeout: unix.SO_RCVTIMEO}
	if e.pipe != socketPipeNone {
		errno = t.attempt(e, retry, func() (err error) {
			r.n, err = unix.Read(e.file.fd, buf)
			return err
		})
		return r, errno
	}
	if flags&(socketMsgOOB|socketMsgErrqueue) != 0 {
		// Neither waits.
		retry.nonblock = true
	}
	stream := e.typ == socketTypeStream
	if stream && len(buf) == 0 {
		// x/sys would read a byte to make room for the control messages.
		oob = nil
	}
	peek := flags&socketMsgPeek != 0
	all := stream && flags&socketMsgWaitall != 0 && flags&socketMsgOOB == 0
	retry.tick = all && peek // The bytes seen already keep the socket readable.
	target := buf
	if flags&socketMsgTrunc != 0 && !socketTruncLength && !stream {
		// Linux returns the length of the whole datagram. Elsewhere, only
		// reading all of it tells.
		target = make([]byte, max(len(buf), socketMaxDatagram))
	}
	host := socketHostFlags(flags&^(socketMsgWaitall|socketMsgTrunc)) | unix.MSG_DONTWAIT
	if flags&socketMsgTrunc != 0 && socketTruncLength {
		host |= unix.MSG_TRUNC
	}
	first := true
	errno = t.attempt(e, retry, func() error {
		at := r.n
		if peek {
			at = 0
		}
		var control []byte
		if first {
			control = oob
		}
		n, oobn, got, from, err := socketHostReceive(e.file.fd, target[at:], control, host)
		if err != nil {
			return err
		}
		if first {
			r.control, r.flags, r.from = oob[:oobn], got, t.addrText(from)
		}
		first = first && peek
		r.n = at + n
		if !all || n == 0 || r.n >= len(target) || (peek && socketEnded(e.file.fd)) {
			return nil
		}
		return unix.EAGAIN
	})
	if errno != 0 && all && r.n > 0 {
		// What had arrived before the timeout or the interrupt.
		errno = 0
	}
	if len(target) > len(buf) {
		copy(buf, target[:r.n])
		if r.n > len(buf) {
			r.flags |= unix.MSG_TRUNC
		}
	}
	return r, errno
}

// socketEnded reports whether the peer sends no more.
func socketEnded(fd int) bool {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN | socketPollRdhup}}
	_, err := unix.Poll(fds, 0)
	return err == nil && fds[0].Revents&(unix.POLLHUP|unix.POLLERR|socketPollRdhup) != 0
}

// socketRoom holds the buffers for control messages that recv takes from
// Unix sockets. PHP reads a FastCGI request in small pieces, and a new buffer
// for each cost a server on macOS a third of its requests per second.
var socketRoom sync.Pool

func (x socketExports) recv(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, fromPtr, fromCap, fromLenPtr uint32) int32 {
	t := x.from(ctx)
	buf, ok := m.Memory().Read(bufPtr, uint32(n))
	if !ok {
		return -errnoEFAULT
	}
	e := t.hold(fd)
	if e == nil {
		return -wasi.EBADF
	}
	defer e.file.release()
	var oob []byte
	if socketRightsStay && e.family == socketFamilyUnix {
		b, ok := socketRoom.Get().(*[socketMaxControl]byte)
		if !ok {
			b = new([socketMaxControl]byte)
		}
		defer socketRoom.Put(b)
		oob = b[:]
	}
	r, errno := t.receive(e, buf, oob, flags)
	if errno != 0 {
		return -errno
	}
	t.guestControl(r.control, 0, flags&socketMsgPeek != 0) // closes them
	socketWriteText(m, r.from, fromPtr, fromCap, fromLenPtr)
	return int32(r.n)
}

// transmit sends data, with the control messages oob, to an address or to
// the peer. A blocking call on a stream sends all of it.
func (t *Sockets) transmit(e *socketEntry, data, oob []byte, to unix.Sockaddr, flags int32) (sent int, errno int32) {
	stream := e.pipe != socketPipeNone || e.typ == socketTypeStream
	if stream && len(data) == 0 {
		if e.pipe != socketPipeNone {
			_, err := unix.Write(e.file.fd, nil)
			return 0, errnoFrom(err)
		}
		// x/sys would send a byte to carry the control messages.
		oob = nil
	}
	r := socketRetry{events: unix.POLLOUT, nonblock: flags&socketMsgDontwait != 0, timeout: unix.SO_SNDTIMEO}
	host := socketHostFlags(flags) | unix.MSG_DONTWAIT
	errno = t.attempt(e, r, func() error {
		chunk := data[sent:]
		if stream && e.file.blocking.Load() {
			// A blocking descriptor waits for room for all of it, and that
			// wait has no end. This much fits once poll(2) says so.
			chunk = chunk[:min(len(chunk), socketAtomic)]
		}
		var n int
		var err error
		if e.pipe != socketPipeNone {
			n, err = unix.Write(e.file.fd, chunk)
		} else {
			n, err = unix.SendmsgN(e.file.fd, chunk, oob, to, host)
			if errors.Is(err, unix.EISCONN) && t.isPeer(e, to) {
				// Linux lets a connected socket name its peer. BSDs do not.
				n, err = unix.SendmsgN(e.file.fd, chunk, oob, nil, host)
			}
		}
		if err != nil {
			return err
		}
		sent += n
		oob = nil
		if !stream || r.nonblock || sent >= len(data) {
			return nil
		}
		return unix.EAGAIN
	})
	if sent > 0 {
		// The next call reports what cut this one short.
		errno = 0
	}
	return sent, errno
}

// isPeer reports whether to is the address that e is connected to.
func (t *Sockets) isPeer(e *socketEntry, to unix.Sockaddr) bool {
	if to == nil {
		return false
	}
	peer, err := unix.Getpeername(e.file.fd)
	return err == nil && t.addrText(peer) == t.addrText(to)
}

func (x socketExports) send(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, toPtr, toLen uint32) int32 {
	return x.sendmsg(ctx, m, fd, bufPtr, n, flags, toPtr, toLen, 0, 0)
}

func (x socketExports) shutdown(ctx context.Context, fd, how int32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return wasi.EBADF
	}
	defer e.file.release()
	switch {
	case e.pipe != socketPipeNone:
		return 0 // it has no halves
	case how < 1 || how > 3:
		return wasi.EINVAL
	}
	return errnoFrom(unix.Shutdown(e.file.fd, int(how)-1))
}

func (x socketExports) name(ctx context.Context, m wasi.Module, fd, peer int32, outPtr, outCap, outLenPtr uint32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return wasi.EBADF
	}
	defer e.file.release()
	var text string
	if e.pipe == socketPipeNone {
		get := unix.Getsockname
		if peer != 0 {
			get = unix.Getpeername
		}
		sa, err := get(e.file.fd)
		if err != nil {
			return errnoFrom(err)
		}
		text = t.addrText(sa)
	}
	socketWriteText(m, text, outPtr, outCap, outLenPtr)
	return 0
}

// socketPollBits pairs the ABI's poll bits with the host's.
var socketPollBits = []struct {
	abi  int32
	host int16
}{
	{socketPollIn, unix.POLLIN},
	{socketPollOut, unix.POLLOUT},
	{socketPollPri, unix.POLLPRI},
	{socketPollHup, unix.POLLHUP},
	{socketPollErr, unix.POLLERR | unix.POLLNVAL},
}

// socketMaxPoll is more fds than a guest has.
const socketMaxPoll = 1 << 20

// hostFile returns the host descriptor of a guest fd that is a file.
func (t *Sockets) hostFile(fd int32) (uintptr, bool) {
	if t.Descriptor == nil {
		return 0, false
	}
	return t.Descriptor(fd)
}

func (x socketExports) poll(ctx context.Context, m wasi.Module, fdsPtr, eventsPtr, reventsPtr uint32, n, timeoutMs int32) int32 {
	t := x.from(ctx)
	mem := m.Memory()
	if n < 0 || n > socketMaxPoll {
		return -wasi.EINVAL
	}
	intr := t.run.Interruption()
	guest := make([]int32, n)
	es := make([]*socketEntry, n)
	fds := make([]unix.PollFd, n)
	files := make([]bool, n)
	for i := range fds {
		f, _ := mem.ReadUint32Le(fdsPtr + uint32(i)*4)
		w, _ := mem.ReadUint32Le(eventsPtr + uint32(i)*4)
		guest[i] = int32(f)
		// A negative fd is one that poll(2) passes over.
		fds[i].Fd = -1
		if int32(w)&socketPollFile != 0 {
			host, ok := t.hostFile(guest[i])
			if !ok {
				return -wasi.ENOTSUP
			}
			fds[i].Fd, files[i] = int32(host), true
		} else if es[i] = t.hold(guest[i]); es[i] != nil {
			defer es[i].file.release()
			fds[i].Fd = int32(es[i].file.fd)
		}
		for _, b := range socketPollBits {
			if int32(w)&b.abi != 0 {
				fds[i].Events |= b.host
			}
		}
	}
	var until time.Time
	if timeoutMs >= 0 {
		until = time.Now().Add(time.Duration(timeoutMs) * time.Millisecond)
	}
	got := make([]int32, n)
	urgent := false
	for {
		if _, err := unix.Poll(fds, 0); err != nil && !errors.Is(err, unix.EINTR) {
			return -errnoFrom(err)
		}
		count := int32(0)
		for i, e := range es {
			got[i] = 0
			if !files[i] && (e == nil || e.closed.Load()) {
				got[i] = socketPollErr
			}
			if files[i] && fds[i].Revents&unix.POLLNVAL != 0 {
				// macOS cannot poll some devices. A read or write tells.
				fds[i].Revents = fds[i].Events & (unix.POLLIN | unix.POLLOUT)
			}
			if fds[i].Events&unix.POLLOUT != 0 && fds[i].Revents&unix.POLLHUP != 0 {
				// BSDs and macOS leave it out, such as for a refused
				// connect. A write does not wait, so Linux has it.
				fds[i].Revents |= unix.POLLOUT
			}
			for _, b := range socketPollBits {
				if fds[i].Revents&b.host != 0 {
					got[i] |= b.abi
				}
			}
			if socketUrgent != nil && e != nil && fds[i].Events&unix.POLLPRI != 0 {
				urgent = true
				if socketUrgent(e.file.fd) {
					got[i] |= socketPollPri
				}
			}
			if got[i] != 0 {
				count++
			}
		}
		if count == 0 && timeoutMs != 0 {
			wait := until
			if tick := time.Now().Add(socketTick); urgent && (until.IsZero() || tick.Before(until)) {
				wait = tick
			}
			errno := t.block(intr, es, fds, wait)
			if errno == wasi.EAGAIN && !wait.Equal(until) {
				errno = 0
			}
			switch errno {
			case 0:
				continue
			case wasi.EAGAIN:
			default:
				return -errno
			}
		}
		for i := range got {
			mem.WriteUint32Le(reventsPtr+uint32(i)*4, uint32(got[i]))
		}
		return count
	}
}

func (x socketExports) available(ctx context.Context, fd int32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return -wasi.EBADF
	}
	defer e.file.release()
	if e.pipe == socketPipeNone && e.typ != socketTypeStream {
		// The next datagram. Some hosts count all of them, or their
		// addresses too.
		r, errno := t.receive(e, make([]byte, socketMaxDatagram), nil, socketMsgPeek|socketMsgDontwait)
		if errno != 0 && errno != wasi.EAGAIN {
			return -errno
		}
		return int32(r.n)
	}
	n, err := unix.IoctlGetInt(e.file.fd, socketFionread)
	if err != nil {
		return -errnoFrom(err)
	}
	return int32(n)
}

// atmark returns 1 when the next byte follows out-of-band data, or 0.
func (x socketExports) atmark(ctx context.Context, fd int32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return -wasi.EBADF
	}
	defer e.file.release()
	n, err := unix.IoctlGetInt(e.file.fd, unix.SIOCATMARK)
	if err != nil {
		return -errnoFrom(err)
	}
	return int32(n)
}

// expose returns a duplicate of e's descriptor for another process, which
// expects it to block.
func (e *socketEntry) expose() (int, error) {
	if !e.file.blocking.Swap(true) {
		if err := unix.SetNonblock(e.file.fd, false); err != nil {
			return -1, err
		}
	}
	return unix.FcntlInt(uintptr(e.file.fd), unix.F_DUPFD_CLOEXEC, 0)
}

// ChildFile returns a host file for the guest fd, to give a child process,
// and a function to call once the child has started.
func (t *Sockets) ChildFile(fd int32) (*os.File, func(), error) {
	e := t.hold(fd)
	if e == nil {
		return nil, nil, os.ErrClosed
	}
	defer e.file.release()
	n, err := e.expose()
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(n), "fd "+strconv.Itoa(int(fd)))
	// The child has its own copy by then, so a close error affects neither side.
	return f, func() { _ = f.Close() }, nil
}
