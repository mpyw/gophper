//go:build unix

//declscope:namespace process

package hostproc

import (
	"os"
	"runtime"
	"syscall"
)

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
