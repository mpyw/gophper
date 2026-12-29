//declscope:namespace exception

package gophper

// ExceptionClass is an exception class that has a message only.
type ExceptionClass struct{ d *classDef }

// Exception adds an exception class. Its parent is RuntimeException unless
// Extends says otherwise. For an exception with data of its own, make a Go
// error type a Class.
func (e *Extension) Exception(name string) *ExceptionClass {
	d := classAdd(e, extensionSite(), name, classKindClass, nil)
	d.parent, d.open = "RuntimeException", true
	return &ExceptionClass{d}
}

// Extends names the parent, an exception class of PHP or of an extension.
func (x *ExceptionClass) Extends(class string) *ExceptionClass {
	x.d.ext.define()
	x.d.parent = class
	return x
}

// Match throws the exception when a Go function returns one of the errors,
// as errors.Is tells.
func (x *ExceptionClass) Match(errs ...error) *ExceptionClass {
	x.d.ext.define()
	x.d.match = append(x.d.match, errs...)
	return x
}

// Doc sets the text of the doc comment.
func (x *ExceptionClass) Doc(text string) *ExceptionClass {
	x.d.ext.define()
	x.d.doc = text
	return x
}

// New returns an error that PHP code catches as this exception.
func (x *ExceptionClass) New(message string) error { return &throwError{x.d.name, message} }

// Exception is an exception that PHP code threw while Go called it. A Go
// function that returns it throws the same object again.
type Exception struct {
	message string
	//declscope:shared
	object *Object
	cause  error
}

//declscope:shared
func (c *conversion) exception(r *wireReader) error {
	class := r.str()
	x := &Exception{message: r.str()}
	r.tag() // wirePHP
	id := r.u64()
	r.tag() // wireKindObject
	r.str()
	r.tag() // the traits
	x.object = c.run.receiveHandle(id, class).object
	if r.tag() == wireGo {
		if v, err := c.run.value(int64(r.u64())); err == nil {
			x.cause, _ = v.ptr.Interface().(error)
		}
	}
	return x
}

// Error returns the message of the exception.
func (x *Exception) Error() string { return x.message }

// Unwrap returns the Go error that the exception stands for, if its class
// is one of Extension.Class, or nil.
func (x *Exception) Unwrap() error { return x.cause }

// Object returns the exception object. Its Class tells what was thrown.
func (x *Exception) Object() *Object { return x.object }
