// Package hostfs is the file system PHP sees: directories of the host and
// io/fs file systems, each mounted at a path.
package hostfs

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/mpyw/gophper-wasm/php/base"
)

// Mount is a file system at a path inside PHP.
type Mount struct {
	// Guest is the absolute path it is mounted at.
	Guest string
	// Open opens it for one run, which closes it.
	Open func() (base.FS, error)
}

// Dir mounts a directory of the host. Its symbolic links may not lead out
// of it, unless it is the whole host.
func Dir(dir, guest string, readOnly bool) Mount {
	return Mount{Guest: guest, Open: func() (base.FS, error) {
		f, err := base.HostFS(dir)
		// The whole host has nothing to stay inside of.
		if err == nil && filepath.Clean(dir) != "/" {
			f, err = openDirectFS(f, dir)
		}
		if err == nil && readOnly {
			f = readOnlyFS{f}
		}
		return f, err
	}}
}

// FS mounts f, which PHP can only read.
func FS(f fs.FS, guest string) Mount {
	return Mount{Guest: guest, Open: func() (base.FS, error) { return readOnlyFS{ioFS{f}}, nil }}
}

// directFS is a directory whose files open in one system call.
//
// The FS in it is an os.Root, which opens every directory on the way to a
// file, to see that no symbolic link leads out. PHP opens hundreds of files
// deep in vendor/ for a request, and spent 95% of Laravel's time there. The
// kernel can check a whole path at once. What it refuses, and what is not a
// plain read, goes to the os.Root.
type directFS struct {
	base.FS
	dir *os.File
}

func openDirectFS(f base.FS, dir string) (base.FS, error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return directFS{f, d}, nil
}

// answered reports whether err, from directStat or directOpen, is what the
// os.Root would say too.
func (directFS) answered(err error) bool {
	return err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func (d directFS) OpenFile(name string, flag int, perm os.FileMode) (base.File, error) {
	if follow := flag == os.O_RDONLY; fs.ValidPath(name) && (follow || flag == os.O_RDONLY|directNoFollow) {
		// Opening a named pipe waits for its other end, so look first.
		if st, err := directStat(d.dir, name, follow); err == nil && (st.Mode().IsRegular() || st.IsDir()) {
			if f, err := directOpen(d.dir, name, follow); err == nil {
				return f, nil
			}
		}
	}
	return d.FS.OpenFile(name, flag, perm)
}

func (d directFS) Stat(name string) (os.FileInfo, error) {
	if fs.ValidPath(name) {
		if st, err := directStat(d.dir, name, true); d.answered(err) {
			return st, directError("stat", name, err)
		}
	}
	return d.FS.Stat(name)
}

func (d directFS) Lstat(name string) (os.FileInfo, error) {
	if fs.ValidPath(name) {
		if st, err := directStat(d.dir, name, false); d.answered(err) {
			return st, directError("lstat", name, err)
		}
	}
	return d.FS.Lstat(name)
}

func (d directFS) Close() error { return errors.Join(d.dir.Close(), d.FS.Close()) }

func directError(op, name string, err error) error {
	if err == nil {
		return nil
	}
	return mountError(op, name, err)
}

// Open opens mounts as one file system. A later mount hides an earlier one
// at the same path, and a deeper one is seen inside the one above it.
func Open(mounts []Mount) (base.FS, error) {
	var m mountFS
	for _, mount := range slices.Backward(mounts) {
		at := strings.TrimPrefix(path.Clean("/"+mount.Guest), "/")
		if slices.ContainsFunc(m, func(o mounted) bool { return o.at == at }) {
			continue
		}
		f, err := mount.Open()
		if err != nil {
			return nil, errors.Join(err, m.Close())
		}
		m = append(m, mounted{at: at, FS: f})
	}
	slices.SortFunc(m, func(a, b mounted) int { return cmp.Compare(len(b.at), len(a.at)) })
	return m, nil
}

type mounted struct {
	at string // with no leading slash; "" is the root
	base.FS
}

// mountFS holds the mounts, deepest first.
type mountFS []mounted

// find returns the mount name is in, and its name there.
func (m mountFS) find(name string) (mounted, string, bool) {
	clean, slash := strings.CutSuffix(name, "/")
	if clean == "." {
		clean = ""
	}
	for _, o := range m {
		rest, ok := clean, o.at == ""
		if !ok {
			if rest, ok = strings.CutPrefix(clean, o.at); ok && rest != "" {
				rest, ok = strings.CutPrefix(rest, "/")
			}
		}
		if !ok {
			continue
		}
		if rest == "" {
			return o, ".", true
		}
		if slash {
			rest += "/"
		}
		return o, rest, true
	}
	return mounted{}, "", false
}

// above reports whether a mount is below name, which is a directory then
// even if nothing else has it.
func (m mountFS) above(name string) bool {
	name = strings.TrimSuffix(name, "/")
	return slices.ContainsFunc(m, func(o mounted) bool {
		return o.at != "" && (name == "." || strings.HasPrefix(o.at, name+"/"))
	})
}

func mountError(op, name string, err error) error {
	return &fs.PathError{Op: op, Path: name, Err: err}
}

func (m mountFS) OpenFile(name string, flag int, perm os.FileMode) (base.File, error) {
	err := mountError("open", name, fs.ErrNotExist)
	if f, sub, ok := m.find(name); ok {
		var file base.File
		if file, err = f.OpenFile(sub, flag, perm); err == nil {
			return file, nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) && m.above(name) {
		return &ioFile{info: dirInfo(path.Base(name))}, nil
	}
	return nil, err
}

func (m mountFS) Stat(name string) (os.FileInfo, error) {
	err := mountError("stat", name, fs.ErrNotExist)
	if f, sub, ok := m.find(name); ok {
		var st os.FileInfo
		if st, err = f.Stat(sub); err == nil {
			return st, nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) && m.above(name) {
		return dirInfo(path.Base(name)), nil
	}
	return nil, err
}

// Lstat reports a link above a mount as the directory it leads to: the
// guest would follow it, as macOS's /etc, away from the mount.
func (m mountFS) Lstat(name string) (os.FileInfo, error) {
	if m.above(name) {
		return m.Stat(name)
	}
	f, sub, ok := m.find(name)
	if !ok {
		return nil, mountError("lstat", name, fs.ErrNotExist)
	}
	return f.Lstat(sub)
}

func (m mountFS) Readlink(name string) (string, error) {
	if m.above(name) {
		return "", mountError("readlink", name, syscall.EINVAL)
	}
	f, sub, ok := m.find(name)
	if !ok {
		return "", mountError("readlink", name, fs.ErrNotExist)
	}
	target, err := f.Readlink(sub)
	if err != nil {
		// Windows has an error of its own for a file that is no link, which
		// WASI does not know. realpath() asks this of every directory.
		if st, statErr := f.Lstat(sub); statErr == nil && st.Mode()&fs.ModeSymlink == 0 {
			err = mountError("readlink", name, syscall.EINVAL)
		}
	}
	return target, err
}

// change runs f on the mount name is in.
func (m mountFS) change(op, name string, f func(base.FS, string) error) error {
	in, sub, ok := m.find(name)
	if !ok {
		return mountError(op, name, fs.ErrNotExist)
	}
	return f(in, sub)
}

func (m mountFS) Mkdir(name string, perm os.FileMode) error {
	if m.above(name) {
		return mountError("mkdir", name, fs.ErrExist)
	}
	return m.change("mkdir", name, func(f base.FS, sub string) error { return f.Mkdir(sub, perm) })
}

func (m mountFS) Chmod(name string, mode os.FileMode) error {
	return m.change("chmod", name, func(f base.FS, sub string) error { return f.Chmod(sub, mode) })
}

func (m mountFS) Chown(name string, uid, gid int) error {
	return m.change("chown", name, func(f base.FS, sub string) error { return f.Chown(sub, uid, gid) })
}

func (m mountFS) Lchown(name string, uid, gid int) error {
	return m.change("lchown", name, func(f base.FS, sub string) error { return f.Lchown(sub, uid, gid) })
}

func (m mountFS) Chtimes(name string, atime, mtime time.Time) error {
	return m.change("chtimes", name, func(f base.FS, sub string) error { return f.Chtimes(sub, atime, mtime) })
}

func (m mountFS) Lchtimes(name string, atime, mtime time.Time) error {
	return m.change("lchtimes", name, func(f base.FS, sub string) error { return f.Lchtimes(sub, atime, mtime) })
}

func (m mountFS) Unlink(name string) error {
	return m.change("unlink", name, func(f base.FS, sub string) error { return f.Unlink(sub) })
}

func (m mountFS) Rmdir(name string) error {
	return m.change("rmdir", name, func(f base.FS, sub string) error { return f.Rmdir(sub) })
}

func (m mountFS) Symlink(target, name string) error {
	return m.change("symlink", name, func(f base.FS, sub string) error { return f.Symlink(target, sub) })
}

func (m mountFS) Rename(from, to string) error {
	return m.both("rename", from, to, base.FS.Rename)
}

func (m mountFS) Link(from, to string) error {
	return m.both("link", from, to, base.FS.Link)
}

// both runs f on the mount that from and to are in. Two mounts are two
// devices, as for rename(2) and link(2).
func (m mountFS) both(op, from, to string, f func(f base.FS, from, to string) error) error {
	in, subFrom, ok := m.find(from)
	if !ok {
		return mountError(op, from, fs.ErrNotExist)
	}
	other, subTo, ok := m.find(to)
	if !ok {
		return mountError(op, to, fs.ErrNotExist)
	}
	if in.at != other.at {
		return mountError(op, to, syscall.EXDEV)
	}
	return f(in.FS, subFrom, subTo)
}

func (m mountFS) Close() error {
	var errs []error
	for _, o := range m {
		errs = append(errs, o.Close())
	}
	return errors.Join(errs...)
}

// readOnlyFS refuses every change with EROFS.
type readOnlyFS struct{ base.FS }

const readOnlyRefused = os.O_WRONLY | os.O_RDWR | os.O_CREATE | os.O_TRUNC | os.O_APPEND

func (r readOnlyFS) OpenFile(name string, flag int, perm os.FileMode) (base.File, error) {
	if flag&readOnlyRefused != 0 {
		return nil, mountError("open", name, syscall.EROFS)
	}
	f, err := r.FS.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return readOnlyFile{f}, nil
}

func (readOnlyFS) Mkdir(name string, _ os.FileMode) error {
	return mountError("mkdir", name, syscall.EROFS)
}

func (readOnlyFS) Chmod(name string, _ os.FileMode) error {
	return mountError("chmod", name, syscall.EROFS)
}
func (readOnlyFS) Chown(name string, _, _ int) error { return mountError("chown", name, syscall.EROFS) }
func (readOnlyFS) Lchown(name string, _, _ int) error {
	return mountError("lchown", name, syscall.EROFS)
}

func (readOnlyFS) Chtimes(name string, _, _ time.Time) error {
	return mountError("chtimes", name, syscall.EROFS)
}

func (readOnlyFS) Lchtimes(name string, _, _ time.Time) error {
	return mountError("lchtimes", name, syscall.EROFS)
}
func (readOnlyFS) Unlink(name string) error     { return mountError("unlink", name, syscall.EROFS) }
func (readOnlyFS) Rmdir(name string) error      { return mountError("rmdir", name, syscall.EROFS) }
func (readOnlyFS) Rename(name, _ string) error  { return mountError("rename", name, syscall.EROFS) }
func (readOnlyFS) Symlink(_, name string) error { return mountError("symlink", name, syscall.EROFS) }
func (readOnlyFS) Link(_, name string) error    { return mountError("link", name, syscall.EROFS) }

// readOnlyFile refuses the changes that need no writable descriptor.
type readOnlyFile struct{ base.File }

func (f readOnlyFile) Chmod(os.FileMode) error { return mountError("chmod", f.Name(), syscall.EROFS) }
func (f readOnlyFile) Chown(int, int) error    { return mountError("chown", f.Name(), syscall.EROFS) }

// ioFS is an io/fs file system as a base.FS. It must be inside a
// readOnlyFS, which refuses what it embeds no implementation for.
type ioFS struct{ fs fs.FS }

func (i ioFS) OpenFile(name string, _ int, _ os.FileMode) (base.File, error) {
	clean, slash := strings.CutSuffix(name, "/")
	f, err := i.fs.Open(clean)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if c, ok := f.(ioContent); ok && st.Mode().IsRegular() && !slash {
		return &ioFile{info: st, ioContent: c, close: f.Close}, nil
	}
	defer func() { _ = f.Close() }() // read in full below
	if st.IsDir() {
		entries, err := fs.ReadDir(i.fs, clean)
		if err != nil {
			return nil, err
		}
		return &ioFile{info: st, entries: entries}, nil
	}
	if slash {
		return nil, mountError("open", name, syscall.ENOTDIR)
	}
	// An fs.File need not seek, and PHP does.
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return &ioFile{info: st, ioContent: bytes.NewReader(b)}, nil
}

func (i ioFS) Stat(name string) (os.FileInfo, error) {
	return fs.Stat(i.fs, strings.TrimSuffix(name, "/"))
}
func (i ioFS) Lstat(name string) (os.FileInfo, error) { return i.Stat(name) }

func (i ioFS) Readlink(name string) (string, error) {
	return "", mountError("readlink", name, syscall.EINVAL)
}
func (ioFS) Mkdir(string, os.FileMode) error             { return syscall.EROFS }
func (ioFS) Chmod(string, os.FileMode) error             { return syscall.EROFS }
func (ioFS) Chown(string, int, int) error                { return syscall.EROFS }
func (ioFS) Lchown(string, int, int) error               { return syscall.EROFS }
func (ioFS) Chtimes(string, time.Time, time.Time) error  { return syscall.EROFS }
func (ioFS) Lchtimes(string, time.Time, time.Time) error { return syscall.EROFS }
func (ioFS) Unlink(string) error                         { return syscall.EROFS }
func (ioFS) Rmdir(string) error                          { return syscall.EROFS }
func (ioFS) Rename(string, string) error                 { return syscall.EROFS }
func (ioFS) Symlink(string, string) error                { return syscall.EROFS }
func (ioFS) Link(string, string) error                   { return syscall.EROFS }
func (ioFS) Close() error                                { return nil }

// ioContent is what PHP does with a file it reads.
type ioContent interface {
	io.ReadSeeker
	io.ReaderAt
}

// ioFile is an open file, or a directory when ioContent is nil.
type ioFile struct {
	ioContent
	close   func() error // nil when there is nothing to close
	info    os.FileInfo
	entries []os.DirEntry
}

func (f *ioFile) Read(p []byte) (int, error) {
	if f.ioContent == nil {
		return 0, syscall.EISDIR
	}
	return f.ioContent.Read(p)
}

func (f *ioFile) ReadAt(p []byte, off int64) (int, error) {
	if f.ioContent == nil {
		return 0, syscall.EISDIR
	}
	return f.ioContent.ReadAt(p, off)
}

func (f *ioFile) Seek(offset int64, whence int) (int64, error) {
	if f.ioContent == nil {
		if offset == 0 && whence == io.SeekStart {
			return 0, nil
		}
		return 0, syscall.EISDIR
	}
	return f.ioContent.Seek(offset, whence)
}

func (f *ioFile) ReadDir(n int) ([]os.DirEntry, error) {
	if f.ioContent != nil {
		return nil, syscall.ENOTDIR
	}
	if n <= 0 {
		n = len(f.entries)
	} else if len(f.entries) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(f.entries))
	got := f.entries[:n]
	f.entries = f.entries[n:]
	return got, nil
}

func (f *ioFile) Name() string                       { return f.info.Name() }
func (f *ioFile) Stat() (os.FileInfo, error)         { return f.info, nil }
func (f *ioFile) Write([]byte) (int, error)          { return 0, syscall.EBADF }
func (f *ioFile) WriteAt([]byte, int64) (int, error) { return 0, syscall.EBADF }
func (f *ioFile) Truncate(int64) error               { return syscall.EINVAL }
func (f *ioFile) Chmod(os.FileMode) error            { return syscall.EROFS }
func (f *ioFile) Chown(int, int) error               { return errors.ErrUnsupported }
func (f *ioFile) Sync() error                        { return nil }
func (f *ioFile) Close() error {
	if f.close == nil {
		return nil
	}
	return f.close()
}

// dirInfo is a directory that exists only as the way to a mount.
type dirInfo string

func (d dirInfo) Name() string     { return path.Base(string(d)) }
func (dirInfo) Size() int64        { return 0 }
func (dirInfo) Mode() os.FileMode  { return os.ModeDir | 0o555 }
func (dirInfo) ModTime() time.Time { return time.Unix(0, 0) }
func (dirInfo) IsDir() bool        { return true }
func (dirInfo) Sys() any           { return nil }
