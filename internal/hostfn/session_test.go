package hostfn

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// testHost runs each function as a Go closure.
type testHost struct {
	fns      []func(ctx context.Context, args string) string
	problems []string
	log      []string
}

func (h *testHost) Definitions() []byte     { return []byte("defs") }
func (h *testHost) Problem(m string)        { h.problems = append(h.problems, m) }
func (h *testHost) Abandoned(int32) Message { return testMessage("abandoned") }
func (h *testHost) RequestStart()           {}
func (h *testHost) RequestEnd()             {}
func (h *testHost) Release(handle int64) {
	h.log = append(h.log, fmt.Sprint("release ", handle))
}
func (h *testHost) Entering(depth int) { h.log = append(h.log, fmt.Sprint("enter ", depth)) }
func (h *testHost) Leaving(depth int)  { h.log = append(h.log, fmt.Sprint("leave ", depth)) }
func (h *testHost) Idle()              { h.log = append(h.log, "idle") }
func (h *testHost) Collect() []byte {
	h.log = append(h.log, "collect")
	return []byte("list")
}
func (h *testHost) Call(ctx context.Context, id int32, args []byte) Message {
	return testMessage(h.fns[id](ctx, string(args)))
}

type testMessage string

func (m testMessage) Bytes() []byte { return []byte(m) }

// testGuest does what gophper_ext_call.c does.
type testGuest struct {
	x     exports
	s     *Session
	m     wasi.Memory
	depth int32
	// serve answers a request. It may call run again.
	serve func(g *testGuest, message string) string
}

func newTestGuest(t *testing.T, h *testHost, ctx context.Context, timeout chan struct{}) *testGuest {
	t.Helper()
	s := NewSession(h, func() context.Context { return ctx }, func() <-chan struct{} { return timeout }, 50*time.Millisecond)
	g := &testGuest{x: exports{func(context.Context) *Session { return s }}, s: s, m: make(wasi.Memory, 1024)}
	g.x.request(ctx, 1)
	return g
}

func (g *testGuest) run(id int32, args string) string {
	ctx := context.Background()
	g.m.WriteString(0, args)
	n := g.x.call(ctx, g.m, id, g.depth, 0, int32(len(args)))
	g.depth++
	defer func() { g.depth-- }()
	for {
		asking := n < 0
		if asking {
			n = -1 - n
		}
		g.x.take(ctx, g.m, 512, n)
		b, _ := g.m.Read(512, uint32(n))
		message := string(b)
		if !asking {
			return message
		}
		reply := g.serve(g, message)
		g.m.WriteString(0, reply)
		n = g.x.resume(ctx, g.m, g.depth, 0, int32(len(reply)))
	}
}

func testAsk(ctx context.Context, message string) string {
	b, err := TicketFrom(ctx).Do(testMessage(message))
	if err != nil {
		return "error: " + err.Error()
	}
	return string(b)
}

func TestSessionNested(t *testing.T) {
	h := &testHost{}
	h.fns = []func(context.Context, string) string{
		func(ctx context.Context, args string) string {
			return "[" + testAsk(ctx, args) + "," + testAsk(ctx, "leaf") + "]"
		},
	}
	g := newTestGuest(t, h, context.Background(), nil)
	g.serve = func(g *testGuest, m string) string {
		if rest, ok := strings.CutPrefix(m, "x"); ok {
			return g.run(0, rest)
		}
		return "<" + m + ">"
	}
	if got := g.run(0, "xxz"); got != "[[[<z>,<leaf>],<leaf>],<leaf>]" {
		t.Errorf("got %s", got)
	}
}

// Requests from many goroutines of one function take turns.
func TestSessionConcurrentRequests(t *testing.T) {
	h := &testHost{}
	h.fns = []func(context.Context, string) string{
		func(ctx context.Context, _ string) string {
			var wg sync.WaitGroup
			out := make([]string, 50)
			for i := range out {
				wg.Go(func() { out[i] = testAsk(ctx, strings.Repeat("a", i+1)) })
			}
			wg.Wait()
			for i, s := range out {
				if len(s) != i+3 {
					return "wrong reply"
				}
			}
			return "ok"
		},
	}
	g := newTestGuest(t, h, context.Background(), nil)
	g.serve = func(_ *testGuest, m string) string { return "<" + m + ">" }
	if got := g.run(0, ""); got != "ok" {
		t.Error(got)
	}
}

func TestSessionNotInCall(t *testing.T) {
	var kept context.Context
	h := &testHost{}
	h.fns = []func(context.Context, string) string{
		func(ctx context.Context, _ string) string { kept = ctx; return "" },
		func(context.Context, string) string { return testAsk(kept, "late") },
	}
	g := newTestGuest(t, h, context.Background(), nil)
	g.serve = func(*testGuest, string) string { return "served" }
	want := "error: " + ErrNotInCall.Error()
	if got := testAsk(context.Background(), "x"); got != want {
		t.Errorf("another context: %s", got)
	}
	g.run(0, "")
	if got := testAsk(kept, "x"); got != want {
		t.Errorf("after the call: %s", got)
	}
	// The same request may use it again, and the next one may not.
	if got := g.run(1, ""); got != "served" {
		t.Errorf("same request: %s", got)
	}
	g.x.request(context.Background(), 0)
	g.x.request(context.Background(), 1)
	if got := g.run(1, ""); got != want {
		t.Errorf("next request: %s", got)
	}
}

func TestSessionExiting(t *testing.T) {
	h := &testHost{}
	h.fns = []func(context.Context, string) string{
		func(ctx context.Context, _ string) string { return testAsk(ctx, "a") + "|" + testAsk(ctx, "b") },
	}
	g := newTestGuest(t, h, context.Background(), nil)
	served := 0
	g.serve = func(*testGuest, string) string { served++; return string(replyExiting) }
	want := "error: " + ErrExiting.Error()
	if got := g.run(0, ""); got != want+"|"+want || served != 1 {
		t.Errorf("got %s after %d requests", got, served)
	}
}

func TestSessionEndsRun(t *testing.T) {
	cause := errors.New("boom")
	h := &testHost{}
	h.fns = []func(context.Context, string) string{
		func(context.Context, string) string { panic(cause) },
		func(context.Context, string) string { runtime.Goexit(); return "" },
	}
	for id, want := range []string{"boom", "Goexit"} {
		g := newTestGuest(t, h, context.Background(), nil)
		func() {
			defer func() {
				err, _ := recover().(error)
				if err == nil || !strings.Contains(err.Error(), want) || (id == 0 && !errors.Is(err, cause)) {
					t.Errorf("recovered %v, want %s", err, want)
				}
			}()
			g.run(int32(id), "")
		}()
		if len(g.s.calls) != 0 {
			t.Error("the call is still there")
		}
	}
	// A guest that lost count must not go on.
	g := newTestGuest(t, h, context.Background(), nil)
	g.depth = 1
	defer func() {
		if recover() == nil {
			t.Error("a wrong depth went unnoticed")
		}
	}()
	g.run(0, "")
}

func TestSessionTimeout(t *testing.T) {
	h := &testHost{}
	block := make(chan struct{})
	defer close(block)
	h.fns = []func(context.Context, string) string{
		func(ctx context.Context, _ string) string { <-ctx.Done(); return context.Cause(ctx).Error() },
		func(context.Context, string) string { <-block; return "" },
	}
	timeout := make(chan struct{})
	close(timeout)
	g := newTestGuest(t, h, context.Background(), timeout)
	if got := g.run(0, ""); got != context.DeadlineExceeded.Error() {
		t.Errorf("got %s", got)
	}
	if got := g.run(1, ""); got != "abandoned" {
		t.Errorf("got %s", got)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("client left"))
	g = newTestGuest(t, h, ctx, nil)
	if got := g.run(0, ""); got != "client left" {
		t.Errorf("got %s", got)
	}
	if got := g.run(1, ""); got != "abandoned" {
		t.Errorf("got %s", got)
	}
}

// Close lets go of a function that waits for PHP when the run is cut short.
func TestSessionClose(t *testing.T) {
	h := &testHost{}
	got := make(chan string, 1)
	h.fns = []func(context.Context, string) string{
		func(ctx context.Context, _ string) string { got <- testAsk(ctx, "x"); return "" },
	}
	g := newTestGuest(t, h, context.Background(), nil)
	g.serve = func(*testGuest, string) string { panic("the guest is gone") }
	func() {
		defer func() { _ = recover() }() // the run ends here
		g.run(0, "")
	}()
	if err := g.s.Close(); err != nil {
		t.Error(err)
	}
	if s := <-got; s != "error: "+ErrExiting.Error() {
		t.Error(s)
	}
}

// PHP asks what it gets back while a function runs, and between calls.
func TestSessionCollect(t *testing.T) {
	h := &testHost{}
	h.fns = []func(context.Context, string) string{
		func(ctx context.Context, _ string) string { return testAsk(ctx, "ask") },
	}
	g := newTestGuest(t, h, context.Background(), nil)
	collect := func() string {
		n := g.x.collect(context.Background())
		g.x.take(context.Background(), g.m, 512, n)
		b, _ := g.m.Read(512, uint32(n))
		return string(b)
	}
	g.serve = func(*testGuest, string) string { return collect() }
	if got := collect() + "," + g.run(0, ""); got != "list,list" {
		t.Errorf("got %s", got)
	}
	if got := strings.Join(h.log, " "); got != "collect enter 1 collect leave 1 idle" {
		t.Errorf("the host saw %s", got)
	}
}
