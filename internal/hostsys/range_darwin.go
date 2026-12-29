//go:build !gophper_range_posix

//declscope:namespace range

package hostsys

// F_OFD_SETLK and F_OFD_GETLK of macOS's <sys/fcntl.h>. x/sys lacks them.
const (
	rangeOFDSet = 90
	rangeOFDGet = 92
)
