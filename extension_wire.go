//declscope:namespace wire

package gophper

import (
	"encoding/binary"
	"errors"
	"math"
)

// Values cross between PHP and Go in a small binary encoding, which
// gophper-wasm's ABI.md describes. Each starts with a tag. Numbers are
// little-endian. A string is its u32 length, its bytes, and a NUL.
//
//declscope:shared // extension_codec.go reads and writes them
const (
	wireNull   byte = 'N'
	wireFalse  byte = 'F'
	wireTrue   byte = 'T'
	wireInt    byte = 'i' // int64
	wireFloat  byte = 'd' // float64
	wireString byte = 's'
	wireArray  byte = 'a' // u32 count, then a key (int or string) and a value for each

	// A value of PHP that Go holds: its u64 number, then a kind (wireKind),
	// the name of its class, and for a date the wireTime. To PHP only the
	// number goes.
	wirePHP byte = 'p'
	// An object that stands for a Go value: the value's u64 number. To PHP
	// the u32 index of its class follows. From PHP, it is the number of the
	// object, held as for wirePHP or 0, the name of its class and its traits.
	wireGo   byte = 'g'
	wireEnum byte = 'e' // u32 index of the class, name of the case

	// These go to PHP only.
	wireTime     byte = 't' // i64 seconds, u32 microseconds, name or offset of the zone
	wireClosure  byte = 'c' // u64 number, u32 index of the signature
	wireIterator byte = 'I' // u64 number
	wireStream   byte = 'S' // u64 number, u32 flags

	//declscope:private
	wireKindObject   byte = 'o'
	wireKindDate     byte = 'd'
	wireKindResource byte = 'r'
)

//declscope:shared
var errWire = errors.New("gophper: bad data from PHP")

// wireWriter appends encoded data.
//
//declscope:shared
type wireWriter struct {
	b []byte
	// refs are the numbers of Go values to fill in when the data goes to
	// PHP. Until then, PHP may let go of an object that has one.
	refs []wireRef
	// keep holds the PHP values in b, so that Go does not give them back
	// before PHP has read it.
	keep []any
	// depth is how many arrays the next value is in.
	//
	//declscope:private
	depth int
}

// wireMaxDepth is the guest's limit too. It stops a value that is inside
// itself.
const wireMaxDepth = 512

// nest runs f, which writes the entries of an array.
//
//declscope:shared
func (w *wireWriter) nest(f func() error) error {
	if w.depth >= wireMaxDepth {
		return errors.New("the value is nested too deeply")
	}
	w.depth++
	defer func() { w.depth-- }()
	return f()
}

// wireRef is a place for a u64 number at an offset, and for a class index
// after it.
//
//declscope:shared
type wireRef struct {
	at    int
	value *goValue
	class bool
}

// ref leaves a place for the number of a Go value.
//
//declscope:shared
func (w *wireWriter) ref(v *goValue, class bool) {
	w.refs = append(w.refs, wireRef{len(w.b), v, class})
	w.u64(0)
	if class {
		w.u32(0)
	}
}

// append adds what another writer has.
//
//declscope:shared
func (w *wireWriter) append(o *wireWriter) {
	for _, r := range o.refs {
		r.at += len(w.b)
		w.refs = append(w.refs, r)
	}
	w.b, w.keep = append(w.b, o.b...), append(w.keep, o.keep...)
}

//declscope:shared
func (w *wireWriter) tag(t byte) { w.b = append(w.b, t) }

//declscope:shared
func (w *wireWriter) u32(v uint32) { w.b = binary.LittleEndian.AppendUint32(w.b, v) }

//declscope:shared
func (w *wireWriter) u64(v uint64) { w.b = binary.LittleEndian.AppendUint64(w.b, v) }

//declscope:shared
func (w *wireWriter) str(s string) {
	w.u32(uint32(len(s)))
	w.b = append(append(w.b, s...), 0)
}

//declscope:shared
func (w *wireWriter) integer(v int64) { w.tag(wireInt); w.u64(uint64(v)) }

//declscope:shared
func (w *wireWriter) float(v float64) { w.tag(wireFloat); w.u64(math.Float64bits(v)) }

//declscope:shared
func (w *wireWriter) string(v string) { w.tag(wireString); w.str(v) }

//declscope:shared
func (w *wireWriter) array(length int) { w.tag(wireArray); w.u32(uint32(length)) }

//declscope:shared
func (w *wireWriter) boolean(v bool) {
	if v {
		w.tag(wireTrue)
	} else {
		w.tag(wireFalse)
	}
}

// wireReader reads encoded data. A read past the end panics with errWire,
// which wireGuard turns into an error. The guest is ours, so it is a bug.
//
//declscope:shared
type wireReader struct{ b []byte }

func (r *wireReader) take(n int) []byte {
	if n < 0 || len(r.b) < n {
		panic(errWire)
	}
	b := r.b[:n]
	r.b = r.b[n:]
	return b
}

//declscope:shared
func (r *wireReader) tag() byte { return r.take(1)[0] }

//declscope:shared
func (r *wireReader) u32() uint32 { return binary.LittleEndian.Uint32(r.take(4)) }

//declscope:shared
func (r *wireReader) u64() uint64 { return binary.LittleEndian.Uint64(r.take(8)) }

//declscope:shared
func (r *wireReader) str() string {
	b := r.take(int(r.u32()) + 1)
	return string(b[:len(b)-1])
}

//declscope:shared
func (r *wireReader) peek() byte {
	if len(r.b) == 0 {
		panic(errWire)
	}
	return r.b[0]
}
