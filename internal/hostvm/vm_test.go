package hostvm

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// TestVMStop keeps the timer off after the run, even if it is set again,
// as a hard timeout firing at the end would.
func TestVMStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v := NewVM(ctx, cancel)
	v.SetTimeout(60)
	if v.timer == nil {
		t.Fatal("no timer")
	}
	timer := v.timer
	v.Stop()
	if timer.Stop() {
		t.Error("the timer was still running")
	}
	v.SetTimeout(60)
	if v.timer != nil {
		t.Error("a timer started after Stop")
	}
}

// vmTestMemory is a guest's memory that nothing else uses.
type vmTestMemory struct{ wasi.Memory }

func (m vmTestMemory) Access(f func(wasi.Memory)) { f(m.Memory) }

// newVMTest returns a VM with its flags at 1, 2 and 4 of the memory.
func newVMTest(t *testing.T) (*VM, wasi.Memory) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	mem := make(wasi.Memory, 64)
	mem.WriteUint32Le(32, 1)
	mem.WriteUint32Le(36, 2)
	mem.WriteUint32Le(40, 4)
	v := NewVM(ctx, cancel)
	if err := v.Attach(vmTestMemory{mem}, 32, 36, 40); err != nil {
		t.Fatal(err)
	}
	return v, mem
}

func TestVMAttach(t *testing.T) {
	v, _ := newVMTest(t)
	if v.vmInterrupt != 1 || v.timedOut != 2 || v.hardTimeout != 4 {
		t.Errorf("located %d, %d, %d", v.vmInterrupt, v.timedOut, v.hardTimeout)
	}
	mem := vmTestMemory{make(wasi.Memory, 8)}
	if err := NewVM(context.Background(), func() {}).Attach(mem, 0, 1<<20, 4); err == nil || !strings.Contains(err.Error(), "gophper_timed_out points outside memory") {
		t.Errorf("outside memory: %v", err)
	}
	// Flags outside the memory are dropped, as a broken guest could have them.
	mem.WriteUint32Le(0, 1<<20)
	v = NewVM(context.Background(), func() {})
	if err := v.Attach(mem, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	v.fire()
}

// TestVMFire raises the flags, and once more if the script has not seen
// the last timeout. A hard timeout arms the timer again.
func TestVMFire(t *testing.T) {
	v, mem := newVMTest(t)
	mem.WriteUint32Le(4, 30) // hard_timeout = 30
	intr := v.Interruption()
	v.fire()
	<-intr
	if mem[1] != 1 || mem[2] != 1 {
		t.Errorf("flags %v", mem[:3])
	}
	v.mu.Lock()
	armed := v.timer != nil
	v.mu.Unlock()
	if !armed {
		t.Error("the hard timeout was not armed")
	}
	// Not seen yet: raised again, and no timer is armed after it.
	v.SetTimeout(0)
	mem[1] = 0
	v.fire()
	if mem[1] != 1 || v.timer != nil {
		t.Errorf("flags %v, timer %v", mem[:3], v.timer)
	}
	// After Stop, the memory may be gone.
	v.Stop()
	mem[1] = 0
	v.Interrupt()
	if mem[1] != 0 {
		t.Error("wrote to the memory after Stop")
	}
}

func TestVMNanosleep(t *testing.T) {
	v, mem := newVMTest(t)
	// A pending signal returns at once, with the flag raised: Deliver may
	// not have raised it yet, and the guest checks right after.
	v.Pending = func() bool { return true }
	start := time.Now()
	v.Nanosleep(int64(time.Hour))
	if mem[1] != 1 {
		t.Error("returned for a signal with no interrupt flag raised")
	}
	v.Pending = nil
	// So does the end of the run.
	v.Cancel()
	v.Nanosleep(int64(time.Hour))
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("slept %s", d)
	}
}
