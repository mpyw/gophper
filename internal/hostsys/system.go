// Package hostsys answers the guest's questions about the system it runs
// on: users and groups, file locks, permissions, the host name and the load. gophper-wasm's
// compat/gophper_sys.c is the guest side.
package hostsys

import (
	"context"
	"os"
	"sync"
	"sync/atomic"

	"github.com/mpyw/gophper/internal/wasi"
)

// ExportSystem adds the host functions to b, the "gophper" host module.
// from returns the state of the instance a call comes from.
func ExportSystem(b wasi.Exports, from func(context.Context) *System) {
	b["user_ids"] = userIDs
	b["user_get"] = userGet
	b["host_name"] = userHostName
	b["host_uname"] = writeUname
	b["host_usage"] = writeUsage
	b["load_average"] = loadAverage
	x := lockExports{from: from}
	b["file_lock"] = x.lock
	b["file_unlock"] = x.unlock
	p := pathExports{from: from}
	b["path_stat"] = p.stat
	b["path_access"] = p.access
	b["path_chmod"] = p.chmod
	b["path_chown"] = p.chown
	b["path_mkfifo"] = p.mkfifo
	b["path_times"] = p.times
	b["path_space"] = p.space
	stdio := stdioExports{from: from}
	b["stdio_stat"] = stdio.stat
	b["stdio_seek"] = stdio.seek
	b["create_mode"] = func(ctx context.Context, mode int32) { from(ctx).setMode(mode) }
	b["umask"] = func(context.Context) int32 { return int32(modeBits(SystemUmask)) }
}

// SystemHostPath maps a path inside PHP to the host file behind it, and
// tells whether PHP may change it. See gophper.Options.HostPath.
type SystemHostPath func(path string) (host string, writable, ok bool)

// SystemDescriptor returns the host's descriptor behind a guest's fd, if it
// has one.
type SystemDescriptor func(fd int32) (host uintptr, ok bool)

// SystemCreate holds the permissions of the file or directory that an
// instance is creating. Instances that share a file system share it, and take
// turns: the file system does not know which one it creates for.
type SystemCreate struct {
	turn sync.Mutex
	// mode is the permissions plus one, or zero for none.
	mode atomic.Int32
}

// Mode returns the permissions, if the guest gave any.
func (c *SystemCreate) Mode() (mode os.FileMode, ok bool) {
	m := c.mode.Load()
	return modeFromBits(m - 1), m > 0
}

// System is the state of one PHP instance: the files it holds locks on.
type System struct {
	//declscope:shared // lock.go
	run wasi.Run
	//declscope:shared // lock.go, path.go
	hostPath SystemHostPath
	//declscope:shared // lock.go
	descriptor SystemDescriptor
	// stdio has the standard streams. One may be an *os.File.
	//
	//declscope:shared // stdio.go
	stdio  [3]any
	create *SystemCreate
	// creating means that it is this instance's turn. Only the guest's
	// goroutine uses it.
	creating bool
	//declscope:shared // lock.go
	mu sync.Mutex
	//declscope:shared // lock.go
	locks map[int32]*os.File
}

// setMode sets the permissions around a call of the guest that creates a
// file. A negative mode ends that.
func (s *System) setMode(mode int32) {
	if mode >= 0 && !s.creating {
		s.create.turn.Lock()
		s.creating = true
	}
	if s.creating {
		s.create.mode.Store(max(mode, -1) + 1)
	}
	if mode < 0 && s.creating {
		s.creating = false
		s.create.turn.Unlock()
	}
}

// NewSystem returns the state for one PHP instance.
func NewSystem(run wasi.Run, hostPath SystemHostPath, descriptor SystemDescriptor, stdio [3]any, create *SystemCreate) *System {
	return &System{run: run, hostPath: hostPath, descriptor: descriptor, stdio: stdio, create: create, locks: map[int32]*os.File{}}
}

// Fork returns the state for a copy of the instance. Locks belong to open
// files, which the copy shares.
func (s *System) Fork(run wasi.Run, descriptor SystemDescriptor) *System {
	return NewSystem(run, s.hostPath, descriptor, s.stdio, s.create)
}

// Close releases every lock the script still holds.
func (s *System) Close() {
	s.setMode(-1) // It may have ended while it created a file.
	s.mu.Lock()
	defer s.mu.Unlock()
	for fd, f := range s.locks {
		_ = f.Close() // Closing releases the lock; its error changes nothing.
		delete(s.locks, fd)
	}
}
