package hostsys

import (
	"context"
	"encoding/binary"

	"github.com/mpyw/gophper/internal/wasi"
)

// usageFields are those of struct rusage in order: the two times in
// microseconds, then the numbers as the host has them.
type usageFields [16]int64

// writeUsage writes what the host process, or its children, have used. All
// instances and their forks count as one.
//
//declscope:shared // system.go
func writeUsage(_ context.Context, m wasi.Module, children int32, out uint32) int32 {
	fields, err := hostUsage(children != 0)
	if err != nil {
		return wasi.EINVAL
	}
	b := make([]byte, 0, len(fields)*8)
	for _, n := range fields {
		b = binary.LittleEndian.AppendUint64(b, uint64(n))
	}
	if !m.Memory().Write(out, b) {
		return wasi.EINVAL
	}
	return 0
}
