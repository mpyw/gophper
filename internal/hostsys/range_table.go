//go:build (!linux && !darwin) || gophper_range_posix

//declscope:namespace range

package hostsys

// rangeTable lists the locks that handles hold on one file, where the host
// does not keep account of them as this package needs it.
type rangeTable []rangeHeld

type rangeHeld struct {
	rangeLock
	owner *rangeHandle
}

func (l rangeLock) overlaps(o rangeLock) bool { return l.start < o.end && o.start < l.end }

// without returns the parts of l that are not in o.
func (l rangeLock) without(o rangeLock) []rangeLock {
	if !l.overlaps(o) {
		return []rangeLock{l}
	}
	var parts []rangeLock
	if l.start < o.start {
		parts = append(parts, rangeLock{kind: l.kind, start: l.start, end: o.start})
	}
	if o.end < l.end {
		parts = append(parts, rangeLock{kind: l.kind, start: o.end, end: l.end})
	}
	return parts
}

// conflict returns a lock of another handle that stands against l.
func (t rangeTable) conflict(owner *rangeHandle, l rangeLock) (rangeLock, bool) {
	for _, h := range t {
		if h.owner != owner && h.overlaps(l) && (h.kind == rangeWrite || l.kind == rangeWrite) {
			return h.rangeLock, true
		}
	}
	return rangeLock{}, false
}

// set returns the table after owner took or released l.
func (t rangeTable) set(owner *rangeHandle, l rangeLock) rangeTable {
	var next rangeTable
	for _, h := range t {
		if h.owner != owner {
			next = append(next, h)
			continue
		}
		for _, part := range h.without(l) {
			next = append(next, rangeHeld{part, owner})
		}
	}
	if l.kind != rangeUnlock {
		next = append(next, rangeHeld{l, owner})
	}
	return next
}

// free returns the parts of l on which no handle has a lock, but for except.
func (t rangeTable) free(l rangeLock, except *rangeHandle) []rangeLock {
	parts := []rangeLock{l}
	for _, h := range t {
		if h.owner == except {
			continue
		}
		var next []rangeLock
		for _, part := range parts {
			next = append(next, part.without(h.rangeLock)...)
		}
		parts = next
	}
	return parts
}
