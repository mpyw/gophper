//declscope:namespace interface

package gophper

import (
	"reflect"
)

// Interface is a PHP interface for the Go interface T.
type Interface[T any] struct{ d *classDef }

// Interface adds an interface. Go functions can then take and return a T.
// PHP code can implement the interface once it has an Adapt.
func (e *Extension) Interface[T any](name string) *Interface[T] {
	t, where := reflect.TypeFor[T](), extensionSite()
	d := classAdd(e, where, name, classKindInterface, t)
	if t.Kind() != reflect.Interface || t.NumMethod() == 0 {
		d.problem(where, "%s is not an interface with methods", t)
	}
	return &Interface[T]{d}
}

// Method declares a method. fn is a method expression, such as Shape.Area.
func (i *Interface[T]) Method(name string, fn any) *Func {
	return i.d.method(extensionSite(), name, fn, funcKindAbstract)
}

// Const adds a constant.
func (i *Interface[T]) Const(name string, value any) *Interface[T] {
	i.d.constant(extensionSite(), name, value)
	return i
}

// Extends names parent interfaces, of PHP or of an extension.
func (i *Interface[T]) Extends(names ...string) *Interface[T] {
	i.d.ext.define()
	i.d.interfaces = append(i.d.interfaces, names...)
	return i
}

// Adapt lets PHP code implement the interface. fn returns a T that calls the
// object. It runs once for an object, and its result must be comparable. The
// result must hold the object, or PHP does not get the object back for it.
func (i *Interface[T]) Adapt(fn func(*Object) T) *Interface[T] {
	i.d.ext.define()
	i.d.adapt = reflect.ValueOf(fn)
	return i
}

// Doc sets the text of the doc comment.
func (i *Interface[T]) Doc(text string) *Interface[T] {
	i.d.ext.define()
	i.d.doc = text
	return i
}
