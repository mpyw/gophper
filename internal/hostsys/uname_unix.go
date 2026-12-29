//go:build unix

//declscope:namespace uname

package hostsys

import "golang.org/x/sys/unix"

func hostUname() (fields [4]string, ok bool) {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return fields, false
	}
	return [4]string{
		unix.ByteSliceToString(u.Sysname[:]), unix.ByteSliceToString(u.Release[:]),
		unix.ByteSliceToString(u.Version[:]), unix.ByteSliceToString(u.Machine[:]),
	}, true
}
