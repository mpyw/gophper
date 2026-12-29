//go:build (linux || darwin) && !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"context"

	"golang.org/x/sys/unix"
)

// ptyOpen makes the guest fds masterFD and slaveFD the two ends of a new
// pseudo-terminal, for proc_open(). A child gets the slave as its terminal.
func (x socketExports) ptyOpen(ctx context.Context, masterFD, slaveFD int32) int32 {
	master, slave, err := socketHostPTY()
	if err != nil {
		return errnoFrom(err)
	}
	t := x.from(ctx)
	t.add(masterFD, &socketEntry{file: newSocketFile(master), pipe: socketPipeBoth})
	t.add(slaveFD, &socketEntry{file: newSocketFile(slave), pipe: socketPipeBoth})
	return 0
}

func socketHostPTY() (master, slave int, err error) {
	if master, err = unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0); err != nil {
		return -1, -1, err
	}
	name, err := socketPTYUnlock(master)
	if err == nil {
		slave, err = unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	}
	if err != nil {
		_ = unix.Close(master) // The first error wins.
		return -1, -1, err
	}
	for _, fd := range []int{master, slave} {
		if err = unix.SetNonblock(fd, true); err != nil {
			_, _ = unix.Close(master), unix.Close(slave) // The first error wins.
			return -1, -1, err
		}
	}
	return master, slave, nil
}
