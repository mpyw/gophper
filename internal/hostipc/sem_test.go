package hostipc

import (
	"encoding/binary"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestSemGet(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	g := newGuest(t, ns)
	id := g.semGet(1, 3, ipcCreate|0o600)
	for _, tt := range []struct {
		name string
		key  int32
		n    int32
		want int32
	}{
		{"existing", 1, 0, id},
		{"existing, fewer", 1, 2, id},
		{"existing, more", 1, 4, -wasi.EINVAL},
		{"none", 2, 0, -wasi.EINVAL},
		{"negative", 2, -1, -wasi.EINVAL},
		{"too many", 2, semPerSet + 1, -wasi.EINVAL},
	} {
		g.is(tt.name, g.semGet(tt.key, tt.n, ipcCreate|0o600), tt.want)
	}
	ns.semaphores = semTotal - 1
	g.is("too many in all", g.semGet(2, 2, ipcCreate|0o600), -errnoENOSPC)
	g.is("the last one", g.semGet(2, 1, ipcCreate|0o600), id+1)
	g.is("remove", g.remove(namespaceSet, id), 0)
	if ns.semaphores != semTotal-3 {
		t.Errorf("%d semaphores", ns.semaphores)
	}
}

func TestSemOp(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	g, other := newGuest(t, ns), newGuest(t, ns)
	other.who = permissionUser{uid: 7, gid: 7}
	id := g.semGet(1, 2, ipcCreate|0o604)
	nowait, undo := int(ipcNowait), int(semUndo)
	for _, tt := range []struct {
		name string
		ops  []int
		want int32
		a, b int32
	}{
		{"up", []int{0, 2, 0}, 0, 2, 0},
		{"none", nil, wasi.EINVAL, 2, 0},
		{"no such semaphore", []int{2, 1, 0}, errnoEFBIG, 2, 0},
		{"would block", []int{0, -3, nowait}, wasi.EAGAIN, 2, 0},
		{"zero would block", []int{0, 0, nowait}, wasi.EAGAIN, 2, 0},
		{"all or nothing", []int{0, -1, 0, 1, -1, nowait}, wasi.EAGAIN, 2, 0},
		{"in order", []int{0, -2, 0, 0, 0, 0, 0, 1, 0, 1, 5, 0}, 0, 1, 5},
		{"over the maximum", []int{0, semMax, 0}, errnoERANGE, 1, 5},
		{"up to the maximum", []int{0, semMax - 1, undo}, 0, semMax, 5},
		{"down again", []int{0, -semMax, 0}, 0, 0, 5},
		{"too much to undo", []int{0, 3, undo}, errnoERANGE, 0, 5},
	} {
		g.is(tt.name, g.op(id, tt.ops...), tt.want)
		g.values(id, tt.a, tt.b)
	}
	g.is("no such set", g.op(99, 0, 1, 0), wasi.EINVAL)
	g.is("too many", g.semOp(g.mem, id, guestData, semOps+1), errnoE2BIG)
	g.is("outside memory", g.semOp(g.mem, id, uint32(len(g.mem))-5, 1), errnoEFAULT)
	other.is("may read", other.op(id, 0, 0, 0), 0)
	other.is("may not change", other.op(id, 0, 1, 0), wasi.EACCES)
}

func TestSemOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ns := newIPCNamespace(ipcNamespaceMemory)
		a, b, c, z := newGuest(t, ns), newGuest(t, ns), newGuest(t, ns), newGuest(t, ns)
		id := a.semGet(1, 1, ipcCreate|0o600)
		two := b.async(func() int32 { return b.op(id, 0, -2, 0) })
		one := c.async(func() int32 { return c.op(id, 0, -1, 0) })
		a.is("waiting for more", a.semCtl(a.mem, id, 0, semGetNCnt, 0), 2)
		a.is("waiting for zero", a.semCtl(a.mem, id, 0, semGetZCnt, 0), 0)

		// 1 is enough for c only.
		a.is("up", a.op(id, 0, 1, 0), 0)
		a.is("c", <-one, 0)
		a.is("waiting for more", a.semCtl(a.mem, id, 0, semGetNCnt, 0), 1)
		// b gets it before a can take it back.
		a.is("up", a.op(id, 0, 2, 0), 0)
		a.is("take back", a.op(id, 0, -1, int(ipcNowait)), wasi.EAGAIN)
		a.is("b", <-two, 0)

		a.is("up", a.op(id, 0, 1, 0), 0)
		zero := z.async(func() int32 { return z.op(id, 0, 0, 0, 0, 1, 0) })
		a.is("waiting for zero", a.semCtl(a.mem, id, 0, semGetZCnt, 0), 1)
		two = b.async(func() int32 { return b.op(id, 0, -2, 0) })
		// Down to 0 lets z go on, up to 1. b still waits for one more.
		a.is("down", a.op(id, 0, -1, 0), 0)
		a.is("z", <-zero, 0)
		a.is("up", a.op(id, 0, 1, 0), 0)
		a.is("b", <-two, 0)
		a.values(id, 0)
	})
}

// TestSemWaitFails ends a blocked call whose next obstacle is an error.
func TestSemWaitFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ns := newIPCNamespace(ipcNamespaceMemory)
		a, b := newGuest(t, ns), newGuest(t, ns)
		id := a.semGet(1, 2, ipcCreate|0o600)
		done := b.async(func() int32 { return b.op(id, 0, -1, 0, 1, -1, int(ipcNowait)) })
		a.is("up", a.op(id, 0, 1, 0), 0)
		a.is("b", <-done, wasi.EAGAIN)
		a.values(id, 1, 0)

		done = b.async(func() int32 { return b.op(id, 0, -2, 0) })
		a.is("remove", a.remove(namespaceSet, id), 0)
		a.is("b", <-done, errnoEIDRM)
		a.is("afterwards", a.op(id, 0, 1, 0), wasi.EINVAL)
	})
}

func TestSemUndo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ns := newIPCNamespace(ipcNamespaceMemory)
		a, b, c := newGuest(t, ns), newGuest(t, ns), newGuest(t, ns)
		undo := int(semUndo)
		id := a.semGet(1, 1, ipcCreate|0o600)
		a.is("up", a.op(id, 0, 1, 0), 0)
		b.is("acquire", b.op(id, 0, -1, undo), 0)
		done := c.async(func() int32 { return c.op(id, 0, -1, undo) })
		b.Close()
		a.is("the one that waited", <-done, 0)
		a.values(id, 0)
		c.is("release", c.op(id, 0, 1, undo), 0)
		c.Close()
		a.values(id, 1)

		// Never below 0, nor above the maximum.
		d, e := newGuest(t, ns), newGuest(t, ns)
		d.is("up", d.op(id, 0, 5, undo), 0)
		a.is("down", a.op(id, 0, -6, 0), 0)
		d.Close()
		a.values(id, 0)
		a.is("up", a.op(id, 0, 5, 0), 0)
		e.is("down", e.op(id, 0, -5, undo), 0)
		a.is("up", a.op(id, 0, semMax, 0), 0)
		e.Close()
		a.values(id, semMax)

		// A value that is set is not undone, and a removed set is forgotten.
		f := newGuest(t, ns)
		f.is("down", f.op(id, 0, -1, undo), 0)
		a.is("set", a.semCtl(a.mem, id, 0, semSetValue, 3), 0)
		f.Close()
		a.values(id, 3)
		a.is("down", a.op(id, 0, -1, undo), 0)
		a.is("remove", a.remove(namespaceSet, id), 0)
		if len(a.undo) != 0 {
			t.Error("the removed set is still to be undone")
		}
	})
}

func TestSemCtl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ns := newIPCNamespace(ipcNamespaceMemory)
		g, w, other := newGuest(t, ns), newGuest(t, ns), newGuest(t, ns)
		other.who = permissionUser{uid: 7, gid: 7}
		id := g.semGet(1, 2, ipcCreate|0o604)
		ctl := func(num, cmd, arg int32) int32 { return g.semCtl(g.mem, id, num, cmd, arg) }
		for _, tt := range []struct {
			name          string
			num, cmd, arg int32
			want          int32
		}{
			{"set", 1, semSetValue, semMax, 0},
			{"get", 1, semGetValue, 0, semMax},
			{"pid", 1, semGetPID, 0, g.pid},
			{"pid of none", 0, semGetPID, 0, 0},
			{"too large", 1, semSetValue, semMax + 1, -errnoERANGE},
			{"negative", 1, semSetValue, -1, -errnoERANGE},
			{"no such semaphore", 2, semGetValue, 0, -wasi.EINVAL},
			{"negative semaphore", -1, semGetValue, 0, -wasi.EINVAL},
			{"no such command", 0, 99, 0, -wasi.EINVAL},
			{"get all", 0, semGetAll, guestData, 0},
			{"get all outside memory", 0, semGetAll, int32(len(g.mem)), -errnoEFAULT},
			{"set all outside memory", 0, semSetAll, int32(len(g.mem)), -errnoEFAULT},
		} {
			g.is(tt.name, ctl(tt.num, tt.cmd, tt.arg), tt.want)
		}
		if a, b := binary.LittleEndian.Uint16(g.mem[guestData:]), binary.LittleEndian.Uint16(g.mem[guestData+2:]); a != 0 || b != semMax {
			t.Errorf("all: %d, %d", a, b)
		}
		g.is("no such set", g.semCtl(g.mem, 99, 0, semGetValue, 0), -wasi.EINVAL)
		other.is("others read", other.semCtl(other.mem, id, 1, semGetValue, 0), semMax)
		other.is("others set", other.semCtl(other.mem, id, 1, semSetValue, 0), -wasi.EACCES)

		// Both commands that set wake those who wait.
		done := w.async(func() int32 { return w.op(id, 0, -1, 0) })
		g.is("set", ctl(0, semSetValue, 1), 0)
		g.is("waited", <-done, 0)
		done = w.async(func() int32 { return w.op(id, 0, -1, 0) })
		binary.LittleEndian.PutUint16(g.mem[guestData:], 4)
		binary.LittleEndian.PutUint16(g.mem[guestData+2:], semMax+1)
		g.is("set all too large", ctl(0, semSetAll, guestData), -errnoERANGE)
		binary.LittleEndian.PutUint16(g.mem[guestData+2:], 7)
		g.is("set all", ctl(0, semSetAll, guestData), 0)
		g.is("waited", <-done, 0)
		g.values(id, 3, 7)
	})
}

func TestSemStat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGuest(t, nil)
		start := time.Now().Unix()
		id := g.semGet(9, 3, ipcCreate|0o600)
		time.Sleep(time.Second)
		g.is("up", g.op(id, 0, 1, 0), 0)
		time.Sleep(time.Second)
		g.is("set", g.set(namespaceSet, id, 1000, 1000, 0o640, 0), 0)
		want := []int64{9, 1000, 1000, 1000, 1000, 0o640, start + 1, start + 2, 3}
		if got := g.fields(namespaceSet, id, len(want)); !slices.Equal(got, want) {
			t.Errorf("fields %v, want %v", got, want)
		}
	})
}

// TestSemProtocol runs what ext/sysvsem does, in many instances at once, some
// of which end with the semaphore acquired.
func TestSemProtocol(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	undo := int(semUndo)
	var wg sync.WaitGroup
	inside := 0
	for i := range 8 {
		wg.Go(func() {
			for round := range 50 {
				g := newGuest(t, ns)
				id := g.semGet(1, 3, ipcCreate|0o600)
				g.is("enter", g.op(id, 2, 0, 0, 2, 1, undo, 1, 1, undo), 0)
				if g.semCtl(g.mem, id, 1, semGetValue, 0) == 1 {
					g.is("set", g.semCtl(g.mem, id, 0, semSetValue, 1), 0)
				}
				g.is("leave", g.op(id, 2, -1, undo), 0)
				g.is("acquire", g.op(id, 0, -1, undo), 0)
				inside++ // The race detector checks it.
				if (i+round)%2 == 0 {
					g.is("release", g.op(id, 0, 1, undo), 0)
				}
				g.Close()
			}
		})
	}
	wg.Wait()
	if inside != 400 {
		t.Errorf("%d times inside, want 400", inside)
	}
	g := newGuest(t, ns)
	g.values(g.semGet(1, 3, 0), 1, 0, 0)
}
