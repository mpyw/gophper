package hostsys

import (
	"context"
	"github.com/mpyw/gophper/internal/wasi"
	"testing"
)

// newGuest returns a module with one page of linear memory, to call
// the host functions with as the guest would.
//
//declscope:shared // user_test.go, path_test.go and lock_test.go
func newGuest(t *testing.T) wasi.Module {
	t.Helper()
	m := make(wasi.Memory, 65536)
	return m
}

// guestRun is a wasi.Run whose interrupt and context the test controls.
//
//declscope:shared // path_test.go and lock_test.go
type guestRun struct {
	ctx  context.Context
	intr chan struct{}
}

func (r guestRun) Context() context.Context      { return r.ctx }
func (r guestRun) Interruption() <-chan struct{} { return r.intr }

// noSystemDescriptor is the SystemDescriptor of a guest whose files are
// none of the host's.
func noSystemDescriptor(int32) (uintptr, bool) { return 0, false }
