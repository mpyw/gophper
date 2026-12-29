//go:build !hostnet_portable

//declscope:namespace socket

package hostnet

import "golang.org/x/sys/unix"

const (
	// socketLingerSeconds is SO_LINGER_SEC: SO_LINGER counts in ticks.
	socketLingerSeconds = unix.SO_LINGER_SEC
	socketKeepidle      = unix.TCP_KEEPALIVE
	// socketGroupOffset is where the first address of a group_req starts.
	// The headers pack it to four bytes.
	socketGroupOffset = 4
)

var socketHostOptions = map[socketOptionKey]socketOption{
	{socketLevelIP, 8}:    {unix.IPPROTO_IP, unix.IP_PKTINFO, socketOptionInt},
	{socketLevelTCP, 3}:   {unix.IPPROTO_TCP, unix.TCP_NOPUSH, socketOptionInt},
	{socketLevelTCP, 25}:  {unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, socketOptionInt},
	{socketLevelTCP, 23}:  {unix.IPPROTO_TCP, unix.TCP_FASTOPEN, socketOptionInt},
	{socketLevelIPv6, 70}: {unix.IPPROTO_IPV6, unix.IPV6_AUTOFLOWLABEL, socketOptionInt},
}

var socketControls = []socketControl{
	{socketLevelSocket, 1, unix.SOL_SOCKET, unix.SCM_RIGHTS, socketControlRights},
	{socketLevelSocket, 29, unix.SOL_SOCKET, unix.SCM_TIMESTAMP, socketControlTime},
	{socketLevelIP, 1, unix.IPPROTO_IP, unix.IP_RECVTOS, socketControlInt},
	{socketLevelIP, 2, unix.IPPROTO_IP, unix.IP_RECVTTL, socketControlInt},
	{socketLevelIP, 8, unix.IPPROTO_IP, unix.IP_PKTINFO, socketControlRaw},
	{socketLevelIPv6, 50, unix.IPPROTO_IPV6, unix.IPV6_PKTINFO, socketControlRaw},
	{socketLevelIPv6, 52, unix.IPPROTO_IPV6, unix.IPV6_HOPLIMIT, socketControlInt},
	{socketLevelIPv6, 67, unix.IPPROTO_IPV6, unix.IPV6_TCLASS, socketControlInt},
}

// socketUrgent reports whether fd has out-of-band data. poll(2) does not
// tell, but select(2) does, for the fds it takes.
var socketUrgent = func(fd int) bool {
	if fd >= unix.FD_SETSIZE {
		return false
	}
	var except unix.FdSet
	except.Set(fd)
	n, err := unix.Select(fd+1, nil, nil, &except, &unix.Timeval{})
	return err == nil && n > 0
}
