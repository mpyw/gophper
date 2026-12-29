//go:build !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"strconv"

	"golang.org/x/sys/unix"
)

const (
	socketLingerSeconds = unix.SO_LINGER
	socketKeepidle      = unix.TCP_KEEPIDLE
	// socketGroupOffset is where the first address of a group_req starts:
	// it is aligned as an int64 is.
	socketGroupOffset = strconv.IntSize / 8
)

var socketHostOptions = map[socketOptionKey]socketOption{
	{socketLevelIP, 19}:   {unix.IPPROTO_IP, unix.IP_BINDANY, socketOptionInt},
	{socketLevelTCP, 3}:   {unix.IPPROTO_TCP, unix.TCP_NOPUSH, socketOptionInt},
	{socketLevelTCP, 13}:  {unix.IPPROTO_TCP, unix.TCP_CONGESTION, socketOptionString},
	{socketLevelTCP, 23}:  {unix.IPPROTO_TCP, unix.TCP_FASTOPEN, socketOptionInt},
	{socketLevelIPv6, 70}: {unix.IPPROTO_IPV6, unix.IPV6_AUTOFLOWLABEL, socketOptionInt},
}

var socketControls = []socketControl{
	{socketLevelSocket, 1, unix.SOL_SOCKET, unix.SCM_RIGHTS, socketControlRights},
	{socketLevelSocket, 29, unix.SOL_SOCKET, unix.SCM_TIMESTAMP, socketControlTime},
	{socketLevelIP, 1, unix.IPPROTO_IP, unix.IP_RECVTOS, socketControlInt},
	{socketLevelIP, 2, unix.IPPROTO_IP, unix.IP_RECVTTL, socketControlInt},
	{socketLevelIPv6, 50, unix.IPPROTO_IPV6, unix.IPV6_PKTINFO, socketControlRaw},
	{socketLevelIPv6, 52, unix.IPPROTO_IPV6, unix.IPV6_HOPLIMIT, socketControlInt},
	{socketLevelIPv6, 67, unix.IPPROTO_IPV6, unix.IPV6_TCLASS, socketControlInt},
}

// socketUrgent is nil: poll(2) tells of out-of-band data.
var socketUrgent func(fd int) bool
