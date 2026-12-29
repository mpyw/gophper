//declscope:namespace engine

package gophper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/mpyw/gophper-wasm/php"
	"github.com/mpyw/gophper-wasm/php/base"

	"github.com/mpyw/gophper/internal/hostproc"
	"github.com/mpyw/gophper/internal/hostvm"
	"github.com/mpyw/gophper/internal/wasi"
)

// engineFamily is the instance of one run, and those that pcntl_fork() made
// of it. The run lasts until the last of them ends.
type engineFamily struct {
	engine *Engine
	opts   Options

	forks sync.WaitGroup
	mu    sync.Mutex
	// live finds an instance by what WASI knows it as.
	live map[*base.WasiStubs]*engineInstance
	// errs are what went wrong in the forked instances.
	errs []error
}

// add makes i known, until remove.
func (f *engineFamily) add(i *engineInstance) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.live[i.wasi] = i
}

func (f *engineFamily) remove(i *engineInstance) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.live, i.wasi)
}

// raise is base.WASIConfig.TakeSignal: the SIGPIPE of a write that nobody
// reads.
func (f *engineFamily) raise(target base.SignalTarget, sig int32) (bool, error) {
	w, _ := target.(*base.WasiStubs)
	f.mu.Lock()
	i := f.live[w]
	f.mu.Unlock()
	return i != nil && i.signals.Raise(sig), nil
}

// forwardSignals delivers what arrives on ch until done is closed. A signal
// from the terminal reaches all of the family, as it does a process group.
// Any other is for the first instance, or for the rest once that has ended.
func (f *engineFamily) forwardSignals(first *engineInstance, ch <-chan os.Signal, done <-chan struct{}) {
	for {
		select {
		case sig := <-ch:
			n, ok := hostproc.ProcessSignalNumber(sig)
			if !ok {
				continue
			}
			f.mu.Lock()
			alone := f.live[first.wasi] != nil && !engineTerminalSignal(n)
			to := []*engineInstance{first}
			if !alone {
				to = to[:0]
				for _, i := range f.live {
					to = append(to, i)
				}
			}
			f.mu.Unlock()
			for _, i := range to {
				i.signals.Deliver(n)
			}
		case <-done:
			return
		}
	}
}

// engineTerminalSignal tells whether a terminal sends the signal: SIGHUP,
// SIGINT, SIGQUIT and SIGWINCH.
func engineTerminalSignal(sig int32) bool { return sig == 1 || sig == 2 || sig == 3 || sig == 28 }

// fork is the proc_fork host function. It starts a copy of the instance, and
// returns its PID or -errno.
func (i *engineInstance) fork(ctx context.Context, m *base.Module) int32 {
	switch {
	case !i.processes.Allowed():
		return -wasi.EPERM
	case i.fibers.suspended():
		// Its stack is a goroutine's, which has no copy.
		return -wasi.ENOTSUP
	case ctx.Err() != nil:
		return -wasi.EAGAIN
	}
	ctx, cancel := context.WithCancel(ctx)
	vm := hostvm.NewVM(ctx, cancel)
	c := &engineInstance{family: i.family, vm: vm, wasi: i.wasi.Fork(), signals: i.signals.Fork(vm), fibers: newFiberSet()}
	vm.Pending = c.signals.Pending
	c.sockets = i.sockets.Fork(vm)
	c.sockets.Descriptor = c.wasi.HostDescriptor
	c.processes = i.processes.Fork(vm, c.sockets, c.signals)
	c.processes.Descriptor = c.wasi.HostDescriptor
	c.tty = i.tty.Fork(vm)
	c.system = i.system.Fork(vm, c.wasi.HostDescriptor)
	c.ranges = i.ranges.Fork(c.wasi.HostDescriptor)
	c.ipc = i.ipc.Fork(vm, c.processes.PID())
	c.extensions = i.extensions.fork()
	c.functions = c.newFunctions(ctx, i.family.opts)
	c.functions.Begin()

	child, err := engineCopy(i.family.engine.newGuest(context.WithValue(ctx, engineInstanceKey{}, c), c.wasi, vm), m)
	if err == nil {
		err = guestAttach(child, vm)
	}
	if err != nil {
		cancel()
		c.processes.Exit(0)
		// The child has not run, so all that is left is to let go of what
		// it shares. ENOMEM is what PHP hears.
		_ = c.close()
		php.ReleaseMemory(child)
		return -wasi.ENOMEM
	}
	i.family.add(c)
	i.family.forks.Go(func() {
		defer cancel()
		defer php.ReleaseMemory(child)
		code, err := c.run(ctx, child, func(m *base.Module) int { return int(php.GophperForkChild(m)) })
		// A canceled run is the first instance's to report.
		if err != nil && ctx.Err() == nil {
			i.family.mu.Lock()
			i.family.errs = append(i.family.errs, fmt.Errorf("forked process %d: %w", c.processes.PID(), err))
			i.family.mu.Unlock()
		}
		status := int32(code&0xff) << 8
		if sig := c.signals.Terminated(); sig != 0 {
			status = sig
		} else if err != nil {
			status = 255 << 8 // What PHP exits with for a fatal error.
		}
		c.processes.Exit(status)
	})
	return c.processes.PID()
}

// engineCopy makes to, which has not started, what from is now: its memory
// and the end of its stack. to needs no copy of what is there already.
func engineCopy(to, from *base.Module) (*base.Module, error) {
	const page = 4096
	const wasmPage = 65536
	size := len(from.Memory)
	to.MaxMem = from.MaxMem
	if grow := (size - len(to.Memory)) / wasmPage; grow > 0 && base.MemoryGrow(to, int32(grow)) < 0 {
		return to, errors.New("gophper: no memory for a copy of PHP")
	}
	for at := 0; at < size; at += page {
		if a, b := to.Memory[at:at+page], from.Memory[at:at+page]; !bytes.Equal(a, b) {
			copy(a, b)
		}
	}
	base.RestoreGlobals(to, base.SaveGlobals(from))
	return to, nil
}
