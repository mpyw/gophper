//go:build hostnet_portable || !(linux || darwin || freebsd)

//declscope:namespace socket

package hostnet

import (
	"context"
	"encoding/binary"
	"syscall"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// Socket options on package net. A host socket is made late, by connect,
// bind or listen. So an option is kept, and set when the host socket is
// made, or at once when there is one. getsockopt returns what PHP set.

// socketOptionKey is an option in the ABI.
type socketOptionKey struct{ level, opt int32 }

// socketBufferDefault is SO_SNDBUF and SO_RCVBUF before PHP sets them.
const socketBufferDefault = 65536

// on reports whether an option is set to other than 0.
func (e *socketEntry) on(level, opt int32) bool {
	v, _ := socketInt(e.options[socketOptionKey{level, opt}])
	return v != 0
}

// timeout is how long a blocking call may wait by the option opt, or 0 for
// a non-blocking one, or -1 for ever.
func (e *socketEntry) timeout(opt int32, nonblock bool) time.Duration {
	if nonblock {
		return 0
	}
	v := e.options[socketOptionKey{socketLevelSocket, opt}]
	if len(v) < 16 {
		return -1
	}
	sec, usec := int64(binary.LittleEndian.Uint64(v)), int64(binary.LittleEndian.Uint64(v[8:]))
	d := time.Duration(min(max(sec, 0), 1e8))*time.Second + time.Duration(usec)*time.Microsecond
	if d == 0 {
		return -1
	}
	return d
}

// control sets the options kept so far on a host socket before its use.
// socketShared.mu must be held.
func (e *socketEntry) control() func(network, address string, c syscall.RawConn) error {
	kept := make(map[socketOptionKey][]byte, len(e.options))
	for k, v := range e.options {
		kept[k] = v
	}
	return func(_, _ string, c syscall.RawConn) error {
		for k, v := range kept {
			if err := socketControlOption(c, k, v); err != nil {
				return err
			}
		}
		return nil
	}
}

func socketControlOption(c syscall.RawConn, k socketOptionKey, v []byte) error {
	var err error
	if cerr := c.Control(func(fd uintptr) { err = socketSetHostOption(fd, k, v) }); cerr != nil {
		return cerr
	}
	return err
}

// live returns the host socket, or nil when there is none yet.
func (e *socketEntry) live() (syscall.RawConn, error) {
	for _, c := range []any{e.conn, e.packet, e.listener} {
		if sc, ok := c.(syscall.Conn); ok {
			return sc.SyscallConn()
		}
	}
	return nil, nil
}

func (x socketExports) setopt(ctx context.Context, m wasi.Module, fd, level, opt int32, valuePtr uint32, valueLen int32) int32 {
	t := x.from(ctx)
	if valueLen < 0 || valueLen > socketOptMax {
		return wasi.EINVAL
	}
	b, ok := m.Memory().Read(valuePtr, uint32(valueLen))
	if !ok {
		return errnoEFAULT
	}
	v := append([]byte(nil), b...)
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	if e == nil {
		return wasi.EBADF
	}
	k := socketOptionKey{level, opt}
	size, ok := socketKeptOptions[k]
	if !ok {
		size, ok = socketHostOptionSizes[k]
	}
	switch {
	case !ok:
		return errnoENOPROTOOPT
	case len(v) < size:
		return wasi.EINVAL
	case size == 16:
		if usec := int64(binary.LittleEndian.Uint64(v[8:])); usec < 0 || usec >= 1e6 {
			return errnoEDOM
		}
	}
	// The host's option is set first. If that fails, the option keeps its
	// old value, as with setsockopt(2).
	c, err := e.live()
	if err != nil {
		return errnoFrom(err)
	}
	if c != nil {
		if err := socketControlOption(c, k, v); err != nil {
			return errnoFrom(err)
		}
	}
	if e.options == nil {
		e.options = map[socketOptionKey][]byte{}
	}
	e.options[k] = v
	return 0
}

// socketKeptOptions holds the options every host keeps, with the least
// length of their values.
var socketKeptOptions = map[socketOptionKey]int{
	{socketLevelSocket, socketOptDebug}:     1,
	{socketLevelSocket, socketOptReuseaddr}: 1, // Go sets it where it means the same
	{socketLevelSocket, socketOptDontroute}: 1,
	{socketLevelSocket, socketOptBroadcast}: 1, // Go sets it
	{socketLevelSocket, socketOptSndbuf}:    4,
	{socketLevelSocket, socketOptRcvbuf}:    4,
	{socketLevelSocket, socketOptKeepalive}: 1,
	{socketLevelSocket, socketOptLinger}:    8,
	{socketLevelSocket, socketOptRcvtimeo}:  16,
	{socketLevelSocket, socketOptSndtimeo}:  16,
	{socketLevelTCP, socketOptNodelay}:      1,
}

func (x socketExports) getopt(ctx context.Context, m wasi.Module, fd, level, opt int32, valuePtr uint32, valueCap int32, lenPtr uint32) int32 {
	t := x.from(ctx)
	if valueCap < 0 {
		return wasi.EINVAL
	}
	t.shared.mu.Lock()
	defer t.shared.mu.Unlock()
	e := t.entries[fd]
	if e == nil {
		return wasi.EBADF
	}
	v, ok := e.option(level, opt)
	if !ok {
		return errnoENOPROTOOPT
	}
	return socketWriteValue(m, v, valuePtr, uint32(valueCap), lenPtr)
}

// option returns an option's value for the guest.
func (e *socketEntry) option(level, opt int32) ([]byte, bool) {
	if level == socketLevelSocket {
		switch opt {
		case socketOptType:
			return socketIntValue(e.typ), true
		case socketOptDomain:
			return socketIntValue(e.family), true
		case socketOptProtocol:
			return socketIntValue(e.protocol), true
		case socketOptAccept:
			if e.listener != nil {
				return socketIntValue(1), true
			}
			return socketIntValue(0), true
		case socketOptError:
			v := e.soError
			e.soError = 0
			return socketIntValue(v), true
		}
	}
	k := socketOptionKey{level, opt}
	if v, ok := e.options[k]; ok {
		if n, ok := socketInt(v); ok && len(v) < 8 {
			if n != 0 && socketKeptOptions[k] == 1 {
				n = 1 // on or off
			}
			return socketIntValue(n), true
		}
		return v, true
	}
	size, ok := socketKeptOptions[k]
	if !ok {
		size, ok = socketHostOptionSizes[k]
	}
	if level == socketLevelSocket && (opt == socketOptSndbuf || opt == socketOptRcvbuf) {
		return socketIntValue(socketBufferDefault), true
	}
	return make([]byte, max(size, 4)), ok
}
