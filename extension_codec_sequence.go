//declscope:namespace codec

package gophper

import (
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/mpyw/gophper/internal/hostfn"
)

// sequence is the codec of iter.Seq and iter.Seq2.
func (s *codecScope) sequence(t reflect.Type) (*codec, error) {
	yield := slices.Collect(t.In(0).Ins())
	failing := len(yield) == 2 && yield[1] == codecErrorType
	var key *codec
	var err error
	valueType := yield[len(yield)-1]
	if failing {
		valueType = yield[0]
	} else if len(yield) == 2 {
		if key, err = s.find(yield[0]); err != nil {
			return nil, fmt.Errorf("key of %s: %w", t, err)
		}
	}
	value, err := s.find(valueType)
	if err != nil {
		return nil, fmt.Errorf("value of %s: %w", t, err)
	}
	keyDoc, noArg := "", value.noArg
	if key != nil {
		keyDoc = codecDocOf(key) + ", "
		if noArg == nil {
			noArg = key.noArg
		}
	}
	doc := "<" + keyDoc + codecDocOf(value) + ">"
	return &codec{
		arg: phpType{"iterable"}, ret: phpType{"Iterator"}, doc: "iterable" + doc, retDoc: "Iterator" + doc,
		accepts: func(name string) bool { return name == "array" || codecIsClass(name) },
		returns: func(name string) bool {
			return slices.ContainsFunc([]string{"iterable", "Traversable", `Gophper\Iterator`}, func(s string) bool { return strings.EqualFold(s, name) })
		},
		nilable: true, noArg: noArg,
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			each, err := codecSequence(c, r, key, value)
			if err != nil {
				return err
			}
			// The Go function cannot see an error in the middle, unless the
			// second value is one.
			v.Set(reflect.MakeFunc(t, func(args []reflect.Value) []reflect.Value {
				stopped := false
				yield := func(k, v reflect.Value) bool {
					in := []reflect.Value{v}
					if failing {
						in = append(in, reflect.Zero(codecErrorType))
					} else if key != nil {
						in = []reflect.Value{k, v}
					}
					stopped = !args[0].Call(in)[0].Bool()
					return !stopped
				}
				err := ErrNotInCall
				if !c.over.Load() {
					err = each(yield)
				}
				switch {
				case err == nil:
				case failing && !stopped:
					args[0].Call([]reflect.Value{reflect.Zero(valueType), reflect.ValueOf(err)})
				default:
					c.fail(err)
				}
				return nil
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
			v = codecGuarded(t, v)
			it := &goIterator{state: &goIteratorState{}, key: key, value: value, call: c, failing: failing}
			if len(yield) == 2 {
				next, stop := iter.Pull2(v.Seq2())
				it.stop = stop
				it.next = func() (any, any, bool) {
					k, v, ok := next()
					if !ok {
						return nil, nil, false
					}
					return k.Interface(), v.Interface(), true
				}
			} else {
				next, stop := iter.Pull(v.Seq())
				it.stop = stop
				it.next = func() (any, any, bool) {
					v, ok := next()
					if !ok {
						return nil, nil, false
					}
					return nil, v.Interface(), true
				}
			}
			w.tag(wireIterator)
			w.ref(&goValue{iter: it}, false)
			return nil
		},
	}, nil
}

// codecGuarded makes a panic of the iterator v keep its stack. iter.Pull
// raises it again on another goroutine.
func codecGuarded(t reflect.Type, v reflect.Value) reflect.Value {
	return reflect.MakeFunc(t, func(in []reflect.Value) []reflect.Value {
		hostfn.Guard(func() { v.Call(in) })
		return nil
	})
}

// codecSequence reads an iterable. The function it returns goes through it.
func codecSequence(c *callState, r *wireReader, key, value *codec) (func(yield func(k, v reflect.Value) bool) error, error) {
	// between is what goes between the key and the value.
	pair := func(r *wireReader, between func()) (k, v reflect.Value, err error) {
		name := codecKeyName(r)
		if key == nil {
			codecSkip(c, r)
		} else {
			k = reflect.New(key.typ).Elem()
			if key.typ.Kind() == reflect.String && r.peek() == wireInt {
				// PHP turns the key "1" into an int.
				r.tag()
				k.SetString(strconv.FormatInt(int64(r.u64()), 10))
			} else if err := key.decode(c, r, k); err != nil {
				return k, v, codecAt(err, "key")
			}
		}
		between()
		v = reflect.New(value.typ).Elem()
		if err := value.decode(c, r, v); err != nil {
			return k, v, codecAt(err, name)
		}
		return k, v, nil
	}
	switch r.peek() {
	case wireArray:
		r.tag()
		n := int(r.u32())
		if n > len(r.b)/2 {
			panic(errWire)
		}
		items := make([][2]reflect.Value, n)
		for i := range items {
			k, v, err := pair(r, func() {})
			if err != nil {
				return nil, err
			}
			items[i] = [2]reflect.Value{k, v}
		}
		return func(yield func(k, v reflect.Value) bool) error {
			for _, it := range items {
				if !yield(it[0], it[1]) {
					break
				}
			}
			return nil
		}, nil
	}
	if !codecHasTrait(r, codecTraversable) {
		return nil, &codecMismatch{want: "iterable", given: codecSkip(c, r)}
	}
	o, err := codecDecodeObject(c, r)
	if err != nil {
		return nil, err
	}
	return func(yield func(k, v reflect.Value) bool) (err error) {
		w := &wireWriter{b: []byte{'i'}}
		if o.encode(c, w) != nil {
			return ErrNotInCall
		}
		var id uint32
		if err := c.ask(w, func(r *wireReader) error { r.tag(); id = uint32(r.u64()); return nil }); err != nil {
			return err
		}
		op := func(op byte) *wireWriter {
			w := &wireWriter{b: []byte{op}}
			w.u32(id)
			return w
		}
		defer func() {
			// This runs the finally of a generator. Any other error means
			// that PHP is gone, and the iterator with it.
			e := c.ask(op('x'), func(*wireReader) error { return nil })
			if _, ok := errors.AsType[*Exception](e); ok && err == nil {
				err = e
			}
		}()
		for {
			var k, v reflect.Value
			end := false
			err := c.ask(op('n'), func(r *wireReader) (err error) {
				if r.tag() == wireNull {
					end = true
					return nil
				}
				// The array is [key, value].
				r.u32()
				index := func() { codecSkip(c, r) }
				index()
				k, v, err = pair(r, index)
				return codecCallbackError("The value of the iterator", err)
			})
			if err != nil || end {
				return err
			}
			if !yield(k, v) {
				return nil
			}
		}
	}, nil
}

// codecKeyName is the key that comes next, for a message.
func codecKeyName(r *wireReader) string {
	ahead := &wireReader{r.b}
	switch ahead.tag() {
	case wireInt:
		return strconv.FormatInt(int64(ahead.u64()), 10)
	case wireString:
		return strconv.Quote(ahead.str())
	}
	return "?"
}
