//go:build (!linux && !darwin) || gophper_range_posix

//declscope:namespace range

package hostsys

import (
	"math"
	"slices"
	"testing"
)

func TestRangeTable(t *testing.T) {
	a, b := &rangeHandle{}, &rangeHandle{}
	read := func(start, end int64) rangeLock { return rangeLock{rangeRead, start, end} }
	write := func(start, end int64) rangeLock { return rangeLock{rangeWrite, start, end} }
	var table rangeTable
	table = table.set(a, read(0, 100)).set(b, read(50, 60)).set(a, write(10, 20)).set(a, rangeLock{rangeUnlock, 90, math.MaxInt64})
	want := rangeTable{{read(0, 10), a}, {read(20, 90), a}, {read(50, 60), b}, {write(10, 20), a}}
	if len(table) != len(want) {
		t.Fatalf("%v, want %v", table, want)
	}
	for _, h := range want {
		if !slices.Contains(table, h) {
			t.Errorf("%v lacks %v", table, h)
		}
	}
	for _, tt := range []struct {
		what  string
		owner *rangeHandle
		l     rangeLock
		busy  bool
	}{
		{"its own", a, write(10, 20), false},
		{"both read", b, read(20, 90), false},
		{"reads what another writes", b, read(19, 20), true},
		{"writes what another reads", a, write(59, 70), true},
		{"just past it", a, write(60, 70), false},
		{"just before it", b, read(20, 21), false},
	} {
		if _, busy := table.conflict(tt.owner, tt.l); busy != tt.busy {
			t.Errorf("%s: %v", tt.what, busy)
		}
	}
	if got := table.free(read(0, 100), a); !slices.Equal(got, []rangeLock{read(0, 50), read(60, 100)}) {
		t.Errorf("free but for a: %v", got)
	}
	if got := table.free(read(0, 100), nil); !slices.Equal(got, []rangeLock{read(90, 100)}) {
		t.Errorf("free: %v", got)
	}
}
