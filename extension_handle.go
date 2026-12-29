//declscope:namespace handle

package gophper

import (
	"runtime"
	"weak"
)

// phpHandle is a PHP value that Go holds.
//
//declscope:shared
type phpHandle struct {
	//declscope:private
	run *extensionRun
	//declscope:private
	generation uint64
	id         uint64
	// count is how often PHP sent it, which is what it gets back.
	//
	//declscope:private
	count  *uint32
	object *Object
}

// handleReturn is how often to give a number back.
//
//declscope:shared
type handleReturn struct {
	id    uint64
	count *uint32
}

// object is receive for an object that stands for a Go value. Its handle
// keeps what a PHP subclass has added.
//
//declscope:shared
func (r *extensionRun) handleObject(v *goValue, id handleReturn, class string) *Object {
	return r.holdHandle(id.id, class, v).object
}

// receiveHandle returns the handle for a value that PHP sent.
//
//declscope:shared
func (r *extensionRun) receiveHandle(id uint64, class string) *phpHandle {
	return r.holdHandle(id, class, nil)
}

func (r *extensionRun) holdHandle(id uint64, class string, value *goValue) *phpHandle {
	r.mu.Lock()
	defer r.mu.Unlock()
	if h := r.handles[id].Value(); h != nil {
		*h.count++
		return h
	}
	h := &phpHandle{run: r, generation: r.generation, id: id, count: new(uint32(1))}
	h.object = &Object{class: class, handle: h, value: value}
	if r.handles == nil {
		r.handles = map[uint64]weak.Pointer[phpHandle]{}
	}
	r.handles[id] = weak.Make(h)
	runtime.AddCleanup(h, r.giveBackHandle, handleReturn{id, h.count})
	return h
}

// giveBackHandle lets PHP free the value, with the next message.
//
//declscope:shared
func (r *extensionRun) giveBackHandle(h handleReturn) {
	if h.id == 0 {
		return // It was $this.
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.returned = append(r.returned, h)
}

// currentHandle reports whether h is of the request being served.
//
//declscope:shared
func (r *extensionRun) currentHandle(h *phpHandle) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return h.run == r && h.generation == r.generation
}
