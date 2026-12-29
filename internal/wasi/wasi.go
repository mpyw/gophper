// Package wasi holds what every package of host functions shares with the
// guest: WASI's errno values, and the PHP instance a host function serves.
package wasi

import (
	"context"
	"encoding/binary"
)

// WASI errno values, as wasi-libc numbers them (__errno_values.h). A host
// function returns them, and the guest sets errno from them.
const (
	EACCES          int32 = 2
	EADDRINUSE      int32 = 3
	EADDRNOTAVAIL   int32 = 4
	EAFNOSUPPORT    int32 = 5
	EAGAIN          int32 = 6
	EALREADY        int32 = 7
	EBADF           int32 = 8
	ECHILD          int32 = 12
	ECONNABORTED    int32 = 13
	ECONNREFUSED    int32 = 14
	ECONNRESET      int32 = 15
	EDESTADDRREQ    int32 = 17
	EHOSTUNREACH    int32 = 23
	EINPROGRESS     int32 = 26
	EINTR           int32 = 27
	EINVAL          int32 = 28
	EIO             int32 = 29
	EISCONN         int32 = 30
	EMSGSIZE        int32 = 35
	ENETUNREACH     int32 = 40
	ENOENT          int32 = 44
	ENOEXEC         int32 = 45
	EEXIST          int32 = 20
	ENOSYS          int32 = 52
	ENOTDIR         int32 = 54
	ENOTCONN        int32 = 53
	ENOTSUP         int32 = 58
	ENOMEM          int32 = 48
	EPERM           int32 = 63
	EPIPE           int32 = 64
	EPROTONOSUPPORT int32 = 66
	EROFS           int32 = 69
	ESPIPE          int32 = 70
	ESRCH           int32 = 71
	ETIMEDOUT       int32 = 73
)

// Run is what host functions need from the PHP instance calling them.
type Run interface {
	// Context is the run's context. A blocking call returns EIO once it
	// is done.
	Context() context.Context
	// Interruption is closed by the next interrupt, such as a timeout
	// firing. A blocking call cut short by it returns EINTR, as a signal
	// would make it.
	Interruption() <-chan struct{}
}

// Module is the guest a host function serves.
type Module interface {
	Memory() Memory
}

// Memory is the guest's linear memory during one host call. Every method
// checks its range, and reports false for one outside the memory.
type Memory []byte

// Memory implements Module, so that a test can pass a Memory as the guest.
func (m Memory) Memory() Memory { return m }

func (m Memory) in(ptr uint32, n uint64) bool { return uint64(ptr)+n <= uint64(len(m)) }

// Read returns n bytes at ptr. They are the guest's own, not a copy.
func (m Memory) Read(ptr, n uint32) ([]byte, bool) {
	if !m.in(ptr, uint64(n)) {
		return nil, false
	}
	end := uint64(ptr) + uint64(n)
	return m[ptr:end:end], true
}

// Write copies b to ptr.
func (m Memory) Write(ptr uint32, b []byte) bool {
	if !m.in(ptr, uint64(len(b))) {
		return false
	}
	copy(m[ptr:], b)
	return true
}

// WriteString copies s to ptr.
func (m Memory) WriteString(ptr uint32, s string) bool {
	if !m.in(ptr, uint64(len(s))) {
		return false
	}
	copy(m[ptr:], s)
	return true
}

// ReadUint32Le reads the u32 at ptr.
func (m Memory) ReadUint32Le(ptr uint32) (uint32, bool) {
	if !m.in(ptr, 4) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(m[ptr:]), true
}

// WriteUint32Le writes the u32 at ptr.
func (m Memory) WriteUint32Le(ptr, v uint32) bool {
	if !m.in(ptr, 4) {
		return false
	}
	binary.LittleEndian.PutUint32(m[ptr:], v)
	return true
}

// Exports holds host functions by the name gophper-wasm imports them by.
// Each takes the context of its instance first.
type Exports map[string]any
