package gophper_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/experimental/sock"

	"github.com/mpyw/gophper"
)

func runEngineCLIWithStdin(t *testing.T, stdin string, args ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args:   args,
		Env:    []string{"TMPDIR=" + gophper.HostToGuest(t.TempDir())},
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Stderr: &out,
		FS:     gophper.HostFS(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), code
}

func TestSmoke(t *testing.T) {
	script, err := filepath.Abs("testdata/smoke.php")
	if err != nil {
		t.Fatal(err)
	}
	out, code := runEngineCLIWithStdin(t, "piped line\n", gophper.HostToGuest(script))
	if code != 0 {
		t.Fatalf("exit code %d\n%s", code, out)
	}
	for _, want := range []string{
		"hooks: 100.0 C\n",
		"pipe: H 3\n",
		"generator: {\"1\":1,\"2\":4,\"3\":9}\n",
		"fiber: Exception: Fibers are not supported on this platform\n",
		"date: 2026-10-09T21:00:00+09:00\n",
		"password: ok\n",
		"file: written by wasm (16 bytes)\n",
		"stdin: piped line\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output:\n%s", want, out)
		}
	}
}

// Fatal errors unwind through longjmp, which needs wasm exception handling.
func TestFatalErrorRunsShutdownFunctions(t *testing.T) {
	out, code := runEngineCLIWithStdin(t, "", "-r", `register_shutdown_function(fn () => print("shutdown\n")); undefined_fn();`)
	if code != 255 {
		t.Errorf("exit code = %d, want 255", code)
	}
	if !strings.Contains(out, "Call to undefined function undefined_fn()") || !strings.HasSuffix(out, "shutdown\n") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestDir(t *testing.T) {
	dir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args:   []string{"-r", `echo getcwd(), "|", file_exists("smoke.php") ? "found" : "missing", "|", getenv("GOPHPER_CWD") === false ? "hidden" : "visible";`},
		Dir:    gophper.HostToGuest(dir),
		Stdout: &out,
		Stderr: &out,
		FS:     gophper.HostFS(),
	})
	if err != nil || code != 0 {
		t.Fatal(code, err, out.String())
	}
	if want := gophper.HostToGuest(dir) + "|found|hidden"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestExitCode(t *testing.T) {
	if _, code := runEngineCLIWithStdin(t, "", "-r", `function a($n) { $n === 0 ? exit(7) : a($n - 1); } a(100);`); code != 7 {
		t.Errorf("exit code = %d, want 7", code)
	}
}

func TestTimeout(t *testing.T) {
	// Timed from inside PHP: starting an instance takes time of its own, and
	// more on a slow machine.
	const loop = `$t = hrtime(true); register_shutdown_function(function () use ($t) { printf("shutdown after %d ms\n", (hrtime(true) - $t) / 1e6); }); for (;;) {}`
	for name, args := range map[string][]string{
		"max_execution_time": {"-d", "max_execution_time=1", "-r", loop},
		"set_time_limit":     {"-r", "set_time_limit(1); " + loop},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{Args: args, Stdout: &out, Stderr: &out})
			if err != nil {
				t.Fatal(err)
			}
			m := regexp.MustCompile(`shutdown after (\d+) ms\n$`).FindStringSubmatch(out.String())
			if code != 255 || !strings.Contains(out.String(), "Maximum execution time of 1 second exceeded") || m == nil {
				t.Fatalf("exit code %d\n%s", code, out.String())
			}
			if ms, _ := strconv.Atoi(m[1]); ms < 950 || ms > 2000 {
				t.Errorf("stopped after %d ms, want about 1000", ms)
			}
		})
	}
}

// A timeout interrupts only the sleep in progress, as a signal would.
// The shutdown function sleeps again and must sleep in full.
func TestTimeoutDuringSleep(t *testing.T) {
	var out bytes.Buffer
	code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args: []string{"-r", `register_shutdown_function(function () {
			$t = hrtime(true); usleep(200000); printf("slept %d ms\n", (hrtime(true) - $t) / 1e6);
		}); set_time_limit(1); sleep(10);`},
		Stdout: &out,
		Stderr: &out,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code != 255 || !regexp.MustCompile(`slept (19\d|2\d\d) ms\n$`).MatchString(out.String()) {
		t.Errorf("exit code %d\n%s", code, out.String())
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := newTestEngine(t).RunCLI(ctx, gophper.Options{Args: []string{"-r", `for (;;) {}`}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
}

// A cancel that arrives while PHP is still starting must not be lost:
// php_request_startup() clears the interrupt flags.
func TestCancelDuringStartup(t *testing.T) {
	e := newTestEngine(t)
	for _, delay := range []time.Duration{0, time.Millisecond, 5 * time.Millisecond} {
		ctx, cancel := context.WithTimeout(context.Background(), delay)
		start := time.Now()
		_, err := e.RunCLI(ctx, gophper.Options{Args: []string{"-r", `for (;;) {}`}})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("delay %s: err = %v", delay, err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("delay %s: took %s", delay, d)
		}
	}
}

// newEngineWith returns an Engine with cfg, closed when the test ends.
func newEngineWith(t *testing.T, cfg gophper.EngineConfig) *gophper.Engine {
	t.Helper()
	e, err := gophper.NewEngine(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	return e
}

// runEngineCLI runs code with e and returns the output.
func runEngineCLI(t *testing.T, e *gophper.Engine, code string) string {
	t.Helper()
	var out bytes.Buffer
	exit, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", code}, Stdout: &out, Stderr: &out})
	if err != nil || exit != 0 {
		t.Fatalf("exit %d, err %v\n%s", exit, err, out.String())
	}
	return out.String()
}

// The cache directory keeps the decompressed binary, which the next
// Engine reads instead of decompressing again.
func TestEngineCacheDir(t *testing.T) {
	dir := t.TempDir()
	// Share wazero's compiled code with the default cache, so that only the
	// binaries start empty.
	if def := gophper.DefaultEngineConfig().CacheDir; def != "" {
		compiled, _ := filepath.Glob(filepath.Join(def, "wazero-*"))
		for _, c := range compiled {
			// Windows may refuse a symbolic link, which only costs time.
			if err := os.Symlink(c, filepath.Join(dir, filepath.Base(c))); err != nil {
				break
			}
		}
	}
	if got := runEngineCLI(t, newEngineWith(t, gophper.EngineConfig{CacheDir: dir}), `echo "first";`); got != "first" {
		t.Fatalf("got %q", got)
	}
	cached, err := filepath.Glob(filepath.Join(dir, "wasm", "*.wasm"))
	if err != nil || len(cached) != 1 {
		t.Fatalf("cached binaries: %v, %v", cached, err)
	}
	info, err := os.Stat(cached[0])
	if err != nil || info.Size() < 1<<20 {
		t.Fatalf("cached binary: %v, %v", info, err)
	}
	if got := runEngineCLI(t, newEngineWith(t, gophper.EngineConfig{CacheDir: dir}), `echo "second";`); got != "second" {
		t.Errorf("from the cache: %q", got)
	}

	// An empty file, as a crash could leave, is replaced.
	if err := os.WriteFile(cached[0], nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runEngineCLI(t, newEngineWith(t, gophper.EngineConfig{CacheDir: dir}), `echo "third";`); got != "third" {
		t.Errorf("over an empty file: %q", got)
	}
	if info, err := os.Stat(cached[0]); err != nil || info.Size() < 1<<20 {
		t.Errorf("the empty file was not replaced: %v, %v", info, err)
	}
	if leftover, _ := filepath.Glob(filepath.Join(dir, "wasm", ".wasm-*")); len(leftover) != 0 {
		t.Errorf("temporary files left: %v", leftover)
	}

	// Failing to keep the binary only costs time. Here "wasm" is taken by a file.
	if err := os.RemoveAll(filepath.Join(dir, "wasm")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wasm"), []byte("in the way"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runEngineCLI(t, newEngineWith(t, gophper.EngineConfig{CacheDir: dir}), `echo "fourth";`); got != "fourth" {
		t.Errorf("without a place for the binary: %q", got)
	}
}

func TestEngineCacheDirInvalid(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := gophper.NewEngine(context.Background(), gophper.EngineConfig{CacheDir: file})
	if err == nil {
		_ = e.Close(context.Background())
		t.Fatal("no error for a cache directory that is a file")
	}
	if !strings.Contains(err.Error(), "compilation cache") {
		t.Errorf("err = %v", err)
	}
}

func TestDefaultEngineConfigWithoutCacheDir(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("LocalAppData", "")
	if cfg := gophper.DefaultEngineConfig(); cfg != (gophper.EngineConfig{}) {
		t.Errorf("got %+v, want no cache directory", cfg)
	}
}

func TestEngineBuildID(t *testing.T) {
	a := newEngineWith(t, gophper.EngineConfig{}).BuildID()
	b := newEngineWith(t, gophper.EngineConfig{}).BuildID()
	if a == "" || a != b {
		t.Errorf("build ids %q and %q", a, b)
	}
}

// PHP_BINARY reports EngineConfig.PHPBinary, and PHP can see it.
func TestEnginePHPBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "php")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := gophper.DefaultEngineConfig()
	cfg.PHPBinary = bin
	got := runEngineCLI(t, newEngineWith(t, cfg), `echo PHP_BINARY, "|", is_file(PHP_BINARY) ? "visible" : "hidden";`)
	if want := gophper.HostToGuest(bin) + "|visible"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// Without PHPBinary, it stays empty, even with a php in PATH: that one
	// would be another PHP.
	var out bytes.Buffer
	_, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args:     []string{"-r", `var_dump(PHP_BINARY);`},
		Env:      []string{"PATH=" + gophper.HostToGuest(dir)},
		FS:       gophper.HostFS(),
		HostPath: gophper.HostPaths,
		Stdout:   &out,
		Stderr:   &out,
	})
	if err != nil || out.String() != "string(0) \"\"\n" {
		t.Errorf("without PHPBinary: %q, %v", out.String(), err)
	}
}

// RunCGI runs php-cgi once: the request comes from the environment, and
// the response has CGI headers.
func TestEngineRunCGI(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "index.php")
	if err := os.WriteFile(script, []byte(`<?php header("X-Test: yes"); echo $_SERVER["REQUEST_METHOD"], " ", $_GET["q"], " ", file_get_contents("php://input");`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	code, err := newTestEngine(t).RunCGI(context.Background(), gophper.Options{
		Env: []string{
			"REDIRECT_STATUS=200", "GATEWAY_INTERFACE=CGI/1.1", "REQUEST_METHOD=POST", "QUERY_STRING=q=1",
			"SCRIPT_FILENAME=" + gophper.HostToGuest(script), "CONTENT_LENGTH=4", "CONTENT_TYPE=text/plain",
		},
		Stdin:  strings.NewReader("body"),
		Stdout: &out,
		Stderr: &stderr,
		FS:     wazero.NewFSConfig().WithReadOnlyDirMount(dir, gophper.HostToGuest(dir)).WithDirMount(t.TempDir(), "/tmp"),
	})
	if err != nil || code != 0 {
		t.Fatalf("exit %d, err %v\n%s", code, err, stderr.String())
	}
	head, body, _ := strings.Cut(out.String(), "\r\n\r\n")
	if !strings.Contains(head, "X-Test: yes") || body != "POST 1 body" {
		t.Errorf("got %q", out.String())
	}
}

// An ExtensionDir that does not exist leaves PHP without extensions.
func TestEngineMissingExtensionDir(t *testing.T) {
	cfg := gophper.DefaultEngineConfig()
	cfg.ExtensionDir = filepath.Join(t.TempDir(), "missing")
	var out bytes.Buffer
	code, err := newEngineWith(t, cfg).RunCLI(context.Background(), gophper.Options{
		Args:   []string{"-d", "extension=dl_test", "-r", `var_dump(extension_loaded("dl_test"));`},
		Stdout: &out,
		Stderr: &out,
	})
	if err != nil || code != 0 || !strings.Contains(out.String(), "Unable to load dynamic library 'dl_test'") || !strings.HasSuffix(out.String(), "bool(false)\n") {
		t.Errorf("exit %d, err %v\n%s", code, err, out.String())
	}
}

// TestEngineCloseDuringRun closes the engine under a running script. Close
// stops the run and waits for it, and a later run is refused.
func TestEngineCloseDuringRun(t *testing.T) {
	engine, err := gophper.NewEngine(context.Background(), gophper.DefaultEngineConfig())
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		_, err := engine.RunCLI(context.Background(), gophper.Options{
			Args:   []string{"-r", `echo "started\n"; for (;;) {}`},
			Stdout: &engineFirstWrite{f: func() { close(started) }},
		})
		ended <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Minute):
		t.Fatal("the script did not start")
	}
	if err := engine.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	default:
		t.Fatal("Close returned before the run ended")
	}
	if _, err := engine.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", "echo 1;"}}); !errors.Is(err, gophper.ErrEngineClosed) {
		t.Errorf("a run after Close: %v, want ErrEngineClosed", err)
	}
}

// engineFirstWrite calls f on the first write.
type engineFirstWrite struct {
	once sync.Once
	f    func()
}

func (w *engineFirstWrite) Write(p []byte) (int, error) {
	w.once.Do(w.f)
	return len(p), nil
}

// TestTimeoutOnOneProcessor runs a loop that calls nothing, on one P.
// Go never preempts wazero's machine code, and the timer of
// max_execution_time sits on the P that armed it: the loop's. Without the
// guest yielding now and then, that timer never ran, and the loop never
// ended. More Ps only made it rare.
func TestTimeoutOnOneProcessor(t *testing.T) {
	engine := newTestEngine(t)
	// Compiled first, with every P: compiling on one takes long.
	if code, err := engine.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", "echo 1;"}}); err != nil || code != 0 {
		t.Fatal(code, err)
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var out bytes.Buffer
	code, err := engine.RunCLI(context.Background(), gophper.Options{
		Args:   []string{"-d", "max_execution_time=1", "-r", `for (;;) {}`},
		Stdout: &out,
		Stderr: &out,
	})
	if err != nil || code != 255 || !strings.Contains(out.String(), "Maximum execution time of 1 second exceeded") {
		t.Errorf("exit %d, err %v\n%s", code, err, out.String())
	}
}

// TestEngineMemoryLimit aborts a script that needs more than MemoryLimit,
// which memory_limit cannot lift: PHP prints "Out of memory" and the run
// returns an error. The Go process goes on, and the next run is not limited.
func TestEngineMemoryLimit(t *testing.T) {
	e := newTestEngine(t)
	var out bytes.Buffer
	code, err := e.RunCLI(context.Background(), gophper.Options{
		Args:        []string{"-d", "memory_limit=-1", "-r", `echo "start\n"; $s = str_repeat("x", 200 << 20); echo "done\n";`},
		Stdout:      &out,
		Stderr:      &out,
		MemoryLimit: 96 << 20,
	})
	if err == nil || !strings.Contains(out.String(), "Out of memory") || strings.Contains(out.String(), "done") {
		t.Errorf("exit %d, %v\n%s", code, err, out.String())
	}
	// More than the limit above, under php.ini's own 128M.
	if got := runEngineCLI(t, e, `echo strlen(str_repeat("x", 100 << 20));`); got != "104857600" {
		t.Errorf("unlimited: %q", got)
	}
	// Too little to start PHP at all, or less than nothing.
	for _, limit := range []int64{1 << 20, -1} {
		if _, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", "echo 1;"}, MemoryLimit: limit}); err == nil {
			t.Errorf("MemoryLimit %d: no error", limit)
		}
	}
}

// TestEngineCompile compiles both binaries ahead of the first run. A done
// ctx returns at once, and the compile goes on. After Close, it refuses.
func TestEngineCompile(t *testing.T) {
	e, err := gophper.NewEngine(context.Background(), gophper.DefaultEngineConfig())
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	// Even from the cache, compiling 16 MB of wasm takes a while.
	if err := e.Compile(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("a done ctx: %v", err)
	}
	if err := e.Compile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := runEngineCLI(t, e, `echo 1;`); got != "1" {
		t.Errorf("after Compile: %q", got)
	}
	if err := e.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := e.Compile(context.Background()); !errors.Is(err, gophper.ErrEngineClosed) {
		t.Errorf("after Close: %v", err)
	}
}

// TestEngineRunCanceledFirst does not start PHP for a ctx done before the
// run: it reports the ctx's error.
func TestEngineRunCanceledFirst(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newTestEngine(t).RunCLI(ctx, gophper.Options{Args: []string{"-r", "echo 1;"}}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// TestEngineBrokenBinary fails the runs of a php.wasm that is damaged, as a
// cache directory may hold one: not wasm, wasm that cannot compile, wasm
// that cannot be instantiated, and wasm without what php.wasm exports.
func TestEngineBrokenBinary(t *testing.T) {
	// BuildID is the digests of php.wasm and php-cgi.wasm, of one length.
	id := newTestEngine(t).BuildID()
	const header = "\x00asm\x01\x00\x00\x00"
	for _, tt := range []struct {
		name, bin, want string
	}{
		{"not wasm", "damaged", "php.wasm: not a wasm module"},
		{"another version", "\x00asm\x02\x00\x00\x00", "compile php.wasm:"},
		// A type () -> (), and a function of it imported from "nosuch".
		{"missing import", header + "\x01\x04\x01\x60\x00\x00" + "\x02\x0c\x01\x06nosuch\x01f\x00\x00", "nosuch"},
		{"empty module", header, "does not export gophper_vm_interrupt"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "wasm"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "wasm", id[:len(id)/2]+".wasm"), []byte(tt.bin), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := newEngineWith(t, gophper.EngineConfig{CacheDir: dir}).RunCLI(context.Background(), gophper.Options{Args: []string{"-r", "echo 1;"}})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

// TestEngineDirNotFromEnv ignores GOPHPER_CWD in Env, which compat reads
// to change directory: only Dir sets it. php-cgi looks for php.ini in the
// working directory, so Env could have loaded another one.
func TestEngineDirNotFromEnv(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	run := func(dir string) string {
		t.Helper()
		var out bytes.Buffer
		_, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
			Args:   []string{"-r", `echo getcwd();`},
			Env:    []string{"GOPHPER_CWD=" + gophper.HostToGuest(other)},
			Dir:    dir,
			FS:     gophper.HostFS(),
			Stdout: &out,
			Stderr: &out,
		})
		if err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run(""); got == gophper.HostToGuest(other) {
		t.Errorf("without Dir: Env's directory %q", got)
	}
	if got, want := run(gophper.HostToGuest(dir)), gophper.HostToGuest(dir); !strings.EqualFold(got, want) {
		t.Errorf("with Dir: %q, want %q", got, want)
	}
}

// engineTestListeners counts the functions wazero would have traced.
//
//declscope:shared // extension_test.go counts them for dl() too
type engineTestListeners struct{ made atomic.Int64 }

func (f *engineTestListeners) NewFunctionListener(api.FunctionDefinition) experimental.FunctionListener {
	f.made.Add(1)
	return nil
}

// TestRunIgnoresContextValues: wazero's experimental settings in the
// caller's ctx do not reach PHP. A socket config would have every guest
// module listen, here on a port taken already, and fail the run.
func TestRunIgnoresContextValues(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	addr, ok := taken.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("%T is no TCP address", taken.Addr())
	}
	port := addr.Port
	listeners := &engineTestListeners{}
	ctx := experimental.WithFunctionListenerFactory(context.Background(), listeners)
	ctx = sock.WithConfig(ctx, sock.NewConfig().WithTCPListener("127.0.0.1", port))
	e, err := gophper.NewEngine(ctx, gophper.DefaultEngineConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close(context.Background()) })
	var out bytes.Buffer
	if code, err := e.RunCLI(ctx, gophper.Options{Args: []string{"-r", "echo 1;"}, Stdout: &out}); err != nil || code != 0 || out.String() != "1" {
		t.Errorf("exit %d, %q, %v", code, out.String(), err)
	}
	if n := listeners.made.Load(); n != 0 {
		t.Errorf("%d function listeners", n)
	}

	// A Function gets them, and the cancel cause.
	type key struct{}
	ctx, cancel := context.WithCancelCause(context.WithValue(ctx, key{}, "request"))
	defer cancel(nil)
	stopped := errors.New("stopped by the caller")
	var value any
	var cause error
	_, _ = e.RunCLI(ctx, gophper.Options{
		Args: []string{"-r", "go_probe();"},
		Functions: map[string]gophper.Function{
			"go_probe": func(ctx context.Context, _ []any) (any, error) {
				value = ctx.Value(key{})
				cancel(stopped)
				cause = context.Cause(ctx)
				return nil, nil
			},
		},
	})
	if value != "request" || !errors.Is(cause, stopped) {
		t.Errorf("a Function got %v, and the cause %v", value, cause)
	}
}
