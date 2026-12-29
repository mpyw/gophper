//go:build !unix

//declscope:namespace process

package hostproc

import "os"

// processPeakKiB is 0: only Unix hosts tell the peak memory of a process.
func processPeakKiB(*os.ProcessState) int64 { return 0 }
