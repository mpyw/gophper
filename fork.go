//declscope:namespace engine

package gophper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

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
	// ctx is the run's. A fork may outlive the instance it came from, so its
	// own context is made from this one.
	ctx context.Context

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
//
//declscope:shared // the guest's imports call it
func (i *engineInstance) fork(ctx context.Context, m *base.Module) int32 {
	switch {
	case !i.processes.Allowed():
		return -wasi.EPERM
	case ctx.Err() != nil:
		return -wasi.EAGAIN
	}
	ctx, cancel := context.WithCancel(i.family.ctx)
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
	const wasmPage = 65536
	size, fresh := len(from.Memory), len(to.Memory)
	to.MaxMem = from.MaxMem
	if grow := (size - fresh) / wasmPage; grow > 0 && base.MemoryGrow(to, int32(grow)) < 0 {
		return to, errors.New("gophper: no memory for a copy of PHP")
	}
	// A script that once used much memory leaves a large one, mostly zeros.
	// One goroutine takes 80 ms for each GiB of it, and PHP waits for them.
	const chunk = 1 << 20
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 8, size/chunk+1) {
		wg.Go(func() {
			for {
				at := int(next.Add(chunk)) - chunk
				if at >= size {
					return
				}
				engineCopyPages(to.Memory, from.Memory, at, min(at+chunk, size), fresh)
			}
		})
	}
	wg.Wait()
	base.RestoreGlobals(to, base.SaveGlobals(from))
	return to, nil
}

// enginePage is a page of zeros.
var enginePage [4096]byte

// engineCopyPages copies the pages of from that differ, from at up to end.
// From fresh on, to has zeros that nobody has read. They stay that way where
// from has zeros too, since a page takes memory of the host once it is read.
func engineCopyPages(to, from []byte, at, end, fresh int) {
	for ; at < end; at += len(enginePage) {
		page := from[at : at+len(enginePage)]
		now := enginePage[:]
		if at < fresh {
			now = to[at : at+len(enginePage)]
		}
		if !bytes.Equal(now, page) {
			copy(to[at:], page)
		}
	}
}
