package hostsys

import (
	"context"
	"strings"

	"github.com/mpyw/gophper/internal/wasi"
)

// writeUname writes the system's name, release, version and machine, each
// ending with a NUL. It returns their length.
//
//declscope:shared // system.go
func writeUname(_ context.Context, m wasi.Module, out uint32, capacity int32) int32 {
	fields, ok := hostUname()
	if !ok {
		return -wasi.ENOSYS
	}
	all := strings.Join(fields[:], "\x00") + "\x00"
	if len(all) > int(capacity) {
		return -wasi.EINVAL
	}
	m.Memory().WriteString(out, all)
	return int32(len(all))
}
