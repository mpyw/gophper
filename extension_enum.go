//declscope:namespace enum

package gophper

import (
	"reflect"
	"strings"
)

// EnumType is what the cases of a PHP enum can be in Go.
type EnumType interface {
	~string | ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

// Enum is a backed PHP enum for the Go type T.
type Enum[T EnumType] struct{ d *classDef }

// Enum adds an enum for the named type T.
func (e *Extension) Enum[T EnumType](name string) *Enum[T] {
	t, where := reflect.TypeFor[T](), extensionSite()
	d := classAdd(e, where, name, classKindEnum, t)
	if t.PkgPath() == "" {
		d.problem(where, "%s is a type of Go itself; declare one, as in type Suit string", t)
	}
	return &Enum[T]{d}
}

// Case adds a case. A Go function that returns another value of T fails with
// a ValueError.
func (e *Enum[T]) Case(name string, value T) *Enum[T] {
	e.d.ext.define()
	where := extensionSite()
	if !phpIsName(name) || strings.EqualFold(name, "class") {
		e.d.problem(where, "case %s: not a name PHP can use", name)
	}
	for _, c := range e.d.cases {
		if c.name == name || c.value == any(value) {
			e.d.problem(where, "case %s: the case at %s has the same name or value", name, c.where)
		}
	}
	e.d.cases = append(e.d.cases, extensionConst{where: where, name: name, value: value})
	return e
}

// Method adds a method. fn is a method expression, such as Suit.Label.
func (e *Enum[T]) Method(name string, fn any) *Func {
	return e.d.method(extensionSite(), name, fn, funcKindMethod)
}

// Static adds a static method.
func (e *Enum[T]) Static(name string, fn any) *Func {
	return e.d.method(extensionSite(), name, fn, funcKindStatic)
}

// Const adds a constant.
func (e *Enum[T]) Const(name string, value any) *Enum[T] {
	e.d.constant(extensionSite(), name, value)
	return e
}

// Implements names interfaces, of PHP or of an extension.
func (e *Enum[T]) Implements(names ...string) *Enum[T] {
	e.d.ext.define()
	e.d.interfaces = append(e.d.interfaces, names...)
	return e
}

// Doc sets the text of the doc comment.
func (e *Enum[T]) Doc(text string) *Enum[T] {
	e.d.ext.define()
	e.d.doc = text
	return e
}
