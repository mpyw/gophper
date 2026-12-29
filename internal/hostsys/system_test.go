package hostsys

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

type systemTestRun struct {
	ctx  context.Context
	intr chan struct{}
}

func (r systemTestRun) Context() context.Context      { return r.ctx }
func (r systemTestRun) Interruption() <-chan struct{} { return r.intr }

// TestSystemCreateTurns lets one instance at a time create a file.
func TestSystemCreateTurns(t *testing.T) {
	create := &SystemCreate{}
	run := systemTestRun{ctx: context.Background()}
	a := NewSystem(run, nil, nil, [3]any{}, create)
	b := a.Fork(run, nil)
	if _, ok := create.Mode(); ok {
		t.Error("permissions before any")
	}
	a.setMode(-1) // Ends nothing.
	a.setMode(0o640)
	a.setMode(0o600) // The same turn.
	if m, ok := create.Mode(); !ok || m != 0o600 {
		t.Errorf("%v, %v", m, ok)
	}
	turn := make(chan os.FileMode)
	go func() {
		b.setMode(0)
		m, _ := create.Mode()
		turn <- m
		b.Close() // It ends while it creates.
	}()
	select {
	case <-turn:
		t.Fatal("two turns at once")
	case <-time.After(20 * time.Millisecond):
	}
	a.setMode(-1)
	if m := <-turn; m != 0 {
		t.Errorf("the other's permissions: %v", m)
	}
	a.setMode(0o755)
	if m, ok := create.Mode(); !ok || m != 0o755 {
		t.Errorf("after the other ended: %v, %v", m, ok)
	}
	a.setMode(-1)
	if _, ok := create.Mode(); ok {
		t.Error("permissions after the last turn")
	}
}

// TestSystemForkLock shares the lock of an open file, and not that of
// another open of it.
func TestSystemForkLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	open := func() *os.File {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() }) // Only a test's file.
		return f
	}
	files := map[int32]*os.File{4: open(), 5: open()}
	descriptor := func(fd int32) (uintptr, bool) {
		f := files[fd]
		if f == nil {
			return 0, false
		}
		return f.Fd(), true
	}
	run := systemTestRun{ctx: context.Background(), intr: make(chan struct{})}
	hostPath := func(p string) (string, bool, bool) { return p, true, true }
	parent := NewSystem(run, hostPath, descriptor, [3]any{}, &SystemCreate{})
	child := parent.Fork(run, descriptor)
	m := make(wasi.Memory, 4096)
	copy(m[100:], path)
	lock := func(s *System, fd, op int32) int32 {
		x := lockExports{from: func(context.Context) *System { return s }}
		return x.lock(context.Background(), m, fd, 100, uint32(len(path)), op)
	}
	const try = lockExclusive | lockNonblock
	for i, tt := range []struct {
		s      *System
		fd, op int32
		want   int32
	}{
		{parent, 4, try, 0},
		{child, 4, try, 0},
		{child, 5, try, wasi.EAGAIN},
		{child, 4, lockUnlock, 0},
		{child, 5, try, 0},
		{parent, 4, try, wasi.EAGAIN},
		{parent, 4, 0, wasi.EINVAL},
	} {
		if got := lock(tt.s, tt.fd, tt.op); got != tt.want {
			t.Errorf("step %d: errno %d, want %d", i, got, tt.want)
		}
	}
	// The end of one instance keeps the lock of a file that both have.
	child.Close()
	if got := lock(parent, 4, try); got != wasi.EAGAIN {
		t.Errorf("after the child: errno %d, want EAGAIN", got)
	}
}

// noSystemDescriptor is the SystemDescriptor of a guest whose files are
// none of the host's.
//
//declscope:shared // lock_test.go, path_test.go, stdio_test.go
func noSystemDescriptor(int32) (uintptr, bool) { return 0, false }
