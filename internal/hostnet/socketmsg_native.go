//go:build (linux || darwin || freebsd) && !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"context"
	"encoding/binary"

	"golang.org/x/sys/unix"

	"github.com/mpyw/gophper/internal/wasi"
)

// Messages with control data. In the ABI, a control message is a header of
// three i32, for its length with the header, its level and its type, and
// then its data, padded to four bytes. Levels, types and data are as on
// Linux, but for SCM_RIGHTS.
//
// SCM_RIGHTS passes file descriptors, and the guest has its own numbers. So
// each fd is a pair of i32 in the ABI:
//
//   - Sent, the guest's fd, and for a file, a duplicate that the guest keeps
//     open for the receiver, or -1.
//   - Received, a handle for sock_adopt, or -1, and the kept duplicate of a
//     file that this instance sent, or -1.

const socketControlHeader = 12

// socketMaxControl is more than any host accepts by default.
const socketMaxControl = 20 << 10

// socketControlKind says how a control message's data maps to the host's.
type socketControlKind uint8

const (
	socketControlRaw socketControlKind = iota
	// socketControlInt is an int, which some hosts send as one byte.
	socketControlInt
	socketControlRights
	socketControlTime
)

// socketControl maps one type of control message.
type socketControl struct {
	level, typ         int32
	hostLevel, hostTyp int32
	kind               socketControlKind
}

// socketSent is a file of the guest in a Unix socket. file is what went into
// it, and keep the guest's duplicate.
type socketSent struct {
	file *socketFile
	id   socketFileID
	keep int32
}

// socketFileID tells one open file on the host from another.
type socketFileID struct{ dev, ino uint64 }

func socketFileIDOf(fd int) (socketFileID, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return socketFileID{}, err
	}
	return socketFileID{uint64(st.Dev), uint64(st.Ino)}, nil
}

// forgetSent drops the file whose duplicate is keep, and returns what to
// release, or nil. t.mu must be held.
func (t *Sockets) forgetSent(keep int32) *socketFile {
	for i, s := range t.sent {
		if s.keep == keep {
			t.sent = append(t.sent[:i:i], t.sent[i+1:]...)
			return s.file
		}
	}
	return nil
}

// takeSent returns the duplicate that stands for the received descriptor
// fd, or -1.
func (t *Sockets) takeSent(fd int) int32 {
	id, err := socketFileIDOf(fd)
	if err != nil {
		return -1
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range t.sent {
		if s.id == id {
			t.forgetSent(s.keep).release()
			return s.keep
		}
	}
	return -1
}

// right returns a host descriptor to send for the guest's fd. The caller
// closes it.
func (t *Sockets) right(fd, keep int32) (int, error) {
	if e := t.hold(fd); e != nil {
		defer e.file.release()
		return e.expose()
	}
	if keep < 0 {
		return -1, unix.EBADF
	}
	n := -1
	if t.Descriptor != nil {
		if h, ok := t.Descriptor(fd); ok {
			var err error
			if n, err = unix.FcntlInt(h, unix.F_DUPFD_CLOEXEC, 0); err != nil {
				return -1, err
			}
		}
	}
	if n < 0 {
		// No host file is behind it. A pipe with nothing in it stands for
		// it, for this instance to know again.
		var p [2]int
		if err := socketHostPipe(&p); err != nil {
			return -1, err
		}
		_ = unix.Close(p[1]) // our own, and unused
		n = p[0]
	}
	id, err := socketFileIDOf(n)
	if err == nil {
		var held int
		if held, err = unix.FcntlInt(uintptr(n), unix.F_DUPFD_CLOEXEC, 0); err == nil {
			t.mu.Lock()
			t.sent = append(t.sent, socketSent{file: newSocketFile(held), id: id, keep: keep})
			t.mu.Unlock()
			return n, nil
		}
	}
	_ = unix.Close(n) // the first error wins
	return -1, err
}

// hostControl translates control messages for the host. done closes what
// it opened, once they are sent.
func (t *Sockets) hostControl(ctl []byte) (oob []byte, done func(), errno int32) {
	var opened []int
	done = func() {
		for _, fd := range opened {
			_ = unix.Close(fd) // our own duplicate
		}
	}
	for len(ctl) >= socketControlHeader {
		n := binary.LittleEndian.Uint32(ctl)
		level := int32(binary.LittleEndian.Uint32(ctl[4:]))
		typ := int32(binary.LittleEndian.Uint32(ctl[8:]))
		if n < socketControlHeader || uint64(n) > uint64(len(ctl)) {
			return nil, done, wasi.EINVAL
		}
		data := ctl[socketControlHeader:n]
		ctl = ctl[min(int(n+3)&^3, len(ctl)):]
		c, ok := socketFindControl(func(c socketControl) bool { return c.level == level && c.typ == typ })
		if !ok {
			return nil, done, wasi.EINVAL
		}
		var host []byte
		switch c.kind {
		case socketControlRights:
			for ; len(data) >= 8; data = data[8:] {
				fd, err := t.right(int32(binary.LittleEndian.Uint32(data)), int32(binary.LittleEndian.Uint32(data[4:])))
				if err != nil {
					return nil, done, errnoFrom(err)
				}
				opened = append(opened, fd)
				host = binary.NativeEndian.AppendUint32(host, uint32(fd))
			}
		case socketControlRaw, socketControlInt:
			host = data
		default:
			return nil, done, wasi.EINVAL
		}
		oob = append(oob, socketHostControl(c, host)...)
	}
	return oob, done, 0
}

// socketHostControl is one control message as the host's struct cmsghdr.
func socketHostControl(c socketControl, data []byte) []byte {
	b := make([]byte, unix.CmsgSpace(len(data)))
	n := unix.CmsgLen(len(data))
	at := unix.SizeofCmsghdr - 8
	// cmsg_len is a size_t on Linux, and a socklen_t elsewhere.
	if at == 8 {
		binary.NativeEndian.PutUint64(b, uint64(n))
	} else {
		binary.NativeEndian.PutUint32(b, uint32(n))
	}
	binary.NativeEndian.PutUint32(b[at:], uint32(c.hostLevel))
	binary.NativeEndian.PutUint32(b[at+4:], uint32(c.hostTyp))
	copy(b[unix.CmsgLen(0):], data)
	return b
}

func socketFindControl(match func(socketControl) bool) (socketControl, bool) {
	for _, c := range socketControls {
		if match(c) {
			return c, true
		}
	}
	return socketControl{}, false
}

// guestControl translates the host's control messages, as far as they fit
// in capacity bytes. It reports whether it left some out. Descriptors left
// out are closed, as the kernel would.
func (t *Sockets) guestControl(oob []byte, capacity int, peek bool) (out []byte, cut bool) {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, true
	}
	for i := range msgs {
		h := msgs[i].Header
		c, ok := socketFindControl(func(c socketControl) bool { return c.hostLevel == h.Level && c.hostTyp == h.Type })
		if !ok || (c.kind == socketControlRights && peek && socketRightsStay) {
			continue
		}
		room := capacity - len(out) - socketControlHeader
		data := msgs[i].Data
		switch c.kind {
		case socketControlRights:
			fds, err := unix.ParseUnixRights(&msgs[i])
			if err != nil {
				return out, true
			}
			data = nil
			for _, fd := range fds {
				if len(data)+8 > room {
					_ = unix.Close(fd) // the guest never sees it
					cut = true
					continue
				}
				handle, keep := t.takeRight(fd, peek)
				data = binary.LittleEndian.AppendUint32(data, uint32(handle))
				data = binary.LittleEndian.AppendUint32(data, uint32(keep))
			}
			if len(data) == 0 {
				continue
			}
		case socketControlInt:
			v := int32(0)
			if len(data) >= 4 {
				v = int32(binary.NativeEndian.Uint32(data))
			} else if len(data) > 0 {
				v = int32(data[0])
			}
			data = socketIntValue(v)
		case socketControlTime:
			data = socketTimeControl(data)
		}
		if len(data) > room {
			cut = true
			continue
		}
		out = binary.LittleEndian.AppendUint32(out, uint32(socketControlHeader+len(data)))
		out = binary.LittleEndian.AppendUint32(out, uint32(c.level))
		out = binary.LittleEndian.AppendUint32(out, uint32(c.typ))
		out = append(out, data...)
		for len(out)%4 != 0 && len(out) < capacity {
			out = append(out, 0)
		}
	}
	return out, cut
}

// socketTimeControl turns the host's struct timeval into two i64.
func socketTimeControl(data []byte) []byte {
	var sec, usec int64
	if len(data) >= 16 {
		sec = int64(binary.NativeEndian.Uint64(data))
		// macOS has 32 bits here, and padding.
		usec = int64(binary.NativeEndian.Uint32(data[8:]))
	} else if len(data) >= 8 {
		sec, usec = int64(int32(binary.NativeEndian.Uint32(data))), int64(binary.NativeEndian.Uint32(data[4:]))
	}
	return binary.LittleEndian.AppendUint64(binary.LittleEndian.AppendUint64(nil, uint64(sec)), uint64(usec))
}

// takeRight keeps the received descriptor fd for sock_adopt, or finds the
// guest's own file that it stands for.
func (t *Sockets) takeRight(fd int, peek bool) (handle, keep int32) {
	if !peek {
		if keep := t.takeSent(fd); keep >= 0 {
			_ = unix.Close(fd) // the guest has its own
			return -1, keep
		}
	}
	e := socketEntryOf(fd)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.received[int32(fd)] = e
	return int32(fd), -1
}

// socketEntryOf makes an entry of a descriptor from another process.
func socketEntryOf(fd int) *socketEntry {
	e := &socketEntry{file: newSocketFile(fd)}
	// Its owner may expect it to block, so it stays as it is.
	e.file.blocking.Store(true)
	typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil {
		e.pipe = socketPipeBoth
		if fl, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err == nil {
			switch fl & unix.O_ACCMODE {
			case unix.O_RDONLY:
				e.pipe = socketPipeRead
			case unix.O_WRONLY:
				e.pipe = socketPipeWrite
			}
		}
		return e
	}
	e.typ = int32(typ)
	if sa, err := unix.Getsockname(fd); err == nil {
		switch sa.(type) {
		case *unix.SockaddrInet4:
			e.family = socketFamilyInet
		case *unix.SockaddrInet6:
			e.family = socketFamilyInet6
		case *unix.SockaddrUnix:
			e.family = socketFamilyUnix
		}
	}
	e.protocol = socketHostProtocol(fd)
	return e
}

func (x socketExports) sendmsg(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, toPtr, toLen, ctlPtr, ctlLen uint32) int32 {
	t := x.from(ctx)
	data, ok := m.Memory().Read(bufPtr, uint32(n))
	if !ok {
		return -errnoEFAULT
	}
	ctl, ok := m.Memory().Read(ctlPtr, ctlLen)
	if !ok {
		return -errnoEFAULT
	}
	e := t.hold(fd)
	if e == nil {
		return -wasi.EBADF
	}
	defer e.file.release()
	var to unix.Sockaddr
	if toLen > 0 && e.pipe == socketPipeNone {
		var errno int32
		if to, errno = t.address(e, socketString(m, toPtr, toLen), false); errno != 0 {
			return -errno
		}
	}
	oob, done, errno := t.hostControl(ctl)
	defer done()
	if errno != 0 {
		return -errno
	}
	sent, errno := t.transmit(e, data, oob, to, flags)
	if errno == wasi.EPIPE && e.pipe == socketPipeNone {
		// Linux tells the first write after a failed connect why it failed.
		// BSDs and macOS keep the reason aside.
		if code, err := unix.GetsockoptInt(e.file.fd, unix.SOL_SOCKET, unix.SO_ERROR); err == nil && code != 0 {
			errno = errnoFrom(unix.Errno(code))
		}
	}
	if errno != 0 {
		return -errno
	}
	return int32(sent)
}

func (x socketExports) recvmsg(ctx context.Context, m wasi.Module, fd int32, bufPtr uint32, n int32, flags int32, fromPtr, fromCap, fromLenPtr, ctlPtr, ctlCap, ctlLenPtr, flagsPtr uint32) int32 {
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
	if ctlCap > 0 || e.family == socketFamilyUnix {
		// Even with no room in the guest, the flags tell what it missed.
		oob = make([]byte, socketMaxControl)
	}
	r, errno := t.receive(e, buf, oob, flags)
	if errno != 0 {
		return -errno
	}
	ctl, cut := t.guestControl(r.control, int(ctlCap), flags&socketMsgPeek != 0)
	got := socketGuestFlags(r.flags)
	if cut {
		got |= socketMsgCtrunc
	}
	socketWriteText(m, r.from, fromPtr, fromCap, fromLenPtr)
	if !m.Memory().Write(ctlPtr, ctl) || !m.Memory().WriteUint32Le(ctlLenPtr, uint32(len(ctl))) || !m.Memory().WriteUint32Le(flagsPtr, uint32(got)) {
		return -errnoEFAULT
	}
	return int32(r.n)
}

// adopt gives the received descriptor handle the guest fd, or closes it
// for a negative one. It returns family<<8 | type for a socket, 0 for
// anything else, or -errno.
func (x socketExports) adopt(ctx context.Context, handle, fd int32) int32 {
	t := x.from(ctx)
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.received[handle]
	if e == nil {
		return -wasi.EBADF
	}
	delete(t.received, handle)
	if fd < 0 {
		e.file.release()
		return 0
	}
	t.entries[fd] = e
	if e.pipe != socketPipeNone {
		return 0
	}
	return e.family<<8 | e.typ
}
