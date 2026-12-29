//go:build !windows && (hostnet_portable || !(linux || darwin || freebsd))

//declscope:namespace socket

package hostnet

import (
	"encoding/binary"
	"syscall"
)

// socketHostOptionSizes is empty: only the options in package syscall reach
// this host.
var socketHostOptionSizes map[socketOptionKey]int

// socketSetHostOption sets an option on the host socket fd.
func socketSetHostOption(fd uintptr, k socketOptionKey, v []byte) error {
	n, _ := socketInt(v)
	switch k {
	case socketOptionKey{socketLevelSocket, socketOptSndbuf}:
		return syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF, int(n))
	case socketOptionKey{socketLevelSocket, socketOptRcvbuf}:
		return syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, int(n))
	case socketOptionKey{socketLevelSocket, socketOptKeepalive}:
		return syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_KEEPALIVE, int(n))
	case socketOptionKey{socketLevelTCP, socketOptNodelay}:
		return syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_NODELAY, int(n))
	case socketOptionKey{socketLevelSocket, socketOptLinger}:
		return syscall.SetsockoptLinger(int(fd), syscall.SOL_SOCKET, syscall.SO_LINGER, &syscall.Linger{
			Onoff: n, Linger: int32(binary.LittleEndian.Uint32(v[4:])),
		})
	}
	return nil
}
