package hostipc

import (
	"math"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestNamespaceKeys(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	a, b := newGuest(t, ns), newGuest(t, ns)
	a.is("missing", a.msgGet(5, 0o600), -wasi.ENOENT)
	id := a.msgGet(5, ipcCreate|0o600)
	a.is("again", b.msgGet(5, ipcCreate|0o600), id)
	a.is("exclusive", b.msgGet(5, ipcCreate|ipcExclusive|0o600), -errnoEEXIST)
	b.who = permissionUser{uid: 7, gid: 7}
	b.is("another user", b.msgGet(5, 0o600), -wasi.EACCES)
	b.is("another user, no mode", b.msgGet(5, 0), id)

	first, second := a.msgGet(ipcPrivate, 0o600), a.msgGet(ipcPrivate, 0o600)
	if first < 0 || second < 0 || first == second {
		t.Errorf("private queues %d and %d", first, second)
	}
	a.is("remove", a.remove(namespaceQueue, id), 0)
	a.is("removed", a.msgGet(5, 0), -wasi.ENOENT)
	if next := a.msgGet(5, ipcCreate|0o600); next == id || next < 0 {
		t.Errorf("the id %d came back as %d", id, next)
	}
	c := newGuest(t, nil)
	c.is("a namespace of its own", c.msgGet(5, 0), -wasi.ENOENT)
}

func TestNamespaceLimit(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	ns.queues.limit = 1
	g := newGuest(t, ns)
	g.is("first", g.msgGet(1, ipcCreate), 0)
	g.is("full", g.msgGet(2, ipcCreate), -errnoENOSPC)
	g.is("existing", g.msgGet(1, ipcCreate), 0)
}

func TestNamespaceObject(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	for _, kind := range []int32{0, namespaceSegment, namespaceSet, namespaceQueue, 4} {
		if o := ns.object(kind, 0); o != nil {
			t.Errorf("kind %d: %v", kind, o)
		}
	}
}

func TestNamespaceFree(t *testing.T) {
	next := int32(math.MaxInt32)
	used := map[int32]bool{0: true, 1: true}
	for _, want := range []int32{math.MaxInt32, 2, 3} {
		if got := namespaceFree(used, &next); got != want {
			t.Errorf("got %d, want %d", got, want)
		}
	}
}
