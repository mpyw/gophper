//go:build !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// socketPTYUnlock lets the slave of a master be opened, and returns its path.
func socketPTYUnlock(master int) (string, error) {
	if err := unix.IoctlSetPointerInt(master, unix.TIOCSPTLCK, 0); err != nil {
		return "", err
	}
	n, err := unix.IoctlGetInt(master, unix.TIOCGPTN)
	return "/dev/pts/" + strconv.Itoa(n), err
}
