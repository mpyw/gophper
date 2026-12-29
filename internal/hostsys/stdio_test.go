//declscope:namespace system

package hostsys

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestSystemStdio(t *testing.T) {
	dir := t.TempDir()
	file, err := os.Create(filepath.Join(dir, "f"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString("hello"); err != nil {
		t.Fatal(err)
	}
	if err := file.Chmod(0o640); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Close(), w.Close() }()

	ctx := context.Background()
	m := newGuest(t)
	system := func(stdio [3]any) systemPathExports {
		s := NewSystem(guestRun{ctx: ctx}, nil, noSystemDescriptor, stdio, &SystemCreate{})
		return systemPathExports{from: func(context.Context) *System { return s }}
	}
	x := system([3]any{file, w, &bytes.Buffer{}})

	const at = 64
	mode := func(fd int32) uint32 {
		t.Helper()
		if errno := x.stdioStat(ctx, m, fd, at); errno != 0 {
			t.Fatalf("stdioStat(%d) = %d", fd, errno)
		}
		v, _ := m.Memory().ReadUint32Le(at)
		return v
	}
	if got := mode(0); got&0o170000 != systemTypeRegular || runtime.GOOS != "windows" && got != systemTypeRegular|0o640 {
		t.Errorf("mode of a file = %o", got)
	}
	if got := mode(1); got&0o170000 != systemTypeFIFO {
		t.Errorf("mode of a pipe = %o", got)
	}
	for fd, want := range []uint32{1, 0} { // The file has both ways.
		mode(int32(fd))
		if got, _ := m.Memory().ReadUint32Le(at + 12); got != want {
			t.Errorf("%d can be read: %d, want %d", fd, got, want)
		}
	}
	for _, fd := range []int32{-1, 2, 3} {
		if errno := x.stdioStat(ctx, m, fd, at); errno != wasi.EBADF {
			t.Errorf("stdioStat(%d) = %d, want EBADF", fd, errno)
		}
		if errno := x.stdioSeek(ctx, m, fd, 0, 1, at); errno != wasi.ESPIPE {
			t.Errorf("stdioSeek(%d) = %d, want ESPIPE", fd, errno)
		}
	}

	for _, tt := range []struct {
		offset     int64
		whence     int32
		want, move int32
	}{
		{0, 1, 0, 5}, {1, 0, 0, 1}, {2, 1, 0, 3}, {-1, 2, 0, 4}, {1 << 33, 0, 0, 0}, {-1, 0, wasi.EINVAL, 0}, {0, 3, wasi.EINVAL, 0},
	} {
		if errno := x.stdioSeek(ctx, m, 0, tt.offset, tt.whence, at); errno != tt.want {
			t.Errorf("stdioSeek(%d, %d) = %d, want %d", tt.offset, tt.whence, errno, tt.want)
			continue
		}
		low, _ := m.Memory().ReadUint32Le(at)
		high, _ := m.Memory().ReadUint32Le(at + 4)
		if got := int64(high)<<32 | int64(low); tt.want == 0 && tt.offset < 1<<33 && got != int64(tt.move) {
			t.Errorf("stdioSeek(%d, %d) went to %d, want %d", tt.offset, tt.whence, got, tt.move)
		} else if tt.offset == 1<<33 && got != tt.offset {
			t.Errorf("offset = %d", got)
		}
	}
	if errno := x.stdioSeek(ctx, m, 1, 0, 1, at); errno != wasi.ESPIPE {
		t.Errorf("seek in a pipe = %d, want ESPIPE", errno)
	}
}
