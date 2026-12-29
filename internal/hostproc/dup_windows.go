//declscope:namespace process

package hostproc

import (
	"os"
	"syscall"
)

// processDup returns a file of its own for the handle h. The two share the
// position.
func processDup(h uintptr) (*os.File, error) {
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return nil, err
	}
	var n syscall.Handle
	if err := syscall.DuplicateHandle(self, syscall.Handle(h), self, &n, 0, false, syscall.DUPLICATE_SAME_ACCESS); err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(n), "file"), nil
}
