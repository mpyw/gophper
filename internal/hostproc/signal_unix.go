//go:build unix

//declscope:namespace process

package hostproc

import (
	"os"
	"runtime"
	"syscall"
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
