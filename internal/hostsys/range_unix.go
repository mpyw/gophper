//go:build unix

//declscope:namespace range

package hostsys

import (
	"errors"
	"math"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// errRangeMode is the error of a write lock through a file open to read.
var errRangeMode = syscall.EBADF

// rangeFcntl does a command of fcntl(2) with the lock l. It returns the lock
// that the kernel answers with, and its process.
func rangeFcntl(f *os.File, cmd int, l rangeLock) (rangeLock, int32, error) {
	k := syscall.Flock_t{Type: syscall.F_UNLCK, Start: l.start, Len: l.length()}
	switch l.kind {
	case rangeRead:
		k.Type = syscall.F_RDLCK
	case rangeWrite:
		k.Type = syscall.F_WRLCK
	}
	sc, err := f.SyscallConn()
	if err != nil {
		return rangeLock{}, 0, err
	}
	var ferr error
	if err := sc.Control(func(fd uintptr) { ferr = syscall.FcntlFlock(fd, cmd, &k) }); err != nil {
		return rangeLock{}, 0, err
	}
	if errors.Is(ferr, syscall.EAGAIN) || errors.Is(ferr, syscall.EACCES) {
		ferr = errRangeBusy
	}
	held := rangeLock{kind: rangeUnlock, start: k.Start, end: math.MaxInt64}
	if k.Len > 0 {
		held.end = k.Start + k.Len
	}
	switch k.Type {
	case syscall.F_RDLCK:
		held.kind = rangeRead
	case syscall.F_WRLCK:
		held.kind = rangeWrite
	}
	return held, k.Pid, ferr
}

// rangeDuplicate returns another descriptor of the open file behind fd.
func rangeDuplicate(fd uintptr) (*os.File, error) {
	d, err := unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(d), "range"), nil
}
