//go:build unix

//declscope:namespace process

package hostproc

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	"github.com/mpyw/gophper/internal/wasi"
)

// processSignalByLinuxUnix holds the signals only Unix hosts have.
var processSignalByLinuxUnix = map[int32]syscall.Signal{
	4:  syscall.SIGILL,
	5:  syscall.SIGTRAP,
	7:  syscall.SIGBUS,
	8:  syscall.SIGFPE,
	10: syscall.SIGUSR1,
	11: syscall.SIGSEGV,
	12: syscall.SIGUSR2,
	13: syscall.SIGPIPE,
	17: syscall.SIGCHLD,
	18: syscall.SIGCONT,
	19: syscall.SIGSTOP,
	20: syscall.SIGTSTP,
	21: syscall.SIGTTIN,
	22: syscall.SIGTTOU,
	23: syscall.SIGURG,
	24: syscall.SIGXCPU,
	25: syscall.SIGXFSZ,
	26: syscall.SIGVTALRM,
	27: syscall.SIGPROF,
	28: syscall.SIGWINCH,
	29: syscall.SIGIO,
	31: syscall.SIGSYS,
}

// processSignalPID sends s to a process, or for a negative pid to a group.
func processSignalPID(pid int, s os.Signal) int32 {
	sig, ok := s.(syscall.Signal)
	if !ok {
		return wasi.EINVAL
	}
	if err := syscall.Kill(pid, sig); err != nil {
		return errnoFrom(err)
	}
	return 0
}

// processIgnoreSignals makes cmd ignore the signals in the bit set, by their
// numbers in PHP. signal.Ignore would do it too, but would end what the
// embedding program has asked signal.Notify for. So a shell ignores them, and
// becomes the program.
//
// PHP may send a signal at once, before the shell has got that far. ready,
// which is for after cmd has started or failed to, waits until it has.
func processIgnoreSignals(cmd *exec.Cmd, ignored int64) (ready func(), err error) {
	var trap strings.Builder
	for n := int32(1); n < 64; n++ {
		if ignored&(1<<n) == 0 {
			continue
		}
		if s, ok := ProcessHostSignal(n); ok {
			_, _ = fmt.Fprintf(&trap, " %d", s) // a strings.Builder never fails
		}
	}
	if trap.Len() == 0 {
		return func() {}, nil
	}
	if _, err := exec.LookPath(cmd.Path); err != nil {
		return func() {}, nil // The start fails, and says why better than the shell would.
	}
	script := "trap ''" + trap.String() + "; "
	ready = func() {}
	// A shell takes a single digit for a descriptor. PHP seldom has all of
	// them in use, and then there is only no waiting.
	fd := 3
	for fd-3 < len(cmd.ExtraFiles) && cmd.ExtraFiles[fd-3] != nil {
		fd++
	}
	if fd < 10 {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		if fd-3 == len(cmd.ExtraFiles) {
			cmd.ExtraFiles = append(cmd.ExtraFiles, w)
		} else {
			cmd.ExtraFiles[fd-3] = w
		}
		script += fmt.Sprintf("exec %d>&-; ", fd)
		ready = func() {
			_ = w.Close() // The shell has the other copy, if it runs.
			// It ends once the shell closes that, or ends itself.
			_, _ = r.Read(make([]byte, 1))
			_ = r.Close() // Nothing was written.
		}
	}
	args := []string{"sh", "-c", script + `exec "$0" "$@"`, cmd.Path}
	if len(cmd.Args) > 0 {
		args = append(args, cmd.Args[1:]...)
	}
	cmd.Path, cmd.Args = "/bin/sh", args
	return ready, nil
}

// processPeakKiB is the peak memory of an ended process.
func processPeakKiB(ps *os.ProcessState) int64 {
	ru, ok := ps.SysUsage().(*syscall.Rusage)
	if !ok {
		return 0
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		return int64(ru.Maxrss) / 1024 // macOS counts bytes, others KiB
	}
	return int64(ru.Maxrss)
}
