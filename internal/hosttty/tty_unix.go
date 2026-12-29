//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

//declscope:namespace tty

package hosttty

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// ttyRaw makes bytes arrive at once, as they are, and without echo.
//
// Ctrl-C and Ctrl-\ are bytes as well, since the guest cannot act on a signal
// while it waits for input. Ctrl-Z still stops the process. Output stays as it
// is, so that what else PHP prints looks right.
func ttyRaw(in, _ *os.File) (restore func() error, err error) {
	var before unix.Termios
	err = ttyControl(in, func(fd uintptr) error {
		t, err := unix.IoctlGetTermios(int(fd), ttyGetMode)
		if err != nil {
			return ttyUnixError(err)
		}
		before = *t
		t.Iflag &^= unix.ICRNL | unix.INLCR | unix.IGNCR | unix.IXON
		t.Lflag &^= unix.ICANON | unix.ECHO | unix.IEXTEN
		t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
		t.Cc[unix.VINTR], t.Cc[unix.VQUIT] = ttyNoKey, ttyNoKey
		return unix.IoctlSetTermios(int(fd), ttySetMode, t)
	})
	if err != nil {
		return nil, err
	}
	return func() error {
		return ttyControl(in, func(fd uintptr) error {
			return unix.IoctlSetTermios(int(fd), ttySetMode, &before)
		})
	}, nil
}

func ttySize(f *os.File) (cols, rows int, err error) {
	err = ttyControl(f, func(fd uintptr) error {
		size, err := unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ)
		if err != nil {
			return ttyUnixError(err)
		}
		cols, rows = int(size.Col), int(size.Row)
		return nil
	})
	return cols, rows, err
}

// ttyUnixError tells a file that is no terminal. Systems differ in the errno
// for one: a pipe or a device may have ioctls of its own.
func ttyUnixError(err error) error {
	for _, no := range []error{unix.ENOTTY, unix.EINVAL, unix.ENODEV, unix.EOPNOTSUPP} {
		if errors.Is(err, no) {
			return errNoTTY
		}
	}
	return err
}
