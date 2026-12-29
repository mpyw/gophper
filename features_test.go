package gophper_test

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/mpyw/gophper"
)

// featuresUnix are the checks that need a Unix host.
var featuresUnix = []string{"fork", "child usage", "sqlite fork", "pty", "sockets pair", "sockets msg", "sockets relative", "sem", "msg", "shmop"}

// TestFeatures runs testdata/features.php, a subtest for each of its checks.
func TestFeatures(t *testing.T) {
	var out bytes.Buffer
	dir := phpWorkingDir(t)
	code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args:      []string{gophper.HostToGuest(filepath.Join(dir, "testdata", "features.php")), gophper.HostToGuest(t.TempDir())},
		Stdout:    &out,
		Stderr:    &out,
		Dir:       gophper.HostToGuest(dir),
		Env:       phpTempDir(),
		FS:        gophper.HostFS(),
		HostPath:  gophper.HostPaths,
		Processes: true,
		Network:   true,
	})
	if err != nil || code != 0 {
		t.Errorf("exit %d, %v", code, err)
	}
	count := 0
	for line := range strings.Lines(out.String()) {
		line = strings.TrimSpace(line)
		name, passed := strings.CutPrefix(line, "ok ")
		if !passed {
			rest, failed := strings.CutPrefix(line, "not ok ")
			if !failed {
				t.Errorf("unexpected output: %s", line)
				continue
			}
			name, _, _ = strings.Cut(rest, ":")
		}
		count++
		t.Run(name, func(t *testing.T) {
			switch {
			case passed:
			case runtime.GOOS == "windows" && slices.ContainsFunc(featuresUnix, func(p string) bool { return strings.HasPrefix(name, p) }):
				t.Skip("needs a Unix host")
			case name == "sqlite native" && !featuresHasSQLite():
				t.Skip("no sqlite3 command")
			case name == "gd ttf" && strings.Contains(line, "no font"):
				t.Skip("no font")
			default:
				t.Error(line)
			}
		})
	}
	if count < 70 {
		t.Errorf("only %d checks ran", count)
	}
}

func featuresHasSQLite() bool {
	_, err := exec.LookPath("sqlite3")
	return err == nil
}
