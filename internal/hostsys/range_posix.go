//go:build unix && ((!linux && !darwin) || gophper_range_posix)

//declscope:namespace range

package hostsys

import (
	"os"
	"slices"
	"sync"
	"syscall"
)

// The BSDs have only the locks of POSIX, which belong to the whole Go
// process. rangeFiles keeps the instances apart, and the process has the
// locks of all of them.
//
// Closing any descriptor of a file drops the locks of the process on it. Each
// close here takes them again at once, and so does the call after a guest's
// close. In between, another process can take them. A close by other code in
// the Go process has no call after it.
//
// To run this on Linux or macOS, use the build tag gophper_range_posix.
var rangeFiles struct {
	mu   sync.Mutex
	list []*rangeShared
}

// rangeLosesLocks makes Range refuse SQLite's WAL mode. A lock that is gone
// for a moment there has lost committed rows in a stress test.
const rangeLosesLocks = true

// rangeShared is a file that some instance has a rangeHandle for.
type rangeShared struct {
	info    os.FileInfo
	handles int
	held    rangeTable
}

// rangeHandle takes the locks of one instance on one file.
type rangeHandle struct {
	file   *os.File
	info   os.FileInfo
	shared *rangeShared
}

// rangeSharedOf returns the entry for the file of info, or nil. The caller
// holds rangeFiles.mu.
func rangeSharedOf(info os.FileInfo) *rangeShared {
	i := slices.IndexFunc(rangeFiles.list, func(s *rangeShared) bool { return os.SameFile(s.info, info) })
	if i < 0 {
		return nil
	}
	return rangeFiles.list[i]
}

func newRangeHandle(file *os.File, info os.FileInfo) *rangeHandle {
	rangeFiles.mu.Lock()
	defer rangeFiles.mu.Unlock()
	s := rangeSharedOf(info)
	if s == nil {
		s = &rangeShared{info: info}
		rangeFiles.list = append(rangeFiles.list, s)
	}
	s.handles++
	return &rangeHandle{file: file, info: info, shared: s}
}

// set takes or releases l, or fails with errRangeBusy.
func (h *rangeHandle) set(l rangeLock) error {
	rangeFiles.mu.Lock()
	defer rangeFiles.mu.Unlock()
	return h.setLocked(l)
}

func (h *rangeHandle) setLocked(l rangeLock) error {
	s := h.shared
	s.restore()
	if l.kind == rangeUnlock {
		// The parts that another instance has a lock on stay.
		for _, part := range s.held.free(l, h) {
			if _, _, err := rangeFcntl(h.file, syscall.F_SETLK, part); err != nil {
				return err
			}
		}
	} else {
		if _, busy := s.held.conflict(h, l); busy {
			return errRangeBusy
		}
		if _, _, err := rangeFcntl(h.file, syscall.F_SETLK, l); err != nil {
			return err
		}
	}
	s.held = s.held.set(h, l)
	return nil
}

// restore takes all locks again, in case a closed descriptor dropped them.
func (s *rangeShared) restore() {
	for _, held := range s.held {
		// If another process has it by now, there is no way back.
		_, _, _ = rangeFcntl(held.owner.file, syscall.F_SETLK, held.rangeLock)
	}
}

// get returns a lock that stands against l and its process, or an unlock.
func (h *rangeHandle) get(l rangeLock) (rangeLock, int32, error) {
	rangeFiles.mu.Lock()
	defer rangeFiles.mu.Unlock()
	h.shared.restore()
	if held, ok := h.shared.held.conflict(h, l); ok {
		return held, int32(os.Getpid()), nil
	}
	return rangeFcntl(h.file, syscall.F_GETLK, l)
}

// close releases the locks.
func (h *rangeHandle) close() {
	rangeFiles.mu.Lock()
	defer rangeFiles.mu.Unlock()
	_ = h.setLocked(rangeAll) // A failure leaves nothing else to try.
	s := h.shared
	s.held = s.held.set(h, rangeAll) // Even then.
	s.handles--
	if s.handles == 0 {
		rangeFiles.list = slices.DeleteFunc(rangeFiles.list, func(o *rangeShared) bool { return o == s })
	}
	_ = h.file.Close() // Nothing was written.
	s.restore()
}

// rangeRetire closes a file that was opened only to look at it.
func rangeRetire(f *os.File) {
	rangeFiles.mu.Lock()
	defer rangeFiles.mu.Unlock()
	info, err := f.Stat()
	_ = f.Close() // Nothing was written.
	if err != nil {
		return // The kernel does not know it, so nothing was dropped.
	}
	if s := rangeSharedOf(info); s != nil {
		s.restore()
	}
}
