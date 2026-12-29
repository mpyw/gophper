package hostipc

import (
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestMsgSelect(t *testing.T) {
	const big = 1 << 40
	for _, tt := range []struct {
		name  string
		kind  int64
		flags int32
		want  string
	}{
		{"the first", 0, 0, "c5"},
		{"the first, whatever the flag", 0, msgExcept, "c5"},
		{"one type", 3, 0, "a3"},
		{"a large type", big, 0, "big"},
		{"the lowest", -5, 0, "a3"},
		{"the lowest of all", math.MinInt64, 0, "a3"},
		{"none as low", -2, 0, ""},
		{"any other", 5, msgExcept, "a3"},
		{"no such type", 4, 0, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newGuest(t, nil)
			id := g.msgGet(1, ipcCreate|0o600)
			g.is("send", g.send(id, 5, "c5", 0), 0)
			g.is("send", g.send(id, 3, "a3", 0), 0)
			g.is("send", g.send(id, 3, "b3", 0), 0)
			g.is("send", g.send(id, big, "big", 0), 0)
			errno, _, text := g.receive(id, 100, tt.kind, tt.flags|ipcNowait)
			want := int32(0)
			if tt.want == "" {
				want = errnoENOMSG
			}
			if errno != want || text != tt.want {
				t.Errorf("errno %d, %q", errno, text)
			}
		})
	}
}

func TestMsgSize(t *testing.T) {
	g := newGuest(t, nil)
	id := g.msgGet(1, ipcCreate|0o600)
	g.is("send", g.send(id, 1<<33, "hello", 0), 0)
	errno, _, _ := g.receive(id, 4, 0, 0)
	g.is("too small", errno, errnoE2BIG)
	errno, kind, text := g.receive(id, 4, 0, msgNoError)
	if errno != 0 || kind != 1<<33 || text != "hell" {
		t.Errorf("errno %d, type %d, %q", errno, kind, text)
	}
	errno, _, _ = g.receive(id, 100, 0, ipcNowait)
	g.is("cut, not kept", errno, errnoENOMSG)
	g.is("send nothing", g.send(id, 1, "", 0), 0)
	errno, kind, text = g.receive(id, 0, 0, 0)
	if errno != 0 || kind != 1 || text != "" {
		t.Errorf("errno %d, type %d, %q", errno, kind, text)
	}
}

func TestMsgErrors(t *testing.T) {
	ns := newIPCNamespace(10)
	g, other := newGuest(t, ns), newGuest(t, ns)
	other.who = permissionUser{uid: 7, gid: 7}
	id := g.msgGet(1, ipcCreate|0o600)
	g.is("too long", g.send(id, 1, strings.Repeat("x", msgBytes+1), 0), wasi.EINVAL)
	g.is("type 0", g.send(id, 0, "x", 0), wasi.EINVAL)
	g.is("a negative type", g.send(id, -1, "x", 0), wasi.EINVAL)
	g.is("no such queue", g.send(99, 1, "x", 0), wasi.EINVAL)
	g.is("outside memory", g.msgSend(g.mem, id, uint32(len(g.mem))-8, 1, 0), errnoEFAULT)
	g.is("no memory left", g.send(id, 1, strings.Repeat("x", 11), 0), errnoENOMEM)
	other.is("not allowed", other.send(id, 1, "x", 0), wasi.EACCES)
	g.is("the rest", g.send(id, 1, strings.Repeat("x", 10), 0), 0)
	g.is("receive: no such queue", g.msgReceive(g.mem, 99, guestData, 1, 0, 0), -wasi.EINVAL)
	g.is("receive: too large", g.msgReceive(g.mem, id, guestData, 1<<31, 0, 0), -wasi.EINVAL)
	g.is("receive: outside memory", g.msgReceive(g.mem, id, uint32(len(g.mem))-8, 1, 0, 0), -errnoEFAULT)
	other.is("receive: not allowed", other.msgReceive(other.mem, id, guestData, 1, 0, 0), -wasi.EACCES)
	if ns.memory != 0 {
		t.Errorf("%d bytes left, want 0", ns.memory)
	}
	g.is("remove", g.remove(namespaceQueue, id), 0)
	if ns.memory != 10 {
		t.Errorf("%d bytes left, want 10", ns.memory)
	}
}

func TestMsgReceiveBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ns := newIPCNamespace(ipcNamespaceMemory)
		s, a, b, c := newGuest(t, ns), newGuest(t, ns), newGuest(t, ns), newGuest(t, ns)
		id := s.msgGet(1, ipcCreate|0o600)
		var text string
		receive := func(g *guest, size uint32, kind int64) <-chan int32 {
			return g.async(func() int32 {
				errno, _, got := g.receive(id, size, kind, 0)
				if errno == 0 {
					text = got
				}
				return errno
			})
		}
		seven := receive(a, 100, 7)
		small := receive(b, 1, 0)
		first := receive(c, 100, 0)
		// a wants another type, and b has no room.
		s.is("send", s.send(id, 1, "for c", 0), 0)
		s.is("b", <-small, errnoE2BIG)
		s.is("c", <-first, 0)
		if text != "for c" {
			t.Errorf("c got %q", text)
		}
		s.is("send", s.send(id, 7, "for a", 0), 0)
		s.is("a", <-seven, 0)
		if text != "for a" {
			t.Errorf("a got %q", text)
		}

		first = receive(a, 100, 0)
		close(a.intr)
		s.is("interrupted", <-first, wasi.EINTR)
		s.is("send", s.send(id, 1, "kept", 0), 0)
		if n := s.fields(namespaceQueue, id, 14)[10]; n != 1 {
			t.Errorf("%d messages, want 1", n)
		}

		seven = receive(b, 100, 7)
		s.is("remove", s.remove(namespaceQueue, id), 0)
		s.is("removed", <-seven, errnoEIDRM)
	})
}

func TestMsgSendBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ns := newIPCNamespace(ipcNamespaceMemory)
		r, a, b := newGuest(t, ns), newGuest(t, ns), newGuest(t, ns)
		id := r.msgGet(1, ipcCreate|0o600)
		r.is("a shorter queue", r.set(namespaceQueue, id, 1000, 1000, 0o600, 10), 0)
		send := func(g *guest, text string) <-chan int32 {
			return g.async(func() int32 { return g.send(id, 1, text, 0) })
		}
		take := func(want string) {
			t.Helper()
			if errno, _, got := r.receive(id, 100, 0, ipcNowait); errno != 0 || got != want {
				t.Errorf("errno %d, %q, want %q", errno, got, want)
			}
		}
		r.is("send", r.send(id, 1, "12345", 0), 0)
		r.is("send", r.send(id, 1, "123", 0), 0)
		r.is("full", r.send(id, 1, "123", ipcNowait), wasi.EAGAIN)
		long, short := send(a, "12345678"), send(b, "1234567")
		take("12345")
		r.is("b", <-short, 0) // 3 bytes and 7 more fit.
		take("123")
		take("1234567")
		r.is("a", <-long, 0)

		// More room, not a receiver, lets it go on.
		long = send(a, "abcdef")
		r.is("set", r.set(namespaceQueue, id, 1000, 1000, 0o600, 20), 0)
		r.is("a", <-long, 0)
		take("12345678")
		take("abcdef")

		// The number of messages is limited too.
		r.is("set", r.set(namespaceQueue, id, 1000, 1000, 0o600, 1), 0)
		r.is("empty", r.send(id, 1, "", 0), 0)
		r.is("one more", r.send(id, 1, "", ipcNowait), wasi.EAGAIN)

		long = send(a, "")
		a.cancel()
		r.is("after the run", <-long, wasi.EIO)
		short = send(b, "")
		r.is("remove", r.remove(namespaceQueue, id), 0)
		r.is("removed", <-short, errnoEIDRM)
	})
}

// TestMsgPermissionTaken ends blocked calls that a new mode does not allow.
func TestMsgPermissionTaken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ns := newIPCNamespace(ipcNamespaceMemory)
		g, mine, other := newGuest(t, ns), newGuest(t, ns), newGuest(t, ns)
		other.who = permissionUser{uid: 7, gid: 7}
		id := g.msgGet(1, ipcCreate|0o666)
		receive := func(g *guest) func() int32 {
			return func() int32 { return g.msgReceive(g.mem, id, guestData, 1, 9, 0) }
		}
		kept := mine.async(receive(mine))
		refused := other.async(receive(other))
		g.is("set", g.set(namespaceQueue, id, 1000, 1000, 0o600, 0), 0)
		g.is("receive", <-refused, -wasi.EACCES)

		g.is("set", g.set(namespaceQueue, id, 1000, 1000, 0o666, 0), 0)
		refused = other.async(func() int32 { return other.send(id, 1, "x", 0) })
		g.is("set", g.set(namespaceQueue, id, 1000, 1000, 0o600, 0), 0)
		g.is("send", <-refused, wasi.EACCES)
		sender := newGuest(t, ns)
		blocked := sender.async(func() int32 { return sender.send(id, 9, "y", 0) })
		g.is("set", g.set(namespaceQueue, id, 1000, 1000, 0o600, 5), 0)
		g.is("sent", <-blocked, 0)
		g.is("received", <-kept, 1)
	})
}

func TestMsgStat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGuest(t, nil)
		start := time.Now().Unix()
		id := g.msgGet(9, ipcCreate|0o640)
		time.Sleep(time.Second)
		pid := g.pid
		g.is("send", g.send(id, 1, "abc", 0), 0)
		g.is("send", g.send(id, 1, "de", 0), 0)
		time.Sleep(time.Second)
		g.pid++
		if errno, _, text := g.receive(id, 10, 0, 0); errno != 0 || text != "abc" {
			t.Errorf("errno %d, %q", errno, text)
		}
		want := []int64{
			9, 1000, 1000, 1000, 1000, 0o640, start + 1, start + 2, start, 2, 1, msgQueueBytes, int64(pid), int64(pid) + 1,
		}
		if got := g.fields(namespaceQueue, id, len(want)); !slices.Equal(got, want) {
			t.Errorf("fields %v, want %v", got, want)
		}
	})
}
