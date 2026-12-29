//declscope:namespace process

package hostproc

import (
	"context"
	"os"
	"sync"
	"sync/atomic"

	"github.com/mpyw/gophper/internal/hostnet"
	"github.com/mpyw/gophper/internal/wasi"
)

// processForkFirstPID is below the PIDs of forked instances. An instance is
// no process of the host's, so its PID must be one that the host gives to
// none. Linux's end here at most, and macOS's far below.
const processForkFirstPID = 1 << 22

var processForkLastPID atomic.Int32

// processFamily is an instance and all that were forked from it, by PID.
// They see each other, as processes do.
type processFamily struct {
	// mu guards parent, group and session of each member too.
	mu      sync.Mutex
	members map[int32]*Processes
}

// ProcessesSignals is the signal state of the instance that a Processes
// belongs to.
type ProcessesSignals interface {
	Deliver(sig int32)
	// Ignored tells whether the script chose to ignore sig.
	Ignored(sig int32) bool
}

const (
	processSignalStop  = 19
	processSignalChild = 17
)

// What process_id returns or does. Keep in sync with gophper-wasm (ABI.md).
const (
	processIDSelf    int32 = 0
	processIDParent  int32 = 1
	processIDGroup   int32 = 2
	processIDSession int32 = 3
	// setpgid(2) and setsid(2).
	processIDSetGroup   int32 = 4
	processIDNewSession int32 = 5
)

// PID is the process ID that PHP sees.
func (p *Processes) PID() int32 { return p.pid }

// Allowed tells whether PHP may start processes.
func (p *Processes) Allowed() bool { return p.allowed }

// Fork returns the processes of a copy of the instance, a child of this one.
// The child has a PID of its own, and no children. It lives until Exit.
func (p *Processes) Fork(run wasi.Run, sockets *hostnet.Sockets, signals ProcessesSignals) *Processes {
	c := &Processes{
		run: run, binDir: p.binDir, sockets: sockets, allowed: p.allowed, hostPath: p.hostPath,
		stdin: p.stdin, stdout: p.stdout, stderr: p.stderr, Signals: signals, forked: true,
		pid: processForkFirstPID + processForkLastPID.Add(1), family: p.family, parent: p,
		children: map[int32]*processChild{}, changed: make(chan struct{}),
	}
	p.family.mu.Lock()
	c.group, c.session = p.group, p.session
	p.family.members[c.pid] = c
	p.family.mu.Unlock()
	p.mu.Lock()
	p.children[c.pid] = &processChild{forked: c}
	p.mu.Unlock()
	return c
}

// Exit ends the instance for the others, with a wait(2) status. Its parent
// can wait for it then, and its children have no parent any more.
func (p *Processes) Exit(status int32) {
	f := p.family
	f.mu.Lock()
	delete(f.members, p.pid)
	for _, m := range f.members {
		if m.parent == p {
			m.parent = nil
		}
	}
	parent := p.parent
	f.mu.Unlock()
	if parent != nil {
		parent.childEnded(p.pid, status)
	}
}

// childEnded keeps the status of a child for wait, and tells the script. One
// that ignores SIGCHLD does not want it, so the child is forgotten.
func (p *Processes) childEnded(pid, status int32) {
	p.mu.Lock()
	if c := p.children[pid]; c != nil {
		c.done, c.status = true, status
		if p.Signals != nil && p.Signals.Ignored(processSignalChild) {
			delete(p.children, pid)
		}
	}
	close(p.changed)
	p.changed = make(chan struct{})
	p.mu.Unlock()
	if p.Signals != nil {
		p.Signals.Deliver(processSignalChild)
	}
}

// id is the process_id host function. It returns an ID or -errno. pid is
// zero for the instance itself.
func (x processExports) id(ctx context.Context, what, pid, group int32) int32 {
	p := x.from(ctx)
	p.family.mu.Lock()
	defer p.family.mu.Unlock()
	of := p
	if pid != 0 {
		of = p.family.members[pid]
	}
	if of == nil {
		return -wasi.ESRCH
	}
	switch what {
	case processIDSelf:
		return p.pid
	case processIDParent:
		switch {
		case p.parent != nil:
			return p.parent.pid
		case p.forked:
			return 1 // The parent has ended.
		}
		return int32(os.Getppid())
	case processIDGroup:
		return of.group
	case processIDSession:
		return of.session
	case processIDSetGroup:
		return p.setGroup(of, group)
	case processIDNewSession:
		for _, m := range p.family.members {
			if m.group == p.pid {
				return -wasi.EPERM
			}
		}
		p.group, p.session = p.pid, p.pid
		return p.pid
	}
	return -wasi.EINVAL
}

// setGroup is setpgid(2). The lock of the family is held.
func (p *Processes) setGroup(of *Processes, group int32) int32 {
	switch {
	case group < 0:
		return -wasi.EINVAL
	case of != p && of.parent != p:
		return -wasi.ESRCH
	case of.session == of.pid || of.session != p.session:
		return -wasi.EPERM
	}
	if group == 0 {
		group = of.pid
	}
	known := group == of.pid
	for _, m := range p.family.members {
		known = known || m.group == group && m.session == of.session
	}
	if !known {
		return -wasi.EPERM
	}
	of.group = group
	return group
}

// signalFamily sends sig to the instances that pid names, as kill(2) does:
// one, or for a pid below one a group, or all. The caller's own signal is
// the guest's to raise.
func (p *Processes) signalFamily(pid, sig int32) int32 {
	p.family.mu.Lock()
	var to []*Processes
	for _, m := range p.family.members {
		if m.pid == pid || pid == -1 || pid == 0 && m.group == p.group || pid < -1 && m.group == -pid {
			to = append(to, m)
		}
	}
	p.family.mu.Unlock()
	switch {
	case len(to) == 0:
		return wasi.ESRCH
	case sig == processSignalStop:
		return wasi.EPERM // No instance can stop and go on.
	case sig == 0:
		return 0
	}
	for _, m := range to {
		if pid <= 0 {
			m.signalHostChildren(sig)
		}
		if m != p && m.Signals != nil {
			m.Signals.Deliver(sig)
		}
	}
	return 0
}

// signalHostChildren sends sig to the host's processes that the instance
// started, which are in its group.
func (p *Processes) signalHostChildren(sig int32) {
	p.mu.Lock()
	var to []*processChild
	for _, c := range p.children {
		if c.forked == nil && !c.done {
			to = append(to, c)
		}
	}
	p.mu.Unlock()
	for _, c := range to {
		_ = c.signal(sig) // kill(2) succeeds if it reached any process.
	}
}
