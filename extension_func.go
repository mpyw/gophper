//declscope:namespace func

package gophper

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Func is a function or method being defined.
type Func struct {
	//declscope:shared
	ext *Extension
	//declscope:shared
	class *classDef // nil for a function
	//declscope:shared
	kind funcKind
	//declscope:shared
	where, what string
	//declscope:shared
	name string
	//declscope:shared
	fn reflect.Value

	//declscope:shared
	params []string
	//declscope:shared
	returns    string
	doc        string
	deprecated *string
}

// funcKind is what a Func is to PHP.
//
//declscope:shared
type funcKind byte

// Kinds of Func.
//
//declscope:shared
const (
	//declscope:private
	funcKindFunction funcKind = iota
	funcKindMethod
	funcKindStatic
	funcKindAbstract
	funcKindConstructor
	funcKindUnserialize
	funcKindGet
	funcKindSet
	funcKindClosure
)

// Params names the parameters, in PHP's own syntax:
//
//	[type] [&]name [= default]
//
//	Params("name", "times = 1")
//	Params("int|string $id")   // a type for a Go any
//	Params("?user", "fn = null") // null arrives as nil
//	Params("&matches")         // written only, through a Go pointer
//	Params("array &items")     // read, and written back
//	Params("#[SensitiveParameter] password")
//
// Leave out the type to use the one the Go type gives. A default is a
// constant expression of PHP.
func (f *Func) Params(params ...string) *Func {
	f.ext.define()
	f.params = append(f.params, params...)
	return f
}

// Returns declares a more exact type than the Go type gives, such as
// "int|false" for an any, or "User" for a *User that is never nil.
func (f *Func) Returns(typ string) *Func {
	f.ext.define()
	f.returns = typ
	return f
}

// Doc sets the text of the doc comment. The tags for types that PHP cannot
// declare, such as "@param list<int> $ids", are added to it.
func (f *Func) Doc(text string) *Func {
	f.ext.define()
	f.doc = text
	return f
}

// Deprecated marks the function with #[Deprecated].
func (f *Func) Deprecated(message string) *Func {
	f.ext.define()
	f.deprecated = &message
	return f
}

// funcBound is a Func whose types are known.
//
//declscope:shared // extension_set.go calls it
type funcBound struct {
	*Func
	class   *classBound
	private bool
	// receiver is the codec of $this.
	//
	//declscope:private
	receiver *codec
	ctx      bool
	params   []funcParam
	result   *codec
	ret      phpType
	failing  bool // the last result is an error
}

//declscope:shared
type funcParam struct {
	paramSpec
	*codec
	declared phpType
	variadic bool
	// out means that PHP's value is not read.
	//
	//declscope:private
	out bool
	// null means that null becomes the zero value.
	//
	//declscope:private
	null bool
	typ  reflect.Type
}

//declscope:shared
var funcContextType = reflect.TypeFor[context.Context]()

// bind works out the declaration. It reports every mistake.
//
//declscope:shared
func (f *Func) bind(scope *codecScope) (*funcBound, []error) {
	var errs []error
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s: %w", f.where, f.what, fmt.Errorf(format, args...)))
	}
	b := &funcBound{Func: f}
	if !f.fn.IsValid() || f.fn.Kind() != reflect.Func || f.fn.IsNil() {
		fail("not a Go function")
		return nil, errs
	}
	t := f.fn.Type()
	in := slices.Collect(t.Ins())
	if f.class != nil {
		b.class = scope.set.named(f.class.name)
	}
	switch f.kind {
	case funcKindMethod, funcKindAbstract, funcKindGet, funcKindSet:
		want := f.class.t
		if f.class.kind == classKindClass {
			want = reflect.PointerTo(want)
		}
		if len(in) == 0 || in[0] != want {
			fail("the first parameter of the Go function must be %s", want)
			return nil, errs
		}
		var err error
		if b.receiver, err = scope.find(want); err != nil {
			fail("%w", err)
			return nil, errs
		}
		in = in[1:]
	}
	if len(in) > 0 && in[0] == funcContextType {
		b.ctx, in = true, in[1:]
	}
	if len(in) != len(f.params) {
		fail("the Go function takes %d arguments, but Params names %d", len(in), len(f.params))
	}
	names, optional := map[string]bool{}, ""
	for i := range min(len(in), len(f.params)) {
		p, err := f.param(scope, f.params[i], in[i], t.IsVariadic() && i == len(in)-1)
		if err != nil {
			fail("parameter %q: %w", f.params[i], err)
			continue
		}
		switch {
		case names[p.name]:
			fail("two parameters have the name $%s", p.name)
		case optional != "" && !p.hasDefault && !p.variadic:
			fail("$%s needs a default, because $%s before it has one", p.name, optional)
		}
		if p.hasDefault {
			optional = p.name
		}
		names[p.name] = true
		b.params = append(b.params, p)
	}
	out := slices.Collect(t.Outs())
	if n := len(out); n > 0 && out[n-1] == codecErrorType {
		b.failing, out = true, out[:n-1]
	}
	if b.binds() {
		if want := reflect.PointerTo(f.class.t); len(out) != 1 || out[0] != want {
			fail("the Go function must return %s, or that and an error", want)
		}
		if f.returns != "" {
			fail("a constructor has no Returns")
		}
		if f.kind == funcKindUnserialize {
			b.ret = phpType{"void"}
		}
		return b, errs
	}
	switch len(out) {
	case 0:
		b.ret = phpType{"void"}
		if f.returns != "" {
			fail("Returns(%q): the Go function returns nothing", f.returns)
		}
	case 1:
		var err error
		if b.result, err = scope.find(out[0]); err != nil {
			fail("result: %w", err)
			break
		}
		b.ret = b.result.ret
		if f.returns != "" {
			ret, err := phpParseType(f.returns)
			if err == nil && !b.result.gives(f.self(ret)) {
				err = fmt.Errorf("%s never gives all of these", out[0])
			}
			if err != nil {
				fail("Returns(%q): %w", f.returns, err)
			}
			b.ret = f.self(ret)
		}
	default:
		fail("the Go function returns %d values; return one, and an error", t.NumOut())
	}
	return b, errs
}

// binds reports whether the result becomes $this.
func (b *funcBound) binds() bool {
	return b.kind == funcKindConstructor || b.kind == funcKindUnserialize
}

// self replaces the word by the name of the class.
func (f *Func) self(t phpType) phpType {
	if i := slices.Index(t, "self"); i >= 0 && f.class != nil {
		t = slices.Clone(t)
		t[i] = f.class.name
	}
	return t
}

func (f *Func) param(scope *codecScope, s string, t reflect.Type, variadic bool) (funcParam, error) {
	spec, err := paramParse(s)
	if err != nil {
		return funcParam{}, err
	}
	p := funcParam{paramSpec: spec, variadic: variadic, typ: t}
	switch {
	case spec.dots && !variadic:
		return p, errors.New("the Go function is not variadic")
	case variadic && spec.hasDefault:
		return p, errors.New("a variadic parameter cannot have a default")
	case variadic && spec.ref:
		return p, errors.New("a variadic parameter cannot be a reference")
	case variadic:
		p.typ = t.Elem()
	case spec.ref && t.Kind() != reflect.Pointer:
		return p, fmt.Errorf("a parameter with & needs a Go pointer, not %s", t)
	case spec.ref:
		p.typ = t.Elem()
	}
	if p.codec, err = scope.find(p.typ); err != nil {
		return p, err
	}
	p.out = spec.ref && spec.typ == nil
	if !p.out && p.noArg != nil {
		return p, p.noArg
	}
	switch {
	case p.out:
	case spec.typ != nil:
		p.declared = f.self(spec.typ)
		if !p.holds(p.declared) {
			return p, fmt.Errorf("%s cannot hold every value of %s", p.typ, spec.typ)
		}
		p.null = p.nilable && p.declared.has("null")
	default:
		p.declared = p.arg
		if spec.nullable || strings.EqualFold(spec.def, "null") {
			if !p.nilable && !p.arg.has("mixed") {
				return p, fmt.Errorf("%s cannot be nil; use a pointer", p.typ)
			}
			p.declared, p.null = p.arg.orNull(), p.nilable
		}
	}
	return p, nil
}

// required is how many arguments a call must have.
func (b *funcBound) required() int {
	n := 0
	for _, p := range b.params {
		if !p.hasDefault && !p.variadic {
			n++
		}
	}
	return n
}

// docComment is the text of Doc, with a tag for each type that says more
// than the declaration.
func (b *funcBound) docComment() string {
	var lines []string
	if b.doc != "" {
		lines = strings.Split(strings.ReplaceAll(b.doc, "*/", "* /"), "\n")
	}
	text := len(lines)
	for _, p := range b.params {
		switch {
		case p.out:
			lines = append(lines, "@param-out "+codecDocOf(p.codec)+" $"+p.name)
		case p.doc != "" && p.paramSpec.typ == nil:
			doc := p.doc
			if p.declared.has("null") && !strings.HasSuffix(doc, "|null") {
				doc += "|null"
			}
			dots := ""
			if p.variadic {
				dots = "..."
			}
			lines = append(lines, "@param "+doc+" "+dots+"$"+p.name)
		}
	}
	if b.result != nil && b.returns == "" {
		if doc := cmp.Or(b.result.retDoc, b.result.doc); doc != "" {
			lines = append(lines, "@return "+doc)
		}
	}
	if text > 0 && len(lines) > text {
		lines = slices.Insert(lines, text, "")
	}
	return funcDocBlock(lines)
}

// funcDocBlock makes a doc comment, or nothing of no lines.
//
//declscope:shared
func funcDocBlock(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	var s strings.Builder
	_, _ = s.WriteString("/**\n") // never fails
	for _, l := range lines {
		_, _ = s.WriteString(strings.TrimRight(" * "+l, " ") + "\n")
	}
	_, _ = s.WriteString(" */")
	return s.String()
}

// Flags in the definitions, as gophper-wasm's compat/gophper_ext.h has them.
const (
	//declscope:shared
	funcStatic = 1
	//declscope:shared
	funcAbstract = 2
	//declscope:shared
	funcPrivate = 4
	//declscope:shared
	funcDeprecated = 8
	funcMethod     = 16
	funcBinds      = 32
	funcClosure    = 64

	//declscope:shared
	funcArgRef = 1
	funcArgOut = 2
	//declscope:shared
	funcArgVariadic = 4
	//declscope:shared
	funcArgSensitive = 8
	//declscope:shared
	funcArgDefault  = 16
	funcArgCallable = 32
)

// define writes the definition for the guest.
//
//declscope:shared
func (b *funcBound) define(w *wireWriter, id int) {
	w.str(b.where)
	w.str(b.name)
	w.u32(uint32(id))
	flags, message := uint32(0), ""
	if b.private {
		flags |= funcPrivate
	}
	if b.deprecated != nil {
		flags |= funcDeprecated
		message = *b.deprecated
	}
	switch b.kind {
	case funcKindMethod, funcKindGet, funcKindSet:
		flags |= funcMethod
	case funcKindStatic:
		if !b.private {
			flags |= funcStatic
		}
	case funcKindAbstract:
		flags |= funcAbstract | funcMethod
	case funcKindConstructor, funcKindUnserialize:
		flags |= funcBinds
	case funcKindClosure:
		flags |= funcClosure
	}
	w.u32(flags)
	w.str(b.ret.wire())
	w.str(b.docComment())
	w.str(message)
	w.u32(uint32(b.required()))
	w.u32(uint32(len(b.params)))
	for _, p := range b.params {
		w.str(p.name)
		w.str(p.declared.wire())
		flags := uint32(0)
		for _, f := range []struct {
			on  bool
			bit uint32
		}{{p.ref, funcArgRef}, {p.out, funcArgOut}, {p.variadic, funcArgVariadic}, {p.sensitive, funcArgSensitive}, {p.hasDefault, funcArgDefault}, {p.declared.has("callable"), funcArgCallable}} {
			if f.on {
				flags |= f.bit
			}
		}
		w.u32(flags)
		w.str(p.def)
	}
}

// param returns the parameter that argument i goes to.
//
//declscope:shared
func (b *funcBound) param(i int) *funcParam { return &b.params[min(i, len(b.params)-1)] }

// takes reports whether n is a number of arguments that PHP sends for b.
// Closure::bindTo can put another function behind a Closure.
//
//declscope:shared
func (b *funcBound) takes(n uint32) bool {
	if k := len(b.params); k > 0 && b.params[k-1].variadic {
		return int(n) >= k-1
	}
	return int(n) == len(b.params)
}

// display is the name in messages.
//
//declscope:shared
func (b *funcBound) display() string {
	if b.class == nil {
		return b.name
	}
	return b.class.name + "::" + b.name
}

// call runs fn, which is the function or a closure of its type, with encoded
// arguments. It returns the last message for the guest.
//
//declscope:shared
func (b *funcBound) call(ctx context.Context, c *conversion, r *wireReader, fn reflect.Value) *runMessage {
	defer c.over.Store(true)
	var in []reflect.Value
	if b.receiver != nil {
		v := reflect.New(b.receiver.typ).Elem()
		if err := b.receiver.decode(c, r, v); err != nil {
			return c.run.throw(c, &throwError{"Error", b.display() + "(): " + err.Error()})
		}
		in = append(in, v)
	}
	if b.ctx {
		in = append(in, reflect.ValueOf(c.context(ctx)))
	}
	type ref struct {
		n int
		v reflect.Value
	}
	var refs []ref
	for i := range int(r.u32()) {
		p := b.param(i)
		v := reflect.New(p.typ)
		switch {
		case p.out:
			codecSkip(c, r)
		case p.null && r.peek() == wireNull:
			r.tag()
		default:
			if err := p.decode(c, r, v.Elem()); err != nil {
				codecDrain(c, r)
				return b.argError(c, i, err)
			}
		}
		if p.ref {
			refs = append(refs, ref{i, v})
			in = append(in, v)
		} else {
			in = append(in, v.Elem())
		}
	}
	out := fn.Call(in)
	var err error
	if b.failing {
		err, _ = out[len(out)-1].Interface().(error)
	}
	if err = c.funcOutcome(err); err != nil {
		return c.run.throw(c, err)
	}
	w := &wireWriter{}
	w.u32(uint32(len(refs)))
	for _, ref := range refs {
		w.u32(uint32(ref.n))
		if err := b.param(ref.n).encode(c, w, ref.v.Elem()); err != nil {
			return b.resultError(c, "$"+b.param(ref.n).name, err)
		}
	}
	switch {
	case b.binds():
		if out[0].IsNil() {
			return b.resultError(c, "Return value", errors.New("the Go function returned nil"))
		}
		number := &wireWriter{}
		number.tag(wireInt)
		number.ref(&goValue{class: b.class, ptr: out[0], fresh: true}, false)
		if !b.class.throwable {
			w.append(number)
			break
		}
		// An exception takes its message from the error.
		w.array(2)
		w.integer(0)
		w.append(number)
		w.integer(1)
		err, _ := out[0].Interface().(error) // the class is Throwable, so *T is one
		w.string(err.Error())
	case b.result == nil:
		w.tag(wireNull)
	default:
		if err := b.result.encode(c, w, out[0]); err != nil {
			return b.resultError(c, "Return value", err)
		}
	}
	return &runMessage{c.run, runResult, w}
}

// funcOutcome adds the exception that stopped an iter.Seq argument to what the
// function returned.
func (c *conversion) funcOutcome(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.failed == nil:
		return err
	case err == nil:
		return c.failed
	}
	if _, ok := errors.AsType[*Exception](err); ok {
		return err
	}
	return &funcIterError{err, c.failed}
}

// funcIterError is the error of a function, which one of PHP came before.
type funcIterError struct{ err, previous error }

func (e *funcIterError) Error() string   { return e.err.Error() }
func (e *funcIterError) Unwrap() []error { return []error{e.err, e.previous} }

// argError throws what PHP does for an argument that PHP did not check.
func (b *funcBound) argError(c *conversion, i int, err error) *runMessage {
	class, path := "Error", ""
	switch e := err.(type) {
	case *codecMismatch:
		class, path = "TypeError", e.path
	case *codecRange:
		class, path = "ValueError", e.path
	}
	return c.run.throw(c, &throwError{class, fmt.Sprintf("%s(): Argument #%d ($%s)%s %s", b.display(), i+1, b.param(i).name, path, err)})
}

func (b *funcBound) resultError(c *conversion, what string, err error) *runMessage {
	class, path := "Error", ""
	if e, ok := err.(*codecRange); ok {
		class, path = "ValueError", e.path
	}
	return c.run.throw(c, &throwError{class, fmt.Sprintf("%s(): %s%s: %s", b.display(), what, path, err)})
}
