//declscope:namespace socket

package hostnet

import (
	"context"
	"net"
	"strconv"
	"strings"

	"github.com/mpyw/gophper/internal/wasi"
)

// interfaces writes the host's network interfaces, one line each, and
// returns the length of the text, which may be more than capacity. A line
// holds, with tabs between: the index, Linux's IFF_* flags, the MTU, the
// name, the hardware address, and the addresses with their prefix lengths,
// with spaces between. Without the network, there are none.
func (x socketExports) interfaces(ctx context.Context, m wasi.Module, outPtr, outCap uint32) int32 {
	t := x.from(ctx)
	if !t.network {
		return 0
	}
	ifs, err := net.Interfaces()
	if err != nil {
		return -errnoFrom(err)
	}
	text := ""
	for _, i := range ifs {
		addrs, err := i.Addrs()
		if err != nil {
			continue // it went away since
		}
		texts := make([]string, 0, len(addrs))
		for _, a := range addrs {
			texts = append(texts, a.String())
		}
		fields := []string{
			strconv.Itoa(i.Index), strconv.Itoa(int(socketInterfaceFlags(i.Flags))), strconv.Itoa(i.MTU),
			i.Name, i.HardwareAddr.String(), strings.Join(texts, " "),
		}
		text += strings.Join(fields, "\t") + "\n"
	}
	if !m.Memory().WriteString(outPtr, text[:min(len(text), int(outCap))]) {
		return -errnoEFAULT
	}
	return int32(len(text))
}

// socketInterfaceFlags maps flags to Linux's IFF_* bits.
func socketInterfaceFlags(flags net.Flags) (iff int32) {
	for _, f := range []struct {
		flag net.Flags
		iff  int32
	}{
		{net.FlagUp, 0x1}, {net.FlagBroadcast, 0x2}, {net.FlagLoopback, 0x8},
		{net.FlagPointToPoint, 0x10}, {net.FlagRunning, 0x40}, {net.FlagMulticast, 0x1000},
	} {
		if flags&f.flag != 0 {
			iff |= f.iff
		}
	}
	return iff
}
