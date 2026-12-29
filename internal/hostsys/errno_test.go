package hostsys

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestErrnoFrom(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int32
	}{
		{nil, 0},
		{&fs.PathError{Op: "stat", Path: "/x", Err: syscall.ENOENT}, wasi.ENOENT},
		{&fs.PathError{Op: "chown", Path: "/x", Err: syscall.EPERM}, wasi.EPERM},
		{&fs.PathError{Op: "open", Path: "/x", Err: syscall.EACCES}, wasi.EACCES},
		{errors.New("something else"), wasi.EIO},
	} {
		if got := errnoFrom(tt.err); got != tt.want {
			t.Errorf("errnoFrom(%v) = %d, want %d", tt.err, got, tt.want)
		}
	}
}
