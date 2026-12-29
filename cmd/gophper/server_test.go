package main

import (
	"runtime/debug"
	"testing"
)

// TestSetServerGC keeps a GOGC that the user set.
func TestSetServerGC(t *testing.T) {
	old := debug.SetGCPercent(100)
	t.Cleanup(func() { debug.SetGCPercent(old) })
	for _, tt := range []struct {
		gogc string
		want int
	}{{"50", 100}, {"off", 100}, {"", serverGCPercent}} {
		setServerGC(tt.gogc)
		if got := debug.SetGCPercent(100); got != tt.want {
			t.Errorf("GOGC=%q: %d, want %d", tt.gogc, got, tt.want)
		}
	}
}
