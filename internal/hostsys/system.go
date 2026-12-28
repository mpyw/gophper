// Package hostsys answers the guest's questions about the system it runs
// on: users and groups, file locks and the host name. gophper-wasm's
// compat/gophper_sys.c is the guest side.
package hostsys

import (
	"context"
	"os"
	"sync"

	"github.com/mpyw/gophper/internal/wasi"
)

// ExportSystem adds the host functions to b, the "gophper" host module.
// from returns the state of the instance a call comes from.
func ExportSystem(b wasi.Exports, from func(context.Context) *System) {
	b["user_ids"] = userIDs
	b["user_get"] = userGet
	b["host_name"] = userHostName
	x := systemLockExports{from: from}
	b["file_lock"] = x.lock
	b["file_unlock"] = x.unlock
	p := systemPathExports{from: from}
	b["path_stat"] = p.stat
	b["path_access"] = p.access
	b["path_chmod"] = p.chmod
	b["path_chown"] = p.chown
}

// SystemHostPath maps a path inside PHP to the host file behind it, and
// tells whether PHP may change it. See gophper.Options.HostPath.
type SystemHostPath func(path string) (host string, writable, ok bool)

// System is the state of one PHP instance: the files it holds locks on.
type System struct {
	run      wasi.Run
	hostPath SystemHostPath
	mu       sync.Mutex
	locks    map[int32]*os.File
}

// NewSystem returns the state for one PHP instance.
func NewSystem(run wasi.Run, hostPath SystemHostPath) *System {
	return &System{run: run, hostPath: hostPath, locks: map[int32]*os.File{}}
}

// Close releases every lock the script still holds.
func (s *System) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for fd, f := range s.locks {
		_ = f.Close() // Closing releases the lock; its error changes nothing.
		delete(s.locks, fd)
	}
}
