//declscope:namespace throw

package gophper

import (
	"errors"
	"reflect"

	"github.com/mpyw/gophper/internal/hostfn"
)

// PanicError is the error of a run that ended because a Go function
// panicked. Unwrap returns the value, if it was an error.
//
//declscope:ignore qualify // public API name
type PanicError = hostfn.PanicError

// Throw returns an error that PHP code catches as an exception of a class,
// such as "InvalidArgumentException".
func Throw(class, message string) error { return &throwError{class, message} }

//declscope:shared
type throwError struct{ class, message string }

func (e *throwError) Error() string { return e.message }

// throw is the message that throws err, by the rules of Extension.Func. c
// has the extension whose Match goes first, and may be nil.
//
//declscope:shared
func (r *extensionRun) throw(c *conversion, err error) *runMessage {
	w := &wireWriter{}
	if c == nil {
		c = &conversion{set: r.set, run: r}
	}
	if x, ok := err.(*Exception); ok && x.object.encode(c, w) == nil {
		return &runMessage{r, runRethrow, w}
	}
	// The exception of PHP somewhere inside becomes the previous one.
	previous := &wireWriter{}
	if x, ok := errors.AsType[*Exception](err); !ok || x.object.encode(c, previous) != nil {
		previous = &wireWriter{b: []byte{wireNull}}
	}
	kind, class := runThrow, "RuntimeException"
	message := err.Error()
	if t, ok := errors.AsType[*throwError](err); ok {
		class = t.class
	} else if v := r.set.thrown(err); v != nil {
		kind = runThrowGo
		if e, ok := v.ptr.Interface().(error); ok { // always, as setLink checks
			message = e.Error()
		}
		w.tag(wireGo)
		w.ref(v, true)
	} else if name := r.set.matchThrown(c.ext, err); name != "" {
		class = name
	}
	if kind == runThrow {
		w.str(class)
	}
	w.str(message)
	w.append(previous)
	return &runMessage{r, kind, w}
}

// thrown finds the outermost error that is an exception class, or nil.
func (s *extensionSet) thrown(err error) *goValue {
	if err == nil {
		return nil
	}
	if _, ok := err.(*Exception); ok {
		return nil
	}
	if t := reflect.TypeOf(err); t.Kind() == reflect.Pointer {
		if c := s.classes[t.Elem()]; c != nil && c.throwable && !reflect.ValueOf(err).IsNil() {
			return &goValue{class: c, ptr: reflect.ValueOf(err)}
		}
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return s.thrown(u.Unwrap())
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			if v := s.thrown(e); v != nil {
				return v
			}
		}
	}
	return nil
}

// matchThrown finds the ExceptionClass.Match for err. Those of first go first.
func (s *extensionSet) matchThrown(first *Extension, err error) string {
	find := func(e *Extension) string {
		for _, d := range e.classes {
			for _, m := range d.match {
				if errors.Is(err, m) {
					return d.name
				}
			}
		}
		return ""
	}
	if first != nil {
		if name := find(first); name != "" {
			return name
		}
	}
	for _, e := range s.exts {
		if e != first {
			if name := find(e); name != "" {
				return name
			}
		}
	}
	return ""
}
