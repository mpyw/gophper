package gophper

import (
	"errors"
	"iter"
	"runtime/debug"

	"github.com/mpyw/gophper-wasm/php/base"
)

// fiberSet switches the stacks of one instance's fibers. PHP's own code calls
// Go functions, so its stack is a goroutine's, and each fiber has one of its
// own. Only one runs at a time.
//
// PHP resumes a fiber from the stack that it later suspends to. So each is a
// coroutine of the one that resumed it, and iter.Pull hands over without the
// scheduler. A panic, which ends the run, goes the same way up to the main
// stack.
//
//declscope:shared // an instance has one
type fiberSet struct {
	//declscope:private
	current *fiber
	//declscope:private
	fibers map[int32]*fiber
	//declscope:private
	last int32
}

type fiber struct {
	// end is where the stack in the guest's memory ends.
	end int32
	// resumer is the fiber to which this one suspends.
	resumer *fiber
	next    func() (struct{}, bool)
	stop    func()
	yield   func(struct{}) bool
}

// fiberFreed is the panic value that unwinds a fiber nobody will resume.
type fiberFreed struct{}

//declscope:shared // an instance has one
func newFiberSet() *fiberSet {
	main := &fiber{}
	return &fiberSet{current: main, fibers: map[int32]*fiber{0: main}}
}

// add returns the number of a new fiber, which starts with the function at
// entry in the guest's table.
//
//declscope:shared // the guest's imports call it
func (s *fiberSet) add(m *base.Module, entry, end, top int32) int32 {
	f := &fiber{end: end}
	f.next, f.stop = iter.Pull(func(yield func(struct{}) bool) {
		defer func() {
			if r := recover(); r != nil && r != any(fiberFreed{}) {
				panic(r)
			}
		}()
		// A setting of the goroutine. An access past the memory is a trap.
		debug.SetPanicOnFault(true)
		f.yield = yield
		m.G0, m.G4 = top, end
		start, ok := m.T0[entry].(func(*base.Module))
		if !ok {
			panic(errors.New("gophper: the entry of a fiber is no function"))
		}
		start(m)
	})
	s.last++
	s.fibers[s.last] = f
	return s.last
}

// switchTo runs the fiber to, and returns once another switches back.
//
//declscope:shared // the guest's imports call it
func (s *fiberSet) switchTo(m *base.Module, to int32) {
	from, f := s.current, s.fibers[to]
	stack := m.G0
	s.current = f
	if f == from.resumer {
		from.resumer = nil
		if !from.yield(struct{}{}) {
			panic(fiberFreed{})
		}
	} else {
		f.resumer = from
		f.next()
	}
	m.G0, m.G4 = stack, from.end
}

// free ends a fiber that is not running.
//
//declscope:shared // the guest's imports call it
func (s *fiberSet) free(id int32) {
	if f := s.fibers[id]; f != nil {
		delete(s.fibers, id)
		f.stop()
	}
}

// close ends the fibers that are left, after the main stack has returned.
//
//declscope:shared // an instance has one
func (s *fiberSet) close() {
	delete(s.fibers, 0)
	for id := range s.fibers {
		s.free(id)
	}
}
