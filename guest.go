package gophper

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"

	phpwasm "github.com/mpyw/gophper-wasm"
	"github.com/mpyw/gophper-wasm/php"
	"github.com/mpyw/gophper-wasm/php/base"

	"github.com/mpyw/gophper/internal/hostvm"
	"github.com/mpyw/gophper/internal/wasi"
)

// guestCall returns the host function called name. A function of another
// type is a bug in this package, which every engine would hit.
func guestCall[F any](x wasi.Exports, name string) F {
	f, ok := x[name].(F)
	if !ok {
		panic(fmt.Sprintf("gophper: host function %s is %T, not %T", name, x[name], f))
	}
	return f
}

// guestNew makes a fresh PHP, which has not started. ctx carries the
// engineInstance.
//
//declscope:shared // an Engine keeps one
type guestNew func(ctx context.Context, w *base.WasiStubs, vm *hostvm.VM) *base.Module

// guestNewWith returns the guestNew of an engine with these host functions.
//
//declscope:shared // NewEngine calls it once
func guestNewWith(host wasi.Exports) guestNew {
	calls := newGuestCalls(host)
	return func(ctx context.Context, w *base.WasiStubs, vm *hostvm.VM) *base.Module {
		return php.NewWithWASI(guestWASI{w, vm}, &guestImports{calls, ctx, engineInstanceFrom(ctx)})
	}
}

// guestAttach gives vm the memory and the interrupt flags of PHP.
//
//declscope:shared // engine.go calls it before PHP starts
func guestAttach(m *base.Module, vm *hostvm.VM) error {
	f := phpwasm.FlagsOf(m)
	return vm.Attach(guestModule{m}, f.VMInterrupt, f.TimedOut, f.HardTimeout)
}

// guestImports are the host functions of one run.
type guestImports struct {
	*guestCalls
	// ctx carries the engineInstance.
	ctx  context.Context
	inst *engineInstance
}

// guestModule is the running PHP, as host functions see it.
type guestModule struct{ m *base.Module }

func (g guestModule) Memory() wasi.Memory { return g.m.Memory }

// Access implements hostvm.Memory.
func (g guestModule) Access(f func(wasi.Memory)) {
	base.AccessMemory(g.m, func(b []byte) { f(b) })
}

// guestWASI is WASI for PHP. Its sleeps end at an interrupt.
type guestWASI struct {
	*base.WasiStubs
	vm *hostvm.VM
}

// Poll_oneoff sleeps through the VM when it waits for nothing but a clock,
// as sleep() and usleep() in PHP do.
func (g guestWASI) Poll_oneoff(m *base.Module, in, out, n, nevents int32) int32 {
	const (
		subscriptionSize = 48
		eventSize        = 32
		absolute         = 1
	)
	mem := wasi.Memory(m.Memory)
	subs, ok := mem.Read(uint32(in), uint32(n)*subscriptionSize)
	events, ok2 := mem.Read(uint32(out), uint32(n)*eventSize)
	if !ok || !ok2 || n != 1 || subs[8] != 0 || binary.LittleEndian.Uint16(subs[40:])&absolute != 0 {
		return g.WasiStubs.Poll_oneoff(m, in, out, n, nevents)
	}
	g.vm.Nanosleep(int64(min(binary.LittleEndian.Uint64(subs[24:]), math.MaxInt64)))
	clear(events)
	copy(events, subs[:8])
	mem.WriteUint32Le(uint32(nevents), 1)
	return 0
}
