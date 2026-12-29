//declscope:namespace call

package gophper

import (
	"context"

	"github.com/mpyw/gophper/internal/hostfn"
)

var (
	// ErrNotInCall is the error of calling PHP at a time or with a context
	// that does not allow it. PHP must be waiting for a Go function of the
	// request, and the context must come from the one that function got.
	ErrNotInCall = hostfn.ErrNotInCall
	// ErrExiting is the error of calling PHP once it is ending, because of
	// exit() or a fatal error. PHP waits for the Go function to return.
	//declscope:ignore qualify // of the same calls as ErrNotInCall
	ErrExiting = hostfn.ErrExiting
)

// Call calls a PHP function by name. The arguments and the result convert as
// for an any. ctx must come from the one that the running Go function got.
func Call(ctx context.Context, function string, args ...any) (out any, err error) {
	c, err := conversionFrom(ctx)
	if err != nil {
		return nil, err
	}
	w := &wireWriter{b: []byte{'f'}}
	w.string(function)
	w.str("") // any result
	if err := c.arguments(w, args); err != nil {
		return nil, err
	}
	err = c.ask(w, func(r *wireReader) error {
		out, err = codecDecodeAny(c, r)
		return err
	})
	return out, err
}
