//declscope:namespace direct

package hostfs

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const directNoFollow = unix.O_NOFOLLOW //declscope:shared(test) // hostfs_test.go

// directAtNoFollowAny is AT_SYMLINK_NOFOLLOW_ANY, which x/sys/unix lacks.
const directAtNoFollowAny = 0x0800

// directOpen opens name below dir. A symbolic link anywhere in name is an
// error, as macOS cannot follow one and stay below dir.
func directOpen(dir *os.File, name string, _ bool) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), filepath.Join(dir.Name(), name)), nil
}

func directStat(dir *os.File, name string, follow bool) (os.FileInfo, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &st, directAtNoFollowAny); err != nil {
		return nil, err
	}
	if follow && st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return nil, unix.ELOOP
	}
	return directInfo{path.Base(name), &syscall.Stat_t{
		Dev: st.Dev, Mode: st.Mode, Nlink: st.Nlink, Ino: st.Ino, Uid: st.Uid, Gid: st.Gid, Rdev: st.Rdev,
		Atimespec: syscall.Timespec(st.Atim), Mtimespec: syscall.Timespec(st.Mtim),
		Ctimespec: syscall.Timespec(st.Ctim), Birthtimespec: syscall.Timespec(st.Btim),
		Size: st.Size, Blocks: st.Blocks, Blksize: st.Blksize, Flags: st.Flags, Gen: st.Gen,
	}}, nil
}

// directInfo is what os.Lstat returns, for a file found another way.
type directInfo struct {
	name string
	st   *syscall.Stat_t
}

func (i directInfo) Name() string       { return i.name }
func (i directInfo) Size() int64        { return i.st.Size }
func (i directInfo) ModTime() time.Time { return time.Unix(i.st.Mtimespec.Unix()) }
func (i directInfo) IsDir() bool        { return i.Mode().IsDir() }
func (i directInfo) Sys() any           { return i.st }

func (i directInfo) Mode() os.FileMode {
	m := os.FileMode(i.st.Mode & 0o777)
	switch i.st.Mode & syscall.S_IFMT {
	case syscall.S_IFBLK:
		m |= fs.ModeDevice
	case syscall.S_IFCHR:
		m |= fs.ModeDevice | fs.ModeCharDevice
	case syscall.S_IFDIR:
		m |= fs.ModeDir
	case syscall.S_IFIFO:
		m |= fs.ModeNamedPipe
	case syscall.S_IFLNK:
		m |= fs.ModeSymlink
	case syscall.S_IFSOCK:
		m |= fs.ModeSocket
	}
	for bit, mode := range map[uint16]os.FileMode{syscall.S_ISUID: fs.ModeSetuid, syscall.S_ISGID: fs.ModeSetgid, syscall.S_ISVTX: fs.ModeSticky} {
		if i.st.Mode&bit != 0 {
			m |= mode
		}
	}
	return m
}
