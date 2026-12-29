package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"
)

// TestLicensesModules fails when go.mod changed without go generate.
func TestLicensesModules(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	cmd := exec.Command("go", "list", "-deps", "-f",
		`{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}`, ".")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(out)) {
		if m := strings.TrimSpace(line); m != "" && !strings.Contains(licensesModules, "---- "+m+": ") {
			t.Errorf("no license for %s: run go generate ./cmd/gophper", m)
		}
	}
}

// TestLicensesWriteErrors reports a failed write to stdout, at each point it
// can fail, rather than printing on as if all went out.
func TestLicensesWriteErrors(t *testing.T) {
	for _, tt := range []struct {
		args []string
		n    int
	}{
		{[]string{"licenses"}, 0},
		{[]string{"licenses"}, 1},
	} {
		cmd := newRootCommand()
		cmd.Writer, cmd.ErrWriter = &licensesBrokenWriter{n: tt.n}, io.Discard
		if err := cmd.Run(context.Background(), append([]string{"gophper"}, tt.args...)); err == nil || !strings.Contains(err.Error(), "broken pipe") {
			t.Errorf("%v after %d writes: %v", tt.args, tt.n, err)
		}
	}
}

// licensesBrokenWriter fails every write after the first n, as a stdout whose
// reader went away.
type licensesBrokenWriter struct{ n int }

func (w *licensesBrokenWriter) Write(p []byte) (int, error) {
	if w.n == 0 {
		return 0, errors.New("broken pipe")
	}
	w.n--
	return len(p), nil
}

// TestLicensesUnreadable reports licenses that cannot be listed or read,
// rather than printing fewer of them.
func TestLicensesUnreadable(t *testing.T) {
	defer func(old fs.FS) { licensesFiles = old }(licensesFiles)
	for _, list := range []bool{false, true} {
		licensesFiles = licensesBrokenFS{list: list}
		cmd := newRootCommand()
		cmd.Writer, cmd.ErrWriter = io.Discard, io.Discard
		if err := cmd.Run(context.Background(), []string{"gophper", "licenses"}); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("listing works %v: %v", list, err)
		}
	}
}

// licensesBrokenFS lists one file, which it cannot open; with list unset, it
// cannot list either.
type licensesBrokenFS struct{ list bool }

func (f licensesBrokenFS) Open(name string) (fs.File, error) {
	if name == "." && f.list {
		return fstest.MapFS{"php.txt": {}}.Open(".")
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
}
