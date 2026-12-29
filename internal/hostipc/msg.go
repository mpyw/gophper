package hostipc

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
)

// Limits, as Linux sets them.
const (
	// msgQueues is MSGMNI.
	//
	//declscope:shared // namespace.go
	msgQueues = 32000
	msgBytes  = 8192 // MSGMAX
	// msgQueueBytes is MSGMNB, the most bytes in a queue. Root can allow
	// more.
	//
	//declscope:shared // ipc.go checks it
	msgQueueBytes = 16384
)

// Flags of msgrcv(2), as <sys/msg.h> numbers them.
const (
	msgNoError int32 = 0o10000
	msgExcept  int32 = 0o20000
)

// msgHeader is the size of a message's type, which comes before its text.
const msgHeader = 8

// msgQueue is a message queue.
//
//declscope:shared // ipc.go and namespace.go
type msgQueue struct {
	permission
	// limit is msg_qbytes.
	limit uint64
	//declscope:private
	messages []msgMessage
	// bytes is the size of all messages.
	//
	//declscope:private
	bytes uint64
	// senders and receivers are the blocked calls, in order.
	//
	//declscope:private
	senders []*msgSender
	//declscope:private
	receivers []*msgReceiver
	//declscope:private
	sentAt, receivedAt, changedAt int64
	//declscope:private
	lastSender, lastReceiver int32
}

type msgMessage struct {
	kind int64
	text []byte
}

// msgSender is a blocked msgsnd.
type msgSender struct {
	ipcWait
	p       *IPC
	message msgMessage
}

// msgReceiver is a msgrcv, blocked or not.
type msgReceiver struct {
	ipcWait
	p     *IPC
	kind  int64
	flags int32
	size  int
	// message is what it got.
	message msgMessage
}

//declscope:shared // ipc.go exports it
func (p *IPC) msgGet(key, flags int32) int32 {
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	return p.ns.queues.get(p.who, key, flags, func(*msgQueue) int32 { return 0 },
		func(perm permission) (*msgQueue, int32) {
			return &msgQueue{permission: perm, limit: msgQueueBytes, changedAt: time.Now().Unix()}, 0
		})
}

// msgSend sends the message at ptr: its type, an i64, and then n bytes.
//
//declscope:shared // ipc.go exports it
func (p *IPC) msgSend(mem wasi.Memory, id int32, ptr, n uint32, flags int32) int32 {
	if n > msgBytes {
		return wasi.EINVAL
	}
	b, ok := mem.Read(ptr, msgHeader+n)
	if !ok {
		return errnoEFAULT
	}
	m := msgMessage{kind: int64(binary.LittleEndian.Uint64(b)), text: bytes.Clone(b[msgHeader:])}
	if m.kind < 1 {
		return wasi.EINVAL
	}
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	q, ok := p.ns.queues.byID[id]
	switch {
	case !ok:
		return wasi.EINVAL
	case !q.allows(p.who, permissionWrite):
		return wasi.EACCES
	case q.fits(m):
		return q.accept(p, m)
	case flags&ipcNowait != 0:
		return wasi.EAGAIN
	}
	w := &msgSender{ipcWait: ipcWait{done: make(chan struct{})}, p: p, message: m}
	q.senders = append(q.senders, w)
	return p.block(&w.ipcWait, func() {
		q.senders = slices.DeleteFunc(q.senders, func(o *msgSender) bool { return o == w })
	})
}

func (q *msgQueue) fits(m msgMessage) bool {
	return q.bytes+uint64(len(m.text)) <= q.limit && uint64(len(q.messages)) < q.limit
}

// accept hands m to the first receiver that waits for it, or queues it.
func (q *msgQueue) accept(p *IPC, m msgMessage) int32 {
	for i := 0; i < len(q.receivers); {
		r := q.receivers[i]
		if !r.wants(m) {
			i++
			continue
		}
		q.receivers = slices.Delete(q.receivers, i, i+1)
		if r.tooSmall(m) {
			r.finish(errnoE2BIG)
			continue
		}
		q.sent(p)
		q.received(r, m)
		r.finish(0)
		return 0
	}
	if int64(len(m.text)) > p.ns.memory {
		return errnoENOMEM
	}
	p.ns.memory -= int64(len(m.text))
	q.sent(p)
	q.messages = append(q.messages, m)
	q.bytes += uint64(len(m.text))
	return 0
}

func (q *msgQueue) sent(p *IPC) {
	q.sentAt, q.lastSender = time.Now().Unix(), p.pid
}

func (q *msgQueue) received(r *msgReceiver, m msgMessage) {
	r.message = m
	q.receivedAt, q.lastReceiver = time.Now().Unix(), r.p.pid
}

// settle lets the senders go on that now can.
func (q *msgQueue) settle() {
	for i := 0; i < len(q.senders); {
		w := q.senders[i]
		if !q.fits(w.message) {
			i++
			continue
		}
		q.senders = slices.Delete(q.senders, i, i+1)
		w.finish(q.accept(w.p, w.message))
	}
}

// msgReceive writes a message to ptr: its type, an i64, and then at most n
// bytes. It returns their number, or -errno.
//
//declscope:shared // ipc.go exports it
func (p *IPC) msgReceive(mem wasi.Memory, id int32, ptr, n uint32, kind int64, flags int32) int32 {
	if n > math.MaxInt32 {
		return -wasi.EINVAL
	}
	// Checked first: a message that cannot be written would be lost.
	b, ok := mem.Read(ptr, msgHeader+n)
	if !ok {
		return -errnoEFAULT
	}
	p.ns.mu.Lock()
	defer p.ns.mu.Unlock()
	q, ok := p.ns.queues.byID[id]
	if !ok {
		return -wasi.EINVAL
	}
	if !q.allows(p.who, permissionRead) {
		return -wasi.EACCES
	}
	r := &msgReceiver{ipcWait: ipcWait{done: make(chan struct{})}, p: p, kind: kind, flags: flags, size: int(n)}
	if i := r.find(q.messages); i >= 0 {
		m := q.messages[i]
		if r.tooSmall(m) {
			return -errnoE2BIG
		}
		q.messages = slices.Delete(q.messages, i, i+1)
		q.bytes -= uint64(len(m.text))
		p.ns.memory += int64(len(m.text))
		q.received(r, m)
		q.settle()
	} else {
		if flags&ipcNowait != 0 {
			return -errnoENOMSG
		}
		q.receivers = append(q.receivers, r)
		if errno := p.block(&r.ipcWait, func() {
			q.receivers = slices.DeleteFunc(q.receivers, func(o *msgReceiver) bool { return o == r })
		}); errno != 0 {
			return -errno
		}
	}
	binary.LittleEndian.PutUint64(b, uint64(r.message.kind))
	return int32(copy(b[msgHeader:], r.message.text))
}

// wants reports whether m is of a type that r asks for.
func (r *msgReceiver) wants(m msgMessage) bool {
	switch {
	case r.kind == 0:
		return true
	case r.kind == math.MinInt64:
		return true // It has no positive counterpart, and every type is below.
	case r.kind < 0:
		return m.kind <= -r.kind
	case r.flags&msgExcept != 0:
		return m.kind != r.kind
	}
	return m.kind == r.kind
}

func (r *msgReceiver) tooSmall(m msgMessage) bool {
	return len(m.text) > r.size && r.flags&msgNoError == 0
}

// find returns the index of the message r gets, or -1: the first one, but of
// the lowest type if r asks for a negative one.
func (r *msgReceiver) find(messages []msgMessage) int {
	best := -1
	for i, m := range messages {
		if !r.wants(m) || (best >= 0 && m.kind >= messages[best].kind) {
			continue
		}
		best = i
		if r.kind >= 0 {
			break
		}
	}
	return best
}

func (q *msgQueue) stat() []int64 {
	return []int64{
		q.sentAt, q.receivedAt, q.changedAt, int64(q.bytes), int64(len(q.messages)), int64(q.limit),
		int64(q.lastSender), int64(q.lastReceiver),
	}
}

// changed ends the blocked calls that the new permissions refuse, and lets
// senders use new room.
func (q *msgQueue) changed(*Namespace) {
	q.changedAt = time.Now().Unix()
	q.receivers = slices.DeleteFunc(q.receivers, func(r *msgReceiver) bool {
		if q.allows(r.p.who, permissionRead) {
			return false
		}
		r.finish(wasi.EACCES)
		return true
	})
	q.senders = slices.DeleteFunc(q.senders, func(w *msgSender) bool {
		if q.allows(w.p.who, permissionWrite) {
			return false
		}
		w.finish(wasi.EACCES)
		return true
	})
	q.settle()
}

func (q *msgQueue) remove(ns *Namespace) {
	ns.queues.drop(q)
	ns.memory += int64(q.bytes)
	for _, r := range q.receivers {
		r.finish(errnoEIDRM)
	}
	for _, w := range q.senders {
		w.finish(errnoEIDRM)
	}
	q.receivers, q.senders = nil, nil
}
