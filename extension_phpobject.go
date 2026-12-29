//declscope:namespace object

package gophper

import (
	"context"
	"errors"
	"reflect"
	"sync"
)

// Object is a PHP object. It belongs to the request that it came from.
type Object struct {
	//declscope:shared
	class string
	// handle is nil for an enum of an extension, which is encoded in enum.
	//declscope:shared
	handle *phpHandle
	//declscope:shared
	enum []byte
	// value is what an object of a class stands for, or nil.
	//declscope:shared
	value *goValue

	//declscope:shared
	mu sync.Mutex
	//declscope:shared
	adapted map[*classBound]reflect.Value
}

// Class returns the name of the object's class.
func (o *Object) Class() string { return o.class }

// Call calls a method, as PHP code outside the class would. The arguments
// and the result convert as for an any.
func (o *Object) Call(ctx context.Context, method string, args ...any) (any, error) {
	return o.ask(ctx, 'm', func(c *conversion, w *wireWriter) error {
		w.str(method)
		return c.arguments(w, args)
	})
}

// Get reads a property.
func (o *Object) Get(ctx context.Context, property string) (any, error) {
	return o.ask(ctx, 'G', func(_ *conversion, w *wireWriter) error {
		w.str(property)
		return nil
	})
}

// Set assigns to a property.
func (o *Object) Set(ctx context.Context, property string, value any) error {
	_, err := o.ask(ctx, 'P', func(c *conversion, w *wireWriter) error {
		w.str(property)
		return c.dynamic(w, value)
	})
	return err
}

func (o *Object) ask(ctx context.Context, op byte, rest func(*conversion, *wireWriter) error) (out any, err error) {
	c, err := conversionFrom(ctx)
	if err != nil {
		return nil, err
	}
	w := &wireWriter{b: []byte{op}}
	if err := o.encode(c, w); err != nil {
		return nil, ErrNotInCall
	}
	if err := rest(c, w); err != nil {
		return nil, err
	}
	err = c.ask(w, func(r *wireReader) error {
		out, err = codecDecodeAny(c, r)
		return err
	})
	return out, err
}

var errObjectForeign = errors.New("the PHP value belongs to another request")

// encode writes the object for PHP.
//
//declscope:shared
func (o *Object) encode(c *conversion, w *wireWriter) error {
	switch {
	case c.run == nil:
		return errCodecConstant
	case o.enum != nil:
		w.b = append(w.b, o.enum...)
	case !c.run.currentHandle(o.handle):
		return errObjectForeign
	default:
		w.tag(wirePHP)
		w.u64(o.handle.id)
		w.keep = append(w.keep, o)
	}
	return nil
}

// New makes a PHP object, as "new" does. ctx is as for Call.
//
//declscope:ignore qualify // read with the package name
func New(ctx context.Context, class string, args ...any) (o *Object, err error) {
	c, err := conversionFrom(ctx)
	if err != nil {
		return nil, err
	}
	w := &wireWriter{b: []byte{'N'}}
	w.str(class)
	if err := c.arguments(w, args); err != nil {
		return nil, err
	}
	err = c.ask(w, func(r *wireReader) error {
		o, err = codecDecodeObject(c, r)
		return err
	})
	return o, err
}
