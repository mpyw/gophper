package main_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mpyw/gophper"
	"github.com/mpyw/gophper/internal/fcgi"
)

// These tests run the built gophper as a subprocess, as a user would. What
// they check is the command line: flags, subcommands, exit codes, and what
// each subcommand wires together. The packages it drives have tests of
// their own.
//
// go test counts only its own process, so the subprocess's statements would
// read as untested. With GOPHPER_TEST_COVERDIR set, TestMain builds the
// binary with -cover, and each run writes its counters there. coverage.sh
// merges them with go test's profile. Without it, the binary is built and
// run plainly.

var (
	// cliBinary is the gophper built for these tests.
	cliBinary string
	// cliCacheDir is shared by every run.
	cliCacheDir string
	// cliCoverDir is where every run gets a GOCOVERDIR of its own, as an
	// absolute path. It is "" when coverage is off.
	cliCoverDir string
)

func TestMain(m *testing.M) {
	os.Exit(cliMain(m))
}

func cliMain(m *testing.M) int {
	dir, err := os.MkdirTemp("", "gophper-cli-test-")
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	cliBinary = filepath.Join(dir, "gophper")
	if runtime.GOOS == "windows" {
		cliBinary += ".exe"
	}
	cliCacheDir = filepath.Join(dir, "cache")

	args := []string{"build", "-o", cliBinary}
	if d := os.Getenv("GOPHPER_TEST_COVERDIR"); d != "" {
		if cliCoverDir, err = filepath.Abs(d); err == nil {
			err = os.MkdirAll(cliCoverDir, 0o755)
		}
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "GOPHPER_TEST_COVERDIR:", err)
			return 1
		}
		args = append(args, "-cover", "-covermode=atomic", "-coverpkg=github.com/mpyw/gophper/...")
	}
	build := exec.Command("go", append(args, ".")...)
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "building gophper:", err)
		return 1
	}
	return m.Run()
}

// cliCoverEnv has the next run count what it covers, in a directory of its
// own. Each run writes a file of the same name, also when it is there, and
// runs that start at once would take each other's temporary file.
func cliCoverEnv(t *testing.T) []string {
	t.Helper()
	if cliCoverDir == "" {
		return nil
	}
	dir, err := os.MkdirTemp(cliCoverDir, "run-")
	if err != nil {
		t.Fatal(err)
	}
	return []string{"GOCOVERDIR=" + dir}
}

// cliCommand prepares a run of gophper with the shared cache. extra comes
// first, as global options do.
func cliCommand(t *testing.T, dir string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(cliBinary, append([]string{"--cache-dir", cliCacheDir}, args...)...)
	cmd.Dir = dir
	// The command's own environment, with PWD for cmd.Dir. HOME stays, as
	// a user's would.
	cmd.Env = cmd.Environ()
	cmd.Env = append(cmd.Env, cliCoverEnv(t)...)
	return cmd
}

// cliRun runs gophper to the end, and returns its output and exit code.
func cliRun(t *testing.T, dir, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := cliCommand(t, dir, args...)
	var out, errOut bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &out, &errOut
	err := cmd.Run()
	if err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatal(err)
		}
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}

// cliServer is a running serve or fcgi.
type cliServer struct {
	addr string
	cmd  *exec.Cmd
	done chan error
	logs *bytes.Buffer
}

var cliListening = regexp.MustCompile(`(?:serving .* on \w+://|FastCGI on )(\S+)`)

// cliStart starts a server and waits until it says where it listens. The
// server is stopped with SIGTERM when the test ends, unless the test did.
func cliStart(t *testing.T, dir string, args ...string) *cliServer {
	t.Helper()
	return cliStartCommand(t, cliCommand(t, dir, args...))
}

func cliStartCommand(t *testing.T, cmd *exec.Cmd) *cliServer {
	t.Helper()
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	cmd.Stdout = logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &cliServer{cmd: cmd, done: make(chan error, 1), logs: logs}
	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if m := cliListening.FindStringSubmatch(sc.Text()); m != nil {
				select {
				case found <- m[1]:
				default:
				}
			}
		}
		s.done <- cmd.Wait()
	}()
	t.Cleanup(func() { s.stop(t) })
	select {
	case s.addr = <-found:
	case err := <-s.done:
		s.done <- err
		t.Fatalf("gophper %s exited before listening: %v", strings.Join(cmd.Args[1:], " "), err)
	case <-time.After(2 * time.Minute):
		t.Fatalf("gophper %s did not listen", strings.Join(cmd.Args[1:], " "))
	}
	return s
}

// stop sends SIGTERM and returns the exit code. It is safe to call twice.
func (s *cliServer) stop(t *testing.T) int {
	t.Helper()
	// Taken back at once: Wait still writes ProcessState until done holds.
	var exited bool
	select {
	case err := <-s.done:
		s.done <- err
		exited = true
	default:
	}
	if !exited {
		if runtime.GOOS == "windows" {
			_ = s.cmd.Process.Kill()
		} else {
			_ = s.cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case err := <-s.done:
			s.done <- err
		case <-time.After(time.Minute):
			_ = s.cmd.Process.Kill()
			t.Error("the server did not stop on SIGTERM")
			<-s.done
		}
	}
	return s.cmd.ProcessState.ExitCode()
}

func cliWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func cliGet(t *testing.T, client *http.Client, url string) (int, string) {
	t.Helper()
	res, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestCLIHelp(t *testing.T) {
	out, _, code := cliRun(t, t.TempDir(), "", "--help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, sub := range []string{"php", "serve", "fcgi", "licenses"} {
		if !strings.Contains(out, sub) {
			t.Errorf("--help does not list %s:\n%s", sub, out)
		}
	}
}

// TestCLIHelpUnknown prints the message of an error that carries its own
// exit code, as urfave/cli's help does for a topic it lacks.
func TestCLIHelpUnknown(t *testing.T) {
	_, errOut, code := cliRun(t, t.TempDir(), "", "help", "nosuch")
	if code != 3 || !strings.Contains(errOut, "gophper: No help topic for 'nosuch'") {
		t.Errorf("exit %d: %s", code, errOut)
	}
}

func TestCLIPHP(t *testing.T) {
	dir := t.TempDir()
	// getcwd() has no symbolic links, which macOS has before TMPDIR.
	if runtime.GOOS != "windows" {
		var err error
		if dir, err = filepath.EvalSymlinks(dir); err != nil {
			t.Fatal(err)
		}
	}
	cliWrite(t, filepath.Join(dir, "args.php"), `<?php echo implode(",", array_slice($argv, 1)), "|", stream_get_contents(STDIN), "|", getcwd();`)
	for _, tt := range []struct {
		name  string
		args  []string
		stdin string
		out   string
		code  int
	}{
		{"code", []string{"-r", `echo 1 + 1;`}, "", "2", 0},
		{"exit code", []string{"-r", `exit(3);`}, "", "", 3},
		// PHP sees the current directory, in its own form on Windows.
		{"file, arguments and stdin", []string{"args.php", "a", "b"}, "in", "a,b|in|" + gophper.HostToGuest(dir), 0},
		{"define", []string{"-d", "memory_limit=77M", "-r", `echo ini_get("memory_limit");`}, "", "77M", 0},
		{"fatal error", []string{"-r", `undefined_fn();`}, "", "", 255},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, errOut, code := cliRun(t, dir, tt.stdin, append([]string{"php"}, tt.args...)...)
			if code != tt.code || (tt.out != "" && out != tt.out) {
				t.Errorf("exit %d, want %d; stdout %q, want %q; stderr %s", code, tt.code, out, tt.out, errOut)
			}
		})
	}
}

// TestCLIPHPName runs gophper under the name php, as a symlink would.
func TestCLIPHPName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	php := filepath.Join(dir, "php")
	if err := os.Symlink(cliBinary, php); err != nil {
		t.Fatal(err)
	}
	// Under the name php, every argument goes to PHP, so the cache comes
	// from the environment.
	cmd := exec.Command(php, "-r", `echo PHP_VERSION_ID >= 80600 ? 'PHP' : '';`)
	cmd.Env = append(cmd.Environ(), "GOPHPER_CACHE_DIR="+cliCacheDir)
	cmd.Env = append(cmd.Env, cliCoverEnv(t)...)
	out, err := cmd.Output()
	if err != nil || string(out) != "PHP" {
		t.Errorf("%q, %v", out, err)
	}
}

// TestCLIPHPBinary starts PHP again through PHP_BINARY, as Composer does.
// TestCLIPHPBinary starts PHP again through PHP_BINARY, on every OS. It has
// no shell, as Composer starts it. With --no-cache,
// PHP_BINARY goes in the temporary directory instead of the cache.
func TestCLIPHPBinary(t *testing.T) {
	for _, noCache := range []bool{false, true} {
		t.Run(fmt.Sprintf("no cache %v", noCache), func(t *testing.T) {
			var args []string
			tmp := t.TempDir()
			if noCache {
				args = append(args, "--no-cache")
			}
			cmd := cliCommand(t, t.TempDir(), append(args, "php", "-r", `
				$p = proc_open([PHP_BINARY, "-r", 'echo 6 * 7, " ", extension_loaded("intl") ? "loaded" : "missing";'], [1 => ["pipe", "w"]], $pipes);
				echo stream_get_contents($pipes[1]), "|", PHP_BINARY;
				exit(proc_close($p));`)...)
			// Without the cache: TMPDIR on Unix, and the user's local
			// application data on Windows.
			cmd.Env = append(cmd.Env, "TMPDIR="+tmp, "LOCALAPPDATA="+tmp)
			var out, errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errOut
			if err := cmd.Run(); err != nil {
				t.Fatalf("%v: %s", err, errOut.String())
			}
			result, binary, _ := strings.Cut(out.String(), "|")
			if result != "42 loaded" {
				t.Errorf("%q %s", out.String(), errOut.String())
			}
			want := cliCacheDir
			switch {
			case noCache && runtime.GOOS == "windows":
				want = filepath.Join(tmp, "gophper")
			case noCache:
				want = filepath.Join(tmp, fmt.Sprintf("gophper-%d", os.Getuid()))
			}
			// The same directory may be spelled two ways: macOS's /var is a
			// link to /private/var, and Windows has 8.3 short names, such as
			// RUNNER~1. So the file is looked for in want instead.
			rel := binary[strings.LastIndex(binary, "/bin/")+1:]
			if !strings.Contains(binary, "/bin/") {
				t.Fatalf("PHP_BINARY %q is in no bin directory", binary)
			}
			mine, err := os.Stat(filepath.Join(want, filepath.FromSlash(rel)))
			if err != nil {
				t.Fatalf("PHP_BINARY %q is not under %q: %v", binary, want, err)
			}
			if !strings.HasSuffix(binary, "/"+mine.Name()) {
				t.Errorf("PHP_BINARY %q names another file than %s", binary, mine.Name())
			}
		})
	}
}

// TestCLIAsPHPWithOptions runs gophper by the name php, with gophper.args
// beside it, as phpBinaryScript leaves it on Windows. The options in the
// file come before the php subcommand.
func TestCLIAsPHPWithOptions(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows reads gophper.args")
	}
	dir := t.TempDir()
	name := "php"
	if runtime.GOOS == "windows" {
		name = "php.exe"
	}
	php := filepath.Join(dir, name)
	b, err := os.ReadFile(cliBinary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(php, b, 0o755); err != nil {
		t.Fatal(err)
	}
	// With no gophper.args, the options come from the environment only.
	bare := exec.Command(php, "-r", `echo "bare";`)
	bare.Env = append(bare.Environ(), "GOPHPER_CACHE_DIR="+cliCacheDir)
	bare.Env = append(bare.Env, cliCoverEnv(t)...)
	if out, err := bare.CombinedOutput(); err != nil || string(out) != "bare" {
		t.Errorf("without gophper.args: %v: %q", err, out)
	}
	// CRLF and a blank line, as an editor on Windows may leave them.
	cliWrite(t, filepath.Join(dir, "gophper.args"), "--cache-dir\r\n"+cliCacheDir+"\r\n\r\n")
	cmd := exec.Command(php, "-r", `echo extension_loaded("intl") ? "loaded" : "missing";`)
	cmd.Env = cmd.Environ()
	cmd.Env = append(cmd.Env, cliCoverEnv(t)...)
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "loaded" {
		t.Errorf("%v: %q", err, out)
	}
}

func TestCLILicenses(t *testing.T) {
	out, _, code := cliRun(t, t.TempDir(), "", "licenses")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{"MIT License", "---- php ----", "---- Go (the standard library and runtime): LICENSE ----"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q", want)
		}
	}
}

func TestCLIServe(t *testing.T) {
	dir := t.TempDir()
	cliWrite(t, filepath.Join(dir, "public", "index.php"), `<?php
echo json_encode([
	"env" => getenv("APP_ENV"),
	"memory_limit" => ini_get("memory_limit"),
	"max_execution_time" => ini_get("max_execution_time"),
	"ro" => is_writable("/ro") ? "writable" : "read-only",
	"tmp" => is_writable(sys_get_temp_dir()),
	"opcache" => (bool) ini_get("opcache.enable"),
]);`)
	cliWrite(t, filepath.Join(dir, "public", "static.txt"), "static")
	cliWrite(t, filepath.Join(dir, "php.ini"), "memory_limit=77M\nmax_execution_time=7\n[PATH=/nowhere]\n")
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "access.log")

	s := cliStart(t, dir, "serve", "--listen", "127.0.0.1:0", "--root", "public",
		"--mount", ".", "--mount", ro+":ro", "--env", "APP_ENV=test",
		"-c", "php.ini", "-d", "memory_limit=99M", "--temp-dir", t.TempDir(),
		"--concurrency", "2", "--max-wait-time", "5s", "--no-opcache", "--access-log", log,
		"--no-network", "--memory-max", "512M")
	code, body := cliGet(t, http.DefaultClient, "http://"+s.addr+"/")
	want := `{"env":"test","memory_limit":"99M","max_execution_time":"7","ro":"read-only","tmp":true,"opcache":false}`
	if code != 200 || body != want {
		t.Errorf("%d %s\nwant %s", code, body, want)
	}
	if code, body := cliGet(t, http.DefaultClient, "http://"+s.addr+"/static.txt"); code != 200 || body != "static" {
		t.Errorf("static: %d %q", code, body)
	}
	// Windows has no SIGTERM: stop kills the process there.
	if code := s.stop(t); code != 0 && runtime.GOOS != "windows" {
		t.Errorf("exit %d after SIGTERM\n%s", code, s.logs)
	}
	if b, _ := os.ReadFile(log); !strings.Contains(string(b), "GET /static.txt") {
		t.Errorf("access log: %q", b)
	}
}

// TestCLIServeModes covers the options that change how PHP runs.
func TestCLIServeModes(t *testing.T) {
	dir := t.TempDir()
	// Whether PHP may start programs, without needing one: a missing one is
	// not found only when the host was asked.
	cliWrite(t, filepath.Join(dir, "index.php"), `<?php echo json_encode([(bool) ini_get("opcache.enable"), function_exists("proc_open") && @proc_open(["gophper-no-such-program"], [], $p) === false && str_ends_with(error_get_last()["message"], "No such file or directory")]);`)
	cliWrite(t, filepath.Join(dir, "router.php"), `<?php if ($_SERVER["REQUEST_URI"] === "/routed") { echo "router"; return; } return false;`)
	for _, tt := range []struct {
		name string
		args []string
		path string
		want string
	}{
		{"workers and opcache", []string{"--opcache-dir", t.TempDir(), "--max-requests", "2"}, "/", `[true,true]`},
		{"fresh instances", []string{"--no-workers"}, "/", `[true,true]`},
		{"no processes", []string{"--no-processes"}, "/", `[true,false]`},
		{"router", []string{"--router", "router.php"}, "/routed", `router`},
		{"front controller off", []string{"--front-controller", "off"}, "/missing", "404 page not found\n"},
		{"access log to stdout, no body limit", []string{"--access-log", "-", "--max-body", "0"}, "/", `[true,true]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := cliStart(t, dir, append([]string{"serve", "-l", "127.0.0.1:0"}, tt.args...)...)
			if _, body := cliGet(t, http.DefaultClient, "http://"+s.addr+tt.path); body != tt.want {
				t.Errorf("%q, want %q", body, tt.want)
			}
			if slices.Contains(tt.args, "-") {
				s.stop(t)
				if !strings.Contains(s.logs.String(), "GET / ") {
					t.Errorf("stdout: %q", s.logs)
				}
			}
		})
	}
}

// TestCLINoCache runs without the compilation cache. PHP_BINARY's script
// then goes in the temporary directory, which must be private.
func TestCLINoCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows' temporary directory is the user's own, with no mode to check")
	}
	dir := t.TempDir()
	tmp := t.TempDir()
	// Someone else's, as far as gophper can tell.
	if err := os.Mkdir(filepath.Join(tmp, fmt.Sprintf("gophper-%d", os.Getuid())), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(tmp, fmt.Sprintf("gophper-%d", os.Getuid())), 0o777); err != nil {
		t.Fatal(err)
	}
	cmd := cliCommand(t, dir, "--no-cache", "php", "-r", `var_dump(PHP_BINARY);`)
	cmd.Env = append(cmd.Env, "TMPDIR="+tmp)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %s", err, errOut.String())
	}
	// PHP still runs, with PHP_BINARY empty: not a php that PATH has.
	if out.String() != "string(0) \"\"\n" || !strings.Contains(errOut.String(), "not a private directory") {
		t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
	}
}

// TestCLIServeDefaultListen starts where no --listen says: 127.0.0.1:8080.
// It may be taken, so either outcome passes. What is checked is that it
// tried there. --domain is left out: it would listen on :80 and :443 of
// every interface.
func TestCLIServeDefaultListen(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "8080"},
	} {
		cmd := cliCommand(t, t.TempDir(), append([]string{"serve"}, tt.args...)...)
		var errOut bytes.Buffer
		cmd.Stderr = &errOut
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			// Still serving: it listened.
			if runtime.GOOS == "windows" {
				_ = cmd.Process.Kill()
			} else {
				_ = cmd.Process.Signal(syscall.SIGTERM)
			}
			<-done
		}
		if !strings.Contains(errOut.String(), tt.want) {
			t.Errorf("%v: %s", tt.args, errOut.String())
		}
	}
}

func TestCLIServeTLS(t *testing.T) {
	dir := t.TempDir()
	cliWrite(t, filepath.Join(dir, "index.php"), `<?php echo $_SERVER["HTTPS"] ?? "off";`)
	cert, key := cliCertificate(t, dir)
	s := cliStart(t, dir, "serve", "-l", "127.0.0.1:0", "--tls-cert", cert, "--tls-key", key)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	if code, body := cliGet(t, client, "https://"+s.addr+"/"); code != 200 || body != "on" {
		t.Errorf("%d %q", code, body)
	}
}

// cliCertificate writes a self-signed certificate for 127.0.0.1.
func cliCertificate(t *testing.T, dir string) (cert, key string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:   time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cert, key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	cliWrite(t, cert, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
	cliWrite(t, key, string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})))
	return cert, key
}

func TestCLIServeErrors(t *testing.T) {
	dir := t.TempDir()
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"cert without key", []string{"--tls-cert", "x.pem"}, "go together"},
		{"domain and cert", []string{"--domain", "example.com", "--tls-cert", "x", "--tls-key", "y"}, "drop --tls-cert"},
		{"bad body size", []string{"--max-body", "lots"}, "--max-body"},
		{"bad memory cap", []string{"--memory-max", "lots"}, "--memory-max"},
		{"bad env", []string{"--env", "NOEQUALS"}, "key=value"},
		{"missing php.ini", []string{"-c", "missing.ini"}, "missing.ini"},
		{"root outside mounts", []string{"--root", "/", "--mount", dir}, "mount"},
		{"missing certificate", []string{"--tls-cert", "missing.pem", "--tls-key", "missing.key"}, "missing.pem"},
		{"unwritable access log", []string{"--access-log", filepath.Join(dir, "no", "such", "log")}, "log"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, errOut, code := cliRun(t, dir, "", append([]string{"serve", "-l", "127.0.0.1:0"}, tt.args...)...)
			if code != 1 || !strings.Contains(errOut, tt.want) {
				t.Errorf("exit %d, want 1 with %q: %s", code, tt.want, errOut)
			}
		})
	}
}

func TestCLIFastCGI(t *testing.T) {
	dir := t.TempDir()
	cliWrite(t, filepath.Join(dir, "index.php"), `<?php echo "fcgi ", $_GET["q"];`)
	// Short: a Unix socket's path is at most about 100 bytes, Windows' too.
	sockDir, err := os.MkdirTemp("", "g")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	listens := []string{"127.0.0.1:0", "unix:" + filepath.Join(sockDir, "php.sock")}
	for _, listen := range listens {
		t.Run(listen, func(t *testing.T) {
			s := cliStart(t, dir, "fcgi", "--listen", listen, "--ping-path", "/ping")
			network, addr := "tcp", s.addr
			if path, ok := strings.CutPrefix(listen, "unix:"); ok {
				network, addr = "unix", path
				// Windows has no such mode: only whether it exists.
				if fi, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o660) {
					t.Errorf("socket mode: %v %v", fi, err)
				}
			}
			for _, tt := range []struct{ uri, want string }{
				{"/index.php?q=1", "fcgi 1"},
				{"/ping", "pong\n"},
			} {
				conn, err := net.Dial(network, addr)
				if err != nil {
					t.Fatal(err)
				}
				script := filepath.Join(dir, "index.php")
				params := map[string]string{
					"REQUEST_METHOD": "GET", "SCRIPT_FILENAME": script, "SCRIPT_NAME": "/index.php",
					"REQUEST_URI": tt.uri, "QUERY_STRING": strings.TrimPrefix(tt.uri[strings.Index(tt.uri+"?", "?"):], "?"),
					"SERVER_PROTOCOL": "HTTP/1.1",
				}
				var out, errOut bytes.Buffer
				_, err = fcgi.Do(context.Background(), conn, params, nil, &out, &errOut)
				_ = conn.Close()
				if err != nil || !strings.HasSuffix(out.String(), tt.want) {
					t.Errorf("%s: %v %q %s", tt.uri, err, out.String(), errOut.String())
				}
			}
		})
	}
}

func TestCLIFastCGIErrors(t *testing.T) {
	dir := t.TempDir()
	busy := cliBusyAddr(t)
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"bad listen mode", []string{"--listen-mode", "9z"}, "--listen-mode"},
		{"missing php.ini", []string{"-c", "missing.ini"}, "missing.ini"},
		{"bad allowed client", []string{"--allowed-clients", "not an address"}, "not an address"},
		{"address in use", []string{"--listen", busy}, busy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, errOut, code := cliRun(t, dir, "", append([]string{"fcgi"}, tt.args...)...)
			if code != 1 || !strings.Contains(errOut, tt.want) {
				t.Errorf("exit %d, want 1 with %q: %s", code, tt.want, errOut)
			}
		})
	}
}

// cliBusyAddr returns an address something listens on until the test ends.
func cliBusyAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().String()
}

// TestCLIServeBusy fails to listen on an address in use.
func TestCLIServeBusy(t *testing.T) {
	busy := cliBusyAddr(t)
	_, errOut, code := cliRun(t, t.TempDir(), "", "serve", "-l", busy)
	if code != 1 || !strings.Contains(errOut, busy) {
		t.Errorf("exit %d: %s", code, errOut)
	}
}

// TestCLICacheDirIsFile still runs PHP when the cache directory is a file.
// Only PHP_BINARY, whose script goes there, is empty.
func TestCLICacheDirIsFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	cliWrite(t, file, "")
	out, errOut, code := cliRun(t, dir, "", "--cache-dir", file, "php", "-r", "var_dump(PHP_BINARY);")
	if code != 0 || out != "string(0) \"\"\n" || !strings.Contains(errOut, "PHP_BINARY") {
		t.Errorf("exit %d: %q %s", code, out, errOut)
	}
}

// TestCLIFastCGIAbstractSocket refuses Linux's abstract sockets, which
// --listen-mode cannot restrict, and leaves a file of that name alone. A
// socket without a path is refused on every OS.
func TestCLIFastCGIAbstractSocket(t *testing.T) {
	if _, errOut, code := cliRun(t, t.TempDir(), "", "fcgi", "--listen", "unix:"); code != 1 || !strings.Contains(errOut, "needs a socket path") {
		t.Errorf("no path: exit %d: %s", code, errOut)
	}
	if runtime.GOOS != "linux" {
		t.Skip("@name is a file name here")
	}
	dir := t.TempDir()
	cliWrite(t, filepath.Join(dir, "@gophper-test"), "kept")
	_, errOut, code := cliRun(t, dir, "", "fcgi", "--listen", "unix:@gophper-test")
	if code != 1 || !strings.Contains(errOut, "abstract socket") {
		t.Errorf("exit %d: %s", code, errOut)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "@gophper-test")); err != nil || string(b) != "kept" {
		t.Errorf("the file: %q, %v", b, err)
	}
}

// TestCLIUsage has PHP measure its CPU time, which is not the time that passes.
func TestCLIUsage(t *testing.T) {
	stdout, stderr, code := cliRun(t, t.TempDir(), "", "php", "-r", `
		$cpu = function () { $u = getrusage(); return $u["ru_utime.tv_sec"] + $u["ru_stime.tv_sec"] + ($u["ru_utime.tv_usec"] + $u["ru_stime.tv_usec"]) / 1e6; };
		$start = $cpu();
		usleep(1500000);
		echo $cpu() - $start < 0.75 ? "idle " : "busy ";
		for ($start = $cpu(), $t = microtime(true); $cpu() - $start < 0.1 && microtime(true) - $t < 20;);
		echo microtime(true) - $t < 20 ? "counts" : "stuck";`)
	if stdout != "idle counts" || stderr != "" || code != 0 {
		t.Errorf("got %q, stderr %q, exit %d", stdout, stderr, code)
	}
}
