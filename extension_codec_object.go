//declscope:namespace codec

package gophper

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"time"
)

var codecObjectType = reflect.TypeFor[*Object]()

// errCodecConstant keeps objects out of constants: a constant is made
// before there is a request to own one.
//
//declscope:shared
var errCodecConstant = errors.New("a constant can only be a scalar, or an array of them")

// codecIsClass reports whether a name in a type is that of a class.
func codecIsClass(name string) bool { return !slices.Contains(phpBuiltinTypes, name) }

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
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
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
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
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
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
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
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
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
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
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
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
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

func codecDecodeEnum(c *callState, r *wireReader) (reflect.Value, error) {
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

func (v codecPHPValue) name() string {
	if v.kind == wireKindResource {
		return "resource"
	}
	return v.object.class
}

func codecDecodePHP(c *callState, r *wireReader) codecPHPValue {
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

// codecDecodeGo reads an object that stands for a Go value: the value, the
// number that PHP holds the object under, and the name of its class.
func codecDecodeGo(c *callState, r *wireReader) (*goValue, handleReturn, string, error) {
	r.tag()
	number := int64(r.u64())
	id, class := handleOnce(r.u64()), r.str()
	r.tag() // the traits
	v, err := c.run.value(number)
	return v, id, class, err
}

// codecDecodeObject reads any object.
//
//declscope:shared // New in extension_object.go
func codecDecodeObject(c *callState, r *wireReader) (*Object, error) {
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
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			o, err := codecDecodeObject(c, r)
			if err == nil {
				v.Set(reflect.ValueOf(o))
			}
			return err
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			o, _ := v.Interface().(*Object) // its type
			return o.encode(c, w)
		},
	}
}
