package server_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mpyw/gophper"
	"github.com/mpyw/gophper/server"
)

// extensionModes are the ways a request can run.
var extensionModes = map[string]func(*server.PHPConfig){
	"worker":            func(*server.PHPConfig) {},
	"worker no opcache": func(c *server.PHPConfig) { c.NoOpcache = true },
	"fresh":             func(c *server.PHPConfig) { c.NoWorkers = true },
	"fresh no opcache":  func(c *server.PHPConfig) { c.NoWorkers, c.NoOpcache = true, true },
}

type extensionKey struct{}

// extensionHandler serves scripts, given by name, with exts.
func extensionHandler(t *testing.T, scripts map[string]string, configure func(*server.PHPConfig), exts ...*gophper.Extension) http.Handler {
	t.Helper()
	engine, err := gophper.NewEngine(context.Background(), gophper.EngineConfig{})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for name, code := range scripts {
		if err := os.WriteFile(filepath.Join(root, name), []byte("<?php "+code), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := server.HTTPConfig{Root: root, PHPConfig: server.PHPConfig{
		TempDir: t.TempDir(), OpcacheDir: t.TempDir(), Concurrency: 2, ErrorLog: io.Discard, Extensions: exts,
		INI: []string{"display_errors=1", "html_errors=0"},
	}}
	configure(&cfg.PHPConfig)
	h, err := server.NewHTTPHandler(engine, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = h.Close()
		_ = engine.Close(context.Background())
	})
	return h
}

func extensionGet(ctx context.Context, h http.Handler, url string) (int, string) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, url, nil))
	return w.Code, w.Body.String()
}

type extensionCounter struct{ n int }

func TestExtensionRequests(t *testing.T) {
	for name, mode := range extensionModes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var released atomic.Int64
			var mu sync.Mutex
			var saved func() (int, error)
			var savedCtx context.Context
			canceled := make(chan error, 1)
			waiting := make(chan struct{}, 1)
			ext := gophper.NewExtension("app")
			counter := ext.Class[extensionCounter]("Counter").Open().OnRelease(func(*extensionCounter) { released.Add(1) })
			counter.Constructor(func() *extensionCounter { return &extensionCounter{} })
			counter.Method("inc", func(c *extensionCounter) int { c.n++; return c.n })
			ext.Func("who", func(ctx context.Context) string { return fmt.Sprint(ctx.Value(extensionKey{})) })
			ext.Func("save", func(ctx context.Context, f func() (int, error)) {
				mu.Lock()
				defer mu.Unlock()
				saved, savedCtx = f, ctx
			}).Params("f")
			ext.Func("use_it", func() string {
				mu.Lock()
				defer mu.Unlock()
				_, err := saved()
				return fmt.Sprint(errors.Is(err, gophper.ErrNotInCall), " ", savedCtx.Err())
			})
			ext.Func("wait", func(ctx context.Context) error {
				waiting <- struct{}{}
				<-ctx.Done()
				canceled <- context.Cause(ctx)
				return ctx.Err()
			})
			ext.Func("polite", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
			ext.Func("boom", func() { panic("boom") })
			h := extensionHandler(t, map[string]string{
				"who.php": `class Mine extends Counter { public $k = 0; function up() { $this->k++; return $this->inc(); } }
					static fn () => 1; $m = new Mine; $m->up(); echo who(), " ", $m->up(), $m->k, " ", (new ReflectionFunction("save"))->getParameters()[0]->getType();`,
				"save.php":  `save(fn () => 1); echo "saved";`,
				"use.php":   `echo use_it();`,
				"wait.php":  `wait(); echo "never";`,
				"boom.php":  `echo "before"; boom(); echo "never";`,
				"slow.php":  `set_time_limit(1); polite(); echo "never";`,
				"cycle.php": `$a = new stdClass; $a->a = $a; $a->c = new Counter; echo "ok";`,
			}, mode, ext)
			ok := func(who string) {
				t.Helper()
				if code, body := extensionGet(context.WithValue(context.Background(), extensionKey{}, who), h, "/who.php"); code != 200 || body != who+" 22 callable" {
					t.Errorf("%d %q", code, body)
				}
			}
			var wg sync.WaitGroup
			for i := range 20 {
				wg.Go(func() { ok(fmt.Sprint("user", i)) })
			}
			wg.Wait()
			extensionEventually(t, "20 released", func() bool { return released.Load() == 20 })
			if code, body := extensionGet(context.Background(), h, "/cycle.php"); code != 200 || body != "ok" {
				t.Errorf("cycle: %d %q", code, body)
			}
			extensionEventually(t, "21 released", func() bool { return released.Load() == 21 })

			for range 3 { // whichever worker takes it
				if code, body := extensionGet(context.Background(), h, "/save.php"); code != 200 || body != "saved" {
					t.Errorf("save: %d %q", code, body)
				}
				if code, body := extensionGet(context.Background(), h, "/use.php"); code != 200 || body != "true context canceled" {
					t.Errorf("use: %d %q", code, body)
				}
			}

			ctx, cancel := context.WithCancelCause(context.Background())
			gone := errors.New("the client is gone")
			go func() { <-waiting; cancel(gone) }()
			if _, body := extensionGet(ctx, h, "/wait.php"); strings.Contains(body, "never") {
				t.Errorf("wait: %q", body)
			}
			if err := <-canceled; !errors.Is(err, gone) {
				t.Errorf("the cause is %v", err)
			}
			ok("after cancel")

			if code, body := extensionGet(context.Background(), h, "/slow.php"); !strings.Contains(body, "Maximum execution time") || strings.Contains(body, "never") {
				t.Errorf("slow: %d %q", code, body)
			}
			ok("after timeout")

			for range 3 {
				if code, body := extensionGet(context.Background(), h, "/boom.php"); code != 500 || strings.Contains(body, "never") {
					t.Errorf("boom: %d %q", code, body)
				}
				ok("after panic")
			}
		})
	}
}

func extensionEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not %s in time", what)
		}
	}
}

// Compiled code relies on the types of functions, so definitions that differ
// do not share it.
func TestExtensionOpcacheDefinitions(t *testing.T) {
	t.Parallel()
	cache, root := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.php"), []byte(`<?php
		function f() { $v = value(); return is_int($v) ? "int" : (is_string($v) ? "string" : "other"); }
		class K extends Base {} echo f(), " ", LIMIT, " ", K::NAME, " ", (new K)->size;`), 0o644); err != nil {
		t.Fatal(err)
	}
	define := func(value any, limit int) *gophper.Extension {
		ext := gophper.NewExtension("app")
		ext.Const("LIMIT", limit)
		if _, ok := value.(int); ok {
			ext.Func("value", func() int { return 1 })
		} else {
			ext.Func("value", func() string { return "s" })
		}
		base := ext.Class[extensionCounter]("Base").Open().Const("NAME", fmt.Sprint(limit))
		base.Constructor(func() *extensionCounter { return &extensionCounter{limit} })
		base.Property("size", func(c *extensionCounter) int { return c.n })
		return ext
	}
	for range 2 {
		for _, tt := range []struct {
			ext  *gophper.Extension
			want string
		}{{define(1, 1), "int 1 1 1"}, {define("s", 1), "string 1 1 1"}, {define(1, 2), "int 2 2 2"}} {
			for _, noWorkers := range []bool{true, false} {
				engine, err := gophper.NewEngine(context.Background(), gophper.EngineConfig{})
				if err != nil {
					t.Fatal(err)
				}
				own, err := server.NewHTTPHandler(engine, server.HTTPConfig{Root: root, PHPConfig: server.PHPConfig{
					TempDir: t.TempDir(), OpcacheDir: cache, NoWorkers: noWorkers, ErrorLog: io.Discard, Extensions: []*gophper.Extension{tt.ext},
				}})
				if err != nil {
					t.Fatal(err)
				}
				for range 3 {
					if code, body := extensionGet(context.Background(), own, "/"); code != 200 || body != tt.want {
						t.Errorf("%d %q, want %q", code, body, tt.want)
					}
				}
				_ = own.Close()
				_ = engine.Close(context.Background())
			}
		}
	}
}

// A mistake in the definitions stops the server from starting.
func TestExtensionConfigErrors(t *testing.T) {
	bad := gophper.NewExtension("bad")
	bad.Func("f", func(chan int) {}).Params("c")
	clash := gophper.NewExtension("clash")
	clash.Func("strlen", func() {})
	engine, err := gophper.NewEngine(context.Background(), gophper.EngineConfig{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = engine.Close(context.Background()) }()
	for want, ext := range map[string]*gophper.Extension{"chan int has no PHP type": bad, "function strlen: PHP already has a function": clash} {
		for _, noWorkers := range []bool{false, true} {
			_, err := server.NewHTTPHandler(engine, server.HTTPConfig{Root: t.TempDir(), PHPConfig: server.PHPConfig{
				TempDir: t.TempDir(), OpcacheDir: t.TempDir(), ErrorLog: io.Discard, Extensions: []*gophper.Extension{ext}, NoWorkers: noWorkers,
			}})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("want %q, got %v", want, err)
			}
		}
	}
}

func TestExtensionFastCGI(t *testing.T) {
	var released atomic.Int64
	ext := gophper.NewExtension("app")
	ext.Class[extensionCounter]("Counter").OnRelease(func(*extensionCounter) { released.Add(1) }).
		Constructor(func() *extensionCounter { return &extensionCounter{} })
	ext.Func("alive", func(ctx context.Context) bool { return ctx.Err() == nil })
	addr, root := startFastCGIScripts(t, map[string]string{"ext.php": `<?php $c = new Counter; var_dump(alive());`}, func(c *server.FastCGIConfig) {
		c.Extensions = []*gophper.Extension{ext}
	})
	c := dialFastCGI(t, addr)
	for range 3 {
		res, err := c.do(1, true, nginxFastCGIParams(root, "GET", "/ext.php", nil), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res.Body, "bool(true)") {
			t.Errorf("%+v", res)
		}
	}
	extensionEventually(t, "3 released", func() bool { return released.Load() == 3 })
}

// PHP saves the session after everything else. What its handler gives Go must
// not reach the next request of the worker.
func TestExtensionSessionHandler(t *testing.T) {
	for name, mode := range extensionModes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var released atomic.Int64
			ext := gophper.NewExtension("app")
			counter := ext.Class[extensionCounter]("Counter").Open().OnRelease(func(*extensionCounter) { released.Add(1) })
			counter.Constructor(func() *extensionCounter { return &extensionCounter{} })
			counter.Method("inc", func(c *extensionCounter) int { c.n++; return c.n })
			ext.Enum[extensionUnit]("Unit").Case("A", "a").Case("B", "b")
			ext.Func("unit", func(u extensionUnit) string { return string(u) }).Params("u = Unit::B")
			ext.Func("take", func(any) {}).Params("v")
			ext.Func("run", func(f func() (any, error)) (any, error) { return f() }).Params("f")
			const start = `ob_start(); class D { function __destruct() { %s } }
				ini_set("session.use_cookies", 0);
				session_set_save_handler(fn ($p, $n) => true, fn () => true, fn ($i) => "", function ($i, $d) { %s; return true; }, fn ($i) => true, fn ($m) => 0);
				session_id("abc"); session_start(); $_SESSION["a"] = 1; ob_end_clean(); echo "s";`
			h := extensionHandler(t, map[string]string{
				"ok.php": `class M extends Counter { public $k = 1; } $m = new M; $m->inc(); $a = [];
					for ($i = 0; $i < 3000; $i++) $a[] = (object) ["i" => $i];
					echo "ok ", $m->inc(), unit(), run(fn () => 7), json_encode($a[2999]);`,
				"take.php":  fmt.Sprintf(start, "", `take(new D)`),
				"dtor.php":  fmt.Sprintf(start, `take(new D2); unit();`, `take(new D)`) + ` class D2 { function __destruct() { unit(); } }`,
				"many.php":  fmt.Sprintf(start, `run(fn () => unit());`, `for ($i = 0; $i < 3000; $i++) { $l[] = new ArrayObject; } take($l); take(new Counter); unit()`),
				"throw.php": fmt.Sprintf(start, "", `take(new D); throw new Exception("no")`),
			}, func(c *server.PHPConfig) { mode(c); c.Concurrency = 1 }, ext)
			counters := int64(0)
			for range 3 {
				for _, script := range []string{"take", "dtor", "many", "throw"} {
					if code, body := extensionGet(context.Background(), h, "/"+script+".php"); !strings.HasPrefix(body, "s") || code != 200 {
						t.Errorf("%s: %d %q", script, code, body)
					}
					if code, body := extensionGet(context.Background(), h, "/ok.php"); code != 200 || body != `ok 2b7{"i":2999}` {
						t.Errorf("after %s: %d %q", script, code, body)
					}
					counters++
				}
				counters++ // the one of many.php
			}
			extensionEventually(t, "all released", func() bool { return released.Load() == counters })
		})
	}
}

// A panic of OnRelease fails its request. The server goes on.
func TestExtensionReleasePanics(t *testing.T) {
	for name, mode := range extensionModes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ext := gophper.NewExtension("app")
			ext.Class[extensionCounter]("Counter").OnRelease(func(*extensionCounter) { panic("release") }).
				Constructor(func() *extensionCounter { return &extensionCounter{} })
			h := extensionHandler(t, map[string]string{
				"two.php": `$a = new Counter; $b = new Counter; $a = null; echo "never";`,
				"end.php": `$a = new Counter; $b = new Counter; echo "x";`,
				"ok.php":  `echo "ok";`,
			}, func(c *server.PHPConfig) { mode(c); c.Concurrency = 1 }, ext)
			for range 3 {
				if code, body := extensionGet(context.Background(), h, "/two.php"); code < 500 {
					t.Errorf("%d %q", code, body)
				}
				extensionGet(context.Background(), h, "/end.php") // The response may be out already.
				if code, body := extensionGet(context.Background(), h, "/ok.php"); code != 200 || body != "ok" {
					t.Errorf("after it: %d %q", code, body)
				}
			}
		})
	}
}

type (
	extensionShape       interface{ Area() int }
	extensionShapeObject struct{ o *gophper.Object }
)

func (extensionShapeObject) Area() int { return 1 }

// Go's garbage collector may find the objects of a request long after it,
// while the worker serves another.
func TestExtensionLateCleanup(t *testing.T) {
	ext := gophper.NewExtension("app")
	shape := ext.Interface[extensionShape]("Shape").Adapt(func(o *gophper.Object) extensionShape { return extensionShapeObject{o} })
	shape.Method("area", extensionShape.Area)
	ext.Func("area", func(s extensionShape) extensionShape { return s }).Params("s")
	ext.Func("gc", runtime.GC)
	h := extensionHandler(t, map[string]string{
		"make.php": `class C implements Shape { function area(): int { return 1; } } $l = []; for ($i = 0; $i < 200; $i++) { $l[] = area(new C); } echo count($l);`,
		"gc.php":   `gc(); class C implements Shape { function area(): int { return 1; } } $c = new C; gc(); echo area($c) === $c ? "same" : "another";`,
	}, func(c *server.PHPConfig) { c.Concurrency = 1 }, ext)
	for range 20 {
		if code, body := extensionGet(context.Background(), h, "/make.php"); code != 200 || body != "200" {
			t.Fatalf("%d %q", code, body)
		}
		if code, body := extensionGet(context.Background(), h, "/gc.php"); code != 200 || body != "same" {
			t.Fatalf("%d %q", code, body)
		}
	}
}

type extensionUnit string
