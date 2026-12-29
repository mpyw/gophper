//go:build unix

//declscope:namespace system

package hostsys

import (
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// systemOwner returns the uid and gid of a file.
func systemOwner(st fs.FileInfo) (uint32, uint32) {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return s.Uid, s.Gid
	}
	return 0, 0
}

// systemBlocks returns the block size of a file, and its 512-byte blocks.
func systemBlocks(st fs.FileInfo) (size uint32, blocks uint64) {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint32(s.Blksize), uint64(s.Blocks)
	}
	return systemBlockSize, 0
}

func systemMkfifo(path string, mode uint32) error { return unix.Mkfifo(path, mode) }

// systemReads tells whether f was opened for reading.
func systemReads(f *os.File, input bool) bool {
	reads := input
	c, err := f.SyscallConn()
	if err != nil {
		return reads
	}
	// If it fails, f is closed, and the read tells.
	_ = c.Control(func(fd uintptr) {
		if flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0); err == nil {
			reads = flags&unix.O_ACCMODE != unix.O_WRONLY
		}
	})
	return reads
}

// systemAccess is access(2) on the host.
func systemAccess(path string, mode int32) error {
	return syscall.Access(path, uint32(mode))
}
