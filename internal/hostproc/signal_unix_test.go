//go:build unix

//declscope:namespace process

package hostproc

import (
	"syscall"
	"testing"
)

// The guest has Linux's numbers. SIGBUS is 10 on macOS, which is SIGUSR1 there.
func TestProcessSignalNumberUnix(t *testing.T) {
	for want, sig := range map[int32]syscall.Signal{7: syscall.SIGBUS, 10: syscall.SIGUSR1, 11: syscall.SIGSEGV, 18: syscall.SIGCONT, 28: syscall.SIGWINCH, 31: syscall.SIGSYS} {
		if n, ok := ProcessSignalNumber(sig); n != want || !ok {
			t.Errorf("ProcessSignalNumber(%v) = %d, %v, want %d", sig, n, ok, want)
		}
		if got, ok := ProcessHostSignal(want); got != sig || !ok {
			t.Errorf("ProcessHostSignal(%d) = %v, %v, want %v", want, got, ok, sig)
		}
	}
}
