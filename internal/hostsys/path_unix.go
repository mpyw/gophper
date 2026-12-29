//go:build unix

//declscope:namespace path

package hostsys

import (
	"io/fs"
	"syscall"

	"golang.org/x/sys/unix"
)

// pathOwner returns the uid and gid of a file.
//
//declscope:shared // stdio.go
func pathOwner(st fs.FileInfo) (uint32, uint32) {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return s.Uid, s.Gid
	}
	return 0, 0
}

// pathBlocks returns the block size of a file, and its 512-byte blocks.
func pathBlocks(st fs.FileInfo) (size uint32, blocks uint64) {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint32(s.Blksize), uint64(s.Blocks)
	}
	return pathBlockSize, 0
}

func pathMkfifo(path string, mode uint32) error { return unix.Mkfifo(path, mode) }

// pathAccess is access(2) on the host.
func pathAccess(path string, mode int32) error {
	return syscall.Access(path, uint32(mode))
}
