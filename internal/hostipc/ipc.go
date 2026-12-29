// Package hostipc gives PHP System V IPC: shared memory, semaphores and
// message queues. gophper-wasm's compat/gophper_ipc.c is the guest side.
//
// The objects live in this process, in a Namespace. The host's own IPC is
// not used: Windows has none, and an instance is not a process, so the
// kernel would not undo what a canceled one did. The rules, limits and errno
// values are Linux's.
//
// The guest cannot map memory of the host. A segment is a Go slice, and the
// guest reads and writes parts of it.
package hostipc

import (
	"context"
	"encoding/binary"
	"maps"
	"os"

	"github.com/mpyw/gophper/internal/wasi"
)

// Flags of the get functions, as <sys/ipc.h> numbers them.
const (
	//declscope:shared // namespace.go reads it
	ipcPrivate int32 = 0
	//declscope:shared // namespace.go reads it
	ipcCreate int32 = 0o1000
	//declscope:shared // namespace.go reads it
	ipcExclusive int32 = 0o2000
	//declscope:shared // sem.go and msg.go read it
	ipcNowait int32 = 0o4000
)

// ExportIPC adds the host functions to b, the "gophper" host module. from
// returns the state of the instance a call comes from.
func ExportIPC(b wasi.Exports, from func(context.Context) *IPC) {
	b["shm_get"] = func(ctx context.Context, key int32, size int64, flags int32) int32 {
		return from(ctx).shmGet(key, size, flags)
	}
	b["shm_attach"] = func(ctx context.Context, m wasi.Module, id, flags int32, size uint32) int32 {
		return from(ctx).shmAttach(m.Memory(), id, flags, size)
	}
	b["shm_detach"] = func(ctx context.Context, handle int32) int32 {
		return from(ctx).shmDetach(handle)
	}
	b["shm_read"] = func(ctx context.Context, m wasi.Module, handle int32, offset int64, buf, n uint32) int32 {
		return from(ctx).shmRead(m.Memory(), handle, offset, buf, n)
	}
	b["shm_write"] = func(ctx context.Context, m wasi.Module, handle int32, offset int64, buf, n uint32) int32 {
		return from(ctx).shmWrite(m.Memory(), handle, offset, buf, n)
	}
	b["shm_lock"] = func(ctx context.Context, handle, on int32) int32 {
		return from(ctx).shmLock(handle, on != 0)
	}
	b["sem_get"] = func(ctx context.Context, key, n, flags int32) int32 {
		return from(ctx).semGet(key, n, flags)
	}
	b["sem_op"] = func(ctx context.Context, m wasi.Module, id int32, ops, n uint32) int32 {
		return from(ctx).semOp(m.Memory(), id, ops, n)
	}
	b["sem_ctl"] = func(ctx context.Context, m wasi.Module, id, num, cmd, arg int32) int32 {
		return from(ctx).semCtl(m.Memory(), id, num, cmd, arg)
	}
	b["msg_get"] = func(ctx context.Context, key, flags int32) int32 {
		return from(ctx).msgGet(key, flags)
	}
	b["msg_send"] = func(ctx context.Context, m wasi.Module, id int32, msg, n uint32, flags int32) int32 {
		return from(ctx).msgSend(m.Memory(), id, msg, n, flags)
	}
	b["msg_receive"] = func(ctx context.Context, m wasi.Module, id int32, msg, n uint32, kind int64, flags int32) int32 {
		return from(ctx).msgReceive(m.Memory(), id, msg, n, kind, flags)
	}
	b["ipc_stat"] = func(ctx context.Context, m wasi.Module, kind, id int32, out uint32) int32 {
		return from(ctx).stat(m.Memory(), kind, id, out)
	}
	b["ipc_set"] = func(ctx context.Context, kind, id, uid, gid, mode int32, queueBytes int64) int32 {
		return from(ctx).set(kind, id, uint32(uid), uint32(gid), mode, queueBytes)
	}
	b["ipc_remove"] = func(ctx context.Context, kind, id int32) int32 {
		return from(ctx).remove(kind, id)
	}
}

// IPC is one PHP instance's part in a Namespace. It stands for the process
// that System V IPC speaks of. Only the instance's own goroutine uses it, but
// for undo, which the namespace's lock guards.
type IPC struct {
	run wasi.Run
	// ns holds the objects.
	//
	//declscope:shared // shm.go, sem.go and msg.go
	ns *Namespace
	// who is checked against the permissions of objects.
	//
	//declscope:shared // shm.go, sem.go and msg.go
	who permissionUser
	// pid is what objects record as the last user.
	//
	//declscope:shared // shm.go, sem.go and msg.go
	pid int32

	// attached holds the attached segments by handle.
	//
	//declscope:shared // shm.go
	attached map[int32]shmAttachment
	// nextHandle is where the search for a free handle starts.
	//
	//declscope:shared // shm.go
	nextHandle int32
	// locked is the segment the guest holds with shm_lock, or nil.
	//
	//declscope:shared // shm.go
	locked *shmSegment
	// undo holds the sets that have something to undo at the end.
	//
	//declscope:shared // sem.go
	undo map[*semSet]struct{}
}

// NewIPC returns the state for one PHP instance. A nil ns gives it a
// namespace of its own, which no other instance sees.
func NewIPC(run wasi.Run, ns *Namespace) *IPC {
	if ns == nil {
		ns = newIPCNamespace(ipcNamespaceMemory)
	}
	return &IPC{
		run: run, ns: ns, who: permissionCurrentUser(), pid: int32(os.Getpid()),
		attached: map[int32]shmAttachment{}, undo: map[*semSet]struct{}{},
	}
}

// Fork returns the state for a forked guest, as fork(2) does: it has the
// attached segments, by the same handles, and nothing to undo. The parent
// must be inside the host call that forks.
func (p *IPC) Fork(run wasi.Run, pid int32) *IPC {
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	for _, a := range p.attached {
		a.segment.attaches++
	}
	return &IPC{
		run: run, ns: p.ns, who: p.who, pid: pid,
		attached: maps.Clone(p.attached), nextHandle: p.nextHandle, undo: map[*semSet]struct{}{},
	}
}

// Close does what the kernel does when a process ends: it undoes the
// SEM_UNDO operations and detaches the segments.
func (p *IPC) Close() {
	if p.locked != nil {
		p.locked.data.Unlock()
		p.locked = nil
	}
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	for s := range p.undo {
		s.exit(p)
	}
	clear(p.undo)
	for _, a := range p.attached {
		a.segment.detach(p)
	}
	clear(p.attached)
}

// ipcWait is a blocked call. The one that lets it go on sets errno, and
// closes done, with the namespace locked.
//
//declscope:shared // sem.go and msg.go embed it
type ipcWait struct {
	done chan struct{}
	//declscope:private
	errno int32
}

// finish lets the call go on.
//
//declscope:shared // sem.go and msg.go
func (w *ipcWait) finish(errno int32) {
	w.errno = errno
	close(w.done)
}

// block waits until w is done, and returns its errno. An interrupt or the end
// of the run stops it, and leave takes w out of its queue. The caller has the
// namespace locked, and has it locked again after.
//
//declscope:shared // sem.go and msg.go
func (p *IPC) block(w *ipcWait, leave func()) int32 {
	intr := p.run.Interruption()
	p.ns.mu.Unlock()
	errno := int32(0)
	select {
	case <-w.done:
	case <-intr:
		errno = wasi.EINTR
	case <-p.run.Context().Done():
	}
	p.ns.mu.Lock()
	select {
	case <-w.done:
		// Done, even if an interrupt came too: what it did stays.
		return w.errno
	default:
	}
	leave()
	if p.run.Context().Err() != nil {
		// The guest tries again after EINTR.
		return wasi.EIO
	}
	return errno
}

// stat writes the fields of an object, each an i64. ABI.md lists them.
//
//declscope:shared(test) // the tests of each kind of object
func (p *IPC) stat(mem wasi.Memory, kind, id int32, out uint32) int32 {
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	o := p.ns.object(kind, id)
	if o == nil {
		return wasi.EINVAL
	}
	perm := o.access()
	if !perm.allows(p.who, permissionRead) {
		return wasi.EACCES
	}
	fields := append([]int64{
		int64(perm.key), int64(perm.uid), int64(perm.gid), int64(perm.creatorUID), int64(perm.creatorGID), int64(perm.mode),
	}, o.stat()...)
	b, ok := mem.Read(out, uint32(len(fields))*8)
	if !ok {
		return errnoEFAULT
	}
	for i, f := range fields {
		binary.LittleEndian.PutUint64(b[i*8:], uint64(f))
	}
	return 0
}

// set changes the owner and the mode of an object, and the size of a queue.
//
//declscope:shared(test) // the tests of each kind of object
func (p *IPC) set(kind, id int32, uid, gid uint32, mode int32, queueBytes int64) int32 {
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	o := p.ns.object(kind, id)
	if o == nil {
		return wasi.EINVAL
	}
	perm := o.access()
	if !perm.owns(p.who) {
		return wasi.EPERM
	}
	if q, ok := o.(*msgQueue); ok {
		if uint64(queueBytes) > msgQueueBytes && !p.who.root() {
			return wasi.EPERM
		}
		q.limit = uint64(queueBytes)
	}
	perm.uid, perm.gid = uid, gid
	perm.mode = perm.mode&^permissionBits | mode&permissionBits
	o.changed(p.ns)
	return 0
}

// remove removes an object. A segment stays until its last detach.
//
//declscope:shared(test) // the tests of each kind of object
func (p *IPC) remove(kind, id int32) int32 {
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	o := p.ns.object(kind, id)
	if o == nil {
		return wasi.EINVAL
	}
	if !o.access().owns(p.who) {
		return wasi.EPERM
	}
	o.remove(p.ns)
	return 0
}
