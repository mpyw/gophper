//declscope:namespace process

package hostproc

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// processTestSignals notes what it gets.
type processTestSignals struct {
	mu      sync.Mutex
	got     []int32
	ignored int32
}

func (s *processTestSignals) Deliver(sig int32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, sig)
}

func (s *processTestSignals) Ignored(sig int32) bool { return s.ignored == sig }

// take returns what came since the last call.
func (s *processTestSignals) take() []int32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	got := s.got
	s.got = nil
	return got
}

// processTestMember is an instance with its host functions.
type processTestMember struct {
	*Processes
	signals *processTestSignals
	x       processExports
	m       wasi.Memory
}

func newProcessTestMember(p *Processes, s *processTestSignals) processTestMember {
	return processTestMember{p, s, processExports{from: func(context.Context) *Processes { return p }}, make(wasi.Memory, 65536)}
}

func newProcessTestFamily(ctx context.Context) processTestMember {
	p := newProcessTable(processTestRun{ctx: ctx, intr: make(chan struct{})}, true, "")
	s := &processTestSignals{}
	p.Signals = s
	return newProcessTestMember(p, s)
}

func (f processTestMember) fork() processTestMember {
	s := &processTestSignals{}
	return newProcessTestMember(f.Fork(f.run, nil, s), s)
}

func (f processTestMember) do(what, pid, group int32) int32 {
	return f.x.id(context.Background(), what, pid, group)
}

func (f processTestMember) waitFor(pid, nohang int32) (got, status int32) {
	got = f.x.wait(context.Background(), f.m, pid, nohang, 64, 72)
	return got, processReadI32(f.m, 64)
}

func TestProcessForkWait(t *testing.T) {
	p := newProcessTestFamily(context.Background())
	a, b := p.fork(), p.fork()
	if p.PID() != int32(os.Getpid()) || a.PID() <= processForkFirstPID || a.PID() == b.PID() || !a.Allowed() {
		t.Fatalf("PIDs %d, %d and %d", p.PID(), a.PID(), b.PID())
	}
	if got, _ := p.waitFor(-1, 1); got != 0 {
		t.Errorf("wait for running children: %d", got)
	}
	if got, _ := a.waitFor(-1, 1); got != -wasi.ECHILD {
		t.Errorf("the child has the parent's children: %d", got)
	}
	b.Exit(3 << 8)
	if got := p.signals.take(); !slices.Equal(got, []int32{processSignalChild}) {
		t.Errorf("the parent got %v", got)
	}
	if got, _ := p.waitFor(a.PID(), 1); got != 0 {
		t.Errorf("wait for the other child: %d", got)
	}
	if got := p.x.kill(context.Background(), b.PID(), 15); got != 0 {
		t.Errorf("kill of a zombie: %d", got)
	}
	if got, status := p.waitFor(-1, 0); got != b.PID() || status != 3<<8 {
		t.Errorf("wait: %d with %#x", got, status)
	}
	if got := p.x.kill(context.Background(), b.PID(), 0); got != wasi.ESRCH {
		t.Errorf("kill after wait: %d", got)
	}
	// A wait that blocks ends with the child.
	go func() {
		time.Sleep(20 * time.Millisecond)
		a.Exit(9)
	}()
	if got, status := p.waitFor(a.PID(), 0); got != a.PID() || status != 9 {
		t.Errorf("a blocking wait: %d with %#x", got, status)
	}
	if got, _ := p.waitFor(-1, 0); got != -wasi.ECHILD {
		t.Errorf("wait without children: %d", got)
	}
	// Nobody waits for the first one.
	p.Exit(0)
}

func TestProcessForkIgnoredChild(t *testing.T) {
	p := newProcessTestFamily(context.Background())
	p.signals.ignored = processSignalChild
	c := p.fork()
	go func() {
		time.Sleep(20 * time.Millisecond)
		c.Exit(0)
	}()
	if got, _ := p.waitFor(c.PID(), 0); got != -wasi.ECHILD {
		t.Errorf("wait: %d, want -ECHILD once it ended", got)
	}
	// Without signals, a child ends all the same.
	p = newProcessTestFamily(context.Background())
	p.Signals = nil
	c = p.fork()
	c.Exit(0)
	if got, _ := p.waitFor(-1, 1); got != c.PID() {
		t.Errorf("wait: %d", got)
	}
}

// TestProcessWaitInterrupted finds the child whose SIGCHLD interrupts.
func TestProcessWaitInterrupted(t *testing.T) {
	intr := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	p := newProcessTable(processTestRun{ctx: ctx, intr: intr}, true, "")
	f := newProcessTestMember(p, nil)
	c := f.fork()
	close(intr)
	if got, _ := f.waitFor(-1, 0); got != -wasi.EINTR {
		t.Errorf("interrupted: %d", got)
	}
	c.Exit(0)
	if got, _ := f.waitFor(-1, 0); got != c.PID() {
		t.Errorf("interrupted with a child that ended: %d", got)
	}
	f.fork()
	p.run = processTestRun{ctx: ctx, intr: make(chan struct{})}
	cancel()
	if got, _ := f.waitFor(-1, 0); got != -wasi.EIO {
		t.Errorf("after the run: %d", got)
	}
}

func TestProcessForkIDs(t *testing.T) {
	p := newProcessTestFamily(context.Background())
	c := p.fork()
	g := c.fork()
	for name, v := range map[string][2]int32{
		"own":                       {c.do(processIDSelf, 0, 0), c.PID()},
		"the first one's parent":    {p.do(processIDParent, 0, 0), int32(os.Getppid())},
		"parent":                    {g.do(processIDParent, 0, 0), c.PID()},
		"group":                     {g.do(processIDGroup, 0, 0), p.PID()},
		"group of another":          {p.do(processIDGroup, g.PID(), 0), p.PID()},
		"session":                   {g.do(processIDSession, 0, 0), p.PID()},
		"of none":                   {p.do(processIDGroup, 1, 0), -wasi.ESRCH},
		"unknown":                   {p.do(99, 0, 0), -wasi.EINVAL},
		"setsid of a leader":        {p.do(processIDNewSession, 0, 0), -wasi.EPERM},
		"setpgid: negative":         {c.do(processIDSetGroup, 0, -1), -wasi.EINVAL},
		"setpgid of the parent":     {c.do(processIDSetGroup, p.PID(), 0), -wasi.ESRCH},
		"setpgid of a grandchild":   {p.do(processIDSetGroup, g.PID(), 0), -wasi.ESRCH},
		"setpgid to an unknown one": {c.do(processIDSetGroup, 0, 12345), -wasi.EPERM},
		"setpgid of the leader":     {p.do(processIDSetGroup, 0, 0), -wasi.EPERM},
	} {
		if v[0] != v[1] {
			t.Errorf("%s: %d, want %d", name, v[0], v[1])
		}
	}
	// A group of its own, which a sibling joins.
	s := p.fork()
	if c.do(processIDSetGroup, 0, 0) != c.PID() || p.do(processIDSetGroup, s.PID(), c.PID()) != c.PID() || s.do(processIDGroup, 0, 0) != c.PID() {
		t.Errorf("groups %d and %d, want %d", c.group, s.group, c.PID())
	}
	// It leads a group, so it cannot start a session. Its child can.
	if got := c.do(processIDNewSession, 0, 0); got != -wasi.EPERM {
		t.Errorf("setsid of a group's leader: %d", got)
	}
	if got := g.do(processIDNewSession, 0, 0); got != g.PID() || g.do(processIDSession, 0, 0) != g.PID() || g.do(processIDGroup, 0, 0) != g.PID() {
		t.Errorf("setsid: %d", got)
	}
	if got := c.do(processIDSetGroup, g.PID(), c.PID()); got != -wasi.EPERM {
		t.Errorf("setpgid into another session: %d", got)
	}
	c.Exit(0)
	if got := g.do(processIDParent, 0, 0); got != 1 {
		t.Errorf("the parent of an orphan: %d", got)
	}
}

func TestProcessForkKill(t *testing.T) {
	p := newProcessTestFamily(context.Background())
	a, b := p.fork(), p.fork()
	g := a.fork()
	b.do(processIDSetGroup, 0, 0)
	ctx := context.Background()
	all := []processTestMember{p, a, b, g}
	for _, tt := range []struct {
		name     string
		from     processTestMember
		pid, sig int32
		errno    int32
		want     [4]bool
	}{
		{"a child", p, a.PID(), 15, 0, [4]bool{1: true}},
		{"the parent", a, p.PID(), 15, 0, [4]bool{0: true}},
		{"a grandchild", p, g.PID(), 15, 0, [4]bool{3: true}},
		{"itself", a, a.PID(), 15, 0, [4]bool{}},
		{"its group", a, 0, 10, 0, [4]bool{0: true, 3: true}},
		{"another group", a, -b.PID(), 10, 0, [4]bool{2: true}},
		{"all", b, -1, 10, 0, [4]bool{0: true, 1: true, 3: true}},
		{"no such group", a, -processTestNoPID, 10, wasi.ESRCH, [4]bool{}},
		{"none", a, processTestNoPID, 10, wasi.ESRCH, [4]bool{}},
		{"only a question", p, a.PID(), 0, 0, [4]bool{}},
		{"a question of a relative", a, p.PID(), 0, 0, [4]bool{}},
		{"stop", p, a.PID(), processSignalStop, wasi.EPERM, [4]bool{}},
	} {
		if got := tt.from.x.kill(ctx, tt.pid, tt.sig); got != tt.errno {
			t.Errorf("%s: errno %d, want %d", tt.name, got, tt.errno)
		}
		for i, m := range all {
			if got := m.signals.take(); (len(got) == 1) != tt.want[i] || len(got) > 1 {
				t.Errorf("%s: instance %d got %v", tt.name, i, got)
			}
		}
	}
	// One without signals gets none, which is no error.
	a.Signals = nil
	if got := p.x.kill(ctx, a.PID(), 15); got != 0 {
		t.Errorf("without signals: %d", got)
	}
}

// TestProcessForkHostChildren has a signal to a group reach programs too,
// and a wait tell groups apart.
func TestProcessForkHostChildren(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	p := newProcessTestFamily(context.Background())
	c := p.fork()
	sleep := func(f processTestMember) int32 {
		errno, pid := spawnProcess(t, f.Processes, f.m, processSpawnCall{path: "/bin/sh", argv: []string{"sh", "-c", "exec sleep 10"}, cwd: t.TempDir()})
		if errno != 0 {
			t.Fatalf("spawn: errno %d", errno)
		}
		return pid
	}
	own, other := sleep(p), sleep(c)
	c.do(processIDSetGroup, 0, 0)
	if got := p.x.kill(context.Background(), 0, 15); got != 0 {
		t.Errorf("kill: %d", got)
	}
	if got, status := p.waitFor(0, 0); got != own || status != 15 {
		t.Errorf("the group's program: %d with %#x, want %d", got, status, own)
	}
	if got, _ := p.waitFor(0, 1); got != -wasi.ECHILD {
		t.Errorf("wait for the own group, which the child left: %d", got)
	}
	if got, _ := p.waitFor(-c.PID(), 1); got != 0 {
		t.Errorf("wait for the child's group: %d", got)
	}
	if got, _ := c.waitFor(other, 1); got != 0 {
		t.Errorf("the program of another group: %d", got)
	}
	if got := p.x.kill(context.Background(), -c.PID(), 9); got != 0 {
		t.Errorf("kill: %d", got)
	}
	if got, status := c.waitFor(other, 0); got != other || status != 9 {
		t.Errorf("the child's program: %d with %#x", got, status)
	}
}

func TestProcessOutputs(t *testing.T) {
	var both bytes.Buffer
	out, err := ProcessOutputs(&both, &both)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { _, _ = out.Write([]byte("ab")) }) // A buffer takes all.
		wg.Go(func() { _, _ = err.Write([]byte("ab")) }) // The same.
	}
	wg.Wait()
	if want := bytes.Repeat([]byte("ab"), 100); !bytes.Equal(both.Bytes(), want) {
		t.Errorf("%q", both.String())
	}
	if out, err := ProcessOutputs(nil, os.Stderr); out != nil || err != os.Stderr {
		t.Errorf("%v and %v, want them as they are", out, err)
	}
}
