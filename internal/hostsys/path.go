//declscope:namespace system

package hostsys

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// access(2) modes, as wasi-libc's <unistd.h> numbers them.
const (
	systemAccessExecute int32 = 1
	systemAccessWrite   int32 = 2
)

// systemBlockSize is the usual size of a block, where the host tells none.
const systemBlockSize = 4096

// systemPathExports are the host functions that WASI lacks for paths:
// permissions, owners and access checks, done on the host file.
type systemPathExports struct {
	from func(context.Context) *System
}

func (x systemPathExports) resolve(ctx context.Context, m wasi.Module, ptr, n uint32) (string, bool, bool) {
	b, _ := m.Memory().Read(ptr, n)
	return x.from(ctx).hostPath(string(b))
}

// stat writes the host file's st_mode, uid, gid and block size, each a u32,
// and its number of 512-byte blocks, a u64. WASI reports the rest itself.
func (x systemPathExports) stat(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, follow int32, out uint32) int32 {
	host, _, ok := x.resolve(ctx, m, pathPtr, pathLen)
	if !ok {
		return wasi.ENOENT
	}
	var st fs.FileInfo
	var err error
	if follow != 0 {
		st, err = os.Stat(host)
	} else {
		st, err = os.Lstat(host)
	}
	if err != nil {
		return systemErrno(err)
	}
	uid, gid := systemOwner(st)
	mem := m.Memory()
	mem.WriteUint32Le(out, systemFileType(st.Mode())|systemModeBits(st.Mode()))
	mem.WriteUint32Le(out+4, uid)
	mem.WriteUint32Le(out+8, gid)
	size, blocks := systemBlocks(st)
	mem.WriteUint32Le(out+12, size)
	mem.WriteUint32Le(out+16, uint32(blocks))
	mem.WriteUint32Le(out+20, uint32(blocks>>32))
	return 0
}

// access checks access(2) modes against the host file.
func (x systemPathExports) access(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, mode int32) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case mode&systemAccessWrite != 0 && !writable:
		return wasi.EROFS
	}
	return systemErrno(systemAccess(host, mode))
}

func (x systemPathExports) chmod(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, mode int32) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case !writable:
		return wasi.EROFS
	}
	return systemErrno(os.Chmod(host, systemFileMode(mode)))
}

// chown changes the owner. -1 keeps the uid or the gid, as chown(2) does.
func (x systemPathExports) chown(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, uid, gid, follow int32) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case !writable:
		return wasi.EROFS
	}
	if follow != 0 {
		return systemErrno(os.Chown(host, int(uid), int(gid)))
	}
	return systemErrno(os.Lchown(host, int(uid), int(gid)))
}

// mkfifo makes a named pipe.
func (x systemPathExports) mkfifo(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, mode int32) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case !writable:
		return wasi.EROFS
	}
	return systemErrno(systemMkfifo(host, systemModeBits(systemFileMode(mode))))
}

// times sets the times of a file, in seconds since 1970. WASI has none before.
func (x systemPathExports) times(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, atime, mtime int64) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case !writable:
		return wasi.EROFS
	}
	return systemErrno(os.Chtimes(host, time.Unix(atime, 0), time.Unix(mtime, 0)))
}

// systemSpace is what statvfs(2) tells of a file system: the size of a
// block, and how many there are, are free, and are for a user to take.
type systemSpace struct{ size, blocks, free, available uint64 }

// space writes the systemSpace of the file system that has the path.
func (x systemPathExports) space(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, out uint32) int32 {
	host, _, ok := x.resolve(ctx, m, pathPtr, pathLen)
	if !ok {
		return wasi.ENOENT
	}
	s, err := systemSpaceOf(host)
	if err != nil {
		return systemErrno(err)
	}
	mem := m.Memory()
	for i, v := range []uint64{s.size, s.blocks, s.free, s.available} {
		at := out + uint32(i)*8
		mem.WriteUint32Le(at, uint32(v))
		mem.WriteUint32Le(at+4, uint32(v>>32))
	}
	return 0
}

// systemFileMode converts the permission bits of st_mode to a FileMode.
//
//declscope:shared // system.go gives new files theirs
func systemFileMode(bits int32) fs.FileMode {
	fm := fs.FileMode(bits) & fs.ModePerm
	if bits&0o4000 != 0 {
		fm |= fs.ModeSetuid
	}
	if bits&0o2000 != 0 {
		fm |= fs.ModeSetgid
	}
	if bits&0o1000 != 0 {
		fm |= fs.ModeSticky
	}
	return fm
}

// systemModeBits converts a FileMode to the permission bits of st_mode.
func systemModeBits(m fs.FileMode) uint32 {
	bits := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return bits
}

func systemErrno(err error) int32 {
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
