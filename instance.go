//declscope:namespace engine

package gophper

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mpyw/gophper-wasm/php/base"

	"github.com/mpyw/gophper/internal/hostfn"
	"github.com/mpyw/gophper/internal/hostipc"
	"github.com/mpyw/gophper/internal/hostnet"
	"github.com/mpyw/gophper/internal/hostproc"
	"github.com/mpyw/gophper/internal/hostsig"
	"github.com/mpyw/gophper/internal/hostsys"
	"github.com/mpyw/gophper/internal/hosttty"
	"github.com/mpyw/gophper/internal/hostvm"
)

// engineInstance is the host side of one running PHP instance: the state
// of each package of host functions. The VM is the wasi.Run they share.
//
//declscope:shared // the guest's imports call it
type engineInstance struct {
	//declscope:private
	family *engineFamily
	//declscope:private
	wasi *base.WasiStubs
	//declscope:private
	vm *hostvm.VM
	//declscope:private
	signals *hostsig.Signals
	//declscope:private
	sockets *hostnet.Sockets
	//declscope:private
	processes *hostproc.Processes
	//declscope:private
	system *hostsys.System
	//declscope:private
	ranges *hostsys.Range
	//declscope:private
	tty *hosttty.TTY
	//declscope:private
	ipc *hostipc.IPC
	//declscope:private
	functions *hostfn.Session
	// extensions is what functions runs.
	//declscope:private
	extensions *extensionRun
	fibers     *fiberSet
}

func newEngineInstance(ctx context.Context, cancel context.CancelFunc, binDir string, family *engineFamily, w *base.WasiStubs, extensions *extensionSet, create *hostsys.SystemCreate) *engineInstance {
	opts := family.opts
	vm := hostvm.NewVM(ctx, cancel)
	inst := &engineInstance{family: family, wasi: w, vm: vm, signals: hostsig.NewSignals(vm), fibers: newFiberSet()}
	vm.Pending = inst.signals.Pending
	hostPath := opts.HostPath
	if hostPath == nil {
		hostPath = func(string) (string, bool, bool) { return "", false, false }
	}
	inst.sockets = hostnet.NewSockets(vm, hostnet.SocketsHostPath(hostPath), opts.Network)
	inst.sockets.Descriptor = w.HostDescriptor
	inst.processes = hostproc.NewProcesses(vm, inst.sockets, opts.Processes, hostPath, binDir, opts.Stdin, opts.Stdout, opts.Stderr)
	inst.processes.Descriptor = w.HostDescriptor
	inst.processes.Signals = inst.signals
	inst.tty = hosttty.NewTTY(vm, [3]any{opts.Stdin, opts.Stdout, opts.Stderr})
	inst.system = hostsys.NewSystem(vm, hostPath, w.HostDescriptor, [3]any{opts.Stdin, opts.Stdout, opts.Stderr}, create)
	inst.ranges = hostsys.NewRange(hostPath, w.HostDescriptor)
	// Objects of System V IPC outlive the run, for others to use. That is
	// for a script that may do so on the host too, with a process.
	var namespace *hostipc.Namespace
	if opts.Processes {
		namespace = hostipc.SharedNamespace
	}
	inst.ipc = hostipc.NewIPC(vm, namespace)
	inst.extensions = &extensionRun{set: extensions}
	inst.functions = inst.newFunctions(ctx, opts)
	return inst
}

// newFunctions returns the session that runs i.extensions.
func (i *engineInstance) newFunctions(ctx context.Context, opts Options) *hostfn.Session {
	current := func() context.Context { return ctx }
	if opts.RequestContext != nil {
		current = opts.RequestContext
	}
	return hostfn.NewSession(i.extensions, current, i.vm.TimedOut, engineFunctionGrace)
}

// close lets go of all that the instance has, once PHP has ended.
func (i *engineInstance) close() error {
	i.vm.Stop()
	i.signals.Stop()
	err := i.functions.Close()
	if err != nil {
		err = fmt.Errorf("php: %w", err)
	}
	i.system.Close()
	i.tty.Close()
	i.ipc.Close()
	i.sockets.Close()
	err = errors.Join(err, i.wasi.CloseAll())
	i.ranges.Close() // After the files: see hostsys.Range.Close.
	return err
}

// engineFunctionGrace is how long a Go function may go on once its context
// is canceled. It is PHP's default hard_timeout.
const engineFunctionGrace = 2 * time.Second

type engineInstanceKey struct{}

// engineInstanceFrom returns the instance a host call comes from.
//
//declscope:shared // the guest's imports call it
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
