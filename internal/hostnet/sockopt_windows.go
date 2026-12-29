//declscope:namespace socket

package hostnet

import (
	"encoding/binary"
	"math"

	"golang.org/x/sys/windows"
)

// socketOptionKind says how Windows takes an option's value.
type socketOptionKind uint8

const (
	socketOptionInt socketOptionKind = iota
	socketOptionLinger
	// socketOptionBytes is the same on every host.
	socketOptionBytes
	// socketOptionGroup is an interface index and a group's address, and
	// for some a source's address.
	socketOptionGroup
)

// socketOptions maps the ABI's options to Winsock's. windows has only some
// of the names.
var socketOptions = map[socketOptionKey]struct {
	level, opt int32
	kind       socketOptionKind
	size       int
}{
	{socketLevelSocket, socketOptSndbuf}:    {windows.SOL_SOCKET, windows.SO_SNDBUF, socketOptionInt, 4},
	{socketLevelSocket, socketOptRcvbuf}:    {windows.SOL_SOCKET, windows.SO_RCVBUF, socketOptionInt, 4},
	{socketLevelSocket, socketOptKeepalive}: {windows.SOL_SOCKET, windows.SO_KEEPALIVE, socketOptionInt, 1},
	{socketLevelSocket, socketOptLinger}:    {windows.SOL_SOCKET, windows.SO_LINGER, socketOptionLinger, 8},
	{socketLevelSocket, socketOptOobinline}: {windows.SOL_SOCKET, 0x100, socketOptionInt, 1},

	{socketLevelTCP, socketOptNodelay}: {windows.IPPROTO_TCP, windows.TCP_NODELAY, socketOptionInt, 1},
	{socketLevelTCP, 4}:                {windows.IPPROTO_TCP, 3, socketOptionInt, 4},  // TCP_KEEPIDLE
	{socketLevelTCP, 5}:                {windows.IPPROTO_TCP, 17, socketOptionInt, 4}, // TCP_KEEPINTVL
	{socketLevelTCP, 6}:                {windows.IPPROTO_TCP, 16, socketOptionInt, 4}, // TCP_KEEPCNT

	{socketLevelIP, 1}:  {windows.IPPROTO_IP, 3, socketOptionInt, 1}, // IP_TOS
	{socketLevelIP, 2}:  {windows.IPPROTO_IP, 4, socketOptionInt, 1}, // IP_TTL
	{socketLevelIP, 32}: {windows.IPPROTO_IP, windows.IP_MULTICAST_IF, socketOptionBytes, 4},
	{socketLevelIP, 33}: {windows.IPPROTO_IP, windows.IP_MULTICAST_TTL, socketOptionInt, 1},
	{socketLevelIP, 34}: {windows.IPPROTO_IP, windows.IP_MULTICAST_LOOP, socketOptionInt, 1},
	{socketLevelIP, 35}: {windows.IPPROTO_IP, windows.IP_ADD_MEMBERSHIP, socketOptionBytes, 8},
	{socketLevelIP, 36}: {windows.IPPROTO_IP, windows.IP_DROP_MEMBERSHIP, socketOptionBytes, 8},
	{socketLevelIP, 42}: {windows.IPPROTO_IP, 41, socketOptionGroup, 8},  // MCAST_JOIN_GROUP
	{socketLevelIP, 43}: {windows.IPPROTO_IP, 43, socketOptionGroup, 12}, // MCAST_BLOCK_SOURCE
	{socketLevelIP, 44}: {windows.IPPROTO_IP, 44, socketOptionGroup, 12}, // MCAST_UNBLOCK_SOURCE
	{socketLevelIP, 45}: {windows.IPPROTO_IP, 42, socketOptionGroup, 8},  // MCAST_LEAVE_GROUP
	{socketLevelIP, 46}: {windows.IPPROTO_IP, 45, socketOptionGroup, 12}, // MCAST_JOIN_SOURCE_GROUP
	{socketLevelIP, 47}: {windows.IPPROTO_IP, 46, socketOptionGroup, 12}, // MCAST_LEAVE_SOURCE_GROUP

	{socketLevelIPv6, 16}: {windows.IPPROTO_IPV6, 4, socketOptionInt, 4},     // IPV6_UNICAST_HOPS
	{socketLevelIPv6, 17}: {windows.IPPROTO_IPV6, 9, socketOptionInt, 4},     // IPV6_MULTICAST_IF
	{socketLevelIPv6, 18}: {windows.IPPROTO_IPV6, 10, socketOptionInt, 4},    // IPV6_MULTICAST_HOPS
	{socketLevelIPv6, 19}: {windows.IPPROTO_IPV6, 11, socketOptionInt, 4},    // IPV6_MULTICAST_LOOP
	{socketLevelIPv6, 20}: {windows.IPPROTO_IPV6, 12, socketOptionBytes, 20}, // IPV6_JOIN_GROUP
	{socketLevelIPv6, 21}: {windows.IPPROTO_IPV6, 13, socketOptionBytes, 20}, // IPV6_LEAVE_GROUP
	{socketLevelIPv6, 26}: {windows.IPPROTO_IPV6, windows.IPV6_V6ONLY, socketOptionInt, 4},
	{socketLevelIPv6, 42}: {windows.IPPROTO_IPV6, 41, socketOptionGroup, 20},
	{socketLevelIPv6, 43}: {windows.IPPROTO_IPV6, 43, socketOptionGroup, 36},
	{socketLevelIPv6, 44}: {windows.IPPROTO_IPV6, 44, socketOptionGroup, 36},
	{socketLevelIPv6, 45}: {windows.IPPROTO_IPV6, 42, socketOptionGroup, 20},
	{socketLevelIPv6, 46}: {windows.IPPROTO_IPV6, 45, socketOptionGroup, 36},
	{socketLevelIPv6, 47}: {windows.IPPROTO_IPV6, 46, socketOptionGroup, 36},
}

// socketHostOptionSizes holds the least length of each option's value.
var socketHostOptionSizes = func() map[socketOptionKey]int {
	sizes := map[socketOptionKey]int{}
	for k, o := range socketOptions {
		sizes[k] = o.size
	}
	return sizes
}()

// socketSetHostOption sets an option on the host socket fd.
func socketSetHostOption(fd uintptr, k socketOptionKey, v []byte) error {
	o, ok := socketOptions[k]
	if !ok {
		return nil // only kept
	}
	var b []byte
	switch o.kind {
	case socketOptionInt:
		n, _ := socketInt(v)
		b = socketIntValue(n)
	case socketOptionLinger:
		// Two u16.
		b = binary.LittleEndian.AppendUint16(nil, uint16(min(binary.LittleEndian.Uint32(v), 1)))
		b = binary.LittleEndian.AppendUint16(b, uint16(min(binary.LittleEndian.Uint32(v[4:]), math.MaxUint16)))
	case socketOptionBytes:
		b = v[:o.size]
	case socketOptionGroup:
		b = socketGroupValue(v[:o.size], k.level == socketLevelIPv6)
	}
	return windows.Setsockopt(windows.Handle(fd), o.level, o.opt, &b[0], int32(len(b)))
}

// socketGroupValue makes a GROUP_REQ, or a GROUP_SOURCE_REQ for a value
// with a source. Each address starts at a multiple of eight.
func socketGroupValue(v []byte, v6 bool) []byte {
	size, family, at := 4, uint16(windows.AF_INET), 4
	if v6 {
		size, family, at = 16, windows.AF_INET6, 8
	}
	b := append(v[:4:4], 0, 0, 0, 0)
	for v = v[4:]; len(v) >= size; v = v[size:] {
		sa := make([]byte, 128)
		binary.LittleEndian.PutUint16(sa, family)
		copy(sa[at:], v[:size])
		b = append(b, sa...)
	}
	return b
}
