//declscope:namespace tty

package hosttty

import "golang.org/x/sys/unix"

// ttySetMode waits for the output to be written, and keeps the input.
const (
	ttyGetMode = unix.TCGETS
	ttySetMode = unix.TCSETSW
	ttyNoKey   = 0
)
