//go:build !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// socketPTYUnlock lets the slave of a master be opened, and returns its path.
func socketPTYUnlock(master int) (string, error) {
	for _, request := range []uint{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK} {
		if err := unix.IoctlSetInt(master, request, 0); err != nil {
			return "", err
		}
	}
	// TIOCPTYGNAME would need unsafe. The name has the minor number, which
	// the two ends share.
	var st unix.Stat_t
	if err := unix.Fstat(master, &st); err != nil {
		return "", err
	}
	return fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev))), nil
}
