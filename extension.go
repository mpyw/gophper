//declscope:namespace extension

package gophper

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
)

// Extension is a PHP extension written in Go: functions, classes and
// constants, with the types that reflection and IDEs see. PHP lists it as a module.
//
//	ext := gophper.NewExtension("myapp")
//	ext.Func("greet", greet).Params("name", "times = 1")
//
// A mistake in a definition is an error that names the line. The run
// returns all of them before PHP starts, and Err returns them for a test.
//
// The first run that uses an Extension fixes it. A definition after that
// panics. Any number of runs may then use it at the same time.
type Extension struct {
	//declscope:shared
	name, version string
	//declscope:shared
	where string
	//declscope:shared
	funcs []*Func
	//declscope:shared
	classes []*classDef
	//declscope:shared
	consts []extensionConst
	//declscope:shared
	converts map[reflect.Type]*convert
	// problems are mistakes found while defining.
	//declscope:shared
	problems []error
	//declscope:shared
	fixed atomic.Bool

	//declscope:shared
	mu sync.Mutex
	// sets are the compiled forms, by the extensions compiled together.
	//declscope:shared
	sets map[string]*extensionSet
}

//declscope:shared
type extensionConst struct {
	where, name string
	value       any
}

// NewExtension returns an empty extension. PHP code finds it by name, as in
// extension_loaded(name).
func NewExtension(name string) *Extension {
	e := &Extension{name: name, where: extensionSite(), converts: map[reflect.Type]*convert{}}
	if !phpIsName(name) {
		e.problem(e.where, "extension %q: not a name PHP can use", name)
	}
	return e
}

// extensionSite is the file and line that called the exported function
// which calls it.
//
//declscope:shared // every definition records its site
func extensionSite() string {
	_, file, line, _ := runtime.Caller(2)
	return fmt.Sprintf("%s:%d", filepath.Base(file), line)
}

// define guards a change to the definitions.
//
//declscope:shared
func (e *Extension) define() {
	if e.fixed.Load() {
		panic("gophper: extension " + e.name + " is in use already, so it cannot change")
	}
}

//declscope:shared
func (e *Extension) problem(where, format string, args ...any) {
	e.problems = append(e.problems, fmt.Errorf("%s: %w", where, fmt.Errorf(format, args...)))
}

// Version sets what phpversion(name) returns.
func (e *Extension) Version(version string) *Extension {
	e.define()
	e.version = version
	return e
}

// Func adds a function. fn is a Go function:
//
//	func([ctx context.Context,] args...) ([T,] [error])
//
// The types of its parameters and result become the PHP declaration. PHP
// needs the names too, so a function with parameters needs Func.Params.
func (e *Extension) Func(name string, fn any) *Func {
	e.define()
	f := &Func{ext: e, where: extensionSite(), what: "function " + name, name: name, fn: reflect.ValueOf(fn)}
	if !phpCanName(name) {
		e.problem(f.where, "%s: not a name PHP can use", f.what)
	}
	e.funcs = append(e.funcs, f)
	return f
}

// Const adds a constant: a scalar, or an array of them.
func (e *Extension) Const(name string, value any) *Extension {
	e.define()
	c := extensionConst{where: extensionSite(), name: name, value: value}
	if !phpCanName(name, "true", "false", "null") {
		e.problem(c.where, "constant %s: not a name PHP can use", name)
	}
	e.consts = append(e.consts, c)
	return e
}

// Err returns every mistake in the definitions, joined, or nil. Pass the
// other extensions whose classes this one uses.
func (e *Extension) Err(others ...*Extension) error {
	_, err := setCompile(append([]*Extension{e}, others...))
	return err
}

//declscope:shared
var errExtensionNil = errors.New("gophper: a nil Extension")
