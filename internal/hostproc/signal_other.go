//go:build !unix

//declscope:namespace process

package hostproc

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/mpyw/gophper/internal/wasi"
)

// processSignalByLinuxUnix is empty: only Unix hosts have these signals.
var processSignalByLinuxUnix = map[int32]syscall.Signal{}

// processSignalPID sends s to a process. Windows can end one, and tell with
// signal 0 whether it is there.
func processSignalPID(pid int, s os.Signal) int32 {
	if pid < 0 {
		return wasi.ESRCH // It has no process groups.
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return wasi.ESRCH
	}
	defer func() { _ = proc.Release() }() // Nothing was written to it.
	if s == syscall.Signal(0) {
		return 0
	}
	if err := proc.Signal(s); err != nil {
		return errnoFrom(err)
	}
	return 0
}

// processIgnoreSignals does nothing: only Unix hosts have signals to ignore.
func processIgnoreSignals(*exec.Cmd, int64) (ready func(), err error) { return func() {}, nil }

// processPeakKiB is 0: only Unix hosts tell the peak memory of a process.
func processPeakKiB(*os.ProcessState) int64 { return 0 }
