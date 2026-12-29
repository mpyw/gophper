//declscope:namespace codec

package gophper

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// function is the codec of a func type.
func (s *codecScope) function(t reflect.Type) (*codec, error) {
	f := &Func{ext: s.ext, kind: funcKindClosure, name: "{closure}", what: "function"}
	b := &funcBound{Func: f}
	in := slices.Collect(t.Ins())
	if len(in) > 0 && in[0] == funcContextType {
		b.ctx, in = true, in[1:]
	}
	out := slices.Collect(t.Outs())
	if n := len(out); n > 0 && out[n-1] == codecErrorType {
		b.failing, out = true, out[:n-1]
	}
	var asArg error
	if !b.failing {
		asArg = fmt.Errorf("the last result of %s must be an error, for the exceptions of PHP", t)
	}
	if len(out) > 1 {
		return nil, fmt.Errorf("%s returns more than a value and an error", t)
	}
	docs := make([]string, len(in))
	for i, p := range in {
		variadic := t.IsVariadic() && i == len(in)-1
		if variadic {
			p = p.Elem()
		}
		c, err := s.find(p)
		if err != nil {
			return nil, fmt.Errorf("parameter of %s: %w", t, err)
		}
		b.params = append(b.params, funcParam{
			paramSpec: paramSpec{name: "arg" + strconv.Itoa(i+1)}, codec: c, declared: c.arg, variadic: variadic, typ: p,
		})
		docs[i] = codecDocOf(c)
		if variadic {
			docs[i] += "..."
		}
	}
	b.ret = phpType{"void"}
	result := "void"
	want := ""
	if len(out) == 1 {
		c, err := s.find(out[0])
		if err != nil {
			return nil, fmt.Errorf("result of %s: %w", t, err)
		}
		b.result, b.ret, result, want = c, c.ret, codecDocOf(c), c.arg.wire()
		if asArg == nil {
			asArg = c.noArg
		}
	}
	doc := "(" + strings.Join(docs, ", ") + "): " + result
	signature := s.set.signature(b)
	return &codec{
		arg: phpType{"callable"}, ret: phpType{"Closure"}, doc: "callable" + doc, retDoc: "Closure" + doc,
		accepts: func(name string) bool { return strings.EqualFold(name, "Closure") },
		nilable: true, noArg: asArg,
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if !codecHasTrait(r, codecCallable) {
				return &codecMismatch{want: "callable", given: codecSkip(c, r)}
			}
			o, err := codecDecodeObject(c, r)
			if err != nil {
				return err
			}
			v.Set(reflect.MakeFunc(t, func(args []reflect.Value) []reflect.Value {
				return codecCallback(c, o, b, want, t, args)
			}))
			return nil
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			if c.run == nil {
				return errCodecConstant
			}
			w.tag(wireClosure)
			w.ref(&goValue{closure: &goClosure{v, b, c}}, false)
			w.u32(uint32(signature))
			return nil
		},
	}, nil
}

// codecCallback calls a PHP function that Go has as a func of type t.
func codecCallback(c *callState, fn *Object, b *funcBound, want string, t reflect.Type, args []reflect.Value) []reflect.Value {
	results := make([]reflect.Value, t.NumOut())
	for i := range results {
		results[i] = reflect.New(t.Out(i)).Elem()
	}
	err := func() error {
		if b.ctx {
			ctx, _ := args[0].Interface().(interface{ Value(any) any })
			args = args[1:]
			var from *callState
			if ctx != nil {
				from, _ = ctx.Value(callStateKey{}).(*callState)
			}
			if from == nil {
				return ErrNotInCall
			}
			// The one of a later call in the same request is as good.
			if from.ticket != c.ticket {
				return ErrNotInCall
			}
		}
		w := &wireWriter{b: []byte{'f'}}
		if fn.encode(c, w) != nil {
			return ErrNotInCall
		}
		w.str(want)
		if t.IsVariadic() {
			last := args[len(args)-1]
			args = args[: len(args)-1 : len(args)-1]
			for i := range last.Len() {
				args = append(args, last.Index(i))
			}
		}
		w.u32(uint32(len(args)))
		for i, a := range args {
			if err := b.param(i).encode(c, w, a); err != nil {
				return fmt.Errorf("gophper: argument %d of the callback: %w", i+1, err)
			}
		}
		return c.ask(w, func(r *wireReader) error {
			if b.result == nil {
				return nil
			}
			if err := b.result.decode(c, r, results[0]); err != nil {
				return codecCallbackError("The value the callback returned", err)
			}
			return nil
		})
	}()
	if err != nil {
		results[len(results)-1].Set(reflect.ValueOf(err))
	}
	return results
}

// codecCallbackError makes a value of PHP that has the wrong type throw what
// it would as an argument.
func codecCallbackError(what string, err error) error {
	switch e := err.(type) {
	case *codecMismatch:
		return &throwError{"TypeError", what + e.path + " " + e.Error()}
	case *codecRange:
		return &throwError{"ValueError", what + e.path + " " + e.Error()}
	}
	return err
}
