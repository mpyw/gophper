//go:build unix

//declscope:namespace lock

package hostsys

import (
	"errors"
	"os"
	"syscall"
)

// errLockBusy is the error of a non-blocking attempt on a held lock.
var errLockBusy = errors.New("hostsys: the file is locked")

// lockFile tries a flock(2) operation without waiting.
func lockFile(f *os.File, op int32) error {
	sc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := sc.Control(func(fd uintptr) { ferr = lockHostDescriptor(fd, op) }); err != nil {
		return err
	}
	return ferr
}

// lockHostDescriptor is lockFile for a descriptor.
func lockHostDescriptor(fd uintptr, op int32) error {
	how := syscall.LOCK_UN
	switch op {
	case lockShared:
		how = syscall.LOCK_SH | syscall.LOCK_NB
	case lockExclusive:
		how = syscall.LOCK_EX | syscall.LOCK_NB
	}
	err := syscall.Flock(int(fd), how)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errLockBusy
	}
	return err
}
