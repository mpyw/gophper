package hostipc

import (
	"math"
	"sync"

	"github.com/mpyw/gophper/internal/wasi"
)

// Kinds of object. Keep in sync with gophper-wasm (ABI.md).
//
//declscope:shared(test) // the tests of each kind of object
const (
	namespaceSegment int32 = 1
	namespaceSet     int32 = 2
	namespaceQueue   int32 = 3
)

// ipcNamespaceMemory is how much the segments and the messages of a Namespace
// may hold, in bytes. Linux has no limit by default, but here a script could
// use up the memory of the whole Go process.
//
//declscope:shared // ipc.go makes the one that instances share
const ipcNamespaceMemory = 4 << 30

// Namespace holds the objects that the instances using it share.
type Namespace struct {
	// mu guards the objects, but not the contents of segments.
	//
	//declscope:shared // each host function takes it
	mu sync.Mutex
	// memory is what may still be used.
	//
	//declscope:shared // shm.go and msg.go take from it
	memory int64
	//declscope:shared // shm.go
	segments namespaceTable[*shmSegment]
	//declscope:shared // sem.go
	sets namespaceTable[*semSet]
	//declscope:shared // msg.go
	queues namespaceTable[*msgQueue]
	// semaphores counts those of all sets.
	//
	//declscope:shared // sem.go
	semaphores int
}

// SharedNamespace is the one of this process, for every engine.
var SharedNamespace = newIPCNamespace(ipcNamespaceMemory)

// newIPCNamespace returns an empty namespace. memory is the most that its
// segments and messages may hold, in bytes.
//
//declscope:shared // ipc.go makes the one that instances share
func newIPCNamespace(memory int64) *Namespace {
	return &Namespace{
		memory:   memory,
		segments: newNamespaceTable[*shmSegment](shmSegments),
		sets:     newNamespaceTable[*semSet](semSets),
		queues:   newNamespaceTable[*msgQueue](msgQueues),
	}
}

// namespaceObject is a segment, a set of semaphores or a queue. Its methods
// need the namespace locked.
type namespaceObject interface {
	//declscope:shared // ipc.go
	access() *permission
	// stat returns the fields of its own that ipc_stat reports.
	//
	//declscope:shared // ipc.go
	stat() []int64
	// changed runs after its permissions changed.
	//
	//declscope:shared // ipc.go
	changed(ns *Namespace)
	//declscope:shared // ipc.go
	remove(ns *Namespace)
}

// object returns the object of a kind, or nil.
//
//declscope:shared // ipc.go
func (n *Namespace) object(kind, id int32) namespaceObject {
	switch kind {
	case namespaceSegment:
		if s, ok := n.segments.byID[id]; ok {
			return s
		}
	case namespaceSet:
		if s, ok := n.sets.byID[id]; ok {
			return s
		}
	case namespaceQueue:
		if q, ok := n.queues.byID[id]; ok {
			return q
		}
	}
	return nil
}

// namespaceTable holds the objects of one kind.
type namespaceTable[T namespaceObject] struct {
	//declscope:shared // each kind of object looks itself up
	byID  map[int32]T
	byKey map[int32]int32
	next  int32
	limit int
}

func newNamespaceTable[T namespaceObject](limit int) namespaceTable[T] {
	return namespaceTable[T]{byID: map[int32]T{}, byKey: map[int32]int32{}, limit: limit}
}

// get finds the object with key, or makes one, and returns its id or -errno.
// check looks at one that exists.
//
//declscope:shared // the get function of each kind
func (t *namespaceTable[T]) get(who permissionUser, key, flags int32, check func(T) int32, create func(permission) (T, int32)) int32 {
	if key != ipcPrivate {
		if id, ok := t.byKey[key]; ok {
			o := t.byID[id]
			if flags&ipcCreate != 0 && flags&ipcExclusive != 0 {
				return -errnoEEXIST
			}
			if errno := check(o); errno != 0 {
				return -errno
			}
			if !o.access().allows(who, flags) {
				return -wasi.EACCES
			}
			return id
		}
		if flags&ipcCreate == 0 {
			return -wasi.ENOENT
		}
	}
	if len(t.byID) >= t.limit {
		return -errnoENOSPC
	}
	o, errno := create(permission{
		key: key, uid: who.uid, gid: who.gid, creatorUID: who.uid, creatorGID: who.gid, mode: flags & permissionBits,
	})
	if errno != 0 {
		return -errno
	}
	id := namespaceFree(t.byID, &t.next)
	o.access().id = id
	t.byID[id] = o
	if key != ipcPrivate {
		t.byKey[key] = id
	}
	return id
}

// forget lets the key of an object be used again.
//
//declscope:shared // shm.go, for a segment that is still attached
func (t *namespaceTable[T]) forget(o T) {
	perm := o.access()
	if perm.key != ipcPrivate {
		delete(t.byKey, perm.key)
		perm.key = ipcPrivate
	}
}

// drop removes an object.
//
//declscope:shared // each kind of object
func (t *namespaceTable[T]) drop(o T) {
	t.forget(o)
	delete(t.byID, o.access().id)
}

// namespaceFree returns an unused number. It goes on from the last one, so
// that a stale id does not name a new object.
//
//declscope:shared // shm.go numbers its handles too
func namespaceFree[T any](used map[int32]T, next *int32) int32 {
	for {
		n := *next
		*next = (n + 1) & math.MaxInt32
		if _, ok := used[n]; !ok {
			return n
		}
	}
}
