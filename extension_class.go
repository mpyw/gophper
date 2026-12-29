//declscope:namespace class

package gophper

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// classDef is a class, interface or enum being defined.
//
//declscope:shared // the other extension files read it
type classDef struct {
	ext         *Extension
	where, name string
	kind        classKind
	// t is the Go type: a struct, an interface, or the type of an enum. Nil
	// for an exception that is only a message.
	t          reflect.Type
	doc        string
	parent     string
	interfaces []string
	open       bool

	constructor *Func
	funcs       []*Func
	props       []*Property
	fields      []classField
	consts      []extensionConst
	cases       []extensionConst // enum

	clone, release, adapt reflect.Value
	serialize             []*Func
	match                 []error
}

//declscope:shared
type classKind byte

// Kinds of classDef, as gophper-wasm's compat/gophper_ext.h has them.
//
//declscope:shared
const (
	classKindClass     classKind = 'c'
	classKindInterface classKind = 'i'
	classKindEnum      classKind = 'e'
)

type classField struct {
	//declscope:shared
	where, name string
	//declscope:shared
	writable bool
}

//declscope:shared
func (d *classDef) what() string {
	switch d.kind {
	case classKindInterface:
		return "interface " + d.name
	case classKindEnum:
		return "enum " + d.name
	}
	return "class " + d.name
}

//declscope:shared
func (d *classDef) problem(where, format string, args ...any) {
	d.ext.problem(where, "%s: %w", d.what(), fmt.Errorf(format, args...))
}

// classAdd registers a definition. where is the caller's.
//
//declscope:shared
func classAdd(e *Extension, where, name string, kind classKind, t reflect.Type) *classDef {
	e.define()
	d := &classDef{ext: e, where: where, name: name, kind: kind, t: t}
	if !phpCanName(name, phpReservedNames...) {
		d.problem(where, "not a name PHP can use")
	}
	e.classes = append(e.classes, d)
	return d
}

//declscope:shared
func (d *classDef) constant(where, name string, value any) {
	d.ext.define()
	if !phpIsName(name) || strings.EqualFold(name, "class") {
		d.problem(where, "constant %s: not a name PHP can use", name)
	}
	d.consts = append(d.consts, extensionConst{where: where, name: name, value: value})
}

// classMagic are the methods with a name in __ that Method takes.
var classMagic = []string{"__tostring", "__invoke"}

//declscope:shared
func (d *classDef) method(where, name string, fn any, kind funcKind) *Func {
	d.ext.define()
	f := &Func{ext: d.ext, class: d, kind: kind, where: where, what: d.what() + ": method " + name, name: name, fn: reflect.ValueOf(fn)}
	lower := strings.ToLower(name)
	switch {
	case !phpIsName(name):
		d.ext.problem(where, "%s: not a name PHP can use", f.what)
	case strings.HasPrefix(name, "__") && (!slices.Contains(classMagic, lower) || kind == funcKindStatic):
		hint := "of the names in __, only __toString and __invoke can be methods"
		if lower == "__construct" {
			hint = "use Constructor"
		}
		d.ext.problem(where, "%s: %s", f.what, hint)
	case d.kind == classKindEnum && slices.Contains([]string{"cases", "from", "tryfrom"}, lower):
		d.ext.problem(where, "%s: PHP gives every enum a method of this name", f.what)
	}
	d.funcs = append(d.funcs, f)
	return f
}

// Class is a PHP class whose objects are values of the Go struct T.
type Class[T any] struct {
	//declscope:shared
	d *classDef
}

// Class adds a class for the struct T. Wherever a Go function takes or
// returns a *T, PHP then sees an object of the class. The value stays in
// Go. While PHP has an object for a pointer, the same pointer is the same
// object.
//
// PHP cannot extend the class unless it is Open, clone it without Clone, or
// serialize it without Serialize.
func (e *Extension) Class[T any](name string) *Class[T] {
	t, where := reflect.TypeFor[T](), extensionSite()
	d := classAdd(e, where, name, classKindClass, t)
	switch {
	case t.Kind() != reflect.Struct:
		d.problem(where, "%s is not a struct", t)
	case t.Size() == 0:
		// Pointers to such values may be equal.
		d.problem(where, "%s has no size, so its objects would be one; add a field", t)
	}
	return &Class[T]{d}
}

// Constructor makes "new" work. fn is
//
//	func([ctx context.Context,] args...) (*T[, error])
//
// Without it, objects come from Go only.
func (c *Class[T]) Constructor(fn any) *Func {
	c.d.ext.define()
	f := &Func{
		ext: c.d.ext, class: c.d, kind: funcKindConstructor, where: extensionSite(),
		what: c.d.what() + ": constructor", name: "__construct", fn: reflect.ValueOf(fn),
	}
	if c.d.constructor != nil {
		c.d.problem(f.where, "a second constructor")
	}
	c.d.constructor = f
	return f
}

// Method adds a method. fn is a method expression, such as (*UserRepository).Find, or
//
//	func(this *T, [ctx context.Context,] args...) ([V,] [error])
func (c *Class[T]) Method(name string, fn any) *Func {
	return c.d.method(extensionSite(), name, fn, funcKindMethod)
}

// Static adds a static method. fn has the form that Extension.Func takes.
func (c *Class[T]) Static(name string, fn any) *Func {
	return c.d.method(extensionSite(), name, fn, funcKindStatic)
}

// Fields makes fields of T properties that PHP code can read. The names are
// those the field has in an array: its php tag, its json tag, or its name.
func (c *Class[T]) Fields(names ...string) *Class[T] {
	return c.addFields(extensionSite(), names, false)
}

// WritableFields is Fields for properties that PHP code can assign to.
func (c *Class[T]) WritableFields(names ...string) *Class[T] {
	return c.addFields(extensionSite(), names, true)
}

func (c *Class[T]) addFields(where string, names []string, writable bool) *Class[T] {
	c.d.ext.define()
	for _, n := range names {
		c.d.fields = append(c.d.fields, classField{where: where, name: n, writable: writable})
	}
	return c
}

// Const adds a class constant: a scalar, or an array of them.
func (c *Class[T]) Const(name string, value any) *Class[T] {
	c.d.constant(extensionSite(), name, value)
	return c
}

// Extends names the parent: a class of another struct, which T embeds by
// value. A T that is an error may extend an exception class of PHP. A Go
// function that returns such an error throws it.
func (c *Class[T]) Extends(class string) *Class[T] {
	c.d.ext.define()
	c.d.parent = class
	return c
}

// Implements names interfaces, of PHP or of an extension.
func (c *Class[T]) Implements(names ...string) *Class[T] {
	c.d.ext.define()
	c.d.interfaces = append(c.d.interfaces, names...)
	return c
}

// Open lets PHP code extend the class. Go code does not see the methods
// that a subclass overrides.
func (c *Class[T]) Open() *Class[T] {
	c.d.ext.define()
	c.d.open = true
	return c
}

// Clone makes "clone" work. fn returns the copy.
func (c *Class[T]) Clone(fn func(*T) (*T, error)) *Class[T] {
	c.d.ext.define()
	c.d.clone = reflect.ValueOf(fn)
	return c
}

// Serialize makes serialize and unserialize work. to returns what to keep,
// as any value that PHP can have, and from makes the object again.
func (c *Class[T]) Serialize[P any](to func(*T) (P, error), from func(P) (*T, error)) *Class[T] {
	c.d.ext.define()
	where := extensionSite()
	if to == nil || from == nil {
		c.d.problem(where, "Serialize needs both functions")
		return c
	}
	// PHP keeps an array, so the value goes in a list of one.
	make := func(name string, kind funcKind, fn any, params ...string) *Func {
		return &Func{
			ext: c.d.ext, class: c.d, kind: kind, where: where, what: c.d.what() + ": Serialize",
			name: name, fn: reflect.ValueOf(fn), params: params,
		}
	}
	c.d.serialize = []*Func{
		make("__serialize", funcKindMethod, func(v *T) ([1]P, error) { p, err := to(v); return [1]P{p}, err }),
		make("__unserialize", funcKindUnserialize, func(p [1]P) (*T, error) { return from(p[0]) }, "data"),
	}
	return c
}

// OnRelease sets a function that runs once for each object that PHP lets go
// of, at the end of the request at the latest. It cannot call PHP. A value
// that many requests share gets a call for each: do not close it here.
//
// While a Go function runs, it waits. If the function returns the value,
// PHP has it again, and OnRelease runs when PHP lets go of that.
func (c *Class[T]) OnRelease(fn func(*T)) *Class[T] {
	c.d.ext.define()
	c.d.release = reflect.ValueOf(fn)
	return c
}

// Doc sets the text of the doc comment.
func (c *Class[T]) Doc(text string) *Class[T] {
	c.d.ext.define()
	c.d.doc = text
	return c
}

// classBound is a class whose place in the set is known.
//
//declscope:shared
type classBound struct {
	*classDef
	index int
	// parent is nil for a parent that is a class of PHP.
	parent *classBound
	// embed is the field of t that has the parent's struct.
	embed []int
	depth int
	// throwable means that the class is an exception, and *t an error.
	throwable bool
}
