//go:build unix

//declscope:namespace compat

package gophper_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/mpyw/gophper"
)

func compatUmask() int {
	mask := syscall.Umask(0o022)
	syscall.Umask(mask)
	return mask
}

// TestCompatBrokenPipe writes where nobody reads. The PHP CLI ignores
// SIGPIPE, so the script sees a failed write, and goes on.
func TestCompatBrokenPipe(t *testing.T) {
	for _, tt := range []struct {
		code string
		exit int
		died os.Signal
	}{
		{`$n = @fwrite(STDOUT, "x"); fwrite(STDERR, var_export($n, true) . " on");`, 0, nil},
		{`pcntl_signal(SIGPIPE, SIG_DFL); @fwrite(STDOUT, "x"); fwrite(STDERR, "on");`, 128 + 13, syscall.SIGPIPE},
	} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		var died os.Signal
		exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
			Args: []string{"-r", tt.code}, Stdout: w, Stderr: &stderr, Died: func(s os.Signal) { died = s },
		})
		if err != nil || exit != tt.exit || died != tt.died || (exit == 0 && !strings.HasSuffix(stderr.String(), " on")) {
			t.Errorf("%s: exit %d, died of %v, %v, stderr %q", tt.code, exit, died, err, stderr.String())
		}
		_ = w.Close() // Only a pipe that nobody reads.
	}
}
