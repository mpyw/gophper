// Package hostvm is the host side of one PHP instance's virtual machine:
// its linear memory, the interrupt flags php-src checks, and the timer of
// max_execution_time.
//
// php-src arms that timer with setitimer(2), and its signal handler sets
// EG(timed_out) and EG(vm_interrupt). The VM then raises "Maximum execution
// time exceeded" at its next interrupt check. WASI has neither.
// gophper-wasm's patches/0004 calls the host's set_timeout instead, and the
// timer writes the same flags into linear memory.
//
// The timer writes from its own goroutine, while the module may be growing
// its memory. So it writes through Memory, which keeps the two apart.
//
// A script blocked inside an internal function, other than sleep and
// sockets, stops only when that function returns.
package hostvm

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// Memory is a linear memory that a goroutine other than the guest's can
// use while the guest runs. Access keeps the memory from growing or moving
// until f returns.
type Memory interface {
	Access(f func(wasi.Memory))
}

// VM is one instance's machine. It implements wasi.Run.
type VM struct {
	ctx    context.Context
	cancel context.CancelFunc

	// Pending reports whether a signal waits for the guest. Nanosleep
	// returns at once then. Nil means none ever does.
	Pending func() bool

	// memory is nil before Attach and after Stop: the end of the run
	// releases it, and a late timer must not touch it then.
	memoryMu sync.Mutex
	memory   Memory
	// Addresses of EG(vm_interrupt), EG(timed_out) and EG(hard_timeout).
	vmInterrupt, timedOut, hardTimeout uint32

	mu    sync.Mutex
	timer *time.Timer
	// timeout is closed when timer fires, and replaced with it.
	timeout chan struct{}
	// stopped keeps a timer that is firing from arming the next one.
	stopped bool
	// interrupted is closed by the next interrupt, then replaced.
	interrupted chan struct{}
}

// NewVM returns the machine for one run. cancel ends it.
func NewVM(ctx context.Context, cancel context.CancelFunc) *VM {
	return &VM{ctx: ctx, cancel: cancel, interrupted: make(chan struct{}), timeout: make(chan struct{})}
}

// ExportVM adds set_timeout and yield to b. from returns the VM a call
// comes from, or nil.
func ExportVM(b wasi.Exports, from func(context.Context) *VM) {
	// Go never preempts the translated code, which is assembly, so a loop
	// that calls nothing else would hold off the stop-the-world GC, and
	// every other goroutine with it. The guest calls yield every so often (gophper-wasm's
	// patches/0014), so that the scheduler can stop this goroutine.
	b["yield"] = func(context.Context) { runtime.Gosched() }
	b["set_timeout"] = func(ctx context.Context, seconds int32) {
		if v := from(ctx); v != nil {
			v.SetTimeout(seconds)
		}
	}
}

// Attach gives the VM the module's memory, and the addresses of the pointers
// to the interrupt flags. gophper-wasm's ABI.md describes them.
func (v *VM) Attach(m Memory, vmInterrupt, timedOut, hardTimeout uint32) error {
	var err error
	m.Access(func(mem wasi.Memory) {
		for _, p := range []struct {
			name string
			at   uint32
			flag *uint32
		}{
			{"gophper_vm_interrupt", vmInterrupt, &v.vmInterrupt},
			{"gophper_timed_out", timedOut, &v.timedOut},
			{"gophper_hard_timeout", hardTimeout, &v.hardTimeout},
		} {
			var ok bool
			if *p.flag, ok = mem.ReadUint32Le(p.at); !ok {
				err = fmt.Errorf("%s points outside memory", p.name)
				return
			}
		}
	})
	if err != nil {
		return err
	}
	v.memoryMu.Lock()
	defer v.memoryMu.Unlock()
	v.memory = m
	return nil
}

// access runs f on the guest's memory, unless there is none.
func (v *VM) access(f func(wasi.Memory)) {
	v.memoryMu.Lock()
	defer v.memoryMu.Unlock()
	if v.memory != nil {
		v.memory.Access(f)
	}
}

func (v *VM) raise(flag uint32) {
	v.access(func(m wasi.Memory) { m.Write(flag, []byte{1}) })
}

// Context implements wasi.Run.
func (v *VM) Context() context.Context { return v.ctx }

// Interruption implements wasi.Run.
func (v *VM) Interruption() <-chan struct{} {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.interrupted
}

// Cancel ends the run.
func (v *VM) Cancel() { v.cancel() }

// TimedOut returns a channel that is closed when the timer now set fires.
func (v *VM) TimedOut() <-chan struct{} {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.timeout
}

// SetTimeout replaces the timer. Zero cancels it.
func (v *VM) SetTimeout(seconds int32) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.timer != nil {
		v.timer.Stop()
		v.timer = nil
	}
	select {
	case <-v.timeout:
		v.timeout = make(chan struct{})
	default:
	}
	if seconds > 0 && !v.stopped {
		v.timer = time.AfterFunc(time.Duration(seconds)*time.Second, v.fire)
	}
}

// Stop cancels the timer for good, and lets go of the memory, at the end of
// the run.
func (v *VM) Stop() {
	v.mu.Lock()
	v.stopped = true
	v.mu.Unlock()
	v.SetTimeout(0)
	v.memoryMu.Lock()
	defer v.memoryMu.Unlock()
	v.memory = nil
}

// fire does what zend_timeout_handler() does for a non-ZTS build.
func (v *VM) fire() {
	v.mu.Lock()
	select {
	case <-v.timeout:
	default:
		close(v.timeout)
	}
	v.mu.Unlock()
	var seen byte
	var hard uint32
	v.access(func(m wasi.Memory) {
		if b, ok := m.Read(v.timedOut, 1); ok {
			seen = b[0]
		}
		hard, _ = m.ReadUint32Le(v.hardTimeout)
	})
	if seen != 0 {
		// The script has not reached an interrupt check since the last
		// timeout. php-src exits with 124 here. A host cannot stop wasm code
		// from outside, so the flags are raised once more and kept.
		v.Interrupt()
		return
	}
	v.Interrupt()
	if hard > 0 {
		v.SetTimeout(int32(hard))
	}
}

// Interrupt makes the VM raise "Maximum execution time exceeded" at its
// next check.
func (v *VM) Interrupt() {
	v.raise(v.timedOut)
	v.Wake()
}

// Wake makes the VM call zend_interrupt_function at its next check, and
// cuts blocking host calls short, as a signal would.
func (v *VM) Wake() {
	v.raise(v.vmInterrupt)
	v.mu.Lock()
	close(v.interrupted)
	v.interrupted = make(chan struct{})
	v.mu.Unlock()
}

// InterruptUntil raises interrupts until done is closed. One interrupt can
// be lost: php_request_startup() clears the flags, so a cancel that arrives
// before it would leave a script running forever.
func (v *VM) InterruptUntil(done <-chan struct{}) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		v.Interrupt()
		select {
		case <-done:
			return
		case <-t.C:
		}
	}
}

// Nanosleep sleeps like nanosleep(2), but returns early on an interrupt or
// when the run's context is done. Without it, usleep() in PHP blocks inside
// the host call, and a timeout waits for the sleep to end.
func (v *VM) Nanosleep(ns int64) {
	// Taken before sleeping, so an earlier interrupt does not cut this one short.
	intr := v.Interruption()
	// A signal that arrived just before is not in intr. The guest takes it
	// at its next interrupt check, so sleeping now would delay its handler.
	// Deliver marks it pending before it raises the flag, so the flag is
	// raised here too: the check right after this call must not miss it,
	// as a script that ends there never checks again.
	if v.Pending != nil && v.Pending() {
		v.raise(v.vmInterrupt)
		return
	}
	t := time.NewTimer(time.Duration(ns))
	defer t.Stop()
	select {
	case <-t.C:
	case <-intr:
	case <-v.ctx.Done():
	}
}
