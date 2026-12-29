//go:build unix

package hostsys

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

// newLocks returns the lock host functions of a fresh instance that
// sees every host path as itself, except "/unmapped".
func newLocks(run guestRun) (*System, lockExports) {
	s := NewSystem(run, func(path string) (string, bool, bool) {
		return path, true, path != "/unmapped"
	}, noSystemDescriptor, [3]any{}, &SystemCreate{})
	return s, lockExports{from: func(context.Context) *System { return s }}
}

// holdLock takes an exclusive flock on path from outside the instance.
func holdLock(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestLock(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m := newGuest(t)
	ctx := context.Background()
	lock := func(x lockExports, fd int32, path string, op int32) int32 {
		ptr, n := putPath(m, path)
		return x.lock(ctx, m, fd, ptr, n, op)
	}

	t.Run("bad requests", func(t *testing.T) {
		_, x := newLocks(guestRun{ctx: ctx})
		for _, tt := range []struct {
			name string
			path string
			op   int32
			want int32
		}{
			{"neither shared nor exclusive", file, lockNonblock, wasi.EINVAL},
			{"no host file", "/unmapped", lockExclusive, wasi.EINVAL},
			{"missing file", file + ".missing", lockExclusive, wasi.EBADF},
			{"unlock without a lock", file, lockUnlock, 0},
		} {
			if got := lock(x, 3, tt.path, tt.op); got != tt.want {
				t.Errorf("%s: errno %d, want %d", tt.name, got, tt.want)
			}
		}
	})

	t.Run("busy", func(t *testing.T) {
		holder := holdLock(t, file)
		intr := make(chan struct{})
		cctx, cancel := context.WithCancel(ctx)
		s, x := newLocks(guestRun{ctx: cctx, intr: intr})
		if got := lock(x, 3, file, lockShared|lockNonblock); got != wasi.EAGAIN {
			t.Errorf("non-blocking: errno %d, want EAGAIN", got)
		}
		close(intr)
		if got := lock(x, 3, file, lockExclusive); got != wasi.EINTR {
			t.Errorf("interrupted: errno %d, want EINTR", got)
		}
		s.run = guestRun{ctx: cctx, intr: make(chan struct{})}
		cancel()
		if got := lock(x, 3, file, lockExclusive); got != wasi.EIO {
			t.Errorf("after the run: errno %d, want EIO", got)
		}

		// Once the holder lets go, the same fd gets the lock, and Close
		// releases it.
		s.run = guestRun{ctx: ctx, intr: make(chan struct{})}
		if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_UN); err != nil {
			t.Fatal(err)
		}
		if got := lock(x, 3, file, lockExclusive); got != 0 {
			t.Fatalf("free: errno %d, want 0", got)
		}
		if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			t.Fatal("the instance's lock did not hold")
		}
		s.Close()
		if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Errorf("Close kept the lock: %v", err)
		}
		if len(s.locks) != 0 {
			t.Errorf("Close left %d files", len(s.locks))
		}
	})

	t.Run("unlock and close", func(t *testing.T) {
		probe, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = probe.Close() }()
		free := func() bool {
			if syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
				return false
			}
			if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_UN); err != nil {
				t.Fatal(err)
			}
			return true
		}
		_, x := newLocks(guestRun{ctx: ctx})
		if lock(x, 3, file, lockExclusive) != 0 || free() {
			t.Fatal("fd 3 did not lock")
		}
		if lock(x, 3, file, lockUnlock) != 0 || !free() {
			t.Error("LOCK_UN kept the lock")
		}
		if lock(x, 4, file, lockShared) != 0 || free() {
			t.Fatal("fd 4 did not lock")
		}
		if x.unlock(ctx, 4) != 0 || !free() {
			t.Error("closing the fd kept the lock")
		}
		if x.unlock(ctx, 5) != 0 {
			t.Error("closing an fd without a lock failed")
		}
	})
	t.Run("lock fails", func(t *testing.T) {
		s, x := newLocks(guestRun{ctx: ctx})
		if lock(x, 3, file, lockShared) != 0 {
			t.Fatal("fd 3 did not lock")
		}
		// The file kept for fd 3 went away under it: the error is no busy
		// lock, and the fd keeps its file for unlock to find.
		if err := s.locks[3].Close(); err != nil {
			t.Fatal(err)
		}
		if got := lock(x, 3, file, lockExclusive); got != wasi.EIO {
			t.Errorf("closed file: errno %d, want EIO", got)
		}
		if s.locks[3] == nil {
			t.Error("fd 3 lost its file")
		}
		if x.unlock(ctx, 3) != 0 {
			t.Error("unlock failed")
		}
	})

	t.Run("lock unsupported", func(t *testing.T) {
		// macOS has no flock(2) on a FIFO. The writer keeps the open from
		// waiting for one.
		if runtime.GOOS != "darwin" {
			t.Skip("only macOS refuses flock(2) on a FIFO")
		}
		fifo := filepath.Join(t.TempDir(), "fifo")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		w, err := os.OpenFile(fifo, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = w.Close() }() // nothing was written
		s, x := newLocks(guestRun{ctx: ctx})
		if got := lock(x, 3, fifo, lockExclusive); got != wasi.EIO {
			t.Errorf("FIFO: errno %d, want EIO", got)
		}
		if len(s.locks) != 0 {
			t.Errorf("kept %d files", len(s.locks))
		}
	})
}

// TestLockFileNil fails for no file, rather than panicking.
func TestLockFileNil(t *testing.T) {
	if err := lockFile(nil, lockShared); !errors.Is(err, os.ErrInvalid) {
		t.Errorf("err = %v", err)
	}
}
