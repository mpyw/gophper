//go:build unix

//declscope:namespace process

package hostproc

import (
	"os"
	"syscall"
)

// processDup returns a file of its own for the descriptor fd. The two share
// the position.
func processDup(fd uintptr) (*os.File, error) {
	// No child may start before the copy closes on exec.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	n, err := syscall.Dup(int(fd))
	if err != nil {
		return nil, err
	}
	syscall.CloseOnExec(n)
	return os.NewFile(uintptr(n), "file"), nil
}
