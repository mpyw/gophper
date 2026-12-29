//declscope:namespace codec

package gophper

import (
	"fmt"
	"io"
	"reflect"
	"slices"
)

var codecStreamType = reflect.TypeFor[*Stream]()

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
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() == wirePHP {
				p := codecDecodePHP(c, r)
				if p.kind != wireKindResource {
					return &codecMismatch{want: "resource", given: p.name()}
				}
				s := &phpStream{call: c, object: p.object}
				if t == codecStreamType {
					v.Set(reflect.ValueOf(&Stream{s}))
				} else {
					v.Set(reflect.ValueOf(s))
				}
				return nil
			}
			return &codecMismatch{want: "resource", given: codecSkip(c, r)}
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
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
