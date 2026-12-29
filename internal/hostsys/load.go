//declscope:namespace load

package hostsys

import (
	"context"
	"math"

	"github.com/mpyw/gophper/internal/wasi"
)

// loadAverage writes the load averages of 1, 5 and 15 minutes as three
// doubles, and returns 0 or -errno.
//
//declscope:shared // system.go exports it
func loadAverage(_ context.Context, m wasi.Module, out uint32) int32 {
	avg, err := loadOSAverage()
	if err != nil {
		return -wasi.ENOSYS
	}
	for i, v := range avg {
		bits := math.Float64bits(v)
		m.Memory().WriteUint32Le(out+uint32(i)*8, uint32(bits))
		m.Memory().WriteUint32Le(out+uint32(i)*8+4, uint32(bits>>32))
	}
	return 0
}

// loadOSAverage is a var so that a test can be a system without it.
var loadOSAverage = loadRead
