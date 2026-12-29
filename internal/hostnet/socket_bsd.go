//go:build (darwin || freebsd) && !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// What the native sockets need from macOS and FreeBSD.
const (
	socketAbstract    = false
	socketTruncLength = false
	// socketPollRdhup asks for nothing: poll(2) reports POLLHUP by itself.
	socketPollRdhup = 0
	// socketAtomic is what a write takes at once after POLLOUT: PIPE_BUF.
	socketAtomic   = 512
	socketFionread = 0x4004667f // FIONREAD, which x/sys lacks
	// socketRightsStay says that a receive with no room for descriptors
	// leaves them open all the same. With MSG_PEEK, their numbers mean
	// nothing.
	socketRightsStay = true
)

// The calls below set close-on-exec afterwards, so no child may start
// between the two.

func socketHostSocket(family, typ, protocol int) (int, error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	fd, err := unix.Socket(family, typ, protocol)
	if err != nil {
		return -1, err
	}
	return fd, socketHostPrepare(fd)
}

func socketHostPair(typ, protocol int, fds *[2]int) (err error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if *fds, err = unix.Socketpair(unix.AF_UNIX, typ, protocol); err != nil {
		return err
	}
	return socketHostPrepare(fds[:]...)
}

func socketHostPipe(p *[2]int) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := unix.Pipe(p[:]); err != nil {
		return err
	}
	return socketHostPrepare(p[:]...)
}

func socketHostAccept(fd int) (int, error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	n, _, err := unix.Accept(fd)
	if err != nil {
		return -1, err
	}
	return n, socketHostPrepare(n)
}

// socketHostReceive is recvmsg(2). An address of a family that x/sys does
// not know is dropped.
func socketHostReceive(fd int, buf, oob []byte, flags int) (n, oobn, got int, from unix.Sockaddr, err error) {
	if len(oob) > 0 {
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
	}
	n, oobn, got, from, err = unix.Recvmsg(fd, buf, oob, flags)
	if errors.Is(err, unix.EAFNOSUPPORT) && n >= 0 {
		err = nil
	}
	if err != nil {
		return 0, 0, 0, nil, err
	}
	if flags&unix.MSG_PEEK == 0 {
		for _, fd := range socketRightsIn(oob[:oobn]) {
			unix.CloseOnExec(fd)
		}
	}
	return n, oobn, got, from, nil
}

// socketHostPrepare makes fds non-blocking and closed on exec, where the
// call that made them cannot. The caller holds syscall.ForkLock.
func socketHostPrepare(fds ...int) error {
	for _, fd := range fds {
		unix.CloseOnExec(fd)
	}
	for _, fd := range fds {
		if err := unix.SetNonblock(fd, true); err != nil {
			for _, fd := range fds {
				_ = unix.Close(fd) // the first error wins
			}
			return err
		}
	}
	return nil
}

// socketRightsIn returns the descriptors in the host's control messages.
func socketRightsIn(oob []byte) []int {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return nil
	}
	var fds []int
	for i := range msgs {
		if msgs[i].Header.Level != unix.SOL_SOCKET || msgs[i].Header.Type != unix.SCM_RIGHTS {
			continue
		}
		if got, err := unix.ParseUnixRights(&msgs[i]); err == nil {
			fds = append(fds, got...)
		}
	}
	return fds
}
