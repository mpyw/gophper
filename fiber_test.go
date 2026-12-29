package gophper_test

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper"
)

func TestFiber(t *testing.T) {
	for _, tt := range []struct{ name, code, want string }{
		{"values both ways", `$f = new Fiber(function ($a) { $b = Fiber::suspend($a + 1); return $b * 2; }); echo $f->start(1), ' '; $f->resume(5); echo $f->getReturn();`, "2 10"},
		{"an exception in and out", `$f = new Fiber(function () { try { Fiber::suspend(); } catch (Exception $e) { throw new LogicException($e->getMessage() . '!'); } });
			$f->start(); try { $f->throw(new Exception('in')); } catch (LogicException $e) { echo $e->getMessage(); }`, "in!"},
		{"nested", `$f = new Fiber(function () { $g = new Fiber(function () { echo 1; Fiber::suspend(); echo 3; }); $g->start(); echo 2; Fiber::suspend(); $g->resume(); echo 4; }); $f->start(); echo '-'; $f->resume();`, "12-34"},
		{"resumed from another fiber", `$a = new Fiber(function () { echo 1; Fiber::suspend(); echo 3; }); $a->start(); echo 2; (new Fiber(fn () => $a->resume()))->start(); echo 4;`, "1234"},
		{"in turns", `$fs = []; foreach (range(0, 2) as $i) { $fs[] = $f = new Fiber(function () use ($i) { for ($n = 0; $n < 3; $n++) { echo $i; Fiber::suspend(); } }); $f->start(); }
			for ($r = 0; $r < 3; $r++) foreach ($fs as $f) $f->resume(); echo $fs[0]->isTerminated() ? 'done' : '';`, "012012012done"},
		{"through an internal function", `$f = new Fiber(fn () => array_map(fn ($x) => Fiber::suspend($x) ?? $x, [1, 2])); $f->start(); $f->resume(7); $f->resume(8); echo json_encode($f->getReturn());`, "[7,8]"},
		{"in a generator", `$f = new Fiber(function () { foreach ((function () { yield Fiber::suspend(1); yield 5; })() as $v) echo $v; }); $f->start(); $f->resume(4);`, "45"},
		{"left suspended", `$f = new Fiber(function () { try { Fiber::suspend(); } finally { echo 'finally'; } }); $f->start(); unset($f); gc_collect_cycles(); echo ' end';`, "finally end"},
		{"left suspended at the end", `$f = new Fiber(function () { try { Fiber::suspend(); } finally { echo 'finally'; } }); $f->start(); echo 'end ';`, "end finally"},
		{"exit inside", `register_shutdown_function(function () { echo ' shutdown'; }); (new Fiber(function () { echo 'in'; exit(0); }))->start(); echo 'never';`, "in shutdown"},
		{"many", `$n = 0; for ($i = 0; $i < 20000; $i++) { $f = new Fiber(function () use (&$n) { Fiber::suspend(); $n++; }); $f->start(); $f->resume(); } echo $n;`, "20000"},
		{"many at once", `$fs = []; for ($i = 0; $i < 1000; $i++) { $fs[$i] = new Fiber(fn () => Fiber::suspend($i) + $i); $fs[$i]->start(); } $s = 0; foreach ($fs as $f) { $f->resume(1); $s += $f->getReturn(); } echo $s;`, "500500"},
		{"endless recursion", `$f = new Fiber(function () { $r = function () use (&$r) { return array_map($r, [1]); }; try { $r(); } catch (Error $e) { echo substr($e->getMessage(), 0, 26); } }); $f->start();`, "Maximum call stack size of"},
		{"an open transaction of output buffers", `$f = new Fiber(function () { ob_start(); echo 'x'; Fiber::suspend(); echo strrev(ob_get_clean() . 'y'); }); $f->start(); $f->resume();`, "yx"},
		{"a regular expression callback", `$f = new Fiber(fn () => preg_replace_callback('/\d/', fn ($m) => Fiber::suspend($m[0]), 'a1b2')); $f->start(); $f->resume('x'); $f->resume('y'); echo $f->getReturn();`, "axby"},
	} {
		if got, code := runPHP(t, tt.code); got != tt.want || code != 0 {
			t.Errorf("%s: %q (exit %d), want %q", tt.name, got, code, tt.want)
		}
	}
}

// TestFiberFatal ends the run inside a fiber, with others left suspended.
func TestFiberFatal(t *testing.T) {
	const left = `$a = new Fiber(function () { Fiber::suspend(); }); $a->start(); `
	before := runtime.NumGoroutine()
	for _, tt := range []struct {
		name, code, want string
		exit             int
	}{
		{"fatal", `(new Fiber(function () { undefined_fn(); }))->start();`, "undefined function", 255},
		{"memory", `ini_set('memory_limit', '16M'); (new Fiber(function () { str_repeat('x', 1 << 26); }))->start();`, "Allowed memory size", 255},
		{"timeout", `set_time_limit(1); (new Fiber(function () { while (true); }))->start();`, "Maximum execution time", 255},
	} {
		out, code := runPHP(t, left+tt.code)
		if code != tt.exit || !strings.Contains(out, tt.want) {
			t.Errorf("%s: exit %d, %s", tt.name, code, out)
		}
	}
	// A nesting that PHP does not check, freed inside a fiber. It must not
	// write past the fiber's stack.
	var out bytes.Buffer
	_, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{Stdout: &out, Stderr: &out, Args: []string{"-r", left +
		`(new Fiber(function () { $a = []; for ($i = 0; $i < 1000000; $i++) $a = [$a]; $a = null; echo 'freed'; }))->start();`}})
	if err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Errorf("deep: %v, %s", err, out.String())
	}
	for i := 0; runtime.NumGoroutine() > before+2; i++ {
		if i > 100 {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestFiberCanceled cancels a run whose fiber waits in the host.
func TestFiberCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err := newTestEngine(t).RunCLI(ctx, gophper.Options{Args: []string{"-r", `(new Fiber(function () { while (true) usleep(1000); }))->start();`}})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%v", err)
	}
}

// TestFiberLockedThread runs PHP on a goroutine tied to its thread, as a
// program with a GUI may.
func TestFiberLockedThread(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	got, code := runPHP(t, `$a = new Fiber(function () { echo 1; Fiber::suspend(); echo 3; }); $a->start(); echo 2; (new Fiber(function () use ($a) { $b = new Fiber(fn () => $a->resume()); $b->start(); echo 4; }))->start();`)
	if got != "1234" || code != 0 {
		t.Errorf("%q (exit %d)", got, code)
	}
}

// TestFiberGoFunctions suspends a fiber in a callback of a Go function, and
// lets the functions end in another order than they started.
func TestFiberGoFunctions(t *testing.T) {
	ext := gophper.NewExtension("fibers")
	ext.Func("go_twice", func(ctx context.Context, f func(context.Context, string) (string, error), s string) (string, error) {
		a, err := f(ctx, s+"1")
		if err != nil {
			return "", err
		}
		b, err := f(ctx, s+"2")
		return a + b, err
	}).Params("f", "s")
	e := newTestEngine(t)
	for _, tt := range []struct{ name, code, want string }{
		{"first in, first out", `$run = fn ($s) => new Fiber(fn () => go_twice(fn ($x) => Fiber::suspend($x), $s));
			$a = $run('a'); $b = $run('b'); echo $a->start(), $b->start(), $a->resume('A'), $b->resume('B'); $a->resume('C'); echo ' ', $a->getReturn(), go_twice(fn ($x) => $x, 'm'); $b->resume('D'); echo $b->getReturn();`, "a1b1a2b2 ACm1m2BD"},
		{"left suspended", `$a = new Fiber(fn () => go_twice(function ($x) { try { return Fiber::suspend($x); } finally { echo 'finally '; } }, 'a')); echo $a->start(), ' '; unset($a); gc_collect_cycles(); echo go_twice(fn ($x) => $x, 'm');`, "a1 finally m1m2"},
		{"started inside", `echo go_twice(function ($x) { $f = new Fiber(fn () => Fiber::suspend() . $x); $f->start(); $f->resume('<'); return $f->getReturn(); }, 'a');`, "<a1<a2"},
	} {
		if got := extensionRun(t, e, tt.code, ext); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func BenchmarkFiberSwitch(b *testing.B) {
	e, err := gophper.NewEngine(context.Background(), gophper.EngineConfig{})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = e.Close(context.Background()) }() // Nothing runs any more.
	var out bytes.Buffer
	_, err = e.RunCLI(context.Background(), gophper.Options{Stdout: &out, Args: []string{"-r",
		`$f = new Fiber(function () { while (true) Fiber::suspend(); }); $f->start(); $t = hrtime(true); for ($i = 0; $i < 1000000; $i++) $f->resume(); echo (hrtime(true) - $t) / 1000000;`}})
	b.Log(out.String(), "ns for a resume and a suspend", err)
}
