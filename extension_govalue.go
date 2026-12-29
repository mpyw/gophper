//declscope:namespace go

package gophper

import (
	"errors"
	"io"
	"reflect"
	"sync/atomic"
)

// goValue is a Go value that PHP has.
//
//declscope:shared
type goValue struct {
	id int64

	// An object of a class.
	class *classBound
	ptr   reflect.Value
	// fresh means that the object is being made: another one for the same
	// pointer is an error.
	fresh bool
	// waiting is the place in extensionRun.released.
	waiting int

	closure *goClosure
	iter    *goIterator
	stream  *goStream

	// owners counts the PHP instances that have the value. Nil means one.
	//
	//declscope:private
	owners *atomic.Int32
}

// extension returns the extension whose function made the value, or nil.
//
//declscope:shared // extension_run.go forks
func (v *goValue) extension() *Extension {
	switch {
	case v.iter != nil:
		return v.iter.call.ext
	case v.closure != nil:
		return v.closure.call.ext
	}
	return nil
}

// share returns the value for another instance, where call converts.
//
//declscope:shared // extension_run.go forks
func (v *goValue) share(call *callState) *goValue {
	if v.owners == nil {
		v.owners = &atomic.Int32{}
		v.owners.Store(1)
		if v.stream != nil {
			v.stream.owners = v.owners
		}
	}
	v.owners.Add(1)
	c := *v
	if v.closure != nil {
		c.closure = &goClosure{v.closure.fn, v.closure.bound, call}
	}
	if v.iter != nil {
		i := *v.iter
		i.call = call
		c.iter = &i
	}
	if v.stream != nil {
		s := *v.stream
		c.stream = &s
	}
	return &c
}

//declscope:shared
type goClosure struct {
	fn    reflect.Value
	bound *funcBound
	call  *callState
}

//declscope:shared
type goIterator struct {
	next func() (any, any, bool)
	stop func()
	// state is what a copy of PHP shares.
	state *goIteratorState
	key   *codec // nil counts
	value *codec
	call  *callState
	// failing means that the second value is an error.
	failing bool
}

//declscope:shared
type goIteratorState struct {
	//declscope:private
	busy atomic.Bool
	// count is the next key, where the iterator has none. Whoever is busy
	// has it.
	//
	//declscope:private
	count int64
}

//declscope:shared
type goStream struct {
	any
	// Each is nil unless PHP may use it.
	reader io.Reader
	writer io.Writer
	seeker io.Seeker
	//declscope:private
	err error
	//declscope:private
	closed bool
	// owners is goValue.owners.
	//
	//declscope:private
	owners *atomic.Int32
}

// pointer returns the value as a pointer to a class of its chain, or an
// invalid Value.
//
//declscope:shared
func (v *goValue) pointer(want reflect.Type) reflect.Value {
	p := v.ptr
	for c := v.class; c != nil; c = c.parent {
		if p.Type().AssignableTo(want) {
			return p
		}
		if c.parent != nil {
			p = p.Elem().FieldByIndex(c.embed).Addr()
		}
	}
	return reflect.Value{}
}

// chain calls f for the value as each class it is, the child first.
//
//declscope:shared
func (v *goValue) chain(f func(c *classBound, p reflect.Value)) {
	p := v.ptr
	for c := v.class; c != nil && c.t != nil; c = c.parent {
		f(c, p)
		if c.parent != nil && c.parent.t != nil {
			p = p.Elem().FieldByIndex(c.embed).Addr()
		}
	}
}

// free runs what the Go code left for the end of the value.
//
//declscope:shared
func (v *goValue) free() {
	if v.stream != nil {
		_ = v.stream.close() // PHP is not there to hear of it.
		return
	}
	if v.owners != nil && v.owners.Add(-1) > 0 {
		return
	}
	v.chain(func(c *classBound, p reflect.Value) {
		if c.release.IsValid() && !c.release.IsNil() {
			c.release.Call([]reflect.Value{p})
		}
	})
	// An iterator that did not stop in time still runs.
	if v.iter != nil && !v.iter.state.busy.Load() {
		v.iter.stop()
	}
}

func (s *goStream) close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.owners != nil && s.owners.Add(-1) > 0 {
		return nil // Another PHP instance still has it open.
	}
	if c, ok := s.any.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// advance writes the next key and value, or null at the end.
//
//declscope:shared
func (i *goIterator) advance(out *wireWriter) error {
	if i.state.busy.Swap(true) {
		// Its own Go function asked for the next value, through PHP.
		return &throwError{"Error", "Cannot resume an already running iterator"}
	}
	k, v, ok := i.next()
	count := i.state.count
	i.state.count++
	i.state.busy.Store(false)
	if !ok {
		out.tag(wireNull)
		return nil
	}
	key := &wireWriter{}
	if i.failing {
		if err, _ := v.(error); err != nil {
			return err
		}
		k, v = nil, k
	}
	if i.key == nil {
		key.integer(count)
	} else if err := i.key.encode(i.call, key, runValueOf(i.key, k)); err != nil {
		return runIteratorError("key", err)
	}
	out.array(2)
	out.integer(0)
	out.append(key)
	out.integer(1)
	if err := i.value.encode(i.call, out, runValueOf(i.value, v)); err != nil {
		return runIteratorError("value", err)
	}
	return nil
}

// serve runs an operation of PHP on a Go stream.
//
//declscope:shared
func (s *goStream) serve(id int32, in *wireReader, out *wireWriter) error {
	switch id {
	case runCallRead:
		buf := make([]byte, in.u32())
		n, tries := 0, 0
		for n == 0 && s.err == nil {
			n, s.err = s.reader.Read(buf)
			if tries++; n == 0 && s.err == nil && tries == 100 {
				s.err = io.ErrNoProgress
			}
		}
		if n > 0 {
			// The error comes with the next read. But exit() ends PHP before
			// that, and a destructor that reads then can go on.
			if errors.Is(s.err, ErrExiting) {
				s.err = nil
			}
			out.string(string(buf[:n]))
			return nil
		}
		err := s.err
		if err == io.EOF {
			// A seek may find more.
			s.err = nil
			out.tag(wireNull)
			return nil
		}
		s.err = nil
		return err
	case runCallWrite:
		n, err := s.writer.Write([]byte(in.str()))
		if err != nil {
			return err
		}
		out.integer(int64(n))
	case runCallSeek:
		off := int64(in.u64())
		n, err := s.seeker.Seek(off, int(in.u32()))
		if err != nil {
			out.tag(wireNull) // fseek() returns -1.
			return nil
		}
		s.err = nil
		out.float(float64(n)) // It may need more than 32 bits.
	case runCallClose:
		if err := s.close(); err != nil {
			return err
		}
		out.tag(wireNull)
	}
	return nil
}
