//go:build darwin || dragonfly || freebsd || netbsd || openbsd

//declscope:namespace tty

package hosttty

import "golang.org/x/sys/unix"

// ttySetMode waits for the output to be written, and keeps the input.
const (
	ttyGetMode = unix.TIOCGETA
	ttySetMode = unix.TIOCSETAW
	ttyNoKey   = 0xff
)
