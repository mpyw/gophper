//go:build !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"encoding/binary"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/mpyw/gophper/internal/wasi"
)

const (
	socketLingerSeconds = unix.SO_LINGER
	socketKeepidle      = unix.TCP_KEEPIDLE
	socketAddrHasLen    = false
	// socketGroupOffset is where the first address of a group_req starts:
	// it is aligned as a long is.
	socketGroupOffset = strconv.IntSize / 8
)

var socketHostOptions = map[socketOptionKey]socketOption{
	{socketLevelSocket, 11}: {unix.SOL_SOCKET, unix.SO_NO_CHECK, socketOptionInt},
	{socketLevelSocket, 12}: {unix.SOL_SOCKET, unix.SO_PRIORITY, socketOptionInt},
	{socketLevelSocket, 16}: {unix.SOL_SOCKET, unix.SO_PASSCRED, socketOptionInt},
	{socketLevelSocket, 17}: {unix.SOL_SOCKET, unix.SO_PEERCRED, socketOptionHost},
	{socketLevelSocket, 25}: {unix.SOL_SOCKET, unix.SO_BINDTODEVICE, socketOptionString},
	{socketLevelSocket, 27}: {unix.SOL_SOCKET, unix.SO_DETACH_FILTER, socketOptionInt},
	{socketLevelSocket, 32}: {unix.SOL_SOCKET, unix.SO_SNDBUFFORCE, socketOptionInt},
	{socketLevelSocket, 33}: {unix.SOL_SOCKET, unix.SO_RCVBUFFORCE, socketOptionInt},
	{socketLevelSocket, 36}: {unix.SOL_SOCKET, unix.SO_MARK, socketOptionInt},
	{socketLevelSocket, 40}: {unix.SOL_SOCKET, unix.SO_RXQ_OVFL, socketOptionInt},
	{socketLevelSocket, 42}: {unix.SOL_SOCKET, unix.SO_PEEK_OFF, socketOptionInt},
	{socketLevelSocket, 46}: {unix.SOL_SOCKET, unix.SO_BUSY_POLL, socketOptionInt},
	{socketLevelSocket, 48}: {unix.SOL_SOCKET, unix.SO_BPF_EXTENSIONS, socketOptionInt},
	{socketLevelSocket, 49}: {unix.SOL_SOCKET, unix.SO_INCOMING_CPU, socketOptionInt},
	{socketLevelSocket, 51}: {unix.SOL_SOCKET, unix.SO_ATTACH_REUSEPORT_CBPF, socketOptionHost},
	{socketLevelSocket, 55}: {unix.SOL_SOCKET, unix.SO_MEMINFO, socketOptionHost},
	{socketLevelSocket, 60}: {unix.SOL_SOCKET, unix.SO_ZEROCOPY, socketOptionInt},
	{socketLevelSocket, 62}: {unix.SOL_SOCKET, unix.SO_BINDTOIFINDEX, socketOptionInt},
	{socketLevelSocket, 68}: {unix.SOL_SOCKET, unix.SO_DETACH_REUSEPORT_BPF, socketOptionInt},

	{socketLevelIP, 8}:  {unix.IPPROTO_IP, unix.IP_PKTINFO, socketOptionInt},
	{socketLevelIP, 10}: {unix.IPPROTO_IP, unix.IP_MTU_DISCOVER, socketOptionInt},
	{socketLevelIP, 11}: {unix.IPPROTO_IP, unix.IP_RECVERR, socketOptionInt},
	{socketLevelIP, 14}: {unix.IPPROTO_IP, unix.IP_MTU, socketOptionInt},
	{socketLevelIP, 15}: {unix.IPPROTO_IP, unix.IP_FREEBIND, socketOptionInt},
	{socketLevelIP, 19}: {unix.IPPROTO_IP, unix.IP_TRANSPARENT, socketOptionInt},
	{socketLevelIP, 24}: {unix.IPPROTO_IP, unix.IP_BIND_ADDRESS_NO_PORT, socketOptionInt},
	{socketLevelIP, 49}: {unix.IPPROTO_IP, unix.IP_MULTICAST_ALL, socketOptionInt},

	{socketLevelIPv6, 23}: {unix.IPPROTO_IPV6, unix.IPV6_MTU_DISCOVER, socketOptionInt},
	{socketLevelIPv6, 24}: {unix.IPPROTO_IPV6, unix.IPV6_MTU, socketOptionInt},
	{socketLevelIPv6, 25}: {unix.IPPROTO_IPV6, unix.IPV6_RECVERR, socketOptionInt},
	{socketLevelIPv6, 29}: {unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_ALL, socketOptionInt},
	{socketLevelIPv6, 70}: {unix.IPPROTO_IPV6, unix.IPV6_AUTOFLOWLABEL, socketOptionInt},
	{socketLevelIPv6, 75}: {unix.IPPROTO_IPV6, unix.IPV6_TRANSPARENT, socketOptionInt},
	{socketLevelIPv6, 78}: {unix.IPPROTO_IPV6, unix.IPV6_FREEBIND, socketOptionInt},

	{socketLevelTCP, 3}:  {unix.IPPROTO_TCP, unix.TCP_CORK, socketOptionInt},
	{socketLevelTCP, 7}:  {unix.IPPROTO_TCP, unix.TCP_SYNCNT, socketOptionInt},
	{socketLevelTCP, 8}:  {unix.IPPROTO_TCP, unix.TCP_LINGER2, socketOptionInt},
	{socketLevelTCP, 9}:  {unix.IPPROTO_TCP, unix.TCP_DEFER_ACCEPT, socketOptionInt},
	{socketLevelTCP, 10}: {unix.IPPROTO_TCP, unix.TCP_WINDOW_CLAMP, socketOptionInt},
	{socketLevelTCP, 12}: {unix.IPPROTO_TCP, unix.TCP_QUICKACK, socketOptionInt},
	{socketLevelTCP, 13}: {unix.IPPROTO_TCP, unix.TCP_CONGESTION, socketOptionString},
	{socketLevelTCP, 18}: {unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, socketOptionInt},
	{socketLevelTCP, 19}: {unix.IPPROTO_TCP, unix.TCP_REPAIR, socketOptionInt},
	{socketLevelTCP, 23}: {unix.IPPROTO_TCP, unix.TCP_FASTOPEN, socketOptionInt},
	{socketLevelTCP, 24}: {unix.IPPROTO_TCP, unix.TCP_TIMESTAMP, socketOptionInt},
	{socketLevelTCP, 25}: {unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, socketOptionInt},
	{socketLevelTCP, 30}: {unix.IPPROTO_TCP, unix.TCP_FASTOPEN_CONNECT, socketOptionInt},

	{socketLevelUDP, 1}:   {unix.IPPROTO_UDP, unix.UDP_CORK, socketOptionInt},
	{socketLevelUDP, 103}: {unix.IPPROTO_UDP, unix.UDP_SEGMENT, socketOptionInt},
	{socketLevelUDP, 104}: {unix.IPPROTO_UDP, unix.UDP_GRO, socketOptionInt},

	{unix.IPPROTO_UDPLITE, 10}: {unix.IPPROTO_UDPLITE, 10, socketOptionInt}, // UDPLITE_SEND_CSCOV
	{unix.IPPROTO_UDPLITE, 11}: {unix.IPPROTO_UDPLITE, 11, socketOptionInt}, // UDPLITE_RECV_CSCOV
}

// socketFilterSize is a struct sock_filter.
const socketFilterSize = 8

func socketSetHostOption(fd int, o socketOption, v []byte) int32 {
	if o.opt != unix.SO_ATTACH_REUSEPORT_CBPF {
		return errnoENOPROTOOPT
	}
	// The value is the filters themselves. The host's points to them.
	if len(v) == 0 || len(v)%socketFilterSize != 0 {
		return wasi.EINVAL
	}
	filters := make([]unix.SockFilter, 0, len(v)/socketFilterSize)
	for ; len(v) > 0; v = v[socketFilterSize:] {
		filters = append(filters, unix.SockFilter{
			Code: binary.LittleEndian.Uint16(v), Jt: v[2], Jf: v[3], K: binary.LittleEndian.Uint32(v[4:]),
		})
	}
	return errnoFrom(unix.SetsockoptSockFprog(fd, o.level, o.opt, &unix.SockFprog{Len: uint16(len(filters)), Filter: &filters[0]}))
}

func socketGetHostOption(fd int, o socketOption) ([]byte, int32) {
	switch o.opt {
	case unix.SO_PEERCRED:
		c, err := unix.GetsockoptUcred(fd, o.level, o.opt)
		if err != nil {
			return nil, errnoFrom(err)
		}
		return append(append(socketIntValue(c.Pid), socketIntValue(int32(c.Uid))...), socketIntValue(int32(c.Gid))...), 0
	case unix.SO_MEMINFO:
		// Nine u32. x/sys has no call for them, but TCPInfo is long
		// enough: six bytes, two of padding, and then u32 only.
		info, err := unix.GetsockoptTCPInfo(fd, o.level, o.opt)
		if err != nil {
			return nil, errnoFrom(err)
		}
		b, err := binary.Append(nil, binary.NativeEndian, info)
		if err != nil {
			return nil, errnoFrom(err)
		}
		// The padding hides half of the second one, SK_MEMINFO_RCVBUF.
		rcvbuf, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF)
		if err != nil {
			return nil, errnoFrom(err)
		}
		out := binary.LittleEndian.AppendUint32(nil, binary.NativeEndian.Uint32(b))
		out = append(out, socketIntValue(int32(rcvbuf))...)
		for b = b[6:]; len(out) < 9*4; b = b[4:] {
			out = binary.LittleEndian.AppendUint32(out, binary.NativeEndian.Uint32(b))
		}
		return out, 0
	}
	return nil, errnoENOPROTOOPT
}

func socketHostProtocol(fd int) int32 {
	n, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_PROTOCOL)
	if err != nil {
		return 0
	}
	return int32(n)
}

var socketHostOnlyFlags = []socketFlag{
	{0x800, unix.MSG_CONFIRM},
	{socketMsgErrqueue, unix.MSG_ERRQUEUE},
	{0x8000, unix.MSG_MORE},
	{0x4000000, unix.MSG_ZEROCOPY},
	{0x20000000, unix.MSG_FASTOPEN},
}

var socketControls = []socketControl{
	{socketLevelSocket, 1, unix.SOL_SOCKET, unix.SCM_RIGHTS, socketControlRights},
	{socketLevelSocket, 2, unix.SOL_SOCKET, unix.SCM_CREDENTIALS, socketControlRaw},
	{socketLevelSocket, 29, unix.SOL_SOCKET, unix.SCM_TIMESTAMP, socketControlTime},
	{socketLevelIP, 1, unix.IPPROTO_IP, unix.IP_TOS, socketControlInt},
	{socketLevelIP, 2, unix.IPPROTO_IP, unix.IP_TTL, socketControlInt},
	{socketLevelIP, 8, unix.IPPROTO_IP, unix.IP_PKTINFO, socketControlRaw},
	{socketLevelIP, 11, unix.IPPROTO_IP, unix.IP_RECVERR, socketControlRaw},
	{socketLevelIPv6, 25, unix.IPPROTO_IPV6, unix.IPV6_RECVERR, socketControlRaw},
	{socketLevelIPv6, 50, unix.IPPROTO_IPV6, unix.IPV6_PKTINFO, socketControlRaw},
	{socketLevelIPv6, 52, unix.IPPROTO_IPV6, unix.IPV6_HOPLIMIT, socketControlInt},
	{socketLevelIPv6, 67, unix.IPPROTO_IPV6, unix.IPV6_TCLASS, socketControlInt},
	{socketLevelUDP, 103, unix.IPPROTO_UDP, unix.UDP_SEGMENT, socketControlRaw},
	{socketLevelUDP, 104, unix.IPPROTO_UDP, unix.UDP_GRO, socketControlInt},
}
