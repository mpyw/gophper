// Package hostfn runs Go functions that PHP calls, and lets them call PHP
// back. gophper-wasm's compat/gophper_ext_call.c is the other side (ABI.md).
//
// The host never calls into the guest. A Go function runs on a goroutine of
// its own, while the guest's goroutine waits in fn_call. When the function
// wants something from PHP, fn_call returns the request, the guest serves
// it, and fn_resume brings the reply and waits again. So only the guest's
// goroutine ever touches PHP's memory.
//
// This package moves messages. What is in them belongs to package gophper.
package hostfn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

var (
	// ErrNotInCall means that PHP was not waiting for a Go function of
	// this request.
	ErrNotInCall = errors.New("gophper: PHP can be used only while it waits for a Go function of the same request")
	// ErrExiting means that PHP is ending: exit() ran, or a fatal error.
	ErrExiting = errors.New("gophper: PHP is exiting")
)

// replyExiting is the guest's reply to a request once PHP is ending.
const replyExiting byte = 'E'

// Message goes to the guest.
type Message interface {
	// Bytes encodes the message. It runs on the guest's goroutine, right
	// before PHP reads the bytes. So nothing PHP releases can make them
	// stale. The Message stays reachable until PHP has read them.
	Bytes() []byte
}

// Host is what a Session runs.
type Host interface {
	// Definitions returns the encoded extensions. Empty means none.
	Definitions() []byte
	// Problem takes a definition that PHP cannot accept.
	Problem(message string)
	// Call runs the function numbered id, and returns its last message. It
	// runs on its own goroutine.
	Call(ctx context.Context, id int32, args []byte) Message
	// Abandoned returns the last message of a call that did not end in time.
	Abandoned(id int32) Message

	// The rest runs on the guest's goroutine.

	// RequestStart and RequestEnd run while no function does. RequestEnd
	// may run twice.
	RequestStart()
	RequestEnd()
	// Release tells that PHP let go of the Go value with this number.
	// Functions may be running.
	Release(handle int64)
	// Entering runs as a function starts, and Leaving as it has ended,
	// before its last message is encoded. depth counts the functions that
	// run, with this one. Fibers can end functions in another order than
	// the reverse. Leaving then runs once, with 1, after the last of them.
	Entering(depth int)
	Leaving(depth int)
	// Idle runs once no function does, after a call or a Release.
	Idle()
	// Collect returns the list of values that Go has no use for any more.
	// Functions may be running.
	Collect() []byte
}

// Session is the host side of one PHP instance.
type Session struct {
	host Host
	// context returns the context of the request being served.
	context func() context.Context
	// timeout returns a channel that is closed when the script runs out of
	// time.
	timeout func() <-chan struct{}
	grace   time.Duration

	// pending is the message that fn_take copies.
	pending []byte
	// asking means that pending is a request.
	asking bool
	// sent keeps the message of pending reachable.
	sent Message
	// ctx is what the functions of this request get. It outlives a call:
	// an iterator that a function returned still uses it.
	ctx    context.Context
	cancel context.CancelCauseFunc
	// base is what the host said the request's context is, as it started. By
	// the end of one, a server may already have the next waiting.
	base context.Context
	// requests go to the innermost call, which is the one that waits.
	requests chan *request

	// Only the guest's goroutine writes these. The lock is for the others.
	mu         sync.Mutex
	calls      []*call
	generation uint64
	// tangled means that a function went on while one that started later
	// runs, in another fiber.
	tangled bool
	// idle is closed while no function runs.
	idle chan struct{}
}

// call is a Go function that is running.
type call struct {
	id int32
	// number is PHP's name for this call.
	number int32
	end    chan outcome
	// serving is the request the guest is working on.
	serving *request
	exiting bool
}

type outcome struct {
	message Message
	panic   *PanicError
}

type request struct {
	generation uint64
	message    Message
	// reply gets nil when the request came too late.
	reply chan []byte
}

// PanicError ends the run when a Go function panics.
type PanicError struct {
	Value any
	Stack []byte
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("panic in a Go function: %v\n\n%s", e.Value, e.Stack)
}

// newPanicError is for a deferred function that recovered v. One that has a
// stack already keeps it.
func newPanicError(v any) *PanicError {
	if p, ok := v.(*PanicError); ok {
		return p
	}
	return &PanicError{Value: v, Stack: debug.Stack()}
}

// Unwrap returns the value if it is an error.
func (e *PanicError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// NewSession returns the session of one instance. A function still running
// grace after it was canceled is left behind.
func NewSession(host Host, current func() context.Context, timeout func() <-chan struct{}, grace time.Duration) *Session {
	idle := make(chan struct{})
	close(idle)
	return &Session{
		host: host, context: current, timeout: timeout, grace: grace,
		requests: make(chan *request), idle: idle,
	}
}

type sessionKey struct{}

// Ticket ties a context to one request of one session.
type Ticket struct {
	session    *Session
	generation uint64
}

// TicketFrom returns the ticket of a context that a Go function got from
// PHP. Another context has none, and Do on that one returns ErrNotInCall.
func TicketFrom(ctx context.Context) Ticket {
	t, _ := ctx.Value(sessionKey{}).(Ticket)
	return t
}

// Do sends PHP a request and returns the reply. Any goroutine may call it,
// and requests take turns.
func (t Ticket) Do(message Message) ([]byte, error) {
	s := t.session
	if s == nil {
		return nil, ErrNotInCall
	}
	s.mu.Lock()
	idle := s.idle
	s.mu.Unlock()
	r := &request{generation: t.generation, message: message, reply: make(chan []byte, 1)}
	select {
	case s.requests <- r:
	case <-idle:
		return nil, ErrNotInCall
	}
	reply := <-r.reply
	switch {
	case reply == nil:
		return nil, ErrNotInCall
	case len(reply) == 1 && reply[0] == replyExiting:
		return nil, ErrExiting
	}
	return reply, nil
}

// Close ends the calls that a run cut short has left. They get ErrExiting.
// It returns a PanicError if the host panics as it lets go of its values.
func (s *Session) Close() (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = newPanicError(v)
		}
	}()
	s.abandon()
	s.stop(nil)
	s.host.RequestEnd()
	return nil
}

// abandon ends the calls that PHP will not go on with.
func (s *Session) abandon() {
	for len(s.calls) > 0 {
		c := s.calls[len(s.calls)-1]
		if c.serving != nil {
			c.serving.reply <- []byte{replyExiting}
			c.serving = nil
		}
		s.stop(ErrExiting)
		s.leave(c)
	}
}

// requestContext returns the context of the request, and makes it at first use.
func (s *Session) requestContext() context.Context {
	if s.ctx == nil {
		ctx := context.WithValue(s.base, sessionKey{}, Ticket{s, s.generation})
		s.ctx, s.cancel = context.WithCancelCause(ctx)
	}
	return s.ctx
}

// stop cancels the context of the request. A shutdown function that PHP
// runs after a timeout gets a new one.
func (s *Session) stop(cause error) {
	if s.ctx != nil {
		s.cancel(cause)
		s.ctx, s.cancel = nil, nil
	}
}

// Guard runs f, and panics with a PanicError if f does.
func Guard(f func()) {
	defer func() {
		if v := recover(); v != nil {
			panic(newPanicError(v))
		}
	}()
	f()
}

func (s *Session) enter(c *call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		s.idle = make(chan struct{})
	}
	s.calls = append(s.calls, c)
}

func (s *Session) leave(c *call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = slices.DeleteFunc(s.calls, func(other *call) bool { return other == c })
	if len(s.calls) == 0 {
		close(s.idle)
	}
}

// start runs a function on its own goroutine, and waits for its first
// message.
func (s *Session) start(id, number int32, args []byte) {
	ctx := s.requestContext()
	c := &call{id: id, number: number, end: make(chan outcome, 1)}
	s.enter(c)
	s.host.Entering(len(s.calls))
	go func() {
		// Goexit runs the deferred function with nothing to recover.
		o := outcome{panic: &PanicError{Value: "runtime.Goexit was called"}}
		defer func() {
			if v := recover(); v != nil {
				o.panic = newPanicError(v)
			}
			c.end <- o
		}()
		o = outcome{message: s.host.Call(ctx, id, args)}
	}()
	s.wait(c)
}

// wait leaves the next message of c in pending: a request, or the last one.
func (s *Session) wait(c *call) {
	timeout, canceled := s.timeout(), s.base.Done()
	var expired <-chan time.Time
	for {
		select {
		case r := <-s.requests:
			switch {
			case r.generation != s.generation:
				r.reply <- nil
			case c.exiting:
				r.reply <- []byte{replyExiting}
			default:
				c.serving = r
				s.send(r.message, true)
				return
			}
		case o := <-c.end:
			s.leave(c)
			if o.panic != nil {
				panic(o.panic)
			}
			s.send(o.message, false)
			return
		case <-timeout:
			timeout = nil
			s.stop(context.DeadlineExceeded)
			expired = time.After(s.grace)
		case <-canceled:
			canceled = nil
			expired = time.After(s.grace)
		case <-expired:
			s.leave(c)
			s.send(s.host.Abandoned(c.id), false)
			return
		}
	}
}

// resume gives the guest's reply to the function that asked, and waits.
func (s *Session) resume(number int32, reply []byte) {
	i := slices.IndexFunc(s.calls, func(c *call) bool { return c.number == number && c.serving != nil })
	if i < 0 {
		// Going on would give the reply to the wrong function.
		panic(fmt.Errorf("hostfn: PHP answers Go function call %d, which asked nothing", number))
	}
	c := s.calls[i]
	s.tangled = s.tangled || i < len(s.calls)-1
	r := c.serving
	c.serving = nil
	if len(reply) == 1 && reply[0] == replyExiting {
		c.exiting = true
	}
	r.reply <- reply
	s.wait(c)
}

// Export adds the host functions to b, the "gophper" host module.
func Export(b wasi.Exports, from func(context.Context) *Session) {
	x := exports{from}
	b["ext_defs"] = x.definitions
	b["ext_problem"] = x.problem
	b["fn_request"] = x.request
	b["fn_call"] = x.call
	b["fn_resume"] = x.resume
	b["fn_take"] = x.take
	b["obj_release"] = x.release
	b["fn_collect"] = x.collect
}

type exports struct {
	from func(context.Context) *Session
}

// definitions writes the encoded extensions, and returns their length. More
// than capacity asks for a retry with that room.
func (x exports) definitions(ctx context.Context, m wasi.Module, out uint32, capacity int32) int32 {
	b := x.from(ctx).host.Definitions()
	if len(b) <= int(capacity) {
		m.Memory().Write(out, b)
	}
	return int32(len(b))
}

func (x exports) problem(ctx context.Context, m wasi.Module, ptr uint32, n int32) {
	b, _ := m.Memory().Read(ptr, uint32(n))
	x.from(ctx).host.Problem(string(b))
}

// request marks the start (1) and the end (0) of a request.
func (x exports) request(ctx context.Context, phase int32) {
	s := x.from(ctx)
	// After a fatal error, PHP leaves its suspended fibers as they are.
	s.abandon()
	s.sent = nil
	if phase == 0 {
		s.stop(nil)
		s.host.RequestEnd()
		return
	}
	s.Begin()
}

// Begin starts a request. The guest tells of its own. A copy of a guest that
// is in the middle of one does not, so its host calls this.
func (s *Session) Begin() {
	s.base = s.context()
	s.mu.Lock()
	s.generation++
	s.mu.Unlock()
	s.host.RequestStart()
}

// call starts a function. number names the call in resume. It returns the
// length of the message that fn_take then copies.
func (x exports) call(ctx context.Context, m wasi.Module, id, number int32, ptr uint32, n int32) int32 {
	s := x.from(ctx)
	args, _ := m.Memory().Read(ptr, uint32(n))
	s.start(id, number, bytes.Clone(args))
	return s.length()
}

// resume returns as call does.
func (x exports) resume(ctx context.Context, m wasi.Module, number int32, ptr uint32, n int32) int32 {
	s := x.from(ctx)
	reply, _ := m.Memory().Read(ptr, uint32(n))
	s.resume(number, bytes.Clone(reply))
	return s.length()
}

// send makes m the pending message.
func (s *Session) send(m Message, asking bool) {
	if !asking && (!s.tangled || len(s.calls) == 0) {
		s.host.Leaving(len(s.calls) + 1)
		s.tangled = false
	}
	s.pending, s.asking, s.sent = m.Bytes(), asking, m
	if len(s.calls) == 0 {
		s.host.Idle()
	}
}

// length is what fn_call and fn_resume return: the length of the pending
// message, or -1 minus it for a request.
func (s *Session) length() int32 {
	n := int32(len(s.pending))
	if s.asking {
		return -1 - n
	}
	return n
}

// release forgets a Go value.
func (x exports) release(ctx context.Context, handle int64) {
	s := x.from(ctx)
	s.host.Release(handle)
	if len(s.calls) == 0 {
		s.host.Idle()
	}
}

// collect makes the list pending, and returns its length. PHP asks while no
// message is.
func (x exports) collect(ctx context.Context) int32 {
	s := x.from(ctx)
	s.sent = nil // It would keep what it names.
	s.pending = s.host.Collect()
	return int32(len(s.pending))
}

// take copies the pending message, and forgets it.
func (x exports) take(ctx context.Context, m wasi.Module, out uint32, capacity int32) int32 {
	s := x.from(ctx)
	n := max(min(len(s.pending), int(capacity)), 0)
	m.Memory().Write(out, s.pending[:n])
	s.pending = nil
	return int32(n)
}
