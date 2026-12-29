//declscope:namespace handle

package gophper

import (
	"hash/maphash"
	"runtime"
	"slices"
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
	//declscope:private
	state  *handleState
	object *Object
}

// handleState is what outlives a phpHandle, to give the number back.
type handleState struct {
	// count is how often PHP sent the value, which is what it gets back.
	count uint32
	// adapted are the buckets of handleTable.adapted that have it.
	adapted  []uint64
	returned bool
}

// handleReturn is how often to give a number back.
//
//declscope:shared
type handleReturn struct {
	//declscope:private
	id uint64
	//declscope:private
	state *handleState
}

// handleOnce is for a number that came once.
//
//declscope:shared
func handleOnce(id uint64) handleReturn { return handleReturn{id, &handleState{count: 1}} }

type handleBorrow struct {
	handleReturn
	depth int
}

type handleEntry struct {
	handle weak.Pointer[phpHandle]
	state  *handleState
}

// handleTable is the values that Go holds. It keeps none of them reachable:
// Go's garbage collector decides when PHP gets one back. The lock of
// extensionRun guards it.
//
//declscope:shared // a field of extensionRun
type handleTable struct {
	//declscope:private
	live map[uint64]handleEntry
	// adapted finds the object behind what Interface.Adapt made, by the hash
	// of that.
	//
	//declscope:private
	adapted map[uint64][]weak.Pointer[phpHandle]
	// returned are to give back with the next message.
	//
	//declscope:private
	returned []handleReturn
	// borrowed are to give back when the Go function that got them has
	// ended.
	//
	//declscope:private
	borrowed []handleBorrow
	// depth counts the Go functions that run.
	//
	//declscope:private
	depth int
}

var handleSeed = maphash.MakeSeed()

// handleObject returns the object that stands for v. Its handle keeps what
// a PHP subclass has added.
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
	if h := r.handles.live[id].handle.Value(); h != nil {
		h.state.count++
		return h
	}
	h := &phpHandle{run: r, generation: r.generation, id: id, state: &handleState{count: 1}}
	h.object = &Object{class: class, handle: h, value: value}
	if r.handles.live == nil {
		r.handles.live = map[uint64]handleEntry{}
	}
	r.handles.live[id] = handleEntry{weak.Make(h), h.state}
	runtime.AddCleanup(h, r.giveBackHandle, handleReturn{id, h.state})
	return h
}

// giveBackHandle lets PHP free the value, with the next message.
//
//declscope:shared
func (r *extensionRun) giveBackHandle(h handleReturn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handles.giveBack(h)
}

func (t *handleTable) giveBack(h handleReturn) {
	if h.id == 0 || h.state.returned {
		return // It was $this, or a sweep was faster than the cleanup.
	}
	h.state.returned = true
	t.returned = append(t.returned, h)
	if t.live[h.id].state == h.state {
		delete(t.live, h.id)
	}
	for _, hash := range h.state.adapted {
		if t.adapted[hash] == nil {
			continue // The request of h is over.
		}
		t.adapted[hash] = slices.DeleteFunc(t.adapted[hash], func(p weak.Pointer[phpHandle]) bool { return p.Value() == nil })
		if len(t.adapted[hash]) == 0 {
			delete(t.adapted, hash)
		}
	}
}

// releaseHandle gives back the object that stands for v, as Go has the value.
// But an object of a PHP subclass has more, which would be lost if the
// running Go function returns v.
//
//declscope:shared
func (r *extensionRun) releaseHandle(v *goValue, id handleReturn, class string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id.id == 0 || class == v.class.name {
		r.handles.giveBack(id)
		return
	}
	r.handles.borrowed = append(r.handles.borrowed, handleBorrow{id, r.handles.depth})
}

// enterHandles tells that depth Go functions run now.
//
//declscope:shared
func (r *extensionRun) enterHandles(depth int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handles.depth = depth
}

// leaveHandles gives back what releaseHandle kept for the function at depth,
// which has ended.
//
//declscope:shared
func (r *extensionRun) leaveHandles(depth int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := &r.handles
	t.depth = depth - 1
	i := len(t.borrowed)
	for ; i > 0 && t.borrowed[i-1].depth >= depth; i-- {
		t.giveBack(t.borrowed[i-1].handleReturn)
	}
	clear(t.borrowed[i:])
	t.borrowed = t.borrowed[:i]
}

// collectHandles finds the values that Go is done with, and returns the list
// of what PHP gets back.
//
//declscope:shared
func (r *extensionRun) collectHandles() []byte {
	runtime.GC()
	r.mu.Lock()
	defer r.mu.Unlock()
	// The cleanups may take a while to run.
	for id, e := range r.handles.live {
		if e.handle.Value() == nil {
			r.handles.giveBack(handleReturn{id, e.state})
		}
	}
	w := &wireWriter{}
	r.handles.list(w)
	return w.b
}

// list writes what PHP gets back, once.
//
//declscope:shared
func (t *handleTable) list(w *wireWriter) {
	w.u32(uint32(len(t.returned)))
	for _, h := range t.returned {
		w.u64(h.id)
		w.u32(h.state.count)
	}
	t.returned = nil
}

// currentHandle reports whether h is of the request being served.
//
//declscope:shared
func (r *extensionRun) currentHandle(h *phpHandle) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return h.run == r && h.generation == r.generation
}

// adaptHandle remembers that v was made of the object that h is for.
//
//declscope:shared
func (r *extensionRun) adaptHandle(h *phpHandle, v any) {
	hash := maphash.Comparable(handleSeed, v)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handles.adapted == nil {
		r.handles.adapted = map[uint64][]weak.Pointer[phpHandle]{}
	}
	r.handles.adapted[hash] = append(r.handles.adapted[hash], weak.Make(h))
	h.state.adapted = append(h.state.adapted, hash)
}

// adaptedHandles returns the objects that v may have been made of.
//
//declscope:shared
func (r *extensionRun) adaptedHandles(v any) []*Object {
	hash := maphash.Comparable(handleSeed, v)
	r.mu.Lock()
	defer r.mu.Unlock()
	var list []*Object
	for _, p := range r.handles.adapted[hash] {
		if h := p.Value(); h != nil {
			list = append(list, h.object)
		}
	}
	return list
}
