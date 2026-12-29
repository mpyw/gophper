//declscope:namespace set

package gophper

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
)

// extensionSet is the extensions of one run, compiled together: their
// classes are common to all of them.
//
//declscope:shared
type extensionSet struct {
	defs  []byte
	exts  []*Extension
	funcs []*funcBound
	// bound are the classes in the order that PHP registers them.
	bound   []*classBound
	classes map[reflect.Type]*classBound
	//declscope:private
	names map[string]*classBound // in lower case
	// closures are the signatures of functions that PHP gets as values. The
	// first takes and returns anything, for those found later.
	//
	//declscope:private
	closures []*funcBound
	//declscope:private
	sealed bool

	// The guest's values are converted on the goroutine of each function.
	//
	//declscope:private
	mu sync.Mutex
	//declscope:private
	scopes map[*Extension]*codecScope
}

// setCompile checks the definitions, and returns every mistake.
//
//declscope:shared // extension.go's Err, and each run
func setCompile(exts []*Extension) (*extensionSet, error) {
	if len(exts) == 0 {
		return nil, nil
	}
	var key strings.Builder
	for _, e := range exts {
		if e == nil {
			return nil, errExtensionNil
		}
		fmt.Fprintf(&key, "%p,", e) //nolint:errcheck // a strings.Builder never fails
	}
	first := exts[0]
	first.mu.Lock()
	defer first.mu.Unlock()
	if s := first.sets[key.String()]; s != nil {
		return s, nil
	}
	s, err := setLink(exts)
	if err != nil {
		return nil, err
	}
	// Until all are fixed, a definition may still change them.
	for _, e := range exts {
		if !e.fixed.Load() {
			return s, nil
		}
	}
	if first.sets == nil {
		first.sets = map[string]*extensionSet{}
	}
	first.sets[key.String()] = s
	return s, nil
}

// named finds a class of the set by its PHP name, or nil.
//
//declscope:shared
func (s *extensionSet) named(name string) *classBound { return s.names[strings.ToLower(name)] }

// signature gives a function type its number.
//
//declscope:shared
func (s *extensionSet) signature(b *funcBound) int {
	if s.sealed {
		return 0
	}
	s.closures = append(s.closures, b)
	return len(s.closures) - 1
}

// setLinker makes an extensionSet, and collects what is wrong.
//
//declscope:shared
type setLinker struct {
	*extensionSet
	//declscope:private
	errs []error
	// taken has where each name was defined.
	//
	//declscope:private
	taken map[string]string
}

//declscope:shared
func (l *setLinker) fail(where, what, format string, args ...any) {
	l.errs = append(l.errs, fmt.Errorf("%s: %s: %w", where, what, fmt.Errorf(format, args...)))
}

// unique records a name. PHP ignores the case of most.
func (l *setLinker) unique(where, kind, name, key string) {
	key = kind + " " + key
	if at, ok := l.taken[key]; ok {
		l.fail(where, kind+" "+name, "defined at %s already", at)
		return
	}
	l.taken[key] = where
}

func setLink(exts []*Extension) (*extensionSet, error) {
	s := &extensionSet{
		exts: exts, scopes: map[*Extension]*codecScope{},
		classes: map[reflect.Type]*classBound{}, names: map[string]*classBound{},
	}
	l := &setLinker{extensionSet: s, taken: map[string]string{}}
	for _, e := range exts {
		l.errs = append(l.errs, e.problems...)
		l.unique(e.where, "extension", e.name, strings.ToLower(e.name))
		s.scopes[e] = &codecScope{set: s, ext: e, done: map[reflect.Type]*codec{}}
	}
	l.order()
	generic := reflect.TypeFor[func(...any) (any, error)]()
	if _, err := s.scopes[exts[0]].find(generic); err != nil {
		return nil, err
	}

	// body has everything, and shape all that compiled PHP depends on: a
	// constant may differ between runs that share opcache's files.
	body, shape := &wireWriter{}, &wireWriter{}
	body.u32(uint32(len(exts)))
	for _, e := range exts {
		for _, w := range []*wireWriter{body, shape} {
			w.str(e.where)
			w.str(e.name)
			w.str(e.version)
		}
		body.u32(uint32(len(e.consts)))
		for _, c := range e.consts {
			// Only the namespace of a constant ignores case.
			i := strings.LastIndex(c.name, `\`) + 1
			l.unique(c.where, "constant", c.name, strings.ToLower(c.name[:i])+c.name[i:])
			l.constant(body, e, "constant "+c.name, c)
			shape.str(c.name)
		}
		funcs := &wireWriter{}
		n := 0
		for _, f := range e.funcs {
			l.unique(f.where, "function", f.name, strings.ToLower(f.name))
			if l.function(funcs, f) != nil {
				n++
			}
		}
		for _, w := range []*wireWriter{body, shape} {
			w.u32(uint32(n))
			w.append(funcs)
		}
	}
	classes := &wireWriter{}
	classes.u32(uint32(len(s.bound)))
	for _, c := range s.bound {
		l.class(classes, c)
	}
	classes.u32(uint32(len(s.closures)))
	for _, b := range s.closures {
		b.define(classes, runCallClosure)
	}
	s.sealed = true
	if len(l.errs) > 0 {
		return nil, errors.Join(l.errs...)
	}
	body.append(classes)
	shape.append(classes)
	hash := sha256.Sum256(shape.b)
	w := &wireWriter{}
	w.str(string(hash[:]))
	s.defs = append(w.b, body.b...)
	return s, nil
}

// order finds the parents, and sorts the classes so that each comes after
// what it needs.
func (l *setLinker) order() {
	for _, e := range l.exts {
		for _, d := range e.classes {
			key := strings.ToLower(d.name)
			l.unique(d.where, "class", d.name, key)
			c := &classBound{classDef: d}
			if d.t != nil {
				if have := l.classes[d.t]; have != nil {
					l.fail(d.where, d.what(), "%s is %s already, defined at %s", d.t, have.what(), have.where)
					continue
				}
				l.classes[d.t] = c
			}
			l.names[key] = c
			l.bound = append(l.bound, c)
		}
	}
	for _, c := range l.bound {
		l.parent(c)
	}
	// The walk up ends at a class with no parent here, unless it is a loop.
	for _, c := range l.bound {
		root := c
		for c.depth = 0; root.parent != nil && c.depth <= len(l.bound); root = root.parent {
			c.depth++
		}
		if c.depth > len(l.bound) {
			l.fail(c.where, c.what(), "it extends itself")
			c.parent = nil
			continue
		}
		if c.throwable = c.kind == classKindClass && root.classDef.parent != ""; !c.throwable || c.t == nil {
			continue
		}
		if !reflect.PointerTo(c.t).Implements(codecErrorType) {
			l.fail(c.where, c.what(), "it extends %s, so *%s must be an error", root.classDef.parent, c.t)
			c.throwable = false
		}
		if c.clone.IsValid() {
			l.fail(c.where, c.what(), "PHP cannot clone an exception, so Clone does nothing")
		}
	}
	for _, c := range l.bound {
		if c.kind == classKindInterface {
			c.depth = l.interfaceDepth(c, len(l.bound))
		}
	}
	stage := map[classKind]int{classKindInterface: 0, classKindEnum: 1, classKindClass: 2}
	slices.SortFunc(l.bound, func(a, b *classBound) int {
		return cmp.Or(cmp.Compare(stage[a.kind], stage[b.kind]), cmp.Compare(a.depth, b.depth), cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)))
	})
	for i, c := range l.bound {
		c.index = i
	}
}

func (l *setLinker) interfaceDepth(c *classBound, limit int) int {
	depth := 0
	if limit < 0 {
		l.fail(c.where, c.what(), "it extends itself")
		return 0
	}
	for _, name := range c.interfaces {
		if p := l.named(name); p != nil && p.kind == classKindInterface {
			if depth = max(depth, l.interfaceDepth(p, limit-1)+1); depth > len(l.bound) {
				return depth
			}
		}
	}
	return depth
}

// parent links c to the class it extends, if that is one of the set.
func (l *setLinker) parent(c *classBound) {
	p := l.named(c.classDef.parent)
	if c.classDef.parent == "" || p == nil {
		return
	}
	switch {
	case p.kind != classKindClass:
		l.fail(c.where, c.what(), "it cannot extend %s; use Implements", p.what())
	case p.t == nil:
		c.parent = p
	case c.t == nil:
		l.fail(c.where, c.what(), "it cannot extend %s, which has a Go value", p.name)
	default:
		f, ok := c.t.FieldByName(p.t.Name())
		if c.t.Kind() != reflect.Struct || !ok || !f.Anonymous || f.Type != p.t || len(f.Index) != 1 {
			l.fail(c.where, c.what(), "%s must embed %s, the struct of %s, to extend it", c.t, p.t, p.name)
			return
		}
		if !f.IsExported() {
			l.fail(c.where, c.what(), "%s embeds %s, which is not exported", c.t, p.t)
			return
		}
		c.parent, c.embed = p, f.Index
	}
}

// constant writes a constant.
func (l *setLinker) constant(w *wireWriter, e *Extension, what string, c extensionConst) {
	typ, value := "null", &wireWriter{b: []byte{wireNull}}
	if c.value != nil {
		codec, err := l.dynamic(e, reflect.TypeOf(c.value))
		if err == nil {
			value = &wireWriter{}
			err = codec.encode(&conversion{set: l.extensionSet, ext: e}, value, reflect.ValueOf(c.value))
			typ = codec.ret.wire()
		}
		if err != nil {
			l.fail(c.where, what, "%w", err)
		}
	}
	w.str(c.where)
	w.str(c.name)
	w.str(typ)
	w.str(string(value.b))
}

// function writes a function, and returns nil if it is wrong.
//
//declscope:shared
func (l *setLinker) function(w *wireWriter, f *Func) *funcBound {
	b, errs := f.bind(l.scopes[f.ext])
	if len(errs) > 0 {
		l.errs = append(l.errs, errs...)
		return nil
	}
	b.define(w, len(l.funcs))
	l.funcs = append(l.funcs, b)
	return b
}

// Flags of a class, as gophper-wasm's compat/gophper_ext.h has them.
const (
	//declscope:shared
	setClassFinal     = 1
	setClassClone     = 2
	setClassSerialize = 4
	setClassAdapts    = 8
	setClassPlain     = 16
)

func (l *setLinker) class(w *wireWriter, c *classBound) {
	w.u32(uint32(slices.Index(l.exts, c.ext)))
	w.tag(byte(c.kind))
	backing := byte('i')
	if c.kind == classKindEnum && c.t.Kind() == reflect.String {
		backing = 's'
	}
	w.tag(backing)
	w.str(c.where)
	w.str(c.name)
	flags := uint32(0)
	for _, f := range []struct {
		on  bool
		bit uint32
	}{
		{c.kind == classKindClass && !c.open, setClassFinal}, {c.clone.IsValid() && !c.clone.IsNil(), setClassClone}, {c.serialize != nil, setClassSerialize},
		{c.adapt.IsValid() && !c.adapt.IsNil(), setClassAdapts}, {c.kind == classKindClass && c.t == nil, setClassPlain},
	} {
		if f.on {
			flags |= f.bit
		}
	}
	w.u32(flags)
	w.str(c.classDef.parent)
	doc := ""
	if c.doc != "" {
		doc = funcDocBlock(setDocLines(c.doc))
	}
	w.str(doc)
	w.u32(uint32(len(c.interfaces)))
	for _, name := range c.interfaces {
		w.str(name)
		l.implements(c, name)
	}

	members := map[string]string{}
	unique := func(where, kind, name, key string) {
		if at, ok := members[kind+key]; ok {
			l.fail(where, c.what(), "%s %s: defined at %s already", kind, name, at)
		}
		members[kind+key] = where
	}
	// Cases are constants to PHP.
	for i, list := range [][]extensionConst{c.consts, c.cases} {
		w.u32(uint32(len(list)))
		for _, k := range list {
			unique(k.where, "constant", k.name, k.name)
			if i == 1 {
				// The value is the backing one, and not the enum's.
				v := reflect.ValueOf(k.value)
				if v.Kind() == reflect.String {
					k.value = v.String()
				} else if v.CanInt() {
					k.value = v.Int()
				} else {
					k.value = v.Uint()
				}
			}
			l.constant(w, c.ext, c.what()+": constant "+k.name, k)
		}
	}

	funcs, n := &wireWriter{}, 0
	var list []*Func
	if c.constructor != nil {
		list = append(list, c.constructor)
	}
	for _, f := range slices.Concat(list, c.funcs, c.serialize) {
		unique(f.where, "method", f.name, strings.ToLower(f.name))
		if l.function(funcs, f) != nil {
			n++
		}
	}
	if c.kind == classKindClass && c.t != nil && c.constructor == nil {
		// Only Go makes objects, so the constructor is private.
		b := &funcBound{Func: &Func{ext: c.ext, class: c.classDef, kind: funcKindStatic, where: c.where, name: "__construct"}, class: c, private: true}
		b.define(funcs, 0)
		n++
	}
	w.u32(uint32(n))
	w.append(funcs)

	props, n := &wireWriter{}, 0
	for _, p := range append(l.fields(c), c.props...) {
		unique(p.where, "property", "$"+p.name, p.name)
		if l.property(props, c, p) {
			n++
		}
	}
	w.u32(uint32(n))
	w.append(props)
}

//declscope:shared
func setDocLines(text string) []string {
	return strings.Split(strings.ReplaceAll(text, "*/", "* /"), "\n")
}

// implements checks what PHP cannot: the Go type must fit too.
func (l *setLinker) implements(c *classBound, name string) {
	i := l.named(name)
	if i == nil || i.kind != classKindInterface || i.t.Kind() != reflect.Interface {
		return
	}
	t := c.t
	if c.kind == classKindClass && t != nil {
		t = reflect.PointerTo(t)
	}
	if t == nil || !t.Implements(i.t) {
		l.fail(c.where, c.what(), "it implements %s, so its Go type must be a %s", i.name, i.t)
	}
}

// fields makes a property of each field that Fields named.
func (l *setLinker) fields(c *classBound) []*Property {
	if len(c.fields) == 0 || c.t.Kind() != reflect.Struct {
		return nil
	}
	have := codecFields(c.t)
	this := reflect.PointerTo(c.t)
	var out []*Property
	for _, f := range c.fields {
		i := slices.IndexFunc(have, func(h codecField) bool { return h.name == f.name })
		if i < 0 {
			l.fail(f.where, c.what(), "%s has no field with the name %q", c.t, f.name)
			continue
		}
		t, index := have[i].typ, have[i].index
		p := &Property{d: c.classDef, where: f.where, name: f.name}
		p.get = reflect.MakeFunc(reflect.FuncOf([]reflect.Type{this}, []reflect.Type{t}, false), func(in []reflect.Value) []reflect.Value {
			return []reflect.Value{in[0].Elem().FieldByIndex(index)}
		})
		if f.writable {
			p.set = reflect.MakeFunc(reflect.FuncOf([]reflect.Type{this, t}, nil, false), func(in []reflect.Value) []reflect.Value {
				in[0].Elem().FieldByIndex(index).Set(in[1])
				return nil
			})
		}
		out = append(out, p)
	}
	return out
}

// dynamic returns the codec of a value whose type is known only now.
//
//declscope:shared
func (s *extensionSet) dynamic(e *Extension, t reflect.Type) (*codec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scopes[cmp.Or(e, s.exts[0])].find(t)
}
