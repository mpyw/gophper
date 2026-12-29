//go:build unix

//declscope:namespace process

package hostproc

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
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

// A child starts with the signals ignored that the script ignores or blocks,
// and is still the program itself, not a shell around it.
func TestProcessIgnoredSignals(t *testing.T) {
	run := processTestRun{ctx: context.Background(), intr: make(chan struct{})}
	const term, usr1 = 15, 10
	for _, tt := range []struct {
		name    string
		ignored int64
		script  string
		want    int32 // a wait(2) status
	}{
		{"none", 0, "kill -TERM $$; exit 3", term},
		{"the one sent", 1 << term, "kill -TERM $$; exit 3", 3 << 8},
		{"another", 1 << usr1, "kill -TERM $$; exit 3", term},
		{"two, by the host's numbers", 1<<term | 1<<usr1, "kill -TERM $$; kill -USR1 $$; exit 3", 3 << 8},
		{"an unknown one", 1 << 40, "kill -TERM $$; exit 3", term},
		{"arguments with spaces and quotes", 1 << term, `[ "$1" = "a 'b' \"c\" \$d" ] && [ -z "$2" ] && [ $# = 2 ] && exit 4`, 4 << 8},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newProcessTable(run, true, "")
			m := newProcessMemory(t)
			errno, pid := spawnProcess(t, p, m, processSpawnCall{
				path: "/bin/sh", argv: []string{"sh", "-c", tt.script, "sh", `a 'b' "c" $d`, ""}, cwd: t.TempDir(), ignored: tt.ignored,
			})
			if errno != 0 {
				t.Fatalf("spawn: errno %d", errno)
			}
			x := processExports{from: func(context.Context) *Processes { return p }}
			if got := x.wait(context.Background(), m, pid, 0, 64, 72); got != pid {
				t.Fatalf("wait: %d, want %d", got, pid)
			}
			if st, _ := m.Memory().ReadUint32Le(64); int32(st) != tt.want {
				t.Errorf("status %#x, want %#x", st, tt.want)
			}
		})
	}
	// The signal comes as soon as the child is there, many times over.
	t.Run("at once", func(t *testing.T) {
		p := newProcessTable(run, true, "")
		m := newProcessMemory(t)
		x := processExports{from: func(context.Context) *Processes { return p }}
		for range 30 {
			errno, pid := spawnProcess(t, p, m, processSpawnCall{path: "/bin/sleep", argv: []string{"sleep", "0.05"}, cwd: t.TempDir(), ignored: 1 << term})
			if errno != 0 {
				t.Fatalf("spawn: errno %d", errno)
			}
			if errno := x.kill(context.Background(), pid, term); errno != 0 {
				t.Fatalf("kill: errno %d", errno)
			}
			if got := x.wait(context.Background(), m, pid, 0, 64, 72); got != pid {
				t.Fatalf("wait: %d, want %d", got, pid)
			}
			if st, _ := m.Memory().ReadUint32Le(64); st != 0 {
				t.Fatalf("status %#x", st)
			}
		}
	})
	t.Run("a missing program", func(t *testing.T) {
		p := newProcessTable(run, true, "")
		errno, _ := spawnProcess(t, p, newProcessMemory(t), processSpawnCall{path: "/no/such/program", argv: []string{"x"}, cwd: t.TempDir(), ignored: 1 << term})
		if errno != wasi.ENOENT {
			t.Errorf("errno %d, want ENOENT", errno)
		}
	})
}

// A process that PHP did not start gets signals too, if PHP may run programs.
func TestProcessKillStranger(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "trap 'echo got; exit 5' USR1; echo ready; while :; do sleep 0.01; done")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }() // It has ended, unless the test failed.
	buf := make([]byte, 16)
	if n, err := out.Read(buf); err != nil || strings.TrimSpace(string(buf[:n])) != "ready" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
	ctx := context.Background()
	run := processTestRun{ctx: ctx, intr: make(chan struct{})}
	pid := int32(cmd.Process.Pid)
	kill := func(allowed bool, pid, sig int32) int32 {
		p := newProcessTable(run, allowed, "")
		return processExports{from: func(context.Context) *Processes { return p }}.kill(ctx, pid, sig)
	}
	for _, tt := range []struct {
		name     string
		allowed  bool
		pid, sig int32
		want     int32
	}{
		{"where PHP may not run programs", false, pid, 0, wasi.ESRCH},
		{"a check", true, pid, 0, 0},
		{"a check of its group", true, -pid, 0, 0},
		{"no such signal", true, pid, 64, wasi.EINVAL},
		{"the signal", true, -pid, 10, 0},
	} {
		if got := kill(tt.allowed, tt.pid, tt.sig); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
	if n, err := out.Read(buf); err != nil || strings.TrimSpace(string(buf[:n])) != "got" {
		t.Errorf("read %q, %v", buf[:n], err)
	}
	if err := cmd.Wait(); err == nil || cmd.ProcessState.ExitCode() != 5 {
		t.Errorf("exit: %v, want 5", cmd.ProcessState)
	}
	if got := kill(true, pid, 0); got != wasi.ESRCH {
		t.Errorf("after its end: %d, want ESRCH", got)
	}
}
