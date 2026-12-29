//go:build darwin || linux

//declscope:namespace tty

package hosttty

import (
	"context"
	"io"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/mpyw/gophper/internal/wasi"
	"golang.org/x/sys/unix"
)

func ttyTestOpen(t *testing.T, user *os.File, name string) *os.File {
	t.Helper()
	program, err := os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, f := range []*os.File{program, user} {
			if err := f.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	return program
}

func ttyTestMode(t *testing.T, f *os.File) unix.Termios {
	t.Helper()
	mode, err := unix.IoctlGetTermios(int(f.Fd()), ttyGetMode)
	if err != nil {
		t.Fatal(err)
	}
	return *mode
}

func TestTTYRaw(t *testing.T) {
	user, program := ttyTestTerminal(t)
	before := ttyTestMode(t, program)
	tty := NewTTY(ttyTestRun{t.Context()}, [3]any{program, program, nil})
	defer tty.Close()
	mode, _ := ttyTestCalls(t, tty)
	for range 2 { // The second call changes nothing.
		if got := mode(0, 1); got != 0 {
			t.Fatalf("tty_mode(0, 1) = %d", got)
		}
	}
	// No newline, and keys that would signal, change or stop the output.
	const keys = "a\r\n\x03\x1c\x13\x11\x16\x04"
	if _, err := user.WriteString(keys); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(keys))
	if _, err := io.ReadFull(program, got); err != nil || string(got) != keys {
		t.Errorf("read %q, %v", got, err)
	}
	// Nothing was echoed, and a newline still becomes two characters.
	if _, err := program.WriteString("x\n"); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 3)
	if _, err := io.ReadFull(user, out); err != nil || string(out) != "x\r\n" {
		t.Errorf("wrote %q, %v", out, err)
	}
	if got := mode(0, 0); got != 0 {
		t.Errorf("tty_mode(0, 0) = %d", got)
	}
	if after := ttyTestMode(t, program); after != before {
		t.Errorf("mode is %+v, was %+v", after, before)
	}
}

func TestTTYSize(t *testing.T) {
	user, program := ttyTestTerminal(t)
	if err := unix.IoctlSetWinsize(int(user.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 321, Row: 45}); err != nil {
		t.Fatal(err)
	}
	tty := NewTTY(ttyTestRun{t.Context()}, [3]any{nil, program, nil})
	defer tty.Close()
	_, size := ttyTestCalls(t, tty)
	m := make(wasi.Memory, 16)
	if got := size(m, 1, 4); got != 0 {
		t.Fatalf("tty_size = %d", got)
	}
	cols, _ := m.ReadUint32Le(4)
	rows, _ := m.ReadUint32Le(8)
	if cols != 321 || rows != 45 {
		t.Errorf("size is %dx%d", cols, rows)
	}
	if got := size(m, 1, 9); got != wasi.EINVAL {
		t.Errorf("tty_size outside of the memory = %d", got)
	}
}

func TestTTYRestoredAtTheEnd(t *testing.T) {
	for name, end := range map[string]func(tty *TTY, cancel func()){
		"closed":   func(tty *TTY, _ func()) { tty.Close() },
		"canceled": func(_ *TTY, cancel func()) { cancel() },
		"panicked": func(tty *TTY, _ func()) {
			defer func() { _ = recover() }() // The panic is the test's own.
			defer tty.Close()
			panic("guest")
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, program := ttyTestTerminal(t)
			before := ttyTestMode(t, program)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			tty := NewTTY(ttyTestRun{ctx}, [3]any{program, program, program})
			defer tty.Close()
			mode, _ := ttyTestCalls(t, tty)
			if got := mode(0, 1); got != 0 {
				t.Fatalf("tty_mode = %d", got)
			}
			if ttyTestMode(t, program) == before {
				t.Fatal("not in raw mode")
			}
			end(tty, cancel)
			for start := time.Now(); ttyTestMode(t, program) != before; time.Sleep(time.Millisecond) {
				if time.Since(start) > 5*time.Second {
					t.Fatal("still in raw mode")
				}
			}
			if got := mode(0, 1); got != wasi.EIO {
				t.Errorf("tty_mode after the end = %d", got)
			}
			if ttyTestMode(t, program) != before {
				t.Error("in raw mode after the end")
			}
		})
	}
}

// Instances that share a terminal leave it as the first one found it.
func TestTTYShared(t *testing.T) {
	_, program := ttyTestTerminal(t)
	before := ttyTestMode(t, program)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				tty := NewTTY(ttyTestRun{t.Context()}, [3]any{program, program, nil})
				mode, _ := ttyTestCalls(t, tty)
				if got := mode(0, 1); got != 0 {
					t.Errorf("tty_mode = %d", got)
				}
				if ttyTestMode(t, program) == before {
					t.Error("not in raw mode")
				}
				tty.Close()
			}
		})
	}
	wg.Wait()
	if ttyTestMode(t, program) != before {
		t.Error("still in raw mode")
	}
}

// ttyTestStopEnv makes TestTTYStopped the process that the test stops.
const ttyTestStopEnv = "GOPHPER_TEST_TTY_STOP"

// TestTTYStopped stops a process in raw mode as Ctrl-Z does. The terminal is
// as before until it goes on, and raw again then.
func TestTTYStopped(t *testing.T) {
	if os.Getenv(ttyTestStopEnv) != "" {
		tty := NewTTY(ttyTestRun{t.Context()}, [3]any{os.Stdin, os.Stdin, nil})
		mode, _ := ttyTestCalls(t, tty)
		if got := mode(0, 1); got != 0 {
			t.Fatalf("tty_mode(0, 1) = %d", got)
		}
		for b := make([]byte, 1); b[0] != 'q'; {
			if _, err := os.Stdin.Read(b); err != nil {
				t.Fatal(err)
			}
		}
		tty.Close()
		return
	}
	user, program := ttyTestTerminal(t)
	before := ttyTestMode(t, program)
	cmd := exec.Command(os.Args[0], "-test.run=^TestTTYStopped$")
	cmd.Env = append(os.Environ(), ttyTestStopEnv+"=1")
	cmd.Stdin = program
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }() // It has ended, unless the test failed.
	raw := func() bool { return ttyTestMode(t, program).Lflag&unix.ICANON == 0 }
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("never ", what)
			}
		}
	}
	until("raw", raw)
	for range 3 {
		if err := cmd.Process.Signal(unix.SIGTSTP); err != nil {
			t.Fatal(err)
		}
		until("stopped", func() bool {
			var status unix.WaitStatus
			pid, err := unix.Wait4(cmd.Process.Pid, &status, unix.WUNTRACED|unix.WNOHANG, nil)
			if err != nil {
				t.Fatal(err)
			}
			return pid != 0 && !status.Exited() // Stopped() is false for SIGSTOP on macOS.
		})
		// The kernel sets PENDIN itself when it goes back to whole lines.
		after := ttyTestMode(t, program)
		after.Lflag &^= unix.PENDIN
		if after != before {
			t.Errorf("mode is %+v, was %+v", after, before)
		}
		if err := cmd.Process.Signal(unix.SIGCONT); err != nil {
			t.Fatal(err)
		}
		until("raw again", raw)
	}
	if _, err := user.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
	after := ttyTestMode(t, program)
	after.Lflag &^= unix.PENDIN
	if after != before {
		t.Errorf("at the end, mode is %+v, was %+v", after, before)
	}
}
