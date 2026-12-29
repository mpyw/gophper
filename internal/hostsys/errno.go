package hostsys

import (
	"errors"
	"io/fs"
	"syscall"

	"github.com/mpyw/gophper/internal/wasi"
)

// errnoFrom maps an error of the os package to a WASI errno.
//
//declscope:shared // path.go, stdio.go
func errnoFrom(err error) int32 {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, fs.ErrNotExist):
		return wasi.ENOENT
	case errors.Is(err, fs.ErrExist):
		return wasi.EEXIST
	case errors.Is(err, errors.ErrUnsupported):
		return wasi.ENOSYS
	case errors.Is(err, syscall.ENOTDIR):
		return wasi.ENOTDIR
	case errors.Is(err, syscall.EPERM):
		// chown and chmod of a file the user does not own. fs.ErrPermission
		// matches it too, but "Permission denied" would be the wrong message.
		return wasi.EPERM
	case errors.Is(err, fs.ErrPermission):
		return wasi.EACCES
	}
	return wasi.EIO
}
