package hostsys

import (
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"math"
	"os"
	"strings"
	"sync"

	"github.com/mpyw/gophper/internal/wasi"
)

// The types of a record lock, as wasi-libc's <fcntl.h> numbers them.
const (
	rangeRead   int32 = 0
	rangeWrite  int32 = 1
	rangeUnlock int32 = 2
)

// rangeAll releases all.
var rangeAll = rangeLock{kind: rangeUnlock, end: math.MaxInt64}

// errRangeBusy is the error of a lock that another one stands against.
var errRangeBusy = errors.New("hostsys: the range is locked")

// rangeLock is a record lock, or an unlock, of the bytes from start to end.
// An end of math.MaxInt64 is past any end of the file.
type rangeLock struct {
	kind       int32
	start, end int64
}

// rangeLockOf returns the lock that a guest asks for. A length of 0 means
// all from start on.
func rangeLockOf(kind int32, start, length int64) (rangeLock, bool) {
	l := rangeLock{kind: kind, start: start, end: math.MaxInt64}
	if length > 0 && length < math.MaxInt64-start {
		l.end = start + length
	}
	return l, kind >= rangeRead && kind <= rangeUnlock && start >= 0 && length >= 0
}

// length is what rangeLockOf takes for l.
func (l rangeLock) length() int64 {
	if l.end == math.MaxInt64 {
		return 0
	}
	return l.end - l.start
}

// Range holds the record locks, those of fcntl(2), of one PHP instance.
//
// To POSIX they belong to a process and a file, whatever the descriptor. An
// instance is the process here: SQLite takes a lock through one fd and
// releases it through another. The Go process has many instances, so its own
// POSIX locks would not keep them apart. Each instance opens a file once
// more for its locks, and rangeHandle takes them there.
type Range struct {
	hostPath   SystemHostPath
	descriptor SystemDescriptor
	mu         sync.Mutex
	files      []*rangeFile
}

// rangeFile is a file that an instance used record locks on.
type rangeFile struct {
	handle *rangeHandle
	// fds are the guest's fds that did.
	fds map[int32]struct{}
}

// NewRange returns the record locks of an instance, which has none yet.
func NewRange(hostPath SystemHostPath, descriptor SystemDescriptor) *Range {
	return &Range{hostPath: hostPath, descriptor: descriptor}
}

// Fork returns the record locks for a copy of the instance: none, as a child
// inherits no record locks.
func (r *Range) Fork(descriptor SystemDescriptor) *Range {
	return NewRange(r.hostPath, descriptor)
}

// Close releases every lock. Call it after the guest's files are closed: see
// range_posix.go.
func (r *Range) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.files {
		f.handle.close()
	}
	r.files = nil
}

// ExportRange adds the host functions to b. from returns the locks of the
// instance a call comes from.
func ExportRange(b wasi.Exports, from func(context.Context) *Range) {
	x := rangeExports{from: from}
	b["file_range_lock"] = x.lock
	b["file_range_test"] = x.test
	b["file_range_close"] = x.close
}

type rangeExports struct {
	from func(context.Context) *Range
}

// lock does fcntl(F_SETLK) for the guest's fd, whose file is at path. It
// never waits.
func (x rangeExports) lock(ctx context.Context, m wasi.Module, fd int32, pathPtr, pathLen uint32, kind int32, start, length int64) int32 {
	l, ok := rangeLockOf(kind, start, length)
	if !ok {
		return wasi.EINVAL
	}
	path, _ := m.Memory().Read(pathPtr, pathLen)
	r := x.from(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	f, err := r.find(fd, string(path))
	if err == nil {
		err = f.handle.set(l)
	}
	return rangeErrno(err)
}

// test does fcntl(F_GETLK). It writes the first lock that stands against
// the given one: its type, start, length and process, each an i64.
func (x rangeExports) test(ctx context.Context, m wasi.Module, fd int32, pathPtr, pathLen uint32, kind int32, start, length int64, out uint32) int32 {
	l, ok := rangeLockOf(kind, start, length)
	to, inside := m.Memory().Read(out, 4*8)
	if !ok || !inside || kind == rangeUnlock {
		return wasi.EINVAL
	}
	path, _ := m.Memory().Read(pathPtr, pathLen)
	r := x.from(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	f, err := r.find(fd, string(path))
	if err != nil {
		return rangeErrno(err)
	}
	held, pid, err := f.handle.get(l)
	if err != nil {
		return rangeErrno(err)
	}
	for i, v := range []int64{int64(held.kind), held.start, held.length(), int64(pid)} {
		binary.LittleEndian.PutUint64(to[i*8:], uint64(v))
	}
	return 0
}

// close drops the locks on the file that the guest's fd was. A process that
// closes any of its descriptors loses them, and SQLite counts on it.
func (x rangeExports) close(ctx context.Context, fd int32) int32 {
	r := x.from(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, f := range r.files {
		if _, ok := f.fds[fd]; ok {
			f.handle.close()
			r.files = append(r.files[:i], r.files[i+1:]...)
			break
		}
	}
	return 0
}

func rangeErrno(err error) int32 {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errRangeBusy):
		return wasi.EAGAIN
	case errors.Is(err, errRangeNoFile):
		return wasi.ENOENT
	case errors.Is(err, errRangeMode):
		return wasi.EBADF
	}
	return wasi.EIO
}

// errRangeNoFile means that a guest's file is none of the host's.
var errRangeNoFile = errors.New("hostsys: no host file")

// find returns the file behind the guest's fd, and opens it for the first
// lock on it.
func (r *Range) find(fd int32, path string) (*rangeFile, error) {
	for _, f := range r.files {
		if _, ok := f.fds[fd]; ok {
			return f, nil
		}
	}
	if rangeLosesLocks && strings.HasSuffix(path, "-shm") {
		return nil, errors.ErrUnsupported
	}
	file, err := r.open(fd, path)
	if err != nil {
		return nil, err
	}
	st, err := file.Stat()
	if err != nil {
		rangeRetire(file)
		return nil, err
	}
	for _, f := range r.files {
		if os.SameFile(f.handle.info, st) {
			f.fds[fd] = struct{}{}
			rangeRetire(file)
			return f, nil
		}
	}
	f := &rangeFile{handle: newRangeHandle(file, st), fds: map[int32]struct{}{fd: {}}}
	r.files = append(r.files, f)
	return f, nil
}

// open opens the file behind fd once more. It does so by its path, to write
// even if this fd only reads: another fd of the instance may take a write
// lock later. The path can name another file by now. Then the descriptor is
// duplicated, and allows what fd does. A fork's child shares the locks taken
// through such a duplicate.
func (r *Range) open(fd int32, path string) (*os.File, error) {
	opened := r.openPath(path)
	h, ok := r.descriptor(fd)
	if !ok {
		if opened == nil {
			return nil, errRangeNoFile
		}
		return opened, nil
	}
	same, err := rangeDuplicate(h)
	if err != nil {
		if opened != nil {
			rangeRetire(opened)
		}
		return nil, err
	}
	if opened == nil {
		return same, nil
	}
	a, errA := opened.Stat()
	b, errB := same.Stat()
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		rangeRetire(opened)
		return same, nil
	}
	rangeRetire(same)
	return opened, nil
}

// openPath opens the host file behind a guest's path, or returns nil.
func (r *Range) openPath(path string) *os.File {
	host, writable, ok := r.hostPath(path)
	if !ok {
		return nil
	}
	// Opening a named pipe would wait for its other end.
	if st, err := os.Stat(host); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	if writable {
		f, err := os.OpenFile(host, os.O_RDWR, 0)
		if err == nil {
			return f
		}
		if !errors.Is(err, fs.ErrPermission) {
			return nil
		}
	}
	f, err := os.Open(host)
	if err != nil {
		return nil // The descriptor may still do.
	}
	return f
}
