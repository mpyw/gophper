package hostsig

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

type testRun struct {
	ctx      context.Context
	intr     chan struct{}
	woken    atomic.Int32
	canceled atomic.Bool
	// onWake runs in Wake, as a guest that takes the signal at once.
	onWake func()
}

func newTestRun(ctx context.Context) *testRun {
	return &testRun{ctx: ctx, intr: make(chan struct{})}
}

func (r *testRun) Context() context.Context      { return r.ctx }
func (r *testRun) Interruption() <-chan struct{} { return r.intr }
func (r *testRun) Wake() {
	r.woken.Add(1)
	if r.onWake != nil {
		r.onWake()
	}
}
func (r *testRun) Cancel() { r.canceled.Store(true) }

// TestSignalsStop cancels the timers a run left, so none fires on a later run.
func TestSignalsStop(t *testing.T) {
	s := NewSignals(newTestRun(context.Background()))
	s.Deliver(15) // SIGTERM, fatal without a handler
	if s.SetAlarm(60) != 0 {
		t.Error("an alarm was already set")
	}
	if len(s.grace) != 1 || s.alarm == nil {
		t.Fatalf("grace %d, alarm %v", len(s.grace), s.alarm)
	}
	grace, alarm := s.grace[15], s.alarm
	s.Stop()
	if grace.Stop() || alarm.Stop() {
		t.Error("a timer was still running")
	}
	s.Deliver(15)
	if s.SetAlarm(60) != 0 || len(s.grace) != 0 || s.alarm != nil {
		t.Errorf("a timer started after Stop: grace %d, alarm %v", len(s.grace), s.alarm)
	}
}

// TestSignalsDeliver marks what the script handles pending, and drops what
// it ignores. A fatal signal the guest does not act on in time ends the run.
func TestSignalsDeliver(t *testing.T) {
	signalGrace = 10 * time.Millisecond
	defer func() { signalGrace = 5 * time.Second }()
	run := newTestRun(context.Background())
	s := NewSignals(run)
	defer s.Stop()
	s.handled, s.ignored = 1<<10, 1<<12
	for _, sig := range []int32{0, 64, -1, 12, 17} {
		// Out of range, ignored, and ignored by default (SIGCHLD).
		s.Deliver(sig)
	}
	if s.Pending() || run.woken.Load() != 0 {
		t.Fatal("a dropped signal is pending")
	}
	s.Deliver(10)
	if !s.Pending() || run.woken.Load() != 1 {
		t.Fatal("SIGUSR1 is not pending")
	}
	if s.wait(1<<10, -1) != 1 {
		t.Error("wait did not see SIGUSR1")
	}
	s.Deliver(15)
	deadline := time.Now().Add(10 * time.Second)
	for !run.canceled.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.Terminated() != 15 || !run.canceled.Load() {
		t.Errorf("terminated %d, canceled %v", s.Terminated(), run.canceled.Load())
	}
}

func TestSignalsWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	run := newTestRun(ctx)
	s := NewSignals(run)
	if got := s.wait(1, 0); got != 0 {
		t.Errorf("timeout: %d", got)
	}
	// A signal while waiting.
	s.handled = 1 << 10
	go func() {
		time.Sleep(10 * time.Millisecond)
		s.Deliver(10)
	}()
	if got := s.wait(1<<10, 10_000); got != 1 {
		t.Errorf("signal: %d", got)
	}
	close(run.intr)
	if got := s.wait(1<<11, -1); got != -wasi.EINTR {
		t.Errorf("interrupt: %d", got)
	}
	run.intr = make(chan struct{})
	cancel()
	if got := s.wait(1<<11, -1); got != -wasi.EIO {
		t.Errorf("end of the run: %d", got)
	}
}

func TestSignalsAlarm(t *testing.T) {
	s := NewSignals(newTestRun(context.Background()))
	defer s.Stop()
	s.SetAlarm(30)
	if left := s.SetAlarm(0); left < 29 || left > 30 {
		t.Errorf("left %d", left)
	}
	if left := s.SetAlarm(0); left != 0 {
		t.Errorf("left %d after cancel", left)
	}
}

// TestExportSignals calls the host functions from outside an instance,
// where from finds none.
func TestExportSignals(t *testing.T) {
	ctx := context.Background()
	var s *Signals
	x := wasi.Exports{}
	ExportSignals(x, func(context.Context) *Signals { return s })
	watch, ok1 := x["sig_watch"].(func(context.Context, int64, int64))
	take, ok2 := x["sig_take"].(func(context.Context) int64)
	wait, ok3 := x["sig_wait"].(func(context.Context, int64, int32) int32)
	alarm, ok4 := x["alarm"].(func(context.Context, int32) int32)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("exports %T", x)
	}
	for _, inst := range []*Signals{nil, NewSignals(newTestRun(ctx))} {
		s = inst
		watch(ctx, 1<<10, 0)
		if s != nil {
			s.Deliver(10)
		}
		want := int64(0)
		if s != nil {
			want = 1 << 10
		}
		if got := take(ctx); got != want {
			t.Errorf("sig_take = %d, want %d", got, want)
		}
		if got := wait(ctx, 1<<10, 0); got != 0 {
			t.Errorf("sig_wait = %d", got)
		}
		if got := alarm(ctx, 0); got != 0 {
			t.Errorf("alarm = %d", got)
		}
	}
}

// TestSignalsTakenNotFatal takes a fatal signal before its grace runs out,
// as a guest that blocks it and waits for it does. The run goes on.
func TestSignalsTakenNotFatal(t *testing.T) {
	signalGrace = 20 * time.Millisecond
	defer func() { signalGrace = 5 * time.Second }()
	run := newTestRun(context.Background())
	s := NewSignals(run)
	defer s.Stop()
	s.Deliver(10) // SIGUSR1, with no handler
	s.Deliver(10) // again: one grace for the signal, not two
	if len(s.grace) != 1 {
		t.Fatalf("%d grace timers", len(s.grace))
	}
	if got := s.take(); got != 1<<10 {
		t.Errorf("took %b", got)
	}
	time.Sleep(10 * signalGrace)
	if run.canceled.Load() || s.Terminated() != 0 {
		t.Errorf("canceled %v, terminated %d", run.canceled.Load(), s.Terminated())
	}
	// Not taken: the grace ends the run.
	s.Deliver(12)
	deadline := time.Now().Add(10 * time.Second)
	for !run.canceled.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.Terminated() != 12 {
		t.Errorf("terminated %d, want 12", s.Terminated())
	}
}

// TestSignalsTakenAtWake takes a fatal signal as soon as the guest is
// woken, before Deliver returns. Its grace was already running, so taking
// it stops it.
func TestSignalsTakenAtWake(t *testing.T) {
	signalGrace = 20 * time.Millisecond
	defer func() { signalGrace = 5 * time.Second }()
	run := newTestRun(context.Background())
	s := NewSignals(run)
	defer s.Stop()
	run.onWake = func() { s.take() }
	s.Deliver(10)
	time.Sleep(10 * signalGrace)
	if run.canceled.Load() || s.Terminated() != 0 {
		t.Errorf("canceled %v, terminated %d", run.canceled.Load(), s.Terminated())
	}
}

// TestSignalsGraceLosesToTake fires a grace timer while take holds the
// lock, as when the guest takes the signal just as its grace runs out. The
// timer finds itself taken, and ends nothing.
func TestSignalsGraceLosesToTake(t *testing.T) {
	signalGrace = time.Millisecond
	defer func() { signalGrace = 5 * time.Second }()
	run := newTestRun(context.Background())
	s := NewSignals(run)
	defer s.Stop()
	s.mu.Lock()
	s.handled = 0
	s.mu.Unlock()
	s.Deliver(10)
	// Hold the lock past the grace, so the timer waits for it, then take
	// the signal as take does, before letting go.
	s.mu.Lock()
	time.Sleep(50 * time.Millisecond)
	s.grace[10].Stop()
	delete(s.grace, 10)
	s.pending = 0
	s.mu.Unlock()
	time.Sleep(50 * time.Millisecond)
	if run.canceled.Load() || s.Terminated() != 0 {
		t.Errorf("canceled %v, terminated %d", run.canceled.Load(), s.Terminated())
	}
}

// TestSignalsFork copies what the script set up, and not what is pending.
func TestSignalsFork(t *testing.T) {
	run := newTestRun(context.Background())
	s := NewSignals(run)
	s.handled, s.ignored = 1<<10, 1<<17
	s.Deliver(10)
	s.SetAlarm(60)
	defer s.Stop()
	child := newTestRun(context.Background())
	c := s.Fork(child)
	if c.Pending() || c.alarm != nil || !c.Ignored(17) || c.Ignored(10) || c.Ignored(15) {
		t.Errorf("pending %v, alarm %v, ignored %b", c.Pending(), c.alarm, c.ignored)
	}
	c.Deliver(10)
	if !c.Pending() || child.woken.Load() != 1 || run.woken.Load() != 1 {
		t.Errorf("pending %v, woken %d and %d", c.Pending(), child.woken.Load(), run.woken.Load())
	}
	c.ignored = 0
	if !s.Ignored(17) {
		t.Error("the child changed its parent")
	}
}
