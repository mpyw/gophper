//declscope:namespace engine

package gophper

import (
	"context"
	"os"
	"time"

	"github.com/mpyw/gophper/internal/hostfn"
	"github.com/mpyw/gophper/internal/hostnet"
	"github.com/mpyw/gophper/internal/hostproc"
	"github.com/mpyw/gophper/internal/hostsig"
	"github.com/mpyw/gophper/internal/hostsys"
	"github.com/mpyw/gophper/internal/hostvm"
)

// engineInstance is the host side of one running PHP instance: the state
// of each package of host functions. The VM is the wasi.Run they share.
type engineInstance struct {
	vm        *hostvm.VM
	signals   *hostsig.Signals
	sockets   *hostnet.Sockets
	processes *hostproc.Processes
	system    *hostsys.System
	functions *hostfn.Session
	// extensions is what functions runs.
	extensions *extensionRun
}

func newEngineInstance(ctx context.Context, cancel context.CancelFunc, binDir string, opts Options, extensions *extensionSet) *engineInstance {
	vm := hostvm.NewVM(ctx, cancel)
	inst := &engineInstance{vm: vm, signals: hostsig.NewSignals(vm)}
	vm.Pending = inst.signals.Pending
	hostPath := opts.HostPath
	if hostPath == nil {
		hostPath = func(string) (string, bool, bool) { return "", false, false }
	}
	inst.sockets = hostnet.NewSockets(vm, hostnet.SocketsHostPath(hostPath), opts.Network)
	inst.processes = hostproc.NewProcesses(vm, inst.sockets, opts.Processes, hostPath, binDir, opts.Stdin, opts.Stdout, opts.Stderr)
	inst.system = hostsys.NewSystem(vm, hostPath)
	current := func() context.Context { return ctx }
	if opts.RequestContext != nil {
		current = opts.RequestContext
	}
	inst.extensions = &extensionRun{set: extensions}
	inst.functions = hostfn.NewSession(inst.extensions, current, vm.TimedOut, engineFunctionGrace)
	return inst
}

// engineFunctionGrace is how long a Go function may go on once its context
// is canceled. It is PHP's default hard_timeout.
const engineFunctionGrace = 2 * time.Second

type engineInstanceKey struct{}

// engineInstanceFrom returns the instance a host call comes from.
func engineInstanceFrom(ctx context.Context) *engineInstance {
	inst, _ := ctx.Value(engineInstanceKey{}).(*engineInstance)
	return inst
}

// engineFrom returns a function that finds one part of the instance a host
// call comes from, or the zero value outside any.
func engineFrom[T any](part func(*engineInstance) T) func(context.Context) T {
	return func(ctx context.Context) T {
		if inst := engineInstanceFrom(ctx); inst != nil {
			return part(inst)
		}
		var zero T
		return zero
	}
}

// forwardSignals delivers what arrives on ch until done is closed.
func (i *engineInstance) forwardSignals(ch <-chan os.Signal, done <-chan struct{}) {
	for {
		select {
		case sig := <-ch:
			if n, ok := hostproc.ProcessSignalNumber(sig); ok {
				i.signals.Deliver(n)
			}
		case <-done:
			return
		}
	}
}
