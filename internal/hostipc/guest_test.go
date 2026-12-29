package hostipc

import (
	"context"
	"encoding/binary"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/mpyw/gophper/internal/wasi"
)

// guest is one instance, with the memory it calls from.
//
//declscope:shared // every test
type guest struct {
	*IPC
	mem    wasi.Memory
	intr   chan struct{}
	cancel context.CancelFunc
	//declscope:private
	t *testing.T
	//declscope:private
	ctx context.Context
}

func (g *guest) Context() context.Context      { return g.ctx }
func (g *guest) Interruption() <-chan struct{} { return g.intr }

// Places in a guest's memory.
//
//declscope:shared // every test
const (
	guestOut  = 0   // what a call writes besides its result
	guestData = 256 // what it reads, or the text of a message
)

// newGuest returns an instance that is user 1000, group 1000.
//
//declscope:shared // every test
func newGuest(t *testing.T, ns *Namespace) *guest {
	t.Helper()
	g := &guest{t: t, mem: make(wasi.Memory, 1<<17), intr: make(chan struct{})}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	g.IPC = NewIPC(g, ns)
	g.who = permissionUser{uid: 1000, gid: 1000}
	t.Cleanup(func() {
		g.cancel()
		g.Close()
	})
	return g
}

// is fails the test unless a call returned want.
//
//declscope:shared // every test
func (g *guest) is(what string, got, want int32) {
	g.t.Helper()
	if got != want {
		g.t.Errorf("%s: %d, want %d", what, got, want)
	}
}

// fields returns what ipc_stat reports.
//
//declscope:shared // every test
func (g *guest) fields(kind, id int32, n int) []int64 {
	g.t.Helper()
	g.is("stat", g.stat(g.mem, kind, id, guestOut), 0)
	out := make([]int64, n)
	for i := range out {
		out[i] = int64(binary.LittleEndian.Uint64(g.mem[guestOut+i*8:]))
	}
	return out
}

// async runs a call that must block, and returns where its result comes.
//
//declscope:shared // sem_test.go, msg_test.go and ipc_test.go
func (g *guest) async(call func() int32) <-chan int32 {
	g.t.Helper()
	done := make(chan int32, 1)
	go func() { done <- call() }()
	synctest.Wait()
	select {
	case r := <-done:
		g.t.Fatalf("the call returned %d, and did not block", r)
	default:
	}
	return done
}

// attach returns a handle.
//
//declscope:shared // ipc_test.go and shm_test.go
func (g *guest) attach(id, flags int32) int32 {
	g.t.Helper()
	h := g.shmAttach(g.mem, id, flags, guestOut)
	if h < 0 {
		g.t.Fatalf("attach: errno %d", -h)
	}
	return h
}

// put writes text to a segment.
//
//declscope:shared // ipc_test.go and shm_test.go
func (g *guest) put(h int32, offset int64, text string) int32 {
	copy(g.mem[guestData:], text)
	return g.shmWrite(g.mem, h, offset, guestData, uint32(len(text)))
}

// text reads n bytes of a segment.
//
//declscope:shared // ipc_test.go and shm_test.go
func (g *guest) text(h int32, offset int64, n uint32) string {
	g.t.Helper()
	g.is("read", g.shmRead(g.mem, h, offset, guestData, n), 0)
	return string(g.mem[guestData : guestData+n])
}

// op runs semop on triples of num, op and flags.
//
//declscope:shared // ipc_test.go and sem_test.go
func (g *guest) op(id int32, ops ...int) int32 {
	for i, v := range ops {
		binary.LittleEndian.PutUint16(g.mem[guestData+i*2:], uint16(v))
	}
	return g.semOp(g.mem, id, guestData, uint32(len(ops)/3))
}

// values returns those of a set.
//
//declscope:shared // ipc_test.go and sem_test.go
func (g *guest) values(id int32, want ...int32) {
	g.t.Helper()
	got := make([]int32, len(want))
	for i := range got {
		got[i] = g.semCtl(g.mem, id, int32(i), semGetValue, 0)
	}
	if !slices.Equal(got, want) {
		g.t.Errorf("values %v, want %v", got, want)
	}
}

//declscope:shared // ipc_test.go and msg_test.go
func (g *guest) send(id int32, kind int64, text string, flags int32) int32 {
	binary.LittleEndian.PutUint64(g.mem[guestData:], uint64(kind))
	copy(g.mem[guestData+8:], text)
	return g.msgSend(g.mem, id, guestData, uint32(len(text)), flags)
}

// receive returns errno and the message.
//
//declscope:shared // msg_test.go
func (g *guest) receive(id int32, size uint32, kind int64, flags int32) (int32, int64, string) {
	n := g.msgReceive(g.mem, id, guestData, size, kind, flags)
	if n < 0 {
		return -n, 0, ""
	}
	return 0, int64(binary.LittleEndian.Uint64(g.mem[guestData:])), string(g.mem[guestData+8 : guestData+8+n])
}
