//declscope:namespace conversion

package gophper

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/mpyw/gophper/internal/hostfn"
)

// conversion is the state of the values of one call.
//
//declscope:shared
type conversion struct {
	set *extensionSet
	// run is nil while a constant is converted, before PHP runs.
	run *extensionRun
	// ext is the extension of the function, whose Convert holds.
	ext    *Extension
	ticket hostfn.Ticket
	// over is set when the function has returned.
	over atomic.Bool

	mu sync.Mutex
	// failed is what stopped an iter.Seq argument, which cannot tell.
	failed error
}

//declscope:shared
type conversionKey struct{}

// newConversion returns the state of a call that got ctx.
//
//declscope:shared
func newConversion(ctx context.Context, r *extensionRun, e *Extension) *conversion {
	return &conversion{set: r.set, run: r, ext: e, ticket: hostfn.TicketFrom(ctx)}
}

// context is what the Go function gets.
//
//declscope:shared
func (c *conversion) context(ctx context.Context) context.Context {
	return context.WithValue(ctx, conversionKey{}, c)
}

// conversionFrom returns the state for a call of PHP with ctx.
//
//declscope:shared
func conversionFrom(ctx context.Context) (*conversion, error) {
	c, _ := ctx.Value(conversionKey{}).(*conversion)
	if c == nil {
		return nil, ErrNotInCall
	}
	return c, nil
}

//declscope:shared
func (c *conversion) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed == nil {
		c.failed = err
	}
}

// ask sends PHP a request. decode reads the reply.
//
//declscope:shared
func (c *conversion) ask(w *wireWriter, decode func(r *wireReader) error) (err error) {
	reply, err := c.ticket.Do(&runMessage{c.run, runRequest, w})
	if err != nil {
		return err
	}
	defer func() {
		switch v := recover(); v {
		case nil:
		case errWire:
			err = errWire
		default:
			panic(v)
		}
	}()
	r := &wireReader{reply}
	if r.tag() == 'X' {
		return c.exception(r)
	}
	if err := decode(r); err != nil {
		codecDrain(c, r)
		return err
	}
	return nil
}

//declscope:shared
func (c *conversion) dynamic(w *wireWriter, v any) error {
	if v == nil {
		w.tag(wireNull)
		return nil
	}
	return codecEncodeAny(c, c.ext, w, reflect.ValueOf(v))
}

//declscope:shared
func (c *conversion) arguments(w *wireWriter, args []any) error {
	w.u32(uint32(len(args)))
	for i, a := range args {
		if err := c.dynamic(w, a); err != nil {
			return fmt.Errorf("gophper: argument %d: %w", i+1, err)
		}
	}
	return nil
}
