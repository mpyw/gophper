//go:build windows

//declscope:namespace lock

package hostsys

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestLockFileWindows takes LockFileEx locks through two handles, as
// two PHP fds hold two host files. Unlocking with no lock is no error, as
// with flock(2).
func TestLockFileWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	open := func() *os.File {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() }) // read-only
		return f
	}
	a, b := open(), open()
	if err := lockFile(b, lockUnlock); err != nil {
		t.Errorf("unlock with no lock: %v", err)
	}
	if err := lockFile(a, lockExclusive); err != nil {
		t.Fatal(err)
	}
	if err := lockFile(b, lockShared); !errors.Is(err, errLockBusy) {
		t.Errorf("shared over exclusive: %v", err)
	}
	// Converting a held lock unlocks first, as flock(2) does.
	if err := lockFile(a, lockShared); err != nil {
		t.Errorf("exclusive to shared: %v", err)
	}
	if err := lockFile(b, lockShared); err != nil {
		t.Errorf("shared beside shared: %v", err)
	}
}

// TestLockFileClosedWindows fails on a closed file, whose handle is
// no longer valid, with the error of that and not as a busy lock.
func TestLockFileClosedWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lockFile(f, lockExclusive); err == nil || errors.Is(err, errLockBusy) {
		t.Errorf("lock of a closed file: %v", err)
	}
}
