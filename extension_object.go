//declscope:namespace codec

package gophper

import (
	"errors"
	"fmt"
	"io"
	"iter"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mpyw/gophper/internal/hostfn"
)

var (
	codecTimeType   = reflect.TypeFor[time.Time]()
	codecObjectType = reflect.TypeFor[*Object]()
	codecStreamType = reflect.TypeFor[*Stream]()
)

// errCodecConstant keeps objects out of constants: a constant is made
// before there is a request to own one.
//
//declscope:shared
var errCodecConstant = errors.New("a constant can only be a scalar, or an array of them")

// phpIsClassType reports whether a name in a type is that of a class.
func codecIsClass(name string) bool { return !slices.Contains(phpBuiltinTypes, name) }

// special returns the codec of a type that is not converted by its kind, or
// nil.
func (s *codecScope) special(t reflect.Type) (*codec, error) {
	switch t {
	case codecTimeType:
		return codecTime(), nil
	case codecObjectType:
		return codecObject(), nil
	case codecStreamType:
		return codecStream(t), nil
	}
	if c := s.set.classes[t]; c != nil {
		switch c.kind {
		case classKindEnum:
			return codecEnum(c), nil
		case classKindInterface:
			return s.iface(t, c), nil
		}
		return nil, fmt.Errorf("%s is the class %s; use *%s", t, c.name, t)
	}
	if t.Kind() == reflect.Pointer {
		if c := s.set.classes[t.Elem()]; c != nil && c.kind == classKindClass {
			return s.object(t, c), nil
		}
	}
	if t.Kind() == reflect.Interface && codecIsStream(t) {
		return codecStream(t), nil
	}
	if t.Kind() == reflect.Func {
		if t.NumOut() == 0 && (t.CanSeq() || t.CanSeq2()) {
			return s.sequence(t)
		}
		return s.function(t)
	}
	return nil, nil
}

// ---- Objects of classes ----

func (s *codecScope) object(t reflect.Type, class *classBound) *codec {
	return &codec{
		arg: phpType{class.name}, ret: phpType{class.name, "null"}, nilable: true,
		accepts: func(name string) bool {
			// A subclass is as good.
			c := s.set.named(name)
			for ; c != nil; c = c.parent {
				if c == class {
					return true
				}
			}
			return false
		},
		returns: codecIsClass,
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
			if r.peek() != wireGo {
				return &codecMismatch{want: class.name, given: codecSkip(c, r)}
			}
			o, id, given, err := codecDecodeGo(c, r)
			if err != nil {
				return err
			}
			c.run.releaseHandle(o, id, given)
			p := o.pointer(t)
			if !p.IsValid() {
				return &codecMismatch{want: class.name, given: given}
			}
			v.Set(p)
			return nil
		},
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			if c.run == nil {
				return errCodecConstant
			}
			w.tag(wireGo)
			w.ref(&goValue{class: class, ptr: v}, true)
			return nil
		},
	}
}

func (s *codecScope) iface(t reflect.Type, class *classBound) *codec {
	return &codec{
		arg: phpType{class.name}, ret: phpType{class.name}, nilable: true,
		returns: codecIsClass,
		accepts: func(name string) bool {
			c := s.set.named(name)
			return c != nil && c.t != nil && (c.kind == classKindClass && reflect.PointerTo(c.t).Implements(t) || c.t.Implements(t))
		},
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
			var o *Object
			switch r.peek() {
			case wireEnum:
				e, err := codecDecodeEnum(c, r)
				if err != nil {
					return err
				}
				if !e.Type().Implements(t) {
					return &codecMismatch{want: class.name, given: c.set.classes[e.Type()].name}
				}
				v.Set(e)
				return nil
			case wireGo:
				g, id, given, err := codecDecodeGo(c, r)
				if err != nil {
					return err
				}
				if p := g.pointer(t); p.IsValid() {
					c.run.releaseHandle(g, id, given)
					v.Set(p)
					return nil
				}
				o = c.run.handleObject(g, id, given)
			case wirePHP:
				var err error
				if o, err = codecDecodeObject(c, r); err != nil {
					return &codecMismatch{want: class.name, given: "resource"}
				}
			default:
				return &codecMismatch{want: class.name, given: codecSkip(c, r)}
			}
			if !class.adapt.IsValid() || class.adapt.IsNil() {
				return &codecMismatch{want: class.name, given: o.class}
			}
			a, err := c.run.adapt(o, class)
			if err == nil {
				v.Set(a)
			}
			return err
		},
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			if c.run == nil {
				return errCodecConstant
			}
			if o := c.run.adaptedObject(v.Elem()); o != nil {
				return o.encode(c, w)
			}
			at := v.Elem().Type()
			if s.set.classes[at] == nil && (at.Kind() != reflect.Pointer || s.set.classes[at.Elem()] == nil) {
				return fmt.Errorf("a %s is not a value of a registered class", at)
			}
			return codecEncodeAny(c, s.ext, w, v.Elem())
		},
	}
}

func codecEnum(class *classBound) *codec {
	return &codec{
		arg: phpType{class.name}, ret: phpType{class.name}, returns: codecIsClass,
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
			if r.peek() != wireEnum {
				return &codecMismatch{want: class.name, given: codecSkip(c, r)}
			}
			e, err := codecDecodeEnum(c, r)
			if err != nil {
				return err
			}
			if e.Type() != v.Type() {
				return &codecMismatch{want: class.name, given: c.set.classes[e.Type()].name}
			}
			v.Set(e)
			return nil
		},
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
			if c.run == nil {
				return errCodecConstant
			}
			for _, k := range class.cases {
				if k.value == v.Interface() {
					w.tag(wireEnum)
					w.u32(uint32(class.index))
					w.str(k.name)
					return nil
				}
			}
			value := strconv.Quote(v.String())
			if v.Kind() != reflect.String {
				value = fmt.Sprintf("%d", v.Interface())
			}
			return &codecRange{message: fmt.Sprintf("%s is not a valid backing value for enum %s", value, class.name)}
		},
	}
}

func codecDecodeEnum(c *conversion, r *wireReader) (reflect.Value, error) {
	r.tag()
	class, name := c.set.bound[r.u32()], r.str()
	for _, k := range class.cases {
		if k.name == name {
			return reflect.ValueOf(k.value), nil
		}
	}
	return reflect.Value{}, errWire
}

// ---- Objects of PHP ----

// Traits of an object, as gophper-wasm's compat/gophper_ext.h has them.
const (
	codecCallable    = 1
	codecTraversable = 2
)

// codecHasTrait tells whether the next value is an object with the trait. PHP
// checks the types of arguments, but not of what is in an array.
func codecHasTrait(r *wireReader, trait byte) bool {
	p := *r
	switch p.tag() {
	case wirePHP:
		p.u64()
		p.tag()
	case wireGo:
		p.u64()
		p.u64()
	default:
		return false
	}
	p.str()
	return p.tag()&trait != 0
}

// codecPHPValue is a value with the tag wirePHP.
type codecPHPValue struct {
	kind byte
	*phpHandle
	time time.Time
}

func codecDecodePHP(c *conversion, r *wireReader) codecPHPValue {
	r.tag()
	id := r.u64()
	v := codecPHPValue{kind: r.tag()}
	v.phpHandle = c.run.receiveHandle(id, r.str())
	r.tag() // the traits
	if v.kind == wireKindDate {
		v.time = codecDate(r)
	}
	return v
}

// codecDate reads what follows the class of a date.
func codecDate(r *wireReader) time.Time {
	sec, usec := int64(r.u64()), int64(r.u32())
	zone := r.str()
	loc := time.UTC
	if zone == "" {
		if offset := int(int32(r.u32())); offset != 0 {
			loc = time.FixedZone("", offset)
		}
	} else if l, err := time.LoadLocation(zone); err == nil {
		loc = l
	}
	return time.Unix(sec, usec*1000).In(loc)
}

// codecDecodeGo reads an object that stands for a Go value: the value, the
// number that PHP holds the object under, and the name of its class.
func codecDecodeGo(c *conversion, r *wireReader) (*goValue, handleReturn, string, error) {
	r.tag()
	number := int64(r.u64())
	id, class := handleOnce(r.u64()), r.str()
	r.tag() // the traits
	v, err := c.run.value(number)
	return v, id, class, err
}

// codecDecodeObject reads any object.
//
//declscope:shared // extension_php.go's New
func codecDecodeObject(c *conversion, r *wireReader) (*Object, error) {
	switch r.peek() {
	case wirePHP:
		if v := codecDecodePHP(c, r); v.kind != wireKindResource {
			return v.object, nil
		}
		return nil, &codecMismatch{want: "object", given: "resource"}
	case wireGo:
		v, id, class, err := codecDecodeGo(c, r)
		if err != nil {
			return nil, err
		}
		return c.run.handleObject(v, id, class), nil
	case wireEnum:
		at := r.b
		r.tag()
		class := c.set.bound[r.u32()]
		r.str()
		return &Object{class: class.name, enum: slices.Clone(at[:len(at)-len(r.b)])}, nil
	}
	return nil, &codecMismatch{want: "object", given: codecSkip(c, r)}
}

func codecObject() *codec {
	return &codec{
		arg: phpType{"object"}, ret: phpType{"object", "null"}, nilable: true,
		accepts: func(name string) bool { return codecIsClass(name) || name == "self" },
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
			o, err := codecDecodeObject(c, r)
			if err == nil {
				v.Set(reflect.ValueOf(o))
			}
			return err
		},
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			o, _ := v.Interface().(*Object) // its type
			return o.encode(c, w)
		},
	}
}

func codecTime() *codec {
	return &codec{
		arg: phpType{"DateTimeInterface"}, ret: phpType{"DateTimeImmutable"},
		accepts: func(name string) bool {
			return slices.ContainsFunc([]string{"DateTimeInterface", "DateTime", "DateTimeImmutable"},
				func(s string) bool { return strings.EqualFold(s, name) })
		},
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
			if r.peek() == wirePHP {
				p := codecDecodePHP(c, r)
				if p.kind == wireKindDate {
					v.Set(reflect.ValueOf(p.time))
					return nil
				}
				return &codecMismatch{want: "DateTimeInterface", given: p.name()}
			}
			return &codecMismatch{want: "DateTimeInterface", given: codecSkip(c, r)}
		},
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
			if c.run == nil {
				return errCodecConstant
			}
			t, _ := v.Interface().(time.Time) // its type
			w.tag(wireTime)
			w.u64(uint64(t.Unix()))
			w.u32(uint32(t.Nanosecond() / 1000))
			w.str(codecZone(t))
			return nil
		},
	}
}

func (v codecPHPValue) name() string {
	if v.kind == wireKindResource {
		return "resource"
	}
	return v.object.class
}

// codecZone names the zone of t so that PHP finds it, or gives its offset.
// A name such as "JST" of time.FixedZone may mean something else to PHP.
func codecZone(t time.Time) string {
	_, offset := t.Zone()
	name := t.Location().String()
	if name == "UTC" {
		return name
	}
	if strings.Contains(name, "/") {
		if l, err := time.LoadLocation(name); err == nil {
			if _, o := t.In(l).Zone(); o == offset {
				return name
			}
		}
	}
	sign := '+'
	if offset < 0 {
		sign, offset = '-', -offset
	}
	s := fmt.Sprintf("%c%02d:%02d", sign, offset/3600, offset/60%60)
	if offset%60 != 0 {
		s += fmt.Sprintf(":%02d", offset%60)
	}
	return s
}

// ---- Streams ----

// codecIsStream reports whether an interface is made of io.Reader,
// io.Writer, io.Closer and io.Seeker only.
func codecIsStream(t reflect.Type) bool {
	if t.NumMethod() == 0 || !reflect.TypeFor[*phpStream]().Implements(t) {
		return false
	}
	for m := range t.Methods() {
		if !slices.Contains([]string{"Read", "Write", "Close", "Seek"}, m.Name) {
			return false
		}
	}
	return true
}

// Flags of a stream, as gophper-wasm's compat/gophper_ext_iter.c has them.
const (
	codecStreamRead  = 1
	codecStreamWrite = 2
	codecStreamSeek  = 4
)

func codecStream(t reflect.Type) *codec {
	return &codec{
		doc: "resource", nilable: true,
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
			if r.peek() == wirePHP {
				p := codecDecodePHP(c, r)
				if p.kind != wireKindResource {
					return &codecMismatch{want: "resource", given: p.name()}
				}
				s := &phpStream{conv: c, object: p.object}
				if t == codecStreamType {
					v.Set(reflect.ValueOf(&Stream{s}))
				} else {
					v.Set(reflect.ValueOf(s))
				}
				return nil
			}
			return &codecMismatch{want: "resource", given: codecSkip(c, r)}
		},
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			if c.run == nil {
				return errCodecConstant
			}
			x := v.Interface()
			if s, ok := x.(*Stream); ok {
				x = s.ReadWriteCloser
			}
			if s, ok := x.(*phpStream); ok {
				return s.object.encode(c, w)
			}
			flags, stream := uint32(0), &goStream{any: x}
			if r, ok := x.(io.Reader); ok && (t == codecStreamType || t.Implements(reflect.TypeFor[io.Reader]())) {
				flags, stream.reader = flags|codecStreamRead, r
			}
			if wr, ok := x.(io.Writer); ok && (t == codecStreamType || t.Implements(reflect.TypeFor[io.Writer]())) {
				flags, stream.writer = flags|codecStreamWrite, wr
			}
			if sk, ok := x.(io.Seeker); ok {
				flags, stream.seeker = flags|codecStreamSeek, sk
			}
			if flags&(codecStreamRead|codecStreamWrite) == 0 {
				return fmt.Errorf("a %s can neither read nor write", t)
			}
			w.tag(wireStream)
			w.ref(&goValue{stream: stream}, false)
			w.u32(flags)
			return nil
		},
	}
}

// ---- Functions ----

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
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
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
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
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
func codecCallback(c *conversion, fn *Object, b *funcBound, want string, t reflect.Type, args []reflect.Value) []reflect.Value {
	results := make([]reflect.Value, t.NumOut())
	for i := range results {
		results[i] = reflect.New(t.Out(i)).Elem()
	}
	err := func() error {
		if b.ctx {
			ctx, _ := args[0].Interface().(interface{ Value(any) any })
			args = args[1:]
			var from *conversion
			if ctx != nil {
				from, _ = ctx.Value(conversionKey{}).(*conversion)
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

// ---- Iterators ----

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
		decode: func(c *conversion, r *wireReader, v reflect.Value) error {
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
		encode: func(c *conversion, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			if c.run == nil {
				return errCodecConstant
			}
			v = codecGuarded(t, v)
			it := &goIterator{state: &goIteratorState{}, key: key, value: value, conv: c, failing: failing}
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
func codecSequence(c *conversion, r *wireReader, key, value *codec) (func(yield func(k, v reflect.Value) bool) error, error) {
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

// ---- any ----

// codecEncodeAny writes a value by its own type.
//
//declscope:shared
func codecEncodeAny(c *conversion, e *Extension, w *wireWriter, v reflect.Value) error {
	if c.run != nil {
		if o := c.run.adaptedObject(v); o != nil {
			return o.encode(c, w)
		}
	}
	elem, err := c.set.dynamic(e, v.Type())
	if err != nil {
		return err
	}
	return elem.encode(c, w, v)
}
