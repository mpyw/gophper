package hostfs

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/mpyw/gophper-wasm/php/base"
)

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

//declscope:shared // Dir opens one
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
