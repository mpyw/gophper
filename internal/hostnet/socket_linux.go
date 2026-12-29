//go:build !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"errors"

	"golang.org/x/sys/unix"
)

// What the native sockets need from Linux.
const (
	// socketAbstract says that a Unix name may be abstract.
	socketAbstract = true
	// socketTruncLength says that MSG_TRUNC returns a datagram's length.
	socketTruncLength = true
	// socketPollRdhup is the poll bit for a peer that sends no more.
	socketPollRdhup = unix.POLLRDHUP
	// socketAtomic is what a write takes at once after POLLOUT: PIPE_BUF.
	socketAtomic   = 4096
	socketFionread = unix.TIOCINQ
	// socketRightsStay says that a receive with no room for descriptors
	// leaves them open all the same.
	socketRightsStay = false
)

// socketUrgent is nil: poll(2) tells of out-of-band data.
var socketUrgent func(fd int) bool

func socketHostSocket(family, typ, protocol int) (int, error) {
	return unix.Socket(family, typ|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, protocol)
}

func socketHostPair(typ, protocol int, fds *[2]int) (err error) {
	*fds, err = unix.Socketpair(unix.AF_UNIX, typ|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, protocol)
	return err
}

func socketHostPipe(p *[2]int) error {
	return unix.Pipe2(p[:], unix.O_NONBLOCK|unix.O_CLOEXEC)
}

func socketHostAccept(fd int) (int, error) {
	n, _, err := unix.Accept4(fd, unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC)
	return n, err
}

// socketHostReceive is recvmsg(2). An address of a family that x/sys does
// not know is dropped.
func socketHostReceive(fd int, buf, oob []byte, flags int) (n, oobn, got int, from unix.Sockaddr, err error) {
	n, oobn, got, from, err = unix.Recvmsg(fd, buf, oob, flags|unix.MSG_CMSG_CLOEXEC)
	if errors.Is(err, unix.EAFNOSUPPORT) && n >= 0 {
		err = nil
	}
	return n, oobn, got &^ unix.MSG_CMSG_CLOEXEC, from, err
}
