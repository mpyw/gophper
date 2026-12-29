//declscope:namespace direct

package hostfs

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const directNoFollow = unix.O_NOFOLLOW //declscope:shared(test) // hostfs_test.go

// directOpen opens name below dir. The kernel follows symbolic links, but
// not out of dir. follow is for a link that name itself is.
func directOpen(dir *os.File, name string, follow bool) (*os.File, error) {
	return directOpenAt(dir, name, unix.O_RDONLY, follow)
}

func directStat(dir *os.File, name string, follow bool) (st os.FileInfo, err error) {
	f, err := directOpenAt(dir, name, unix.O_PATH, follow)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return f.Stat()
}

func directOpenAt(dir *os.File, name string, flags uint64, follow bool) (*os.File, error) {
	if !follow {
		flags |= unix.O_NOFOLLOW
	}
	fd, err := unix.Openat2(int(dir.Fd()), name, &unix.OpenHow{
		Flags:   flags | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS,
	})
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), filepath.Join(dir.Name(), name)), nil
}
