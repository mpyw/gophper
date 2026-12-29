//go:build !gophper_range_posix

//declscope:namespace range

package hostsys

import "golang.org/x/sys/unix"

const (
	rangeOFDSet = unix.F_OFD_SETLK
	rangeOFDGet = unix.F_OFD_GETLK
)
