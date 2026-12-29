package gophper_test

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/mpyw/gophper"
)

// runPHP runs code with the host file system mounted and host access, as
// the CLI does.
//
//declscope:shared // net, database, process, signal and system tests
func runPHP(t *testing.T, code string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args:   []string{"-r", code},
		Stdout: &out,
		Stderr: &out,
		// As the CLI: the whole host is mounted, and PHP starts in the
		// directory the test runs in. On Windows, / is no directory.
		Dir:       gophper.HostToGuest(phpWorkingDir(t)),
		Env:       phpTempDir(),
		FS:        gophper.HostFS(),
		HostPath:  gophper.HostPaths,
		Processes: true,
		Network:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), exit
}

// phpTempDir is the environment that has PHP find the host's temporary
// directory. Without it, PHP takes /tmp, which Windows lacks.
//
//declscope:shared // features_test.go needs it too
func phpTempDir() []string {
	return []string{"TMPDIR=" + gophper.HostToGuest(os.TempDir())}
}

//declscope:shared // features_test.go needs it too
func phpWorkingDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}
