//go:build !unix && !windows

//declscope:namespace range

package hostsys

import (
	"errors"
	"os"
)

// errRangeMode is the error of a write lock through a file open to read.
var errRangeMode = errors.New("hostsys: the file is open to read")

// rangeLosesLocks: see range_posix.go.
const rangeLosesLocks = false

// rangeHandle fails every lock: this host has none that gophper knows of. A
// lock that succeeded without excluding anyone would let two writers in.
type rangeHandle struct {
	file *os.File
	info os.FileInfo
}

func newRangeHandle(file *os.File, info os.FileInfo) *rangeHandle {
	return &rangeHandle{file: file, info: info}
}

func (h *rangeHandle) set(rangeLock) error { return errors.ErrUnsupported }

func (h *rangeHandle) get(rangeLock) (rangeLock, int32, error) {
	return rangeLock{}, 0, errors.ErrUnsupported
}

func (h *rangeHandle) close() { _ = h.file.Close() } // Nothing was written.

func rangeRetire(f *os.File) { _ = f.Close() } // Nothing was written.

func rangeDuplicate(uintptr) (*os.File, error) { return nil, errors.ErrUnsupported }
