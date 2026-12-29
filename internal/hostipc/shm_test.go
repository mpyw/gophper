package hostipc

import (
	"encoding/binary"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestShmGet(t *testing.T) {
	g := newGuest(t, newIPCNamespace(1000))
	id := g.shmGet(1, 600, ipcCreate|0o600)
	for _, tt := range []struct {
		name  string
		key   int32
		size  int64
		flags int32
		want  int32
	}{
		{"existing", 1, 0, 0, id},
		{"existing, smaller", 1, 599, ipcCreate, id},
		{"existing, larger", 1, 601, ipcCreate, -wasi.EINVAL},
		{"existing, negative", 1, -1, 0, -wasi.EINVAL},
		{"no size", 2, 0, ipcCreate, -wasi.EINVAL},
		{"negative size", 2, -5, ipcCreate, -wasi.EINVAL},
		{"no memory left", 2, 401, ipcCreate, -errnoENOSPC},
		{"the rest", 2, 400, ipcCreate, id + 1},
	} {
		g.is(tt.name, g.shmGet(tt.key, tt.size, tt.flags), tt.want)
	}
	g.is("remove", g.remove(namespaceSegment, id), 0)
	g.is("room again", g.shmGet(1, 600, ipcCreate|0o600), id+2)
}

func TestShmReadWrite(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	a, b := newGuest(t, ns), newGuest(t, ns)
	const size = 5 << 30 / 2 // Over 2 GiB, and never written in full.
	id := a.shmGet(1, size, ipcCreate|0o600)
	ha, hb := a.attach(id, 0), b.attach(id, shmReadOnly)
	if got := int64(binary.LittleEndian.Uint64(b.mem[guestOut:])); got != size {
		t.Errorf("size %d", got)
	}
	copy(b.mem[guestData:], "junk")
	if got := b.text(hb, size-4, 4); got != "\x00\x00\x00\x00" {
		t.Errorf("a new segment has %q", got)
	}
	a.is("empty write at the end", a.put(ha, size, ""), 0)
	a.is("read-only", b.put(hb, 0, "x"), wasi.EACCES)

	outside := uint32(len(a.mem))
	for _, tt := range []struct {
		name   string
		handle int32
		offset int64
		buf, n uint32
		want   int32
	}{
		{"no such handle", 99, 0, 0, 1, wasi.EINVAL},
		{"negative offset", ha, -1, 0, 1, errnoEFAULT},
		{"offset past the end", ha, size + 1, 0, 0, errnoEFAULT},
		{"past the end", ha, size - 1, 0, 2, errnoEFAULT},
		{"outside the guest's memory", ha, 0, outside, 1, errnoEFAULT},
	} {
		a.is("read: "+tt.name, a.shmRead(a.mem, tt.handle, tt.offset, tt.buf, tt.n), tt.want)
		a.is("write: "+tt.name, a.shmWrite(a.mem, tt.handle, tt.offset, tt.buf, tt.n), tt.want)
	}
}

func TestShmContents(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	a, b := newGuest(t, ns), newGuest(t, ns)
	id := a.shmGet(1, 10, ipcCreate|0o600)
	ha, hb := a.attach(id, 0), b.attach(id, 0)
	a.is("write", a.put(ha, 3, "hello"), 0)
	if got := b.text(hb, 0, 10); got != "\x00\x00\x00hello\x00\x00" {
		t.Errorf("read %q", got)
	}
}

func TestShmAttach(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	g, other := newGuest(t, ns), newGuest(t, ns)
	other.who = permissionUser{uid: 7, gid: 7}
	id := g.shmGet(1, 10, ipcCreate|0o604)
	g.is("nothing", g.shmAttach(g.mem, 99, 0, guestOut), -wasi.EINVAL)
	g.is("outside memory", g.shmAttach(g.mem, id, 0, uint32(len(g.mem))), -errnoEFAULT)
	other.is("to write", other.shmAttach(other.mem, id, 0, guestOut), -wasi.EACCES)
	other.attach(id, shmReadOnly)
	h := g.attach(id, 0)
	if n := g.fields(namespaceSegment, id, 13)[12]; n != 2 {
		t.Errorf("attached %d times, want 2", n)
	}
	g.is("detach", g.shmDetach(h), 0)
	g.is("detach again", g.shmDetach(h), wasi.EINVAL)
}

func TestShmRemoveAttached(t *testing.T) {
	ns := newIPCNamespace(10)
	a, b := newGuest(t, ns), newGuest(t, ns)
	id := a.shmGet(1, 10, ipcCreate|0o600)
	h := a.attach(id, 0)
	a.is("remove", a.remove(namespaceSegment, id), 0)
	a.is("remove again", a.remove(namespaceSegment, id), 0)
	a.is("by key", b.shmGet(1, 0, 0), -wasi.ENOENT)
	if f := a.fields(namespaceSegment, id, 6); f[0] != int64(ipcPrivate) || f[5] != 0o1600 {
		t.Errorf("fields %v", f)
	}
	a.is("still there", a.put(h, 0, "x"), 0)
	hb := b.attach(id, 0)
	a.is("detach", a.shmDetach(h), 0)
	if got := b.text(hb, 0, 1); got != "x" {
		t.Errorf("read %q", got)
	}
	b.is("the last detach", b.shmDetach(hb), 0)
	b.is("gone", b.shmAttach(b.mem, id, 0, guestOut), -wasi.EINVAL)
	if ns.memory != 10 {
		t.Errorf("%d bytes left, want 10", ns.memory)
	}
}

func TestShmStat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGuest(t, nil)
		start := time.Now().Unix()
		id := g.shmGet(9, 10, ipcCreate|0o640)
		time.Sleep(time.Second)
		h := g.attach(id, 0)
		time.Sleep(time.Second)
		g.pid++
		g.is("detach", g.shmDetach(h), 0)
		time.Sleep(time.Second)
		g.is("set", g.set(namespaceSegment, id, 1000, 5, 0o600, 0), 0)
		want := []int64{9, 1000, 5, 1000, 1000, 0o600, 10, start + 1, start + 2, start + 3, int64(g.pid) - 1, int64(g.pid), 0}
		if got := g.fields(namespaceSegment, id, len(want)); !slices.Equal(got, want) {
			t.Errorf("fields %v, want %v", got, want)
		}
	})
}

func TestShmLock(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	a, b := newGuest(t, ns), newGuest(t, ns)
	id := a.shmGet(1, 10, ipcCreate|0o600)
	ha, hb := a.attach(id, 0), b.attach(id, 0)
	h2 := a.attach(a.shmGet(2, 10, ipcCreate|0o600), 0)
	a.is("nothing", a.shmLock(99, true), wasi.EINVAL)
	a.is("not locked", a.shmLock(ha, false), wasi.EINVAL)
	a.is("lock", a.shmLock(ha, true), 0)
	a.is("twice", a.shmLock(ha, true), wasi.EINVAL)
	a.is("another", a.shmLock(h2, true), wasi.EINVAL)
	a.is("unlock another", a.shmLock(h2, false), wasi.EINVAL)
	a.is("detach", a.shmDetach(ha), wasi.EINVAL)
	a.is("write", a.put(ha, 0, "1"), 0)

	// b waits for both writes.
	read := make(chan string)
	go func() { read <- b.text(hb, 0, 2) }()
	time.Sleep(10 * time.Millisecond)
	a.is("write", a.put(ha, 1, "2"), 0)
	a.is("unlock", a.shmLock(ha, false), 0)
	if got := <-read; got != "12" {
		t.Errorf("read %q", got)
	}
}

// TestShmConcurrent has instances write and read whole segments, which must
// never mix.
func TestShmConcurrent(t *testing.T) {
	ns := newIPCNamespace(ipcNamespaceMemory)
	const size = 10000
	var wg sync.WaitGroup
	for i := range 4 {
		g := newGuest(t, ns)
		h := g.attach(g.shmGet(1, size, ipcCreate|0o600), 0)
		wg.Go(func() {
			for range 100 {
				g.is("write", g.put(h, 0, strings.Repeat(string(rune('a'+i)), size)), 0)
				if got := g.text(h, 0, size); strings.Count(got, got[:1]) != size {
					t.Error("read parts of two writes")
				}
			}
		})
	}
	wg.Wait()
}
