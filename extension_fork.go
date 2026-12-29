//declscope:namespace run

package gophper

import (
	"context"
	"sync/atomic"
)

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
		copies[v] = v.runShare(newConversion(context.Background(), c, v.runExtension()))
		c.values[id] = copies[v]
	}
	for p, v := range r.pointers {
		c.pointers[p] = copies[v]
	}
	return c
}

// runExtension returns the one whose function made the value, or nil.
func (v *goValue) runExtension() *Extension {
	switch {
	case v.iter != nil:
		return v.iter.conv.ext
	case v.closure != nil:
		return v.closure.conv.ext
	}
	return nil
}

// runShare returns the value for another instance, where conv converts.
func (v *goValue) runShare(conv *conversion) *goValue {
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
		c.closure = &goClosure{v.closure.fn, v.closure.bound, conv}
	}
	if v.iter != nil {
		i := *v.iter
		i.conv = conv
		c.iter = &i
	}
	if v.stream != nil {
		s := *v.stream
		c.stream = &s
	}
	return &c
}
