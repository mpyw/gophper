//go:build (linux || darwin) && !gophper_range_posix

//declscope:namespace range

package hostsys

import "os"

// rangeLosesLocks: see range_posix.go.
const rangeLosesLocks = false

// rangeHandle takes the locks of one instance on one file, as locks of an
// open file description. They stand against those of other descriptions,
// and against the POSIX locks of other processes. No other descriptor of the
// file drops them when it closes.
type rangeHandle struct {
	file *os.File
	info os.FileInfo
}

func newRangeHandle(file *os.File, info os.FileInfo) *rangeHandle {
	return &rangeHandle{file: file, info: info}
}

// set takes or releases l, or fails with errRangeBusy.
func (h *rangeHandle) set(l rangeLock) error {
	_, _, err := rangeFcntl(h.file, rangeOFDSet, l)
	return err
}

// get returns a lock that stands against l and its process, or an unlock.
func (h *rangeHandle) get(l rangeLock) (rangeLock, int32, error) {
	return rangeFcntl(h.file, rangeOFDGet, l)
}

// close releases the locks. A duplicate has them in common with the guest's
// descriptor, so closing it is not enough.
func (h *rangeHandle) close() {
	// A failure of either leaves nothing else to try.
	_ = h.set(rangeAll)
	_ = h.file.Close()
}

// rangeRetire closes a file that was opened only to look at it.
func rangeRetire(f *os.File) { _ = f.Close() } // Nothing was written.
