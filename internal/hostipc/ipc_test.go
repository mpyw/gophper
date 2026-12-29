package hostipc

import (
	"context"
	"os"
	"testing"
	"testing/synctest"

	"github.com/mpyw/gophper/internal/wasi"
)

// ipcExport returns a host function by its name and type.
func ipcExport[F any](t *testing.T, b wasi.Exports, name string) F {
	t.Helper()
	f, ok := b[name].(F)
	if !ok {
		t.Fatalf("%s is %T, not %T", name, b[name], f)
	}
	return f
}

// TestExportIPC calls each host function once, with the types that
// guest_imports.go expects.
func TestExportIPC(t *testing.T) {
	g := newGuest(t, nil)
	b := wasi.Exports{}
	ExportIPC(b, func(context.Context) *IPC { return g.IPC })
	ctx := context.Background()

	seg := ipcExport[func(context.Context, int32, int64, int32) int32](t, b, "shm_get")(ctx, 1, 8, ipcCreate|0o600)
	h := ipcExport[func(context.Context, wasi.Module, int32, int32, uint32) int32](t, b, "shm_attach")(ctx, g.mem, seg, 0, guestOut)
	lock := ipcExport[func(context.Context, int32, int32) int32](t, b, "shm_lock")
	type copying = func(context.Context, wasi.Module, int32, int64, uint32, uint32) int32
	copy(g.mem[guestData:], "abc")
	g.is("shm_lock", lock(ctx, h, 1), 0)
	g.is("shm_write", ipcExport[copying](t, b, "shm_write")(ctx, g.mem, h, 0, guestData, 3), 0)
	g.is("shm_read", ipcExport[copying](t, b, "shm_read")(ctx, g.mem, h, 1, guestData, 2), 0)
	if got := string(g.mem[guestData : guestData+3]); got != "bcc" {
		t.Errorf("read %q", got)
	}
	g.is("shm_lock off", lock(ctx, h, 0), 0)
	g.is("shm_detach", ipcExport[func(context.Context, int32) int32](t, b, "shm_detach")(ctx, h), 0)

	set := ipcExport[func(context.Context, int32, int32, int32) int32](t, b, "sem_get")(ctx, 1, 3, ipcCreate|0o600)
	copy(g.mem[guestData:], []byte{1, 0, 2, 0, 0, 0})
	g.is("sem_op", ipcExport[func(context.Context, wasi.Module, int32, uint32, uint32) int32](t, b, "sem_op")(ctx, g.mem, set, guestData, 1), 0)
	g.is("sem_ctl", ipcExport[func(context.Context, wasi.Module, int32, int32, int32, int32) int32](t, b, "sem_ctl")(ctx, g.mem, set, 1, semGetValue, 0), 2)

	q := ipcExport[func(context.Context, int32, int32) int32](t, b, "msg_get")(ctx, 1, ipcCreate|0o600)
	copy(g.mem[guestData:], "\x01\x00\x00\x00\x00\x00\x00\x00hi")
	g.is("msg_send", ipcExport[func(context.Context, wasi.Module, int32, uint32, uint32, int32) int32](t, b, "msg_send")(ctx, g.mem, q, guestData, 2, 0), 0)
	g.is("msg_receive", ipcExport[func(context.Context, wasi.Module, int32, uint32, uint32, int64, int32) int32](t, b, "msg_receive")(ctx, g.mem, q, guestData, 9, 0, 0), 2)

	g.is("ipc_set", ipcExport[func(context.Context, int32, int32, int32, int32, int32, int64) int32](t, b, "ipc_set")(ctx, namespaceQueue, q, -2, 6, 0o640, 100), 0)
	g.is("ipc_stat", ipcExport[func(context.Context, wasi.Module, int32, int32, uint32) int32](t, b, "ipc_stat")(ctx, g.mem, namespaceQueue, q, guestOut), 0)
	if f := g.fields(namespaceQueue, q, 12); f[1] != 1<<32-2 || f[2] != 6 || f[5] != 0o640 || f[11] != 100 {
		t.Errorf("fields %v", f)
	}
	g.is("ipc_remove", ipcExport[func(context.Context, int32, int32) int32](t, b, "ipc_remove")(ctx, namespaceQueue, q), 0)
	if len(b) != 15 {
		t.Errorf("%d host functions, and 15 tested", len(b))
	}
}

func TestIPCControlErrors(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	g, other := newGuest(t, ns), newGuest(t, ns)
	other.who = permissionUser{uid: 7, gid: 7}
	id := g.msgGet(1, ipcCreate|0o600)

	g.is("stat of nothing", g.stat(g.mem, namespaceQueue, 99, guestOut), wasi.EINVAL)
	g.is("stat outside memory", g.stat(g.mem, namespaceQueue, id, uint32(len(g.mem))-8), errnoEFAULT)
	other.is("stat", other.stat(other.mem, namespaceQueue, id, guestOut), wasi.EACCES)
	g.is("set of nothing", g.set(namespaceQueue, 99, 0, 0, 0, 0), wasi.EINVAL)
	other.is("set", other.set(namespaceQueue, id, 7, 7, 0o666, 1), wasi.EPERM)
	g.is("a longer queue", g.set(namespaceQueue, id, 1000, 1000, 0o600, msgQueueBytes+1), wasi.EPERM)
	g.is("a negative one", g.set(namespaceQueue, id, 1000, 1000, 0o600, -1), wasi.EPERM)
	g.is("remove nothing", g.remove(namespaceQueue, 99), wasi.EINVAL)
	other.is("remove", other.remove(namespaceQueue, id), wasi.EPERM)
	other.who = permissionUser{}
	other.is("root sets a longer queue", other.set(namespaceQueue, id, 7, 7, 0o1666, msgQueueBytes+1), 0)
	if f := g.fields(namespaceQueue, id, 12); f[5] != 0o666 || f[11] != msgQueueBytes+1 {
		t.Errorf("fields %v", f)
	}
	g.is("the creator removes", g.remove(namespaceQueue, id), 0)
}

func TestIPCBlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGuest(t, nil)
		id := g.semGet(1, 1, ipcCreate|0o600)
		acquire := func() int32 { return g.op(id, 0, -1, 0) }

		done := g.async(acquire)
		close(g.intr)
		g.is("interrupted", <-done, wasi.EINTR)
		g.intr = make(chan struct{})

		done = g.async(acquire)
		g.cancel()
		g.is("after the run", <-done, wasi.EIO)
		close(g.intr)
		g.is("canceled and interrupted", acquire(), wasi.EIO)

		g.is("release", g.op(id, 0, 1, 0), 0)
		g.values(id, 1)
		g.is("does not wait", acquire(), 0)
	})
}

// TestIPCBlockDone keeps the result of a call that was done as the interrupt
// came.
func TestIPCBlockDone(t *testing.T) {
	g := newGuest(t, nil)
	close(g.intr)
	for range 50 {
		w := &ipcWait{done: make(chan struct{})}
		w.finish(errnoEIDRM)
		g.ns.mu.Lock()
		g.is("done", g.block(w, func() { t.Error("left the queue") }), errnoEIDRM)
		g.ns.mu.Unlock()
	}
}

func TestIPCClose(t *testing.T) {
	ns := newIPCNamespace(100)
	a, b := newGuest(t, ns), newGuest(t, ns)
	seg := a.shmGet(1, 100, ipcCreate|0o600)
	h := a.attach(seg, 0)
	a.is("lock", a.shmLock(h, true), 0)
	a.is("remove", a.remove(namespaceSegment, seg), 0)
	set := a.semGet(1, 2, ipcCreate|0o600)
	a.is("take", a.op(set, 0, 3, int(semUndo), 1, 2, 0), 0)
	a.Close()
	b.values(set, 0, 2)
	b.is("the segment", b.shmAttach(b.mem, seg, 0, guestOut), -wasi.EINVAL)
	if ns.memory != 100 {
		t.Errorf("%d bytes left, want 100", ns.memory)
	}
	a.Close() // Again changes nothing.
	b.values(set, 0, 2)
}

func TestIPCFork(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	parent := newGuest(t, ns)
	seg := parent.shmGet(1, 10, ipcCreate|0o600)
	h := parent.attach(seg, 0)
	set := parent.semGet(1, 1, ipcCreate|0o600)
	parent.is("up", parent.op(set, 0, 1, int(semUndo)), 0)

	child := newGuest(t, ns)
	child.Close()
	child.IPC = parent.Fork(child, 4242)
	if n := parent.fields(namespaceSegment, seg, 13)[12]; n != 2 {
		t.Errorf("attached %d times, want 2", n)
	}
	child.is("write", child.put(h, 0, "child"), 0)
	if got := parent.text(h, 0, 5); got != "child" {
		t.Errorf("the parent read %q", got)
	}
	if next := child.attach(seg, 0); next == h {
		t.Error("the child's handle was used again")
	}
	child.is("up", child.op(set, 0, 1, 0), 0)
	child.is("pid", child.semCtl(child.mem, set, 0, semGetPID, 0), 4242)
	child.Close()
	parent.values(set, 2)
	parent.is("still attached", parent.put(h, 0, "p"), 0)
	parent.Close()
	last := newGuest(t, ns)
	last.values(set, 1)
	last.is("pid", last.semCtl(last.mem, set, 0, semGetPID, 0), int32(os.Getpid()))
}
