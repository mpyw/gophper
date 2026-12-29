package hostsys

import (
	"context"
	"io/fs"
	"os"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// access(2) modes, as wasi-libc's <unistd.h> numbers them.
const (
	pathAccessExecute int32 = 1
	pathAccessWrite   int32 = 2
)

// pathBlockSize is the usual size of a block, where the host tells none.
const pathBlockSize = 4096

// pathExports are the host functions that WASI lacks for paths:
// permissions, owners and access checks, done on the host file.
//
//declscope:shared // system.go
type pathExports struct {
	from func(context.Context) *System
}

func (x pathExports) resolve(ctx context.Context, m wasi.Module, ptr, n uint32) (string, bool, bool) {
	b, _ := m.Memory().Read(ptr, n)
	return x.from(ctx).hostPath(string(b))
}

// stat writes the host file's st_mode, uid, gid and block size, each a u32,
// and its number of 512-byte blocks, a u64. WASI reports the rest itself.
//
//declscope:shared // system.go
func (x pathExports) stat(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, follow int32, out uint32) int32 {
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
		return errnoFrom(err)
	}
	uid, gid := pathOwner(st)
	mem := m.Memory()
	mem.WriteUint32Le(out, modeTypeBits(st.Mode())|modeBits(st.Mode()))
	mem.WriteUint32Le(out+4, uid)
	mem.WriteUint32Le(out+8, gid)
	size, blocks := pathBlocks(st)
	mem.WriteUint32Le(out+12, size)
	mem.WriteUint32Le(out+16, uint32(blocks))
	mem.WriteUint32Le(out+20, uint32(blocks>>32))
	return 0
}

// access checks access(2) modes against the host file.
//
//declscope:shared // system.go
func (x pathExports) access(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, mode int32) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case mode&pathAccessWrite != 0 && !writable:
		return wasi.EROFS
	}
	return errnoFrom(pathAccess(host, mode))
}

//declscope:shared // system.go
func (x pathExports) chmod(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, mode int32) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case !writable:
		return wasi.EROFS
	}
	return errnoFrom(os.Chmod(host, modeFromBits(mode)))
}

// chown changes the owner. -1 keeps the uid or the gid, as chown(2) does.
//
//declscope:shared // system.go
func (x pathExports) chown(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, uid, gid, follow int32) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case !writable:
		return wasi.EROFS
	}
	if follow != 0 {
		return errnoFrom(os.Chown(host, int(uid), int(gid)))
	}
	return errnoFrom(os.Lchown(host, int(uid), int(gid)))
}

// mkfifo makes a named pipe.
//
//declscope:shared // system.go
func (x pathExports) mkfifo(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, mode int32) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case !writable:
		return wasi.EROFS
	}
	return errnoFrom(pathMkfifo(host, modeBits(modeFromBits(mode))))
}

// times sets the times of a file, in seconds since 1970. WASI has none before.
//
//declscope:shared // system.go
func (x pathExports) times(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, atime, mtime int64) int32 {
	host, writable, ok := x.resolve(ctx, m, pathPtr, pathLen)
	switch {
	case !ok:
		return wasi.ENOENT
	case !writable:
		return wasi.EROFS
	}
	return errnoFrom(os.Chtimes(host, time.Unix(atime, 0), time.Unix(mtime, 0)))
}

// space writes the diskSpace of the file system that has the path.
//
//declscope:shared // system.go
func (x pathExports) space(ctx context.Context, m wasi.Module, pathPtr, pathLen uint32, out uint32) int32 {
	host, _, ok := x.resolve(ctx, m, pathPtr, pathLen)
	if !ok {
		return wasi.ENOENT
	}
	s, err := diskSpaceOf(host)
	if err != nil {
		return errnoFrom(err)
	}
	mem := m.Memory()
	for i, v := range []uint64{s.size, s.blocks, s.free, s.available} {
		at := out + uint32(i)*8
		mem.WriteUint32Le(at, uint32(v))
		mem.WriteUint32Le(at+4, uint32(v>>32))
	}
	return 0
}
