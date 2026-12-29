//declscope:namespace convert

package gophper

import (
	"fmt"
	"reflect"
)

// Convert makes T appear in PHP as P does. A UUID becomes a string with
//
//	ext.Convert(uuid.UUID.String, uuid.Parse)
//
// An error of from becomes a ValueError. A nil from makes T a type for
// results only. The conversion holds in this extension alone.
func (e *Extension) Convert[T, P any](to func(T) P, from func(P) (T, error)) *Extension {
	e.define()
	t, where := reflect.TypeFor[T](), extensionSite()
	switch {
	case to == nil:
		e.problem(where, "Convert of %s: to is nil", t)
	case e.converts[t] != nil:
		e.problem(where, "Convert of %s: there is one already", t)
	}
	e.converts[t] = &convert{as: reflect.TypeFor[P](), to: reflect.ValueOf(to), from: reflect.ValueOf(from)}
	return e
}

// convert is what Extension.Convert registers for a Go type.
//
//declscope:shared
type convert struct {
	//declscope:private
	as reflect.Type
	//declscope:private
	to, from reflect.Value // from may be nil
}

//declscope:shared
func (s *codecScope) converted(t reflect.Type, conv *convert) (*codec, error) {
	if s.ext.converts[conv.as] != nil {
		return nil, fmt.Errorf("Convert: %s becomes %s, which is converted itself", t, conv.as)
	}
	as, err := s.find(conv.as)
	if err != nil {
		return nil, fmt.Errorf("Convert: %s becomes %w", t, err)
	}
	noArg := as.noArg
	if conv.from.IsNil() {
		noArg = fmt.Errorf("%s is for results only, because its Convert has no from", t)
	}
	return &codec{
		arg: as.arg, ret: as.ret, doc: as.doc, retDoc: as.retDoc, accepts: as.accepts, returns: as.returns, noArg: noArg,
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
			p := reflect.New(conv.as).Elem()
			if err := as.decode(c, r, p); err != nil {
				return err
			}
			out := conv.from.Call([]reflect.Value{p})
			if err, _ := out[1].Interface().(error); err != nil {
				return &codecRange{message: err.Error()}
			}
			v.Set(out[0])
			return nil
		},
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
			return as.encode(c, w, conv.to.Call([]reflect.Value{v})[0])
		},
	}, nil
}
