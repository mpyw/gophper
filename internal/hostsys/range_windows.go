//declscope:namespace range

package hostsys

import (
	"errors"
	"math"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// errRangeMode is the error of a write lock through a file open to read.
// Windows has no such error.
var errRangeMode = syscall.EBADF

// rangeLosesLocks: see range_posix.go.
const rangeLosesLocks = false

// rangeHandle takes the locks of one instance on one file with LockFileEx.
// They belong to the handle, so they stand against those of other instances
// and other processes. SQLite for Windows locks the same bytes.
//
// They are mandatory: no other handle can read what one has a write lock on.
// SQLite keeps no data there. Unlike POSIX, a lock is released only as it
// was taken, and never changes its type. So held lists each one, and
// changing one releases it first. Another process can get in between. SQLite
// for Windows does the same.
type rangeHandle struct {
	file *os.File
	info os.FileInfo
	held rangeTable
}

func newRangeHandle(file *os.File, info os.FileInfo) *rangeHandle {
	return &rangeHandle{file: file, info: info}
}

// set takes or releases l, or fails with errRangeBusy.
func (h *rangeHandle) set(l rangeLock) error {
	next := h.held.set(h, l)
	var before, after rangeTable
	for _, held := range h.held {
		if held.overlaps(l) {
			before = append(before, held)
		}
	}
	for _, held := range next {
		// What does not overlap l may be the rest of one that did.
		if held.overlaps(l) || rangeContains(before, held.rangeLock) {
			after = append(after, held)
		}
	}
	for i, held := range before {
		if err := h.release(held.rangeLock); err != nil {
			return errors.Join(err, h.acquireAll(before[:i]))
		}
	}
	if err := h.acquireAll(after); err != nil {
		// SQLite counts on what it had. It has another lock that keeps others
		// out meanwhile.
		if back := h.acquireAll(before); back != nil {
			return errors.New("hostsys: lost a lock while changing it: " + back.Error())
		}
		return err
	}
	h.held = next
	return nil
}

// rangeContains reports whether l is a part of one of the locks in t.
func rangeContains(t rangeTable, l rangeLock) bool {
	for _, held := range t {
		if held.start <= l.start && l.end <= held.end {
			return true
		}
	}
	return false
}

// acquireAll takes all of locks or none.
func (h *rangeHandle) acquireAll(locks rangeTable) error {
	for i, l := range locks {
		if err := h.acquire(l.rangeLock); err != nil {
			for _, taken := range locks[:i] {
				err = errors.Join(err, h.release(taken.rangeLock))
			}
			return err
		}
	}
	return nil
}

func (h *rangeHandle) acquire(l rangeLock) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if l.kind == rangeWrite {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	at, n := rangeOverlapped(l)
	err := windows.LockFileEx(windows.Handle(h.file.Fd()), flags, 0, uint32(n), uint32(n>>32), at)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return errRangeBusy
	}
	return err
}

func (h *rangeHandle) release(l rangeLock) error {
	at, n := rangeOverlapped(l)
	return windows.UnlockFileEx(windows.Handle(h.file.Fd()), 0, uint32(n), uint32(n>>32), at)
}

// rangeOverlapped returns the position and the length of l.
func rangeOverlapped(l rangeLock) (*windows.Overlapped, uint64) {
	return &windows.Overlapped{Offset: uint32(l.start), OffsetHigh: uint32(l.start >> 32)}, uint64(l.end - l.start)
}

// get returns a lock that stands against l, or an unlock. Windows does not
// tell of the locks of others, so it tries l and releases it. The process
// stays unknown. Bytes that this handle has a lock on count as free: trying
// them would need to release that one.
func (h *rangeHandle) get(l rangeLock) (rangeLock, int32, error) {
	for _, part := range h.held.free(l, nil) {
		for _, kind := range []int32{rangeRead, rangeWrite} {
			if kind > l.kind {
				break
			}
			part.kind = kind
			err := h.acquire(part)
			if errors.Is(err, errRangeBusy) {
				// Only a write lock stands against reading.
				return rangeLock{kind: rangeWrite - kind, start: part.start, end: part.end}, -1, nil
			}
			if err == nil {
				err = h.release(part)
			}
			if err != nil {
				return rangeLock{}, 0, err
			}
		}
	}
	return rangeLock{kind: rangeUnlock, start: l.start, end: math.MaxInt64}, 0, nil
}

// close releases the locks.
func (h *rangeHandle) close() {
	// A failure of either leaves nothing else to try. Windows releases what is
	// left some time after the handle closes.
	_ = h.set(rangeAll)
	_ = h.file.Close()
}

// rangeRetire closes a file that was opened only to look at it.
func rangeRetire(f *os.File) { _ = f.Close() } // Nothing was written.

// rangeDuplicate returns another handle of the open file behind fd.
func rangeDuplicate(fd uintptr) (*os.File, error) {
	p := windows.CurrentProcess()
	var d windows.Handle
	if err := windows.DuplicateHandle(p, windows.Handle(fd), p, &d, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(d), "range"), nil
}
