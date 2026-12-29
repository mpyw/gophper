//declscope:namespace load

package hostsys

import (
	"encoding/binary"
	"errors"

	"golang.org/x/sys/unix"
)

// loadRead reads a struct loadavg: three uint32, and after 4 bytes of
// padding the long that they are multiples of.
func loadRead() (avg [3]float64, err error) {
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil {
		return avg, err
	}
	if len(b) != 24 {
		return avg, errors.New("vm.loadavg has an unknown size")
	}
	scale := float64(binary.LittleEndian.Uint64(b[16:]))
	for i := range avg {
		avg[i] = float64(binary.LittleEndian.Uint32(b[i*4:])) / scale
	}
	return avg, nil
}
