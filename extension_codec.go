//declscope:namespace codec

package gophper

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// codec is how values of one Go type look in PHP, and how they cross.
//
//declscope:shared // extension_func.go makes a function from them
type codec struct {
	// arg and ret are the declared types. Nil declares none, which doc then
	// explains. They differ for a class: *User is User, and comes back ?User.
	arg, ret phpType
	// doc is what PHPDoc says, if it says more than the declaration. retDoc
	// is for a result, if that differs.
	doc, retDoc string
	// accepts reports whether the Go type can hold values of a PHP type,
	// so that Params and Returns may name it. Nil means those in arg.
	accepts func(name string) bool
	// returns is accepts for what Returns may name besides. The guest
	// checks each result.
	returns func(name string) bool
	// noArg says why PHP cannot give a value of the type. Nil means it can.
	noArg error
	typ   reflect.Type
	// nilable means that null can become the zero value of the Go type.
	nilable bool
	// decode sets v, the zero value, from the next value in r.
	decode func(c *callState, r *wireReader, v reflect.Value) error
	encode func(c *callState, w *wireWriter, v reflect.Value) error
}

// holds reports whether every name of t is one the Go type can hold.
//
//declscope:shared
func (c *codec) holds(t phpType) bool {
	for _, name := range t {
		ok := name == "null" && c.nilable || c.arg.has(name)
		if !ok && c.accepts != nil {
			ok = c.accepts(name)
		}
		if !ok {
			return false
		}
	}
	return true
}

// gives is holds for Returns.
//
//declscope:shared
func (c *codec) gives(t phpType) bool {
	for _, name := range t {
		ok := c.holds(phpType{name}) || c.ret.has(name)
		if !ok && c.returns != nil {
			ok = c.returns(name)
		}
		if !ok {
			return false
		}
	}
	return true
}

// docType is the type for PHPDoc.
func (c *codec) docType() string {
	if c.doc != "" {
		return c.doc
	}
	return c.arg.String()
}

// codecMismatch is a value inside an array that the Go type cannot take. The
// guest has checked the declared types already.
//
//declscope:shared
type codecMismatch struct {
	path string
	//declscope:private
	want, given string
}

func (e *codecMismatch) Error() string {
	return fmt.Sprintf("must be of type %s, %s given", e.want, e.given)
}

// codecRange is a value that the Go type cannot hold.
//
//declscope:shared
type codecRange struct {
	path, message string
}

func (e *codecRange) Error() string { return e.message }

// codecAt adds a step to the path of an error from inside an array.
func codecAt(err error, key string) error {
	switch e := err.(type) {
	case *codecMismatch:
		e.path = "[" + key + "]" + e.path
	case *codecRange:
		e.path = "[" + key + "]" + e.path
	}
	return err
}

// codecSkip reads the next value and returns its PHP type. It gives back
// what PHP holds for it.
//
//declscope:shared
func codecSkip(c *callState, r *wireReader) string {
	switch r.tag() {
	case wireNull:
		return "null"
	case wireFalse:
		return "false"
	case wireTrue:
		return "true"
	case wireInt:
		r.u64()
		return "int"
	case wireFloat:
		r.u64()
		return "float"
	case wireString:
		r.str()
		return "string"
	case wireArray:
		for range r.u32() {
			codecSkip(c, r)
			codecSkip(c, r)
		}
		return "array"
	case wirePHP:
		id := r.u64()
		kind, class := r.tag(), r.str()
		r.tag() // the traits
		if kind == wireKindDate {
			codecDate(r)
		}
		c.run.giveBackHandle(handleOnce(id))
		if kind == wireKindResource {
			return "resource"
		}
		return class
	case wireGo:
		r.u64()
		id, class := r.u64(), r.str()
		r.tag() // the traits
		c.run.giveBackHandle(handleOnce(id))
		return class
	case wireEnum:
		class := c.set.bound[r.u32()]
		r.str()
		return class.name
	}
	panic(errWire)
}

// codecDrain skips what an error left unread.
//
//declscope:shared
func codecDrain(c *callState, r *wireReader) {
	defer func() {
		if v := recover(); v != nil && v != errWire {
			panic(v)
		}
	}()
	for len(r.b) > 0 {
		codecSkip(c, r)
	}
}

// codecScope finds the codecs for the definitions of one extension, whose
// conversions it has.
//
//declscope:shared
type codecScope struct {
	set  *extensionSet
	ext  *Extension
	done map[reflect.Type]*codec
}

//declscope:shared
var codecErrorType = reflect.TypeFor[error]()

// find returns the codec of t. A recursive type finds the codec being made.
//
//declscope:shared
func (s *codecScope) find(t reflect.Type) (*codec, error) {
	if c := s.done[t]; c != nil {
		return c, nil
	}
	c := &codec{typ: t}
	s.done[t] = c
	made, err := s.make(t)
	if err != nil {
		delete(s.done, t)
		return nil, err
	}
	*c = *made
	c.typ = t
	return c, nil
}

func (s *codecScope) make(t reflect.Type) (*codec, error) {
	if conv := s.ext.converts[t]; conv != nil {
		return s.converted(t, conv)
	}
	if c, err := s.special(t); c != nil || err != nil {
		return c, err
	}
	switch t.Kind() {
	case reflect.Bool:
		return &codec{
			arg: phpType{"bool"}, ret: phpType{"bool"},
			accepts: func(n string) bool { return n == "false" || n == "true" },
			decode: func(c *callState, r *wireReader, v reflect.Value) error {
				switch r.peek() {
				case wireTrue, wireFalse:
					v.SetBool(r.tag() == wireTrue)
					return nil
				}
				return &codecMismatch{want: "bool", given: codecSkip(c, r)}
			},
			encode: func(_ *callState, w *wireWriter, v reflect.Value) error { w.boolean(v.Bool()); return nil },
		}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if t.PkgPath() == "time" && t.Name() == "Duration" {
			return nil, errors.New("time.Duration has no PHP type; use ext.Convert(time.Duration.Seconds, ...) or an int")
		}
		return codecInt(t), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return codecUint(t), nil
	case reflect.Float32, reflect.Float64:
		return &codec{
			arg: phpType{"float"}, ret: phpType{"float"},
			accepts: func(n string) bool { return n == "int" },
			decode: func(c *callState, r *wireReader, v reflect.Value) error {
				switch r.peek() {
				case wireFloat:
					r.tag()
					v.SetFloat(math.Float64frombits(r.u64()))
					return nil
				case wireInt:
					r.tag()
					v.SetFloat(float64(int64(r.u64())))
					return nil
				}
				return &codecMismatch{want: "float", given: codecSkip(c, r)}
			},
			encode: func(_ *callState, w *wireWriter, v reflect.Value) error { w.float(v.Float()); return nil },
		}, nil
	case reflect.String:
		return &codec{
			arg: phpType{"string"}, ret: phpType{"string"},
			decode: func(c *callState, r *wireReader, v reflect.Value) error {
				if r.peek() != wireString {
					return &codecMismatch{want: "string", given: codecSkip(c, r)}
				}
				r.tag()
				v.SetString(r.str())
				return nil
			},
			encode: func(_ *callState, w *wireWriter, v reflect.Value) error { w.string(v.String()); return nil },
		}, nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return codecBytes(), nil
		}
		return s.list(t)
	case reflect.Array:
		return s.list(t)
	case reflect.Map:
		return s.dict(t)
	case reflect.Struct:
		return s.shape(t)
	case reflect.Pointer:
		return s.pointer(t)
	case reflect.Interface:
		if t.NumMethod() == 0 {
			return codecAny(s), nil
		}
		return nil, fmt.Errorf("the interface %s has no PHP type; register it with ext.Interface[%s]", t, t)
	}
	return nil, fmt.Errorf("%s has no PHP type; give it one with ext.Convert", t)
}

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

// codecTooBig is the error for an unsigned integer above PHP_INT_MAX.
func codecTooBig(v reflect.Value) error {
	return &codecRange{message: fmt.Sprintf("%d does not fit in a PHP int; return a string or a float", v.Interface())}
}

func codecInt(t reflect.Type) *codec {
	return &codec{
		arg: phpType{"int"}, ret: phpType{"int"},
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() != wireInt {
				return &codecMismatch{want: "int", given: codecSkip(c, r)}
			}
			r.tag()
			i := int64(r.u64())
			if v.OverflowInt(i) {
				low := int64(-1) << (t.Bits() - 1)
				return &codecRange{message: fmt.Sprintf("must be between %d and %d", low, -(low + 1))}
			}
			v.SetInt(i)
			return nil
		},
		encode: func(_ *callState, w *wireWriter, v reflect.Value) error {
			w.integer(v.Int())
			return nil
		},
	}
}

func codecUint(t reflect.Type) *codec {
	return &codec{
		arg: phpType{"int"}, ret: phpType{"int"},
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() != wireInt {
				return &codecMismatch{want: "int", given: codecSkip(c, r)}
			}
			r.tag()
			i := int64(r.u64())
			if i < 0 || v.OverflowUint(uint64(i)) {
				if t.Bits() == 64 {
					return &codecRange{message: "must be greater than or equal to 0"}
				}
				return &codecRange{message: fmt.Sprintf("must be between 0 and %d", uint64(1)<<t.Bits()-1)}
			}
			v.SetUint(uint64(i))
			return nil
		},
		encode: func(_ *callState, w *wireWriter, v reflect.Value) error {
			if v.Uint() > math.MaxInt64 {
				return codecTooBig(v)
			}
			w.integer(int64(v.Uint()))
			return nil
		},
	}
}

func codecBytes() *codec {
	return &codec{
		arg: phpType{"string"}, ret: phpType{"string"},
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() != wireString {
				return &codecMismatch{want: "string", given: codecSkip(c, r)}
			}
			r.tag()
			v.SetBytes([]byte(r.str()))
			return nil
		},
		encode: func(_ *callState, w *wireWriter, v reflect.Value) error { w.string(string(v.Bytes())); return nil },
	}
}

// list is the codec of slices and Go arrays.
func (s *codecScope) list(t reflect.Type) (*codec, error) {
	elem, err := s.find(t.Elem())
	if err != nil {
		return nil, err
	}
	return &codec{
		arg: phpType{"array"}, ret: phpType{"array"},
		doc:     "list<" + codecDocOf(elem) + ">",
		noArg:   elem.noArg,
		nilable: t.Kind() == reflect.Slice,
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() != wireArray {
				return &codecMismatch{want: "array", given: codecSkip(c, r)}
			}
			r.tag()
			n := int(r.u32())
			if t.Kind() == reflect.Slice {
				// Each entry takes two bytes at least.
				if n > len(r.b)/2 {
					panic(errWire)
				}
				v.Set(reflect.MakeSlice(t, n, n))
			} else if n != t.Len() {
				return &codecRange{message: fmt.Sprintf("must have %d elements, %d given", t.Len(), n)}
			}
			for i := range n {
				if key := r.tag(); key == wireString {
					r.str()
					return &codecRange{message: "must be a list"}
				} else if r.u64() != uint64(i) {
					return &codecRange{message: "must be a list"}
				}
				if err := elem.decode(c, r, v.Index(i)); err != nil {
					return codecAt(err, strconv.Itoa(i))
				}
			}
			return nil
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
			w.array(v.Len())
			return w.nest(func() error {
				for i := range v.Len() {
					w.integer(int64(i))
					if err := elem.encode(c, w, v.Index(i)); err != nil {
						return codecAt(err, strconv.Itoa(i))
					}
				}
				return nil
			})
		},
	}, nil
}

// codecDocOf names an element. While a recursive type is being made, its
// codec has no name yet.
//
//declscope:shared
func codecDocOf(c *codec) string {
	if d := c.docType(); d != "" {
		return d
	}
	return "array"
}

// dict is the codec of maps.
func (s *codecScope) dict(t reflect.Type) (*codec, error) {
	intKey := false
	switch t.Key().Kind() {
	case reflect.String:
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		intKey = true
	default:
		return nil, fmt.Errorf("%s has no PHP type: the keys of a PHP array are strings and ints", t)
	}
	elem, err := s.find(t.Elem())
	if err != nil {
		return nil, err
	}
	key := "string"
	if intKey {
		key = "int"
	}
	return &codec{
		arg: phpType{"array"}, ret: phpType{"array"},
		doc:     "array<" + key + ", " + codecDocOf(elem) + ">",
		noArg:   elem.noArg,
		nilable: true,
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() != wireArray {
				return &codecMismatch{want: "array", given: codecSkip(c, r)}
			}
			r.tag()
			m := reflect.MakeMap(t)
			for range r.u32() {
				k := reflect.New(t.Key()).Elem()
				name := ""
				switch tag := r.tag(); {
				case tag == wireInt:
					i := int64(r.u64())
					name = strconv.FormatInt(i, 10)
					if !intKey {
						// PHP turns the key "1" into an int.
						k.SetString(name)
					} else if k.OverflowInt(i) {
						return &codecRange{message: "has the key " + name + ", which is out of range"}
					} else {
						k.SetInt(i)
					}
				case intKey:
					r.str()
					return &codecRange{message: "must have int keys only"}
				default:
					k.SetString(r.str())
				}
				e := reflect.New(t.Elem()).Elem()
				if err := elem.decode(c, r, e); err != nil {
					return codecAt(err, cmp.Or(name, strconv.Quote(k.String())))
				}
				m.SetMapIndex(k, e)
			}
			v.Set(m)
			return nil
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
			keys := v.MapKeys()
			slices.SortFunc(keys, func(a, b reflect.Value) int {
				if intKey {
					return cmp.Compare(a.Int(), b.Int())
				}
				return cmp.Compare(a.String(), b.String())
			})
			w.array(len(keys))
			return w.nest(func() error {
				for _, k := range keys {
					name := ""
					switch {
					case !intKey:
						w.string(k.String())
						name = strconv.Quote(k.String())
					default:
						w.integer(k.Int())
						name = strconv.FormatInt(k.Int(), 10)
					}
					if err := elem.encode(c, w, v.MapIndex(k)); err != nil {
						return codecAt(err, name)
					}
				}
				return nil
			})
		},
	}, nil
}

// pointer is the codec of *T: T or null.
func (s *codecScope) pointer(t reflect.Type) (*codec, error) {
	if t.Elem().Kind() == reflect.Struct && t.Elem() != codecTimeType && s.ext.converts[t.Elem()] == nil {
		return nil, fmt.Errorf("%s is not a class; register it with ext.Class[%s], or use %s for an array", t, t.Elem().Name(), t.Elem())
	}
	elem, err := s.find(t.Elem())
	if err != nil {
		return nil, err
	}
	if elem.nilable {
		return nil, fmt.Errorf("%s has no PHP type: %s can be nil already", t, t.Elem())
	}
	doc := ""
	if elem.doc != "" {
		doc = elem.doc + "|null"
	}
	return &codec{
		arg: elem.arg.orNull(), ret: elem.ret.orNull(), doc: doc, accepts: elem.accepts, returns: elem.returns, noArg: elem.noArg, nilable: true,
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() == wireNull {
				r.tag()
				return nil
			}
			p := reflect.New(t.Elem())
			if err := elem.decode(c, r, p.Elem()); err != nil {
				if e, ok := err.(*codecMismatch); ok && e.path == "" {
					e.want = elem.arg.orNull().String()
				}
				return err
			}
			v.Set(p)
			return nil
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			return elem.encode(c, w, v.Elem())
		},
	}, nil
}

// codecAny is the codec of any. It writes a value as its own type does.
func codecAny(s *codecScope) *codec {
	return &codec{
		arg: phpType{"mixed"}, ret: phpType{"mixed"},
		accepts: func(string) bool { return true },
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			x, err := codecDecodeAny(c, r)
			if err == nil && x != nil {
				v.Set(reflect.ValueOf(x))
			}
			return err
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
			if v.IsNil() {
				w.tag(wireNull)
				return nil
			}
			return codecEncodeAny(c, s.ext, w, v.Elem())
		},
	}
}

// codecDecodeAny reads any value.
//
//declscope:shared
func codecDecodeAny(c *callState, r *wireReader) (any, error) {
	switch r.peek() {
	case wirePHP:
		v := codecDecodePHP(c, r)
		switch v.kind {
		case wireKindDate:
			return v.time, nil
		case wireKindResource:
			return &Stream{&phpStream{call: c, object: v.object}}, nil
		}
		return v.object, nil
	case wireGo:
		v, id, class, err := codecDecodeGo(c, r)
		if err != nil {
			return nil, err
		}
		c.run.releaseHandle(v, id, class)
		return v.ptr.Interface(), nil
	case wireEnum:
		v, err := codecDecodeEnum(c, r)
		if err != nil {
			return nil, err
		}
		return v.Interface(), nil
	}
	switch r.tag() {
	case wireNull:
		return nil, nil
	case wireFalse:
		return false, nil
	case wireTrue:
		return true, nil
	case wireInt:
		return int64(r.u64()), nil
	case wireFloat:
		return math.Float64frombits(r.u64()), nil
	case wireString:
		return r.str(), nil
	case wireArray:
		n := int(r.u32())
		if n > len(r.b)/2 {
			panic(errWire)
		}
		keys, vals, list := make([]string, n), make([]any, n), true
		for i := range n {
			if r.tag() == wireInt {
				k := int64(r.u64())
				list = list && k == int64(i)
				keys[i] = strconv.FormatInt(k, 10)
			} else {
				list = false
				keys[i] = r.str()
			}
			var err error
			if vals[i], err = codecDecodeAny(c, r); err != nil {
				return nil, codecAt(err, keys[i])
			}
		}
		if list {
			return vals, nil
		}
		m := make(map[string]any, n)
		for i, k := range keys {
			m[k] = vals[i]
		}
		return m, nil
	}
	panic(errWire)
}

// codecEncodeAny writes a value by its own type.
//
//declscope:shared
func codecEncodeAny(c *callState, e *Extension, w *wireWriter, v reflect.Value) error {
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

// codecField is one key of the array a struct becomes.
//
//declscope:shared
type codecField struct {
	name  string
	index []int
	//declscope:private
	optional bool
	typ      reflect.Type
}

// codecFields lists the keys of a struct, as encoding/json would: embedded
// structs are flattened, a shallower field hides a deeper one, and two at
// the same depth hide each other.
//
//declscope:shared // Class.Fields finds properties by the same names
func codecFields(t reflect.Type) []codecField {
	type level struct {
		t     reflect.Type
		index []int
	}
	var out []codecField
	seen := map[string]bool{}
	visited := map[reflect.Type]bool{}
	for next := []level{{t, nil}}; len(next) > 0; {
		var deeper []level
		var here []codecField
		count := map[string]int{}
		for _, l := range next {
			if visited[l.t] {
				continue
			}
			visited[l.t] = true
			for f := range l.t.Fields() {
				index := append(slices.Clone(l.index), f.Index...)
				tag, tagged := f.Tag.Lookup("php")
				if !tagged {
					tag = f.Tag.Get("json")
				}
				if tag == "-" {
					continue
				}
				name, opts, _ := strings.Cut(tag, ",")
				if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
					deeper = append(deeper, level{f.Type, index})
					continue
				}
				if !f.IsExported() {
					continue
				}
				name = cmp.Or(name, f.Name)
				count[name]++
				here = append(here, codecField{
					name: name, index: index, typ: f.Type,
					optional: f.Type.Kind() == reflect.Pointer || strings.Contains(opts, "omitempty") || strings.Contains(opts, "omitzero"),
				})
			}
		}
		for _, f := range here {
			if !seen[f.name] && count[f.name] == 1 {
				out = append(out, f)
			}
		}
		for name := range count {
			seen[name] = true
		}
		next = deeper
	}
	slices.SortStableFunc(out, func(a, b codecField) int { return slices.Compare(a.index, b.index) })
	return out
}

// shape is the codec of a struct: an array with a key for each field.
func (s *codecScope) shape(t reflect.Type) (*codec, error) {
	fields := codecFields(t)
	if len(fields) == 0 && t.NumField() > 0 {
		return nil, fmt.Errorf("%s has no exported fields to make an array of; give it a type with ext.Convert", t)
	}
	codecs := make([]*codec, len(fields))
	byName := make(map[string]int, len(fields))
	docs := make([]string, len(fields))
	var noArg error
	for i, f := range fields {
		var err error
		if f.typ.Kind() == reflect.Func && s.ext.converts[f.typ] == nil {
			return nil, fmt.Errorf("field %s of %s is a function, which an array cannot hold; give one of the types an ext.Convert", f.name, t)
		}
		if codecs[i], err = s.find(f.typ); err != nil {
			return nil, fmt.Errorf("field %s of %s: %w", f.name, t, err)
		}
		if noArg == nil {
			noArg = codecs[i].noArg
		}
		byName[f.name] = i
		mark := ""
		if f.optional {
			mark = "?"
		}
		docs[i] = f.name + mark + ": " + codecDocOf(codecs[i])
	}
	return &codec{
		arg: phpType{"array"}, ret: phpType{"array"},
		doc: "array{" + strings.Join(docs, ", ") + "}", noArg: noArg,
		decode: func(c *callState, r *wireReader, v reflect.Value) error {
			if r.peek() != wireArray {
				return &codecMismatch{want: "array", given: codecSkip(c, r)}
			}
			r.tag()
			found := make([]bool, len(fields))
			for range r.u32() {
				name := ""
				if r.tag() == wireInt {
					name = strconv.FormatInt(int64(r.u64()), 10)
				} else {
					name = r.str()
				}
				i, ok := byName[name]
				if !ok {
					codecSkip(c, r)
					continue
				}
				found[i] = true
				if r.peek() == wireNull && fields[i].optional && codecs[i].nilable {
					r.tag()
					continue
				}
				if err := codecs[i].decode(c, r, v.FieldByIndex(fields[i].index)); err != nil {
					return codecAt(err, strconv.Quote(name))
				}
			}
			for i, ok := range found {
				if !ok && !fields[i].optional {
					return &codecMismatch{path: "[" + strconv.Quote(fields[i].name) + "]", want: codecs[i].arg.String(), given: "none"}
				}
			}
			return nil
		},
		encode: func(c *callState, w *wireWriter, v reflect.Value) error {
			w.array(len(fields))
			return w.nest(func() error {
				for i, f := range fields {
					w.string(f.name)
					if err := codecs[i].encode(c, w, v.FieldByIndex(f.index)); err != nil {
						return codecAt(err, strconv.Quote(f.name))
					}
				}
				return nil
			})
		},
	}, nil
}
