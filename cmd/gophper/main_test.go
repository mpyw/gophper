package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// mainUnresolvable returns a relative path that filepath.Abs fails on, and
// the error it fails with. On Linux, getcwd(2) fails once the working
// directory is removed. Windows refuses a NUL, though it keeps the working
// directory from being removed. macOS resolves both, so it has no such path.
func mainUnresolvable(t *testing.T) (string, error) {
	t.Helper()
	switch runtime.GOOS {
	case "linux":
		dir := filepath.Join(t.TempDir(), "gone")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		return "rel", syscall.ENOENT
	case "windows":
		return "rel\x00", syscall.EINVAL
	}
	t.Skip("only Linux and Windows have a relative path that filepath.Abs cannot resolve")
	return "", nil
}

// TestMainUnresolvablePaths reports each option whose relative path cannot
// be made absolute, rather than going on with a path that means nothing.
func TestMainUnresolvablePaths(t *testing.T) {
	// PHP_BINARY's script goes here, not in the user's own directories.
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	mount := t.TempDir()
	rel, want := mainUnresolvable(t)
	for _, args := range [][]string{
		{"--cache-dir", rel, "serve", "--mount", mount},
		{"--no-cache", "serve", "--mount", rel},
		{"--no-cache", "serve", "--mount", mount, "--root", rel},
		{"--no-cache", "serve", "--mount", mount, "--temp-dir", rel},
	} {
		cmd := newRootCommand()
		cmd.Writer, cmd.ErrWriter = io.Discard, io.Discard
		if err := cmd.Run(context.Background(), append([]string{"gophper"}, args...)); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", args, err, want)
		}
	}
	// php starts in the working directory, which Linux cannot name.
	if runtime.GOOS == "linux" {
		cmd := newRootCommand()
		cmd.Writer, cmd.ErrWriter = io.Discard, io.Discard
		if err := cmd.Run(context.Background(), []string{"gophper", "--no-cache", "php", "-r", ""}); !errors.Is(err, want) {
			t.Errorf("php: %v, want %v", err, want)
		}
	}
}
