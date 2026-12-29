//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

//declscope:namespace tty

package hosttty

import (
	"errors"
	"os"
	"os/signal"

	"golang.org/x/sys/unix"
)

// ttyRaw makes bytes arrive at once, as they are, and without echo.
//
// Ctrl-C and Ctrl-\ are bytes as well, since the guest cannot act on a signal
// while it waits for input. Ctrl-Z still stops the process, and the terminal
// is as before in the meantime. Output stays as it is, so that what else PHP
// prints looks right.
func ttyRaw(in, _ *os.File) (restore func() error, err error) {
	var before unix.Termios
	err = ttyControl(in, func(fd uintptr) error {
		t, err := unix.IoctlGetTermios(int(fd), ttyGetMode)
		if err != nil {
			return ttyUnixError(err)
		}
		before = *t
		return nil
	})
	if err != nil {
		return nil, err
	}
	back := func() error {
		return ttyControl(in, func(fd uintptr) error {
			return unix.IoctlSetTermios(int(fd), ttySetMode, &before)
		})
	}
	raw := func() error { return ttySetRaw(in, before) }
	end := ttyWatchStop(back, raw) // First, so that no stop finds it raw.
	if err := raw(); err != nil {
		end()
		return nil, err
	}
	return func() error {
		end()
		return back()
	}, nil
}

// ttyWatchStop calls back before SIGTSTP stops the process, and raw when it
// goes on. A shell wants the terminal in the meantime. end ends that.
func ttyWatchStop(back, raw func() error) (end func()) {
	if signal.Ignored(unix.SIGTSTP) {
		return func() {} // There is no job control.
	}
	stop, cont := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(stop, unix.SIGTSTP)
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-done:
				return
			case <-stop:
			}
			// Without a terminal to restore, it stops all the same.
			_ = back()
			signal.Notify(cont, unix.SIGCONT)
			// To itself, that cannot fail. It may return before the stop.
			_ = unix.Kill(os.Getpid(), unix.SIGSTOP)
			<-cont
			signal.Stop(cont)
			_ = raw() // The next read tells, if the terminal is gone.
		}
	}()
	return func() {
		signal.Stop(stop)
		close(done)
		<-ended
	}
}

// ttySetRaw turns raw mode on, where t is the mode from before.
func ttySetRaw(in *os.File, t unix.Termios) error {
	t.Iflag &^= unix.ICRNL | unix.INLCR | unix.IGNCR | unix.IXON
	t.Lflag &^= unix.ICANON | unix.ECHO | unix.IEXTEN
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	t.Cc[unix.VINTR], t.Cc[unix.VQUIT] = ttyNoKey, ttyNoKey
	return ttyControl(in, func(fd uintptr) error {
		return unix.IoctlSetTermios(int(fd), ttySetMode, &t)
	})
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
