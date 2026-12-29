package hosttty

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

type ttyTestRun struct{ ctx context.Context }

func (r ttyTestRun) Context() context.Context      { return r.ctx }
func (r ttyTestRun) Interruption() <-chan struct{} { return nil }

// ttyTestCalls returns the host functions as the guest calls them.
func ttyTestCalls(t *testing.T, tty *TTY) (mode func(fd, raw int32) int32, size func(m wasi.Memory, fd int32, ptr uint32) int32) {
	t.Helper()
	b := wasi.Exports{}
	ExportTTY(b, func(context.Context) *TTY { return tty })
	modeFunc, ok := b["tty_mode"].(func(context.Context, wasi.Module, int32, int32) int32)
	if !ok {
		t.Fatalf("tty_mode is a %T", b["tty_mode"])
	}
	sizeFunc, ok := b["tty_size"].(func(context.Context, wasi.Module, int32, uint32) int32)
	if !ok {
		t.Fatalf("tty_size is a %T", b["tty_size"])
	}
	return func(fd, raw int32) int32 { return modeFunc(t.Context(), nil, fd, raw) },
		func(m wasi.Memory, fd int32, ptr uint32) int32 { return sizeFunc(t.Context(), m, fd, ptr) }
}

func TestTTYNoTerminal(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "file"))
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, f := range []*os.File{file, r, w} {
			if err := f.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	for name, stream := range map[string]any{
		"file":     file,
		"pipe":     r,
		"reader":   &bytes.Buffer{},
		"nil":      nil,
		"nil file": (*os.File)(nil),
	} {
		t.Run(name, func(t *testing.T) {
			tty := NewTTY(ttyTestRun{t.Context()}, [3]any{stream, stream, stream})
			defer tty.Close()
			mode, size := ttyTestCalls(t, tty)
			for _, fd := range []int32{0, 1, 2, 3, -1} {
				if got := mode(fd, 1); got != ttyENOTTY {
					t.Errorf("tty_mode(%d) = %d", fd, got)
				}
				if got := size(make(wasi.Memory, 8), fd, 0); got != ttyENOTTY {
					t.Errorf("tty_size(%d) = %d", fd, got)
				}
			}
		})
	}
}
