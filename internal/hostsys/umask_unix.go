//go:build unix

//declscope:namespace system

package hostsys

import (
	"os"
	"syscall"
)

// SystemUmask is the process's umask. The only way to read it is to set it,
// so that happens once, before anything can create a file.
var SystemUmask = func() os.FileMode {
	mask := syscall.Umask(0o077)
	syscall.Umask(mask)
	return os.FileMode(mask)
}()
