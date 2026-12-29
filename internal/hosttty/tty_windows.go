//declscope:namespace tty

package hosttty

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// ttyRaw makes keys arrive at once and without echo, as the bytes that a
// terminal elsewhere sends for them. Ctrl-C is a byte too. The console also
// has to understand ANSI sequences in the output.
func ttyRaw(in, out *os.File) (restore func() error, err error) {
	restoreIn, err := ttyConsoleMode(in,
		windows.ENABLE_VIRTUAL_TERMINAL_INPUT,
		windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT|windows.ENABLE_PROCESSED_INPUT)
	if err != nil {
		return nil, err
	}
	if out == nil {
		return restoreIn, nil
	}
	restoreOut, err := ttyConsoleMode(out, windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING, 0)
	switch {
	case errors.Is(err, errNoTTY):
		return restoreIn, nil // The output goes to a file or a pipe.
	case err != nil:
		return nil, errors.Join(err, restoreIn())
	}
	return func() error { return errors.Join(restoreOut(), restoreIn()) }, nil
}

func ttyConsoleMode(f *os.File, on, off uint32) (restore func() error, err error) {
	var before uint32
	err = ttyControl(f, func(fd uintptr) error {
		if windows.GetConsoleMode(windows.Handle(fd), &before) != nil {
			return errNoTTY
		}
		return windows.SetConsoleMode(windows.Handle(fd), before&^off|on)
	})
	if err != nil {
		return nil, err
	}
	return func() error {
		return ttyControl(f, func(fd uintptr) error {
			return windows.SetConsoleMode(windows.Handle(fd), before)
		})
	}, nil
}

// ttySize returns the size of the window, not of the buffer behind it. Only
// the output side of a console has one.
func ttySize(f *os.File) (cols, rows int, err error) {
	err = ttyControl(f, func(fd uintptr) error {
		var info windows.ConsoleScreenBufferInfo
		if windows.GetConsoleScreenBufferInfo(windows.Handle(fd), &info) != nil {
			return errNoTTY
		}
		cols = int(info.Window.Right) - int(info.Window.Left) + 1
		rows = int(info.Window.Bottom) - int(info.Window.Top) + 1
		return nil
	})
	return cols, rows, err
}
