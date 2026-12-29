//go:build hostnet_portable || !(linux || darwin)

//declscope:namespace socket

package hostnet

import (
	"context"

	"github.com/mpyw/gophper/internal/wasi"
)

// ptyOpen refuses: PHP has no pseudo-terminals on Windows either.
func (socketExports) ptyOpen(context.Context, int32, int32) int32 { return wasi.ENOTSUP }
