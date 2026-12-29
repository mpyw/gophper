//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd || windows)

//declscope:namespace tty

package hosttty

import "os"

func ttyRaw(_, _ *os.File) (restore func() error, err error) { return nil, errNoTTY }

func ttySize(*os.File) (cols, rows int, err error) { return 0, 0, errNoTTY }
