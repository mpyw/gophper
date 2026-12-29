package hostipc

import (
	"encoding/binary"
	"math"
	"sync"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

const (
	// shmReadOnly is the SHM_RDONLY of shmat(2).
	shmReadOnly int32 = 0o10000
	// shmRemoved is the SHM_DEST of a mode: removed, but still attached.
	shmRemoved int32 = 0o1000
	// shmSegments is Linux's SHMMNI.
	//
	//declscope:shared // namespace.go
	shmSegments = 4096
)

// shmSegment is a shared memory segment.
//
//declscope:shared // ipc.go and namespace.go
type shmSegment struct {
	permission
	// attaches counts the instances' attachments.
	attaches int
	data     shmData

	//declscope:private
	ns *Namespace
	//declscope:private
	size int64
	//declscope:private
	attachedAt, detachedAt, changedAt int64
	//declscope:private
	creatorPID, lastAttacher int32
}

// shmData is the contents of a segment. Its lock is not the namespace's, so a
// large copy holds up only this segment. The guest keeps it across the host
// calls of one operation.
type shmData struct {
	sync.Mutex
	// bytes is nil until the first write.
	bytes []byte
}

// shmAttachment is a segment as one instance attached it.
//
//declscope:shared // ipc.go keeps them
type shmAttachment struct {
	segment *shmSegment
	//declscope:private
	readOnly bool
}

//declscope:shared // ipc.go exports it
func (p *IPC) shmGet(key int32, size int64, flags int32) int32 {
	n := p.ns
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.segments.get(p.who, key, flags, func(s *shmSegment) int32 {
		if size < 0 || size > s.size {
			return wasi.EINVAL
		}
		return 0
	}, func(perm permission) (*shmSegment, int32) {
		if size < 1 || size > math.MaxInt {
			return nil, wasi.EINVAL
		}
		if size > n.memory {
			return nil, errnoENOSPC
		}
		n.memory -= size
		return &shmSegment{permission: perm, ns: n, size: size, changedAt: time.Now().Unix(), creatorPID: p.pid}, 0
	})
}

// shmAttach returns a handle for the segment, and writes its size, an i64.
//
//declscope:shared // ipc.go exports it
func (p *IPC) shmAttach(mem wasi.Memory, id, flags int32, size uint32) int32 {
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	s, ok := p.ns.segments.byID[id]
	if !ok {
		return -wasi.EINVAL
	}
	mode := permissionRead | permissionWrite
	if flags&shmReadOnly != 0 {
		mode = permissionRead
	}
	if !s.allows(p.who, mode) {
		return -wasi.EACCES
	}
	out, ok := mem.Read(size, 8)
	if !ok {
		return -errnoEFAULT
	}
	binary.LittleEndian.PutUint64(out, uint64(s.size))
	s.attaches++
	s.attachedAt, s.lastAttacher = time.Now().Unix(), p.pid
	handle := namespaceFree(p.attached, &p.nextHandle)
	p.attached[handle] = shmAttachment{segment: s, readOnly: flags&shmReadOnly != 0}
	return handle
}

//declscope:shared // ipc.go exports it
func (p *IPC) shmDetach(handle int32) int32 {
	a, ok := p.attached[handle]
	if !ok || a.segment == p.locked {
		return wasi.EINVAL
	}
	delete(p.attached, handle)
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	a.segment.detach(p)
	return 0
}

// detach takes one attachment away. The last one of a removed segment frees
// it. The namespace is locked.
//
//declscope:shared // ipc.go, at the end of an instance
func (s *shmSegment) detach(p *IPC) {
	s.attaches--
	s.detachedAt, s.lastAttacher = time.Now().Unix(), p.pid
	if s.attaches == 0 && s.mode&shmRemoved != 0 {
		s.free()
	}
}

func (s *shmSegment) free() {
	s.ns.segments.drop(s)
	s.ns.memory += s.size
}

// shmLock keeps the segment to this instance until it unlocks. The guest
// runs nothing but its own copying meanwhile, so nobody waits long. It holds
// one at a time.
//
//declscope:shared // ipc.go exports it
func (p *IPC) shmLock(handle int32, on bool) int32 {
	a, ok := p.attached[handle]
	if !ok || (on && p.locked != nil) || (!on && p.locked != a.segment) {
		return wasi.EINVAL
	}
	if on {
		a.segment.data.Lock()
		p.locked = a.segment
	} else {
		p.locked = nil
		a.segment.data.Unlock()
	}
	return 0
}

// shmRange returns the guest's buffer, if it and the part of the segment
// exist.
func (p *IPC) shmRange(mem wasi.Memory, a shmAttachment, offset int64, buf, n uint32) ([]byte, int32) {
	if offset < 0 || offset > a.segment.size || int64(n) > a.segment.size-offset {
		return nil, errnoEFAULT
	}
	b, ok := mem.Read(buf, n)
	if !ok {
		return nil, errnoEFAULT
	}
	return b, 0
}

//declscope:shared // ipc.go exports it
func (p *IPC) shmRead(mem wasi.Memory, handle int32, offset int64, buf, n uint32) int32 {
	a, ok := p.attached[handle]
	if !ok {
		return wasi.EINVAL
	}
	b, errno := p.shmRange(mem, a, offset, buf, n)
	if errno != 0 {
		return errno
	}
	d := &a.segment.data
	if p.locked != a.segment {
		d.Lock()
		defer d.Unlock()
	}
	if d.bytes == nil {
		clear(b)
	} else {
		copy(b, d.bytes[offset:])
	}
	return 0
}

//declscope:shared // ipc.go exports it
func (p *IPC) shmWrite(mem wasi.Memory, handle int32, offset int64, buf, n uint32) int32 {
	a, ok := p.attached[handle]
	if !ok {
		return wasi.EINVAL
	}
	if a.readOnly {
		// Native code would crash.
		return wasi.EACCES
	}
	b, errno := p.shmRange(mem, a, offset, buf, n)
	if errno != 0 {
		return errno
	}
	d := &a.segment.data
	if p.locked != a.segment {
		d.Lock()
		defer d.Unlock()
	}
	if d.bytes == nil {
		d.bytes = make([]byte, a.segment.size)
	}
	copy(d.bytes[offset:], b)
	return 0
}

func (s *shmSegment) stat() []int64 {
	return []int64{
		s.size, s.attachedAt, s.detachedAt, s.changedAt, int64(s.creatorPID), int64(s.lastAttacher), int64(s.attaches),
	}
}

func (s *shmSegment) changed(*Namespace) { s.changedAt = time.Now().Unix() }

func (s *shmSegment) remove(ns *Namespace) {
	if s.attaches == 0 {
		s.free()
		return
	}
	// No key finds it any more, but its id still works, as on Linux.
	ns.segments.forget(s)
	s.mode |= shmRemoved
}
