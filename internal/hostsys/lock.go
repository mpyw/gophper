//declscope:namespace system

package hostsys

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// flock(2) operations, as wasi-libc's <sys/file.h> numbers them.
const (
	systemLockShared    int32 = 1
	systemLockExclusive int32 = 2
	systemLockNonblock  int32 = 4
	systemLockUnlock    int32 = 8
)

// systemLockPoll is how often a blocking flock tries again. Trying again, rather
// than one blocking call, lets an interrupt or the end of the run stop it.
const systemLockPoll = 10 * time.Millisecond

// systemLockExports are the file_lock and file_unlock host functions.
type systemLockExports struct {
	from func(context.Context) *System
}

// lock does flock(2) for the guest fd, whose file is at path. The host's own
// descriptor of the file takes it. A lock belongs to an open file, so a copy
// of the guest shares it, and two fds of one path conflict.
//
// A descriptor that the host cannot lock has another file opened for it.
func (x systemLockExports) lock(ctx context.Context, m wasi.Module, fd int32, pathPtr, pathLen uint32, op int32) int32 {
	s := x.from(ctx)
	b, _ := m.Memory().Read(pathPtr, pathLen)
	path := string(b)

	s.mu.Lock()
	f := s.locks[fd]
	s.mu.Unlock()
	if h, ok := s.descriptor(fd); ok && f == nil {
		return s.lockDescriptor(h, op)
	}
	if op&systemLockUnlock != 0 {
		if f != nil {
			// Closing the file releases the lock too, so neither error
			// changes anything for the guest.
			_ = systemLockFile(f, systemLockUnlock)
			_ = f.Close()
			s.mu.Lock()
			delete(s.locks, fd)
			s.mu.Unlock()
		}
		return 0
	}
	if op&(systemLockShared|systemLockExclusive) == 0 {
		return wasi.EINVAL
	}
	opened := f == nil
	if opened {
		host, _, ok := s.hostPath(path)
		if !ok {
			// No host file: nothing else can hold the lock.
			return wasi.EINVAL
		}
		var err error
		if f, err = os.Open(host); err != nil {
			return wasi.EBADF
		}
	}
	keep := func() {
		s.mu.Lock()
		s.locks[fd] = f
		s.mu.Unlock()
	}
	errno, err := s.acquire(op, func(how int32) error { return systemLockFile(f, how) })
	if err != nil && opened {
		_ = f.Close() // The lock error wins.
		return errno
	}
	// Kept without the lock too, for unlock and close to find.
	keep()
	return errno
}

// lockDescriptor does the operation op on a descriptor of the host's.
func (s *System) lockDescriptor(h uintptr, op int32) int32 {
	switch {
	case op&systemLockUnlock != 0:
		if err := systemLockDescriptor(h, systemLockUnlock); err != nil {
			return wasi.EIO
		}
		return 0
	case op&(systemLockShared|systemLockExclusive) == 0:
		return wasi.EINVAL
	}
	errno, _ := s.acquire(op, func(how int32) error { return systemLockDescriptor(h, how) })
	return errno
}

// acquire tries to lock until that works, or op tells not to wait. err is
// not nil if the host cannot lock at all.
func (s *System) acquire(op int32, try func(how int32) error) (errno int32, err error) {
	intr := s.run.Interruption()
	for {
		err := try(op & (systemLockShared | systemLockExclusive))
		switch {
		case err == nil:
			return 0, nil
		case !errors.Is(err, errSystemLockBusy):
			return wasi.EIO, err
		case op&systemLockNonblock != 0:
			return wasi.EAGAIN, nil
		}
		select {
		case <-time.After(systemLockPoll):
		case <-intr:
			return wasi.EINTR, nil
		case <-s.run.Context().Done():
			return wasi.EIO, nil
		}
	}
}

// unlock releases the lock of a guest fd that is being closed.
func (x systemLockExports) unlock(ctx context.Context, fd int32) int32 {
	s := x.from(ctx)
	s.mu.Lock()
	f := s.locks[fd]
	delete(s.locks, fd)
	s.mu.Unlock()
	if f != nil {
		_ = f.Close() // Closing releases the lock; its error changes nothing.
	}
	return 0
}
