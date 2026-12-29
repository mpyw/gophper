//go:build (linux || darwin || freebsd) && !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"context"
	"encoding/binary"
	"math"
	"net/netip"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mpyw/gophper/internal/wasi"
)

// Socket options. The guest passes Linux's level, name and value, and the
// tables here say what they are on the host. An option in no table fails
// with ENOPROTOOPT: some take pointers, which must not come from a guest.

// socketOptionKind says what an option's value is.
type socketOptionKind uint8

const (
	socketOptionInt socketOptionKind = iota
	// socketOptionByte is an int that this host takes as one byte.
	socketOptionByte
	socketOptionLinger
	socketOptionTime
	socketOptionString
	// socketOptionAddr is an IPv4 address, or an ip_mreqn to set.
	socketOptionAddr
	// socketOptionMreq is an ip_mreqn, or its first 8 bytes.
	socketOptionMreq
	// socketOptionMreq6 is an ipv6_mreq, or an in6_pktinfo, which is alike.
	socketOptionMreq6
	// socketOptionGroup is an interface index and a group's address, and
	// for some a source's address.
	socketOptionGroup
	// socketOptionHost is one that socketHostOption handles.
	socketOptionHost
)

// socketOptionKey is an option in the ABI.
type socketOptionKey struct{ level, opt int32 }

// socketOption is an option on the host.
type socketOption struct {
	level, opt int
	kind       socketOptionKind
}

// socketOptions holds what every native host has. socketHostOptions adds
// the host's own.
var socketOptions = map[socketOptionKey]socketOption{
	{socketLevelSocket, socketOptDebug}:     {unix.SOL_SOCKET, unix.SO_DEBUG, socketOptionInt},
	{socketLevelSocket, socketOptReuseaddr}: {unix.SOL_SOCKET, unix.SO_REUSEADDR, socketOptionInt},
	{socketLevelSocket, socketOptDontroute}: {unix.SOL_SOCKET, unix.SO_DONTROUTE, socketOptionInt},
	{socketLevelSocket, socketOptBroadcast}: {unix.SOL_SOCKET, unix.SO_BROADCAST, socketOptionInt},
	{socketLevelSocket, socketOptSndbuf}:    {unix.SOL_SOCKET, unix.SO_SNDBUF, socketOptionInt},
	{socketLevelSocket, socketOptRcvbuf}:    {unix.SOL_SOCKET, unix.SO_RCVBUF, socketOptionInt},
	{socketLevelSocket, socketOptKeepalive}: {unix.SOL_SOCKET, unix.SO_KEEPALIVE, socketOptionInt},
	{socketLevelSocket, socketOptOobinline}: {unix.SOL_SOCKET, unix.SO_OOBINLINE, socketOptionInt},
	{socketLevelSocket, socketOptLinger}:    {unix.SOL_SOCKET, socketLingerSeconds, socketOptionLinger},
	{socketLevelSocket, socketOptReuseport}: {unix.SOL_SOCKET, unix.SO_REUSEPORT, socketOptionInt},
	{socketLevelSocket, socketOptRcvlowat}:  {unix.SOL_SOCKET, unix.SO_RCVLOWAT, socketOptionInt},
	{socketLevelSocket, socketOptSndlowat}:  {unix.SOL_SOCKET, unix.SO_SNDLOWAT, socketOptionInt},
	{socketLevelSocket, socketOptRcvtimeo}:  {unix.SOL_SOCKET, unix.SO_RCVTIMEO, socketOptionTime},
	{socketLevelSocket, socketOptSndtimeo}:  {unix.SOL_SOCKET, unix.SO_SNDTIMEO, socketOptionTime},
	{socketLevelSocket, 29}:                 {unix.SOL_SOCKET, unix.SO_TIMESTAMP, socketOptionInt},

	{socketLevelIP, 1}:  {unix.IPPROTO_IP, unix.IP_TOS, socketOptionInt},
	{socketLevelIP, 2}:  {unix.IPPROTO_IP, unix.IP_TTL, socketOptionInt},
	{socketLevelIP, 3}:  {unix.IPPROTO_IP, unix.IP_HDRINCL, socketOptionInt},
	{socketLevelIP, 12}: {unix.IPPROTO_IP, unix.IP_RECVTTL, socketOptionInt},
	{socketLevelIP, 13}: {unix.IPPROTO_IP, unix.IP_RECVTOS, socketOptionInt},
	{socketLevelIP, 32}: {unix.IPPROTO_IP, unix.IP_MULTICAST_IF, socketOptionAddr},
	{socketLevelIP, 33}: {unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, socketOptionByte},
	{socketLevelIP, 34}: {unix.IPPROTO_IP, unix.IP_MULTICAST_LOOP, socketOptionByte},
	{socketLevelIP, 35}: {unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, socketOptionMreq},
	{socketLevelIP, 36}: {unix.IPPROTO_IP, unix.IP_DROP_MEMBERSHIP, socketOptionMreq},
	{socketLevelIP, 42}: {unix.IPPROTO_IP, unix.MCAST_JOIN_GROUP, socketOptionGroup},
	{socketLevelIP, 43}: {unix.IPPROTO_IP, unix.MCAST_BLOCK_SOURCE, socketOptionGroup},
	{socketLevelIP, 44}: {unix.IPPROTO_IP, unix.MCAST_UNBLOCK_SOURCE, socketOptionGroup},
	{socketLevelIP, 45}: {unix.IPPROTO_IP, unix.MCAST_LEAVE_GROUP, socketOptionGroup},
	{socketLevelIP, 46}: {unix.IPPROTO_IP, unix.MCAST_JOIN_SOURCE_GROUP, socketOptionGroup},
	{socketLevelIP, 47}: {unix.IPPROTO_IP, unix.MCAST_LEAVE_SOURCE_GROUP, socketOptionGroup},

	{socketLevelIPv6, 7}:  {unix.IPPROTO_IPV6, unix.IPV6_CHECKSUM, socketOptionInt},
	{socketLevelIPv6, 16}: {unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, socketOptionInt},
	{socketLevelIPv6, 17}: {unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_IF, socketOptionInt},
	{socketLevelIPv6, 18}: {unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_HOPS, socketOptionInt},
	{socketLevelIPv6, 19}: {unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_LOOP, socketOptionInt},
	{socketLevelIPv6, 20}: {unix.IPPROTO_IPV6, unix.IPV6_JOIN_GROUP, socketOptionMreq6},
	{socketLevelIPv6, 21}: {unix.IPPROTO_IPV6, unix.IPV6_LEAVE_GROUP, socketOptionMreq6},
	{socketLevelIPv6, 26}: {unix.IPPROTO_IPV6, unix.IPV6_V6ONLY, socketOptionInt},
	{socketLevelIPv6, 42}: {unix.IPPROTO_IPV6, unix.MCAST_JOIN_GROUP, socketOptionGroup},
	{socketLevelIPv6, 43}: {unix.IPPROTO_IPV6, unix.MCAST_BLOCK_SOURCE, socketOptionGroup},
	{socketLevelIPv6, 44}: {unix.IPPROTO_IPV6, unix.MCAST_UNBLOCK_SOURCE, socketOptionGroup},
	{socketLevelIPv6, 45}: {unix.IPPROTO_IPV6, unix.MCAST_LEAVE_GROUP, socketOptionGroup},
	{socketLevelIPv6, 46}: {unix.IPPROTO_IPV6, unix.MCAST_JOIN_SOURCE_GROUP, socketOptionGroup},
	{socketLevelIPv6, 47}: {unix.IPPROTO_IPV6, unix.MCAST_LEAVE_SOURCE_GROUP, socketOptionGroup},
	{socketLevelIPv6, 49}: {unix.IPPROTO_IPV6, unix.IPV6_RECVPKTINFO, socketOptionInt},
	{socketLevelIPv6, 50}: {unix.IPPROTO_IPV6, unix.IPV6_PKTINFO, socketOptionMreq6},
	{socketLevelIPv6, 51}: {unix.IPPROTO_IPV6, unix.IPV6_RECVHOPLIMIT, socketOptionInt},
	{socketLevelIPv6, 62}: {unix.IPPROTO_IPV6, unix.IPV6_DONTFRAG, socketOptionInt},
	{socketLevelIPv6, 66}: {unix.IPPROTO_IPV6, unix.IPV6_RECVTCLASS, socketOptionInt},
	{socketLevelIPv6, 67}: {unix.IPPROTO_IPV6, unix.IPV6_TCLASS, socketOptionInt},

	{socketLevelTCP, socketOptNodelay}: {unix.IPPROTO_TCP, unix.TCP_NODELAY, socketOptionInt},
	{socketLevelTCP, 2}:                {unix.IPPROTO_TCP, unix.TCP_MAXSEG, socketOptionInt},
	{socketLevelTCP, 4}:                {unix.IPPROTO_TCP, socketKeepidle, socketOptionInt},
	{socketLevelTCP, 5}:                {unix.IPPROTO_TCP, unix.TCP_KEEPINTVL, socketOptionInt},
	{socketLevelTCP, 6}:                {unix.IPPROTO_TCP, unix.TCP_KEEPCNT, socketOptionInt},
}

func socketFindOption(level, opt int32) (socketOption, bool) {
	key := socketOptionKey{level, opt}
	if o, ok := socketOptions[key]; ok {
		return o, true
	}
	o, ok := socketHostOptions[key]
	return o, ok
}

func (x socketExports) setopt(ctx context.Context, m wasi.Module, fd, level, opt int32, valuePtr uint32, valueLen int32) int32 {
	t := x.from(ctx)
	if valueLen < 0 || valueLen > socketOptMax {
		return wasi.EINVAL
	}
	v, ok := m.Memory().Read(valuePtr, uint32(valueLen))
	if !ok {
		return errnoEFAULT
	}
	e := t.hold(fd)
	if e == nil {
		return wasi.EBADF
	}
	defer e.file.release()
	o, ok := socketFindOption(level, opt)
	if !ok {
		return errnoENOPROTOOPT
	}
	switch o.kind {
	case socketOptionMreq, socketOptionGroup:
		// Joining a group sends packets.
		if !t.network {
			return wasi.EACCES
		}
	case socketOptionMreq6:
		if !t.network && o.opt != unix.IPV6_PKTINFO {
			return wasi.EACCES
		}
	}
	return o.set(e.file.fd, v)
}

// set sets the option from the guest's value.
func (o socketOption) set(fd int, v []byte) int32 {
	short := func(n int) bool { return len(v) < n }
	switch o.kind {
	case socketOptionInt:
		n, ok := socketInt(v)
		if !ok {
			return wasi.EINVAL
		}
		return errnoFrom(unix.SetsockoptInt(fd, o.level, o.opt, int(n)))
	case socketOptionByte:
		n, ok := socketInt(v)
		if !ok || n < 0 || n > math.MaxUint8 {
			return wasi.EINVAL
		}
		return errnoFrom(unix.SetsockoptByte(fd, o.level, o.opt, byte(n)))
	case socketOptionLinger:
		if short(8) {
			return wasi.EINVAL
		}
		return errnoFrom(unix.SetsockoptLinger(fd, o.level, o.opt, &unix.Linger{
			Onoff:  int32(binary.LittleEndian.Uint32(v)),
			Linger: int32(binary.LittleEndian.Uint32(v[4:])),
		}))
	case socketOptionTime:
		if short(16) {
			return wasi.EINVAL
		}
		sec, usec := int64(binary.LittleEndian.Uint64(v)), int64(binary.LittleEndian.Uint64(v[8:]))
		if usec < 0 || usec >= 1e6 {
			return errnoEDOM
		}
		// Far longer than any run, and within what each host takes.
		sec = min(sec, 1e8)
		tv := unix.NsecToTimeval(max(sec, 0)*int64(time.Second) + usec*int64(time.Microsecond))
		return errnoFrom(unix.SetsockoptTimeval(fd, o.level, o.opt, &tv))
	case socketOptionString:
		return errnoFrom(unix.SetsockoptString(fd, o.level, o.opt, string(v)))
	case socketOptionAddr, socketOptionMreq:
		var mreq unix.IPMreqn
		switch {
		case len(v) >= 12:
			copy(mreq.Multiaddr[:], v)
			copy(mreq.Address[:], v[4:])
			mreq.Ifindex = int32(binary.LittleEndian.Uint32(v[8:]))
		case len(v) >= 8:
			return errnoFrom(unix.SetsockoptIPMreq(fd, o.level, o.opt, &unix.IPMreq{Multiaddr: [4]byte(v), Interface: [4]byte(v[4:])}))
		case o.kind == socketOptionAddr && len(v) >= 4:
			return errnoFrom(unix.SetsockoptInet4Addr(fd, o.level, o.opt, [4]byte(v)))
		default:
			return wasi.EINVAL
		}
		return errnoFrom(unix.SetsockoptIPMreqn(fd, o.level, o.opt, &mreq))
	case socketOptionMreq6:
		if short(20) {
			return wasi.EINVAL
		}
		mreq := unix.IPv6Mreq{Multiaddr: [16]byte(v), Interface: binary.LittleEndian.Uint32(v[16:])}
		return errnoFrom(unix.SetsockoptIPv6Mreq(fd, o.level, o.opt, &mreq))
	case socketOptionGroup:
		b, ok := socketGroupValue(v, o.level == unix.IPPROTO_IPV6)
		if !ok {
			return wasi.EINVAL
		}
		return errnoFrom(unix.SetsockoptString(fd, o.level, o.opt, string(b)))
	}
	return socketSetHostOption(fd, o, v)
}

// socketGroupValue makes the host's struct group_req, or group_source_req
// for a value with a source, from the ABI's.
func socketGroupValue(v []byte, v6 bool) ([]byte, bool) {
	size := 4
	if v6 {
		size = 16
	}
	if len(v) != 4+size && len(v) != 4+2*size {
		return nil, false
	}
	b := binary.NativeEndian.AppendUint32(nil, binary.LittleEndian.Uint32(v))
	b = append(b, make([]byte, socketGroupOffset-len(b))...)
	for v = v[4:]; len(v) > 0; v = v[size:] {
		b = append(b, socketStorage(v[:size])...)
	}
	return b, true
}

// socketStorage is a struct sockaddr_storage with an address and no port.
func socketStorage(ip []byte) []byte {
	const v4Size, v6Size = 16, 28
	b := make([]byte, 128)
	size, family, at := v4Size, unix.AF_INET, 4
	if len(ip) == 16 {
		size, family, at = v6Size, unix.AF_INET6, 8
	}
	if socketAddrHasLen {
		b[0], b[1] = byte(size), byte(family)
	} else {
		binary.NativeEndian.PutUint16(b, uint16(family))
	}
	copy(b[at:], ip)
	return b
}

func (x socketExports) getopt(ctx context.Context, m wasi.Module, fd, level, opt int32, valuePtr uint32, valueCap int32, lenPtr uint32) int32 {
	t := x.from(ctx)
	e := t.hold(fd)
	if e == nil {
		return wasi.EBADF
	}
	defer e.file.release()
	if valueCap < 0 {
		return wasi.EINVAL
	}
	v, errno := e.option(level, opt)
	if errno != 0 {
		return errno
	}
	return socketWriteValue(m, v, valuePtr, uint32(valueCap), lenPtr)
}

// option returns an option's value for the guest.
func (e *socketEntry) option(level, opt int32) ([]byte, int32) {
	fd := e.file.fd
	if level == socketLevelSocket && e.pipe == socketPipeNone {
		switch opt {
		case socketOptType:
			return socketIntValue(e.typ), 0
		case socketOptDomain:
			return socketIntValue(e.family), 0
		case socketOptProtocol:
			return socketIntValue(e.protocolNumber()), 0
		case socketOptError:
			n, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
			if err != nil {
				return nil, errnoFrom(err)
			}
			if n == 0 {
				return socketIntValue(0), 0
			}
			return socketIntValue(errnoFrom(unix.Errno(n))), 0
		case socketOptAccept:
			if e.file.listening.Load() {
				return socketIntValue(1), 0
			}
			return socketIntValue(0), 0
		}
	}
	o, ok := socketFindOption(level, opt)
	if !ok {
		if _, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE); err != nil {
			return nil, errnoFrom(err)
		}
		return nil, errnoENOPROTOOPT
	}
	return o.get(fd)
}

// protocolNumber is SO_PROTOCOL: the protocol a socket has by default when
// socket(2) got 0.
func (e *socketEntry) protocolNumber() int32 {
	switch {
	case e.protocol != 0 || e.family == socketFamilyUnix:
		return e.protocol
	case e.typ == socketTypeStream:
		return socketLevelTCP
	case e.typ == socketTypeDgram:
		return socketLevelUDP
	}
	return 0
}

// get reads the option as the guest's value.
func (o socketOption) get(fd int) ([]byte, int32) {
	switch o.kind {
	case socketOptionInt:
		n, err := unix.GetsockoptInt(fd, o.level, o.opt)
		if o.boolean() && n != 0 {
			n = 1 // macOS returns the bit it keeps
		}
		return socketIntValue(int32(n)), errnoFrom(err)
	case socketOptionByte:
		n, err := unix.GetsockoptByte(fd, o.level, o.opt)
		return socketIntValue(int32(n)), errnoFrom(err)
	case socketOptionLinger:
		l, err := unix.GetsockoptLinger(fd, o.level, o.opt)
		if err != nil {
			return nil, errnoFrom(err)
		}
		on := int32(0)
		if l.Onoff != 0 {
			on = 1
		}
		return append(socketIntValue(on), socketIntValue(l.Linger)...), 0
	case socketOptionTime:
		tv, err := unix.GetsockoptTimeval(fd, o.level, o.opt)
		if err != nil {
			return nil, errnoFrom(err)
		}
		b := binary.LittleEndian.AppendUint64(nil, uint64(tv.Sec))
		return binary.LittleEndian.AppendUint64(b, uint64(tv.Usec)), 0
	case socketOptionString:
		s, err := unix.GetsockoptString(fd, o.level, o.opt)
		return append([]byte(s), 0), errnoFrom(err)
	case socketOptionAddr:
		a, err := unix.GetsockoptInet4Addr(fd, o.level, o.opt)
		return netip.AddrFrom4(a).AsSlice(), errnoFrom(err)
	case socketOptionMreq6:
		r, err := unix.GetsockoptIPv6Mreq(fd, o.level, o.opt)
		if err != nil {
			return nil, errnoFrom(err)
		}
		return binary.LittleEndian.AppendUint32(r.Multiaddr[:], r.Interface), 0
	case socketOptionMreq, socketOptionGroup:
		return nil, errnoENOPROTOOPT // only for setting
	}
	return socketGetHostOption(fd, o)
}

// boolean reports whether the option is on or off.
func (o socketOption) boolean() bool {
	switch o.level {
	case unix.SOL_SOCKET:
		switch o.opt {
		case unix.SO_DEBUG, unix.SO_REUSEADDR, unix.SO_DONTROUTE, unix.SO_BROADCAST, unix.SO_KEEPALIVE,
			unix.SO_OOBINLINE, unix.SO_REUSEPORT, unix.SO_TIMESTAMP:
			return true
		}
	case unix.IPPROTO_TCP:
		return o.opt == unix.TCP_NODELAY
	}
	return false
}

// socketFlag pairs a message flag of the ABI with the host's.
type socketFlag struct {
	abi  int32
	host int
}

var socketFlags = append([]socketFlag{
	{socketMsgOOB, unix.MSG_OOB},
	{socketMsgPeek, unix.MSG_PEEK},
	{0x4, unix.MSG_DONTROUTE},
	{socketMsgCtrunc, unix.MSG_CTRUNC},
	{socketMsgTrunc, unix.MSG_TRUNC},
	{0x80, unix.MSG_EOR},
	{0x4000, unix.MSG_NOSIGNAL},
}, socketHostOnlyFlags...)

// socketHostFlags maps the ABI's message flags to the host's. One that the
// host lacks is dropped, as a kernel does with a flag it does not know.
func socketHostFlags(flags int32) (host int) {
	for _, f := range socketFlags {
		if flags&f.abi != 0 {
			host |= f.host
		}
	}
	return host
}

func socketGuestFlags(host int) (flags int32) {
	for _, f := range socketFlags {
		if host&f.host != 0 {
			flags |= f.abi
		}
	}
	return flags
}
