//declscope:namespace system

package hostsys

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestSystemUname(t *testing.T) {
	m := newGuest(t)
	n := systemUname(context.Background(), m, 64, 1024)
	if runtime.GOOS == "windows" {
		if n != -wasi.ENOSYS {
			t.Errorf("%d, want ENOSYS", n)
		}
		return
	}
	b, _ := m.Memory().Read(64, uint32(n))
	got := strings.Split(string(b), "\x00")
	if len(got) != 5 || got[4] != "" {
		t.Fatalf("%q", b)
	}
	for i, flag := range []string{"-s", "-r", "-v", "-m"} {
		want, err := exec.Command("uname", flag).Output()
		if err != nil {
			t.Skip(err)
		}
		if got[i] != strings.TrimSpace(string(want)) {
			t.Errorf("uname %s: %q, want %q", flag, got[i], want)
		}
	}
	if n := systemUname(context.Background(), m, 64, 8); n != -wasi.EINVAL {
		t.Errorf("without room: %d, want EINVAL", n)
	}
}
