//declscope:namespace run

package gophper

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"sync"

	"github.com/mpyw/gophper/internal/hostfn"
)

// extensionRun is the extensions of one PHP instance. It implements
// hostfn.Host.
//
// It has two tables. Values of Go that PHP has are here under a number, which
// is all the PHP object knows. Values of PHP that Go has are in the guest,
// under a number too, and Go's garbage collector decides when to give one
// back.
//
//declscope:shared // instance.go makes one
type extensionRun struct {
	set      *extensionSet
	problems []error

	mu sync.Mutex
	// generation counts requests. A PHP value of another one is refused.
	generation uint64
	//declscope:private
	next int64
	//declscope:private
	values map[int64]*goValue
	// pointers finds the value that an object of a class stands for, by *T
	// and by the *Parent inside it.
	//
	//declscope:private
	pointers map[any]*goValue
	handles  handleTable

	// released waits for Idle, and releasing finds them as pointers does.
	// Only the guest's goroutine uses these.
	//
	//declscope:private
	released []*goValue
	//declscope:private
	releasing map[any]*goValue
}

var _ hostfn.Host = (*extensionRun)(nil)

// fork returns the extensions of a copy of the PHP instance. Go's memory has
// no copy. So both have the same Go values, and one ends when both have let
// go of it. A PHP value that Go holds stays the first instance's.
//
//declscope:shared // fork.go copies the rest of the instance
func (r *extensionRun) fork() *extensionRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := &extensionRun{set: r.set, next: r.next}
	if len(r.values) == 0 {
		return c
	}
	c.values, c.pointers = map[int64]*goValue{}, map[any]*goValue{}
	copies := map[*goValue]*goValue{}
	for id, v := range r.values {
		copies[v] = v.share(newCallState(context.Background(), c, v.extension()))
		c.values[id] = copies[v]
	}
	for p, v := range r.pointers {
		c.pointers[p] = copies[v]
	}
	return c
}

// value finds what an object stands for.
//
//declscope:shared
func (r *extensionRun) value(id int64) (*goValue, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v := r.values[id]; v != nil {
		return v, nil
	}
	return nil, errors.New("PHP has let go of the object")
}

// adapt returns what the interface makes of a PHP object, once for each.
//
//declscope:shared
func (r *extensionRun) adapt(o *Object, c *classBound) (reflect.Value, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if v, ok := o.adapted[c]; ok {
		return v, nil
	}
	v := c.adapt.Call([]reflect.Value{reflect.ValueOf(o)})[0]
	if v.IsNil() || !v.Elem().Comparable() {
		return v, fmt.Errorf("gophper: Adapt of %s must return a value that == can compare", c.name)
	}
	if o.adapted == nil {
		o.adapted = map[*classBound]reflect.Value{}
	}
	o.adapted[c] = v
	r.adaptHandle(o.handle, v.Interface())
	return v, nil
}

// adaptedObject is the reverse of adapt, or nil.
//
//declscope:shared
func (r *extensionRun) adaptedObject(v reflect.Value) *Object {
	if !v.Comparable() {
		return nil
	}
	for _, o := range r.adaptedHandles(v.Interface()) {
		o.mu.Lock()
		for _, have := range o.adapted {
			if have.Interface() == v.Interface() {
				o.mu.Unlock()
				return o
			}
		}
		o.mu.Unlock()
	}
	return nil
}

// register gives v its number. It returns the value that PHP has already
// for the same pointer, if there is one.
func (r *extensionRun) register(v *goValue) (*goValue, error) {
	if v.class != nil {
		if have := r.pointers[v.ptr.Interface()]; have != nil {
			if v.fresh {
				return nil, fmt.Errorf("the Go function returned a %s that has an object already", v.ptr.Type())
			}
			return have, nil
		}
		// PHP let go of the object while Go functions ran, and one of them
		// gives the value back. OnRelease has not run, and must not run now.
		if old := r.releasing[v.ptr.Interface()]; old != nil {
			r.released[old.waiting] = nil
			r.settled(old)
			if !v.fresh {
				v = old
			}
		}
	}
	if r.values == nil {
		r.values, r.pointers = map[int64]*goValue{}, map[any]*goValue{}
	}
	// PHP has room for 31 bits. The number of a live value is taken.
	for taken := true; taken; _, taken = r.values[r.next] {
		r.next = r.next%math.MaxInt32 + 1
	}
	v.id = r.next
	r.values[v.id] = v
	v.chain(func(_ *classBound, p reflect.Value) { r.pointers[p.Interface()] = v })
	return v, nil
}

// queue has Idle free v.
func (r *extensionRun) queue(v *goValue) {
	v.waiting = len(r.released)
	r.released = append(r.released, v)
	v.chain(func(_ *classBound, p reflect.Value) {
		if r.releasing == nil {
			r.releasing = map[any]*goValue{}
		}
		r.releasing[p.Interface()] = v
	})
}

// settled undoes the part of queue that finds v.
func (r *extensionRun) settled(v *goValue) {
	v.chain(func(_ *classBound, p reflect.Value) {
		if r.releasing[p.Interface()] == v {
			delete(r.releasing, p.Interface())
		}
	})
}

// forget drops v from the tables.
func (r *extensionRun) forget(v *goValue) {
	delete(r.values, v.id)
	v.chain(func(_ *classBound, p reflect.Value) {
		if r.pointers[p.Interface()] == v {
			delete(r.pointers, p.Interface())
		}
	})
}

// Kinds of message to the guest.
//
//declscope:shared
const (
	runRequest byte = 'q'
	runResult  byte = 'r'
	// These throw. runThrow is a class and a message, runThrowGo an object
	// of a class and a message, and runRethrow an exception of PHP. The
	// first two end with the previous exception, or null.
	runThrow   byte = 'x'
	runThrowGo byte = 'y'
	runRethrow byte = 'X'
)

// runMessage implements hostfn.Message.
//
//declscope:shared
type runMessage struct {
	run  *extensionRun
	kind byte
	*wireWriter
}

// Bytes implements hostfn.Message.
func (m *runMessage) Bytes() []byte {
	r := m.run
	r.mu.Lock()
	defer r.mu.Unlock()
	head := &wireWriter{b: []byte{m.kind}}
	r.handles.list(head)
	for _, ref := range m.refs {
		v, err := r.register(ref.value)
		if err != nil {
			head.b[0] = runThrow
			head.str("Error")
			head.str(err.Error())
			head.tag(wireNull)
			return head.b
		}
		number := &wireWriter{}
		number.u64(uint64(v.id))
		if ref.class {
			number.u32(uint32(v.class.index))
		}
		copy(m.b[ref.at:], number.b)
	}
	return append(head.b, m.b...)
}

// Definitions implements hostfn.Host.
func (r *extensionRun) Definitions() []byte {
	if r.set == nil {
		return nil
	}
	return r.set.defs
}

// Problem implements hostfn.Host.
func (r *extensionRun) Problem(message string) { r.problems = append(r.problems, errors.New(message)) }

// Numbers of the functions that every run has, as gophper-wasm's
// compat/gophper_ext.h has them.
const (
	runCallClone = -1
	runCallNext  = -2
	//declscope:shared
	runCallRead = -3
	//declscope:shared
	runCallWrite = -4
	//declscope:shared
	runCallSeek = -5
	//declscope:shared
	runCallClose = -6
	//declscope:shared
	runCallClosure = -7
)

// Call implements hostfn.Host.
func (r *extensionRun) Call(ctx context.Context, id int32, args []byte) hostfn.Message {
	in := &wireReader{args}
	if id >= 0 {
		b := r.set.funcs[id]
		return b.call(ctx, newCallState(ctx, r, b.ext), in, b.fn)
	}
	v, err := r.value(int64(in.u64()))
	if err != nil {
		return r.throw(nil, &throwError{"Error", err.Error()})
	}
	out := &wireWriter{}
	out.u32(0) // no references
	switch id {
	case runCallClosure:
		if !v.closure.bound.takes((&wireReader{in.b}).u32()) {
			return r.throw(nil, &throwError{"Error", "Cannot call a Go function through the Closure of another"})
		}
		return v.closure.bound.call(ctx, newCallState(ctx, r, v.closure.call.ext), in, v.closure.fn)
	case runCallClone:
		res := v.class.clone.Call([]reflect.Value{v.ptr})
		if err, _ := res[1].Interface().(error); err != nil {
			return r.throw(newCallState(ctx, r, v.class.ext), err)
		}
		if res[0].IsNil() {
			return r.throw(nil, &throwError{"Error", v.class.name + ": Clone returned nil"})
		}
		out.tag(wireInt)
		out.ref(&goValue{class: v.class, ptr: res[0], fresh: true}, false)
	case runCallNext:
		if err := v.iter.advance(out); err != nil {
			return r.throw(v.iter.call, err)
		}
	default:
		if err := v.stream.serve(id, in, out); err != nil {
			return r.throw(newCallState(ctx, r, nil), err)
		}
	}
	return &runMessage{r, runResult, out}
}

//declscope:shared
func runIteratorError(what string, err error) error {
	class, path := "Error", ""
	if e, ok := err.(*codecRange); ok {
		class, path = "ValueError", e.path
	}
	return &throwError{class, "The " + what + " of the iterator" + path + ": " + err.Error()}
}

// runValueOf is a value of the static type that the codec is for: a nil
// interface has lost it.
//
//declscope:shared
func runValueOf(c *codec, v any) reflect.Value {
	p := reflect.New(c.typ).Elem()
	if v != nil {
		p.Set(reflect.ValueOf(v))
	}
	return p
}

// Abandoned implements hostfn.Host.
func (r *extensionRun) Abandoned(id int32) hostfn.Message {
	name := "gophper"
	if id >= 0 {
		name = r.set.funcs[id].display()
	}
	return r.throw(nil, &throwError{"Error", name + "(): the Go function did not stop in time"})
}

// RequestStart implements hostfn.Host.
func (r *extensionRun) RequestStart() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
}

// RequestEnd implements hostfn.Host. PHP has let go of everything, or died.
func (r *extensionRun) RequestEnd() {
	r.mu.Lock()
	left := slices.SortedFunc(maps.Values(r.values), func(a, b *goValue) int { return cmp.Compare(a.id, b.id) })
	r.values, r.pointers, r.handles = nil, nil, handleTable{}
	r.generation++
	r.mu.Unlock()
	for _, v := range left {
		r.queue(v)
	}
	r.Idle()
}

// Release implements hostfn.Host.
func (r *extensionRun) Release(handle int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v := r.values[handle]; v != nil {
		r.forget(v)
		r.queue(v)
	}
}

// Entering implements hostfn.Host.
func (r *extensionRun) Entering(depth int) { r.enterHandles(depth) }

// Leaving implements hostfn.Host.
func (r *extensionRun) Leaving(depth int) { r.leaveHandles(depth) }

// Collect implements hostfn.Host. PHP asks when it uses much memory, which
// Go's garbage collector cannot see.
func (r *extensionRun) Collect() []byte { return r.collectHandles() }

// Idle implements hostfn.Host.
func (r *extensionRun) Idle() {
	// Each value gets its turn, even if one before it panics.
	var failed any
	for i := 0; i < len(r.released); i++ {
		if v := r.released[i]; v != nil {
			r.settled(v)
			func() {
				defer func() { failed = cmp.Or(failed, recover()) }()
				hostfn.Guard(v.free)
			}()
		}
	}
	r.released = nil
	if failed != nil {
		panic(failed)
	}
}
