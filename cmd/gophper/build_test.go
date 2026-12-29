//declscope:namespace cli

package main_test

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// cliBuildApp writes files, whose names have slashes, to a new directory.
func cliBuildApp(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	for name, content := range files {
		cliWrite(t, filepath.Join(dir, filepath.FromSlash(name)), content)
	}
	return dir
}

// cliBuildExe runs gophper build, with the options before the directory.
func cliBuildExe(t *testing.T, dir string, options []string, command ...string) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "my app.exe")
	args := slices.Concat([]string{"build", "-o", exe}, options, []string{dir}, command)
	if _, stderr, code := cliRun(t, t.TempDir(), "", args...); code != 0 || !strings.Contains(stderr, " files of ") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	return exe
}

// cliBuildCmd prepares a run of an app, with a cache of its own.
func cliBuildCmd(t *testing.T, exe, cache, dir string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GOPHPER_CACHE_DIR="+cache)
	if cliCoverDir != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+cliCoverDir)
	}
	return cmd
}

func cliBuildRun(t *testing.T, cmd *exec.Cmd, stdin string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &out, &errOut
	if err := cmd.Run(); err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); !ok {
			t.Fatal(err)
		}
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

func cliBuildUnpacked(t *testing.T, cache string) []string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(cache, "apps", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

func cliBuildTime(t *testing.T, day string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestBuildPHP(t *testing.T) {
	dir := cliBuildApp(t, map[string]string{
		"bin/tool.php": `<?php require __DIR__ . "/../src/lib.php";
			echo json_encode([array_slice($argv, 1), ini_get("precision"), ini_get("serialize_precision"), basename(getcwd()), lib(), stream_get_contents(STDIN)]);
			passthru(escapeshellarg(PHP_BINARY) . " -r " . escapeshellarg("echo PHP_SAPI, 40 + 2;"));
			exit(3);`,
		"src/lib.php": `<?php function lib() { return "lib"; }`,
		"php.ini":     "serialize_precision = 7\n",
	})
	exe := cliBuildExe(t, dir, nil, "php", "-d", "precision=9", "-c", "php.ini", "bin/tool.php", "always")
	// The app needs nothing of where it came from.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	cache, wd := t.TempDir(), filepath.Join(t.TempDir(), "here")
	if err := os.Mkdir(wd, 0o755); err != nil {
		t.Fatal(err)
	}
	want := `[["always","--help","-d","a b"],"9","7","here","lib","in"]cli42`
	for range 2 {
		out, stderr, code := cliBuildRun(t, cliBuildCmd(t, exe, cache, wd, "--help", "-d", "a b"), "in")
		if out != want || code != 3 {
			t.Fatalf("exit %d, got %q, want %q\n%s", code, out, want, stderr)
		}
	}
	if dirs := cliBuildUnpacked(t, cache); len(dirs) != 1 || !strings.HasPrefix(filepath.Base(dirs[0]), "my app-") {
		t.Errorf("unpacked to %q", dirs)
	}
	out, _, code := cliBuildRun(t, cliBuildCmd(t, exe, cache, wd, "--gophper", "--version"), "")
	if code != 0 || !strings.HasPrefix(out, "gophper version") {
		t.Errorf("--gophper: exit %d, %q", code, out)
	}
	if out, _, _ := cliBuildRun(t, cliBuildCmd(t, exe, cache, wd, "--gophper", "licenses"), ""); !strings.Contains(out, "PHP") {
		t.Error("no licenses")
	}
}

func TestBuildServe(t *testing.T) {
	dir := cliBuildApp(t, map[string]string{
		"public/index.php": `<?php echo "page ", $_SERVER["REQUEST_URI"], ini_get("precision"), getenv("COLOR");`,
		"public/a.css":     "body{}",
		"secret.txt":       "secret",
		"tool.php":         `<?php echo "tool ", $argv[1], file_exists("secret.txt") ? " in the app" : "";`,
	})
	exe := cliBuildExe(t, dir, nil, "serve", "--root=public", "-d", "precision=9", "--listen", "127.0.0.1:1")
	cache := t.TempDir()
	// A later --listen wins, and another -e is added.
	s := cliStartCommand(t, cliBuildCmd(t, exe, cache, t.TempDir(), "--listen", "127.0.0.1:0", "-e", "COLOR=red"))
	for path, want := range map[string]string{"/x": "page /x9red", "/a.css": "body{}", "/../secret.txt": ""} {
		if _, got := cliGet(t, http.DefaultClient, "http://"+s.addr+path); want != "" && got != want || strings.Contains(got, "secret\n") || got == "secret" {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	s.stop(t)
	out, stderr, code := cliBuildRun(t, cliBuildCmd(t, exe, cache, t.TempDir(), "php", "tool.php", "x"), "")
	if out != "tool x in the app" || code != 0 {
		t.Errorf("exit %d, %q\n%s", code, out, stderr)
	}
	// A cache relative to the directory where it starts.
	cmd := cliBuildCmd(t, exe, "cache", t.TempDir(), "php", "-r", `echo strlen(PHP_BINARY) > 0 ? "ok" : "";`)
	if out, stderr, _ := cliBuildRun(t, cmd, ""); out != "ok" {
		t.Errorf("%q\n%s", out, stderr)
	}
	if len(cliBuildUnpacked(t, filepath.Join(cmd.Dir, "cache"))) != 1 {
		t.Error("not in the relative cache")
	}
}

func TestBuildFiles(t *testing.T) {
	dir := cliBuildApp(t, map[string]string{
		"list.php": `<?php
			foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator(__DIR__, FilesystemIterator::SKIP_DOTS), RecursiveIteratorIterator::SELF_FIRST) as $f) {
				$n[] = str_replace("\\", "/", substr($f, strlen(__DIR__) + 1)) . (is_link($f) ? "@" : (is_dir($f) ? "/" : ""));
			}
			sort($n); echo implode(" ", $n);
			if ($argc > 1) echo " ", decoct(fileperms(__DIR__ . "/run.sh") & 0777), decoct(fileperms(__DIR__ . "/ro") & 0777), file_get_contents(__DIR__ . "/public/storage/s"), date(" Y", filemtime(__DIR__ . "/run.sh"));`,
		"run.sh": "#!/bin/sh\n", "ro/x": "", "storage/public/s": "stored", "public/i": "",
		".git/config": "", "sub/.git/config": "", "node_modules/a/b": "", "sub/node_modules/c": "",
		"logs/a.log": "", "logs/keep": "", "sub/logs/a.log": "", ".env": "",
	})
	options := []string{"--exclude", "node_modules", "--exclude", "/logs/*.log"}
	want := ".env list.php logs/ logs/keep public/ public/i ro/ ro/x run.sh storage/ storage/public/ storage/public/s sub/ sub/logs/ sub/logs/a.log"
	args := []string(nil)
	if runtime.GOOS != "windows" {
		old := cliBuildTime(t, "2001-02-03")
		for _, err := range []error{
			os.Chmod(filepath.Join(dir, "run.sh"), 0o755),
			os.Chtimes(filepath.Join(dir, "run.sh"), old, old),
			os.Chmod(filepath.Join(dir, "ro"), 0o555),
			// Laravel's is absolute.
			os.Symlink(filepath.Join(dir, "storage", "public"), filepath.Join(dir, "public", "storage")),
			os.Symlink("../list.php", filepath.Join(dir, "sub", "link")),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "ro"), 0o755) }) // Only for its removal.
		want = strings.Replace(want, "public/i ", "public/i public/storage@ ", 1)
		want = strings.Replace(want, "sub/ ", "sub/ sub/link@ ", 1) + " 755755stored 2001"
		args = []string{"modes"}
	}
	// An executable in the directory is no part of the next.
	inside := filepath.Join(dir, "sub", "out")
	for range 2 {
		if _, stderr, code := cliRun(t, dir, "", slices.Concat([]string{"build", "-o", inside}, options, []string{".", "php", "list.php"})...); code != 0 {
			t.Fatal(stderr)
		}
	}
	if err := os.Rename(inside, inside+".exe"); err != nil {
		t.Fatal(err)
	}
	if out, stderr, _ := cliBuildRun(t, cliBuildCmd(t, inside+".exe", t.TempDir(), dir, args...), ""); out != want {
		t.Errorf("got  %s\nwant %s\n%s", out, want, stderr)
	}
}

func TestBuildErrors(t *testing.T) {
	dir := cliBuildApp(t, map[string]string{"a.php": "<?php", "public/index.php": "<?php"})
	other := filepath.Join(t.TempDir(), "other")
	cliWrite(t, other, strings.Repeat("no program\n", 100))
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-o", "x"}, "which directory"},
		{[]string{dir, "php", "a.php"}, "output"},
		{[]string{"-o", "x", dir}, "how does it run"},
		{[]string{"-o", "x", dir, "--"}, "how does it run"},
		{[]string{"-o", "x", dir, "run"}, "want php or serve"},
		{[]string{"-o", "x", dir, "fcgi"}, "use serve"},
		{[]string{"-o", "x", dir, "php"}, "needs a script"},
		{[]string{"-o", "x", dir, "php", "-d"}, "needs a script"},
		{[]string{"-o", "x", dir, "php", "-c"}, "needs a value"},
		{[]string{"-o", "x", dir, "php", "-r", "echo 1;"}, "before the script"},
		{[]string{"-o", "x", dir, "php", "b.php"}, "b.php"},
		{[]string{"-o", "x", dir, "php", "../a.php"}, "in the directory"},
		{[]string{"-o", "x", dir, "php", other}, "in the directory"},
		{[]string{"-o", "x", dir, "serve", "--bogus"}, "bogus"},
		{[]string{"-o", "x", dir, "serve", "extra"}, "extra"},
		{[]string{"-o", "x", dir, "serve", "--root", "nowhere"}, "nowhere"},
		{[]string{"-o", "x", dir, "serve", "--mount", "/"}, "in the directory"},
		{[]string{"-o", "x", dir + "-gone", "php", "a.php"}, "app-gone"},
		{[]string{"-o", dir, dir, "php", "a.php"}, "is a directory"},
		{[]string{"-o", filepath.Join(dir, "no", "x"), dir, "php", "a.php"}, "no"},
		{[]string{"-o", "x", "--exclude", "[", dir, "php", "a.php"}, "--exclude ["},
		{[]string{"-o", "x", "--gophper", other, dir, "php", "a.php"}, "no executable"},
		{[]string{"-o", "x", "--gophper", other + "-gone", dir, "php", "a.php"}, "other-gone"},
	} {
		wd := t.TempDir()
		_, stderr, code := cliRun(t, wd, "", append([]string{"build"}, tt.args...)...)
		if code != 1 || !strings.Contains(stderr, tt.want) {
			t.Errorf("%q: exit %d, %q, want %q", tt.args, code, stderr, tt.want)
		}
		if left, err := os.ReadDir(wd); err != nil || len(left) > 0 {
			t.Errorf("%q left %v, %v", tt.args, left, err)
		}
	}
}

func TestBuildLinkOut(t *testing.T) {
	dir := cliBuildApp(t, map[string]string{"a.php": "<?php echo 1;"})
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "away")); err != nil {
		t.Skip(err) // Windows lets not everyone.
	}
	if _, stderr, code := cliRun(t, t.TempDir(), "", "build", "-o", "x", dir, "php", "a.php"); code != 1 || !strings.Contains(stderr, "--exclude away") {
		t.Errorf("exit %d, %q", code, stderr)
	}
	cliBuildExe(t, dir, []string{"--exclude", "away"}, "php", "a.php")
}

// TestBuildAtOnce starts an app several times before it is unpacked.
func TestBuildAtOnce(t *testing.T) {
	files := map[string]string{"a.php": `<?php echo count(glob(__DIR__ . "/files/*"));`}
	for i := range 200 {
		files["files/"+strings.Repeat("x", i+1)[:min(i+1, 100)]+string(rune('a'+i%26))] = "content"
	}
	exe := cliBuildExe(t, cliBuildApp(t, files), nil, "php", "a.php")
	cache := t.TempDir()
	var wg sync.WaitGroup
	got := make([]string, 6)
	for i := range got {
		cmd := cliBuildCmd(t, exe, cache, t.TempDir())
		wg.Go(func() {
			b, err := cmd.CombinedOutput()
			got[i] = string(b)
			if err != nil {
				got[i] += err.Error()
			}
		})
	}
	wg.Wait()
	for _, g := range got[1:] {
		if g != got[0] || g == "0" {
			t.Fatalf("got %q", got)
		}
	}
	all, err := os.ReadDir(filepath.Join(cache, "apps"))
	if err != nil || len(all) != 1 {
		t.Errorf("left %v, %v", all, err)
	}
}
