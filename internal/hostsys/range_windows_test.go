package hostsys

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestRangeHandleWindows takes the locks of SQLite through two handles.
func TestRangeHandleWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	open := func() *rangeHandle {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		st, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		h := newRangeHandle(f, st)
		t.Cleanup(h.close)
		return h
	}
	const pending, reserved, shared, end = 0x40000000, 0x40000001, 0x40000002, 0x40000200
	a, b, c := open(), open(), open()
	for i, tt := range []struct {
		h    *rangeHandle
		l    rangeLock
		want error
	}{
		{a, rangeLock{rangeRead, shared, end}, nil},
		{b, rangeLock{rangeRead, shared, end}, nil},
		{a, rangeLock{rangeWrite, reserved, shared}, nil},
		{b, rangeLock{rangeWrite, reserved, shared}, errRangeBusy},
		{a, rangeLock{rangeWrite, pending, reserved}, nil},
		{a, rangeLock{rangeWrite, shared, end}, errRangeBusy},
		{b, rangeAll, nil},
		{a, rangeLock{rangeWrite, shared, end}, nil},
		{b, rangeLock{rangeRead, shared, end}, errRangeBusy},
		{a, rangeLock{rangeRead, shared, end}, nil},
		{a, rangeLock{rangeUnlock, pending, shared}, nil},
		{b, rangeLock{rangeRead, shared, end}, nil},
		{a, rangeLock{rangeUnlock, shared + 1, end - 1}, nil},
		{b, rangeLock{rangeWrite, shared + 1, end - 1}, nil},
	} {
		if err := tt.h.set(tt.l); err != tt.want {
			t.Errorf("step %d: %v, want %v", i, err, tt.want)
		}
	}
	if held, _, err := c.get(rangeLock{rangeWrite, end - 1, end}); err != nil || held.kind != rangeRead {
		t.Errorf("what a reads: %v, %v", held, err)
	}
	if held, _, err := a.get(rangeLock{rangeRead, shared + 1, end - 1}); err != nil || held.kind != rangeWrite {
		t.Errorf("what b writes: %v, %v", held, err)
	}
	if held, _, err := a.get(rangeLock{rangeWrite, 0, 10}); err != nil || held.kind != rangeUnlock {
		t.Errorf("what is free: %v, %v", held, err)
	}
	// Closing releases.
	a.close()
	b.close()
	if err := c.set(rangeLock{rangeWrite, 0, math.MaxInt64}); err != nil {
		t.Errorf("after the others closed: %v", err)
	}
}
