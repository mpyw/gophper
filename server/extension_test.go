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
