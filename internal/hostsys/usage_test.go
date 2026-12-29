//declscope:namespace system

package hostsys

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestSystemUsage(t *testing.T) {
	m := newGuest(t)
	micros := func() int64 {
		t.Helper()
		if errno := systemUsage(context.Background(), m, 0, 64); errno != 0 {
			t.Fatal(errno)
		}
		b, _ := m.Memory().Read(64, 16)
		return int64(binary.LittleEndian.Uint64(b) + binary.LittleEndian.Uint64(b[8:]))
	}
	before := micros()
	for start := time.Now(); micros()-before < 50_000; {
		if time.Since(start) > 10*time.Second {
			t.Fatal("a busy process uses no CPU time")
		}
	}
	if errno := systemUsage(context.Background(), m, 1, 64); errno != 0 {
		t.Errorf("of children: %d", errno)
	}
	if errno := systemUsage(context.Background(), m, 0, 0xfffffff0); errno != wasi.EINVAL {
		t.Errorf("outside of the memory: %d", errno)
	}
}
