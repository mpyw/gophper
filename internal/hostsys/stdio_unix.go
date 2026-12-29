//go:build unix

//declscope:namespace stdio

package hostsys

import (
	"os"

	"golang.org/x/sys/unix"
)

// stdioReads tells whether f was opened for reading.
func stdioReads(f *os.File, input bool) bool {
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
