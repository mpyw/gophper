package hostsys

import (
	"io/fs"
	"testing"
)

func TestModeBits(t *testing.T) {
	for _, tt := range []struct {
		in   fs.FileMode
		want uint32
	}{
		{0o644, 0o644},
		{fs.ModeDir | 0o755, 0o755},
		{fs.ModeSetuid | 0o755, 0o4755},
		{fs.ModeSetgid | 0o755, 0o2755},
		{fs.ModeSticky | fs.ModeDir | 0o777, 0o1777},
		{fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky | 0o700, 0o7700},
	} {
		if got := modeBits(tt.in); got != tt.want {
			t.Errorf("modeBits(%v) = %o, want %o", tt.in, got, tt.want)
		}
	}
}
