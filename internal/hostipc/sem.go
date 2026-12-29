package hostipc

import (
	"encoding/binary"
	"slices"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// Limits, as Linux sets them. It allows more semaphores in all.
const (
	// semSets is SEMMNI.
	//
	//declscope:shared // namespace.go
	semSets   = 32000
	semPerSet = 32000   // SEMMSL
	semTotal  = 1024000 // SEMMNS
	semOps    = 500     // SEMOPM
	semMax    = 32767   // SEMVMX and SEMAEM
)

// semUndo is SEM_UNDO.
//
//declscope:shared(test) // ipc_test.go
const semUndo int32 = 0x1000

// Commands of semctl(2), as <sys/sem.h> numbers them.
const (
	//declscope:shared(test) // ipc_test.go
	semGetPID int32 = 11
	//declscope:shared(test) // guest_test.go and ipc_test.go
	semGetValue int32 = 12
	semGetAll   int32 = 13
	semGetNCnt  int32 = 14
	semGetZCnt  int32 = 15
	semSetValue int32 = 16
	semSetAll   int32 = 17
)

// semSet is a set of semaphores.
//
//declscope:shared // ipc.go and namespace.go
type semSet struct {
	permission
	//declscope:private
	values []int32
	// pids are the instances that changed each semaphore last.
	//
	//declscope:private
	pids []int32
	// undo is what to add to each semaphore when an instance ends.
	//
	//declscope:private
	undo map[*IPC][]int32
	// waiting holds the blocked calls, in order.
	//
	//declscope:private
	waiting []*semWait
	//declscope:private
	operatedAt, changedAt int64
}

// semOperation is a struct sembuf.
type semOperation struct {
	num   int
	add   int32
	flags int32
}

// semWait is a blocked semop.
type semWait struct {
	ipcWait
	p   *IPC
	ops []semOperation
	// on is the operation that cannot be done yet.
	on semOperation
}

//declscope:shared // ipc.go exports it
func (p *IPC) semGet(key, n, flags int32) int32 {
	ns := p.ns
	ns.mu.Lock()
	defer ns.mu.Unlock()
	if n < 0 || n > semPerSet {
		return -wasi.EINVAL
	}
	return ns.sets.get(p.who, key, flags, func(s *semSet) int32 {
		if int(n) > len(s.values) {
			return wasi.EINVAL
		}
		return 0
	}, func(perm permission) (*semSet, int32) {
		if n == 0 {
			return nil, wasi.EINVAL
		}
		if ns.semaphores+int(n) > semTotal {
			return nil, errnoENOSPC
		}
		ns.semaphores += int(n)
		return &semSet{
			permission: perm, values: make([]int32, n), pids: make([]int32, n),
			undo: map[*IPC][]int32{}, changedAt: time.Now().Unix(),
		}, 0
	})
}

// semOp does all of the operations at once, and blocks until it can.
//
//declscope:shared // ipc.go exports it
func (p *IPC) semOp(mem wasi.Memory, id int32, ptr, n uint32) int32 {
	if n == 0 {
		return wasi.EINVAL
	}
	if n > semOps {
		return errnoE2BIG
	}
	b, ok := mem.Read(ptr, n*6)
	if !ok {
		return errnoEFAULT
	}
	ops := make([]semOperation, n)
	mode, highest := permissionRead, 0
	for i := range ops {
		f := b[i*6:]
		op := semOperation{
			num:   int(binary.LittleEndian.Uint16(f)),
			add:   int32(int16(binary.LittleEndian.Uint16(f[2:]))),
			flags: int32(int16(binary.LittleEndian.Uint16(f[4:]))),
		}
		if op.add != 0 {
			mode = permissionWrite
		}
		highest = max(highest, op.num)
		ops[i] = op
	}

	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	s, ok := p.ns.sets.byID[id]
	switch {
	case !ok:
		return wasi.EINVAL
	case highest >= len(s.values):
		return errnoEFBIG
	case !s.allows(p.who, mode):
		return wasi.EACCES
	}
	on, errno := s.try(p, ops)
	if on == nil {
		if errno == 0 {
			s.settle()
		}
		return errno
	}
	w := &semWait{ipcWait: ipcWait{done: make(chan struct{})}, p: p, ops: ops, on: *on}
	s.waiting = append(s.waiting, w)
	return p.block(&w.ipcWait, func() {
		s.waiting = slices.DeleteFunc(s.waiting, func(o *semWait) bool { return o == w })
	})
}

// try does the operations, or none of them. It returns the one that must
// wait, if any, or an errno.
func (s *semSet) try(p *IPC, ops []semOperation) (*semOperation, int32) {
	values := slices.Clone(s.values)
	undo := slices.Clone(s.undo[p])
	for i, op := range ops {
		v := values[op.num] + op.add
		switch {
		case v < 0 || (op.add == 0 && v != 0):
			if op.flags&ipcNowait != 0 {
				return nil, wasi.EAGAIN
			}
			return &ops[i], 0
		case v > semMax:
			return nil, errnoERANGE
		}
		values[op.num] = v
		if op.flags&semUndo != 0 && op.add != 0 {
			if undo == nil {
				undo = make([]int32, len(values))
			}
			undo[op.num] -= op.add
			if u := undo[op.num]; u < -semMax-1 || u > semMax {
				return nil, errnoERANGE
			}
		}
	}
	s.values = values
	for _, op := range ops {
		s.pids[op.num] = p.pid
	}
	if undo != nil {
		s.undo[p] = undo
		p.undo[s] = struct{}{}
	}
	s.operatedAt = time.Now().Unix()
	return nil, 0
}

// settle lets go on what can, from the first in line, after a change. The
// one that changes a semaphore does the work of those it wakes, so it cannot
// take the semaphore back before them.
func (s *semSet) settle() {
	for i := 0; i < len(s.waiting); {
		w := s.waiting[i]
		on, errno := s.try(w.p, w.ops)
		if on != nil {
			w.on = *on
			i++
			continue
		}
		s.waiting = slices.Delete(s.waiting, i, i+1)
		w.finish(errno)
		if errno == 0 {
			// The values changed again, maybe for one before it.
			i = 0
		}
	}
}

// exit undoes what p did with SEM_UNDO. The namespace is locked.
//
//declscope:shared // ipc.go, at the end of an instance
func (s *semSet) exit(p *IPC) {
	for i, add := range s.undo[p] {
		if add != 0 {
			s.values[i] = min(max(s.values[i]+add, 0), semMax)
			s.pids[i] = p.pid
		}
	}
	delete(s.undo, p)
	s.operatedAt = time.Now().Unix()
	s.settle()
}

// semCtl does the commands of semctl(2) about values. arg is the value for
// SETVAL, and the address of an array of u16 for GETALL and SETALL. It
// returns the value asked for, or -errno.
//
//declscope:shared // ipc.go exports it
func (p *IPC) semCtl(mem wasi.Memory, id, num, cmd, arg int32) int32 {
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	s, ok := p.ns.sets.byID[id]
	if !ok {
		return -wasi.EINVAL
	}
	mode := permissionRead
	switch cmd {
	case semSetValue, semSetAll:
		mode = permissionWrite
	case semGetPID, semGetValue, semGetAll, semGetNCnt, semGetZCnt:
	default:
		return -wasi.EINVAL
	}
	if !s.allows(p.who, mode) {
		return -wasi.EACCES
	}
	if cmd == semGetAll || cmd == semSetAll {
		return -s.all(mem, uint32(arg), cmd == semSetAll, p.pid)
	}
	if num < 0 || int(num) >= len(s.values) {
		return -wasi.EINVAL
	}
	switch cmd {
	case semGetPID:
		return s.pids[num]
	case semGetValue:
		return s.values[num]
	case semSetValue:
		if arg < 0 || arg > semMax {
			return -errnoERANGE
		}
		s.assign(int(num), arg, p.pid)
		s.changedAt = time.Now().Unix()
		s.settle()
		return 0
	}
	count := int32(0)
	for _, w := range s.waiting {
		if w.on.num == int(num) && (w.on.add == 0) == (cmd == semGetZCnt) {
			count++
		}
	}
	return count
}

// all copies every value to or from the guest, and returns an errno.
func (s *semSet) all(mem wasi.Memory, ptr uint32, set bool, pid int32) int32 {
	b, ok := mem.Read(ptr, uint32(len(s.values))*2)
	if !ok {
		return errnoEFAULT
	}
	if !set {
		for i, v := range s.values {
			binary.LittleEndian.PutUint16(b[i*2:], uint16(v))
		}
		return 0
	}
	values := make([]int32, len(s.values))
	for i := range values {
		values[i] = int32(binary.LittleEndian.Uint16(b[i*2:]))
		if values[i] > semMax {
			return errnoERANGE
		}
	}
	for i, v := range values {
		s.assign(i, v, pid)
	}
	s.changedAt = time.Now().Unix()
	s.settle()
	return 0
}

// assign sets one value. Nothing before it is undone any more.
func (s *semSet) assign(i int, v, pid int32) {
	s.values[i], s.pids[i] = v, pid
	for _, u := range s.undo {
		u[i] = 0
	}
}

func (s *semSet) stat() []int64 {
	return []int64{s.operatedAt, s.changedAt, int64(len(s.values))}
}

func (s *semSet) changed(*Namespace) { s.changedAt = time.Now().Unix() }

func (s *semSet) remove(ns *Namespace) {
	ns.sets.drop(s)
	ns.semaphores -= len(s.values)
	for p := range s.undo {
		// The other instances' own maps are theirs to use, but only with
		// the namespace locked.
		delete(p.undo, s)
	}
	clear(s.undo)
	for _, w := range s.waiting {
		w.finish(errnoEIDRM)
	}
	s.waiting = nil
}
