//declscope:namespace system

package hostsys

import (
	"context"
	"strings"

	"github.com/mpyw/gophper/internal/wasi"
)

// systemUname writes the system's name, release, version and machine, each
// ending with a NUL. It returns their length.
func systemUname(_ context.Context, m wasi.Module, out uint32, capacity int32) int32 {
	fields, ok := systemHostUname()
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
