package hostnet

import (
	"context"
	"github.com/mpyw/gophper/internal/wasi"
	"testing"
)

// newGuest returns a module whose memory the host functions read and write.
//
//declscope:shared // socket_test.go and dns_test.go call host functions with it
func newGuest(t *testing.T) wasi.Module {
	t.Helper()
	m := make(wasi.Memory, 65536)
	return m
}

// guestString writes s at off and returns where it is.
//
//declscope:shared // socket_test.go and dns_test.go
func guestString(t *testing.T, m wasi.Module, off uint32, s string) (uint32, uint32) {
	t.Helper()
	if !m.Memory().WriteString(off, s) {
		t.Fatalf("cannot write %q at %d", s, off)
	}
	return off, uint32(len(s))
}

// guestRead returns n bytes at off as a string.
//
//declscope:shared // socket_test.go and dns_test.go
func guestRead(t *testing.T, m wasi.Module, off, n uint32) string {
	t.Helper()
	b, ok := m.Memory().Read(off, n)
	if !ok {
		t.Fatalf("cannot read %d bytes at %d", n, off)
	}
	return string(b)
}

// guestRun is a wasi.Run whose interrupts the test fires.
//
//declscope:shared // socket_test.go and dns_test.go
type guestRun struct {
	ctx    context.Context
	cancel context.CancelFunc
	intr   chan struct{}
}

// newGuestRun returns a run that lasts until the test ends.
//
//declscope:shared // socket_test.go and dns_test.go
func newGuestRun(t *testing.T) *guestRun {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &guestRun{ctx: ctx, cancel: cancel, intr: make(chan struct{})}
}

func (r *guestRun) Context() context.Context      { return r.ctx }
func (r *guestRun) Interruption() <-chan struct{} { return r.intr }
