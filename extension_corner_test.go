//declscope:namespace extension

package gophper_test

import (
	"context"
	"errors"
	"iter"
	"strings"
	"testing"

	"github.com/mpyw/gophper"
)

type extensionBox struct {
	V     any `php:"v"`
	calls int
}

// extensionCornerExtension has the simplest thing of each kind, for PHP to use in
// every place it can.
func extensionCornerExtension() *gophper.Extension {
	ext := gophper.NewExtension("corner")
	box := ext.Class[extensionBox]("Box").Open().WritableFields("v")
	box.Constructor(func(v any) *extensionBox { return &extensionBox{V: v} }).Params("v = null")
	box.Method("run", func(b *extensionBox, f func(any) (any, error)) (any, error) { return f(b.V) }).Params("f")
	box.Method("add", func(b *extensionBox, a, c int) int { b.calls++; return a + c + b.calls - 1 }).Params("a", "c = 10")
	box.Static("of", func(v any) *extensionBox { return &extensionBox{V: v} }).Params("v").Returns("Box")
	box.Method("__toString", func(b *extensionBox) string { return "box" })
	ext.Func("run", func(f func() (any, error)) (any, error) { return f() }).Params("f")
	ext.Func("each", func(in iter.Seq[any], f func(any) error) error {
		for v := range in {
			if err := f(v); err != nil {
				return err
			}
		}
		return nil
	}).Params("in", "f")
	ext.Func("count_up", func(n int) iter.Seq[int] {
		return func(yield func(int) bool) {
			for i := range n {
				if !yield(i) {
					return
				}
			}
		}
	}).Params("n")
	ext.Func("compare", func() func(a, b int) int { return func(a, b int) int { return b - a } })
	ext.Func("upper", func() func(string, int) string { return func(s string, _ int) string { return strings.ToUpper(s) } })
	ext.Func("loader", func() func(context.Context, string) error {
		return func(ctx context.Context, class string) error {
			_, err := gophper.Call(ctx, "define_it", class)
			return err
		}
	})
	ext.Func("handler", func() func(context.Context, int, string, ...any) error {
		return func(_ context.Context, _ int, message string, _ ...any) error {
			return errors.New("handled " + message)
		}
	})
	ext.Func("old", func() int { return 1 }).Deprecated("use new")
	return ext
}

func TestExtensionCorners(t *testing.T) {
	for name, opts := range map[string][]string{
		"plain":   nil,
		"opcache": {"-d", "opcache.enable_cli=1", "-d", "opcache.optimization_level=0x7FFFFFFF"},
		"asserts": {"-d", "opcache.enable_cli=1", "-d", "opcache.protect_memory=1", "-d", "zend.assertions=1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			extensionCornerCheck(t, opts)
		})
	}
}

func extensionCornerCheck(t *testing.T, args []string) {
	extensionCheckWith(t, gophper.Options{Args: args, FS: gophper.NewFSConfig().WithDirMount(t.TempDir(), "/tmp")}, `
		function define_it($c) { eval("class $c {}"); }
		interface HasV { public mixed $v { get; } }
		class Sub extends Box implements HasV { public int $extra = 1; public function add(int $a, int $c = 1): int { return parent::add($a, $c) * 100; } }
		#[Attribute] class Attr { function __construct(public $x) {} }
		class UsesConst { const B = 3; public function __construct(private Box $b = new Box(5)) {} function v() { return $this->b->v; } }
		function capture(callable $f) { ob_start(); $f(); return ob_get_clean(); }
	`, []extensionCase{
		// Calls of every form.
		{`(new Box)->add(c: 1, a: 2)`, `3`},
		{`(new Box)->add(...)(1)`, `11`},
		{`array_map([new Box, "add"], [1, 2], [1, 1])`, `[2,4]`},
		{`call_user_func_array([new Box, "add"], ["c" => 3, "a" => 4])`, `7`},
		{`Box::of(...)(3)->v`, `3`},
		{`array_map(Box::of(...), [1])[0]->v`, `1`},
		{`array_map("Box::of", [1])[0]->v`, `1`},
		{`(new ReflectionMethod("Box", "add"))->invoke(new Box, 1, 2)`, `3`},
		{`(new ReflectionMethod("Box", "add"))->invokeArgs(new Box, ["a" => 1])`, `11`},
		{`(new ReflectionClass("Box"))->newInstance(4)->v`, `4`},
		{`(new ReflectionClass("Box"))->newLazyGhost(fn ($b) => $b->__construct(1))`, `Error: Cannot make instance of internal class lazy: Box is internal`},
		{`(new Sub)->add(1)`, `200`},
		{`(new Sub)->add(...)(1, 2)`, `300`},
		{`(new UsesConst)->v()`, `5`},
		{`(new Box)->nope()`, `Error: Call to undefined method Box::nope()`},
		{`Box::add(1)`, `Error: Non-static method Box::add() cannot be called statically`},
		{`(new Box)->add(b: 1)`, `Error: Unknown named parameter $b`},
		{`(new Box)->add(1, a: 1)`, `Error: Named parameter $a overwrites previous argument`},
		{`run(run(...))`, `ArgumentCountError: Too few arguments to function run(), 0 passed and exactly 1 expected`},
		{`(clone new Sub)`, `Error: Trying to clone an uncloneable object of class Sub`},

		// Functions that PHP calls back.
		{`$a = [1, 3, 2]; usort($a, compare()); return $a`, `[3,2,1]`},
		{`(function () { ob_start(upper(...)()); echo "abc"; return ob_get_flush(); })()`, "ABC\"abc\""},
		{`spl_autoload_register($l = loader()); $r = class_exists("Made\\Up") ? 1 : (new LoadedNow)::class; spl_autoload_unregister($l); return $r`, `ParseError: syntax error, unexpected namespaced name "Made\Up", expecting identifier`},
		{`spl_autoload_functions()[0] instanceof Closure`, `true`},
		{`new LoadedLater`, `{}`},
		{`spl_autoload_unregister(spl_autoload_functions()[0])`, `true`},
		{`set_error_handler(handler()); try { return $undefined; } finally { restore_error_handler(); }`, `RuntimeException: handled Undefined variable $undefined`},
		{`set_error_handler(fn ($n, $m) => throw new ErrorException($m)); try { return old(); } finally { restore_error_handler(); }`, `ErrorException: Function old() is deprecated, use new`},
		{`@old()`, `1`},
		{`iterator_apply($i = new ArrayIterator([1, 2]), run(...), [fn () => true])`, `2`},
		{`array_filter([1, 0], (new Box)->run(...))`, `TypeError: Box::run(): Argument #1 ($f) must be of type callable, int given`},

		// Iterators in every place for one.
		{`[...count_up(3)]`, `[0,1,2]`},
		{`(function () { yield from count_up(2); yield 5; })()->current()`, `0`},
		{`iterator_to_array((function () { yield from count_up(2); })())`, `[0,1]`},
		{`iterator_to_array(new LimitIterator(count_up(9), 2, 2), false)`, `[2,3]`},
		{`iterator_count(new CachingIterator(count_up(4)))`, `4`},
		{`each(count_up(2), function ($v) { if ($v) throw new Exception("at $v"); })`, `Exception: at 1`},
		{`each((function () { yield 1; throw new Exception("gen"); })(), fn () => 1)`, `Exception: gen`},
		{`foreach (count_up(2) as &$v) {}`, `Error: An iterator cannot be used with foreach by reference`},
		{`$i = count_up(2); each($i, function () use ($i) { $i->next(); })`, `null`},

		// Values as PHP shows and compares them.
		{`preg_replace("/#\\d+/", "#n", capture(fn () => var_dump(new Box(1))))`, "\"object(Box)#n (1) {\\n  [\\\"v\\\"]=>\\n  int(1)\\n}\\n\""},
		{`print_r(new Sub("x"), true)`, `"Sub Object\n(\n    [extra] => 1\n    [v] => x\n)\n"`},
		{`var_export(new Box([1]), true)`, `"\\Box::__set_state(array(\n   'v' => \n  array (\n    0 => 1,\n  ),\n))"`},
		{`get_object_vars(new Sub(2))`, `{"extra":1,"v":2}`},
		{`$v = []; foreach (new Sub(2) as $k => $x) { $v[$k] = $x; } return $v`, `{"v":2,"extra":1}`},
		{`$a = new Box(1); $b = $a; return [$a == $b, $a === $b, in_array($a, [$b], true)]`, `[true,true,true]`},
		{`(string) new Box . strlen(new Box)`, `"box3"`},
		{`(bool) new Box`, `true`},
		{`[isset((new Box)->v), isset((new Box(1))->v), isset((new Box)->nope), empty((new Box(0))->v), (new Box)->v ?? "d"]`, `[false,true,false,true,"d"]`},
		{`serialize(new Box)`, `Exception: Serialization of 'Box' is not allowed`},
		{`$w = new WeakMap; $b = new Box; $w[$b] = 1; unset($b); return count($w)`, `0`},
		{`$s = new SplObjectStorage; $b = new Box; $s[$b] = 1; return isset($s[$b])`, `true`},
		{`$b = new Box; $b->v = $b; return $b->v === $b`, `true`},
		{`$b = new Box(1); $b->v++; $b->v .= "x"; $b->v ??= 5; return $b->v`, `"2x"`},
		{`$b = new Box([1]); $c = $b->v; $c[] = 2; return $b->v`, `[1]`},
		{`(new Sub(1))->v`, `1`},

		// Deep and wide.
		{`$f = fn ($n) => $n ? run(fn () => $f($n - 1)) : "end"; $f = function ($n) use (&$f) { return $n ? run(fn () => $f($n - 1)) : "end"; }; return $f(50)`, `"end"`},
		{`$f = function () use (&$f) { return run($f); }; $f()`, `Error: Maximum call stack size of 8339456 bytes (zend.max_allowed_stack_size - zend.reserved_stack_size) reached. Infinite recursion?`},
		{`strlen(run(fn () => str_repeat("x", 20000000)))`, `20000000`},
		{`count(run(fn () => range(1, 200000)))`, `200000`},
	}, extensionCornerExtension())
}

// Limits of PHP that a Go function meets end PHP as they do anywhere, and
// Go gets its values back.
func TestExtensionLimits(t *testing.T) {
	released := 0
	ext := gophper.NewExtension("limits")
	box := ext.Class[extensionBox]("Box").OnRelease(func(*extensionBox) { released++ })
	box.Constructor(func() *extensionBox { return &extensionBox{} })
	ext.Func("huge", func(n int) string { return strings.Repeat("x", n) }).Params("n")
	ext.Func("many", func(n int) []int { return make([]int, n) }).Params("n")
	ext.Func("size_of", func(v any) bool { return v != nil }).Params("v")
	ext.Func("ask_big", func(ctx context.Context) error {
		_, err := gophper.Call(ctx, "strlen", strings.Repeat("x", 20000000))
		if !errors.Is(err, gophper.ErrExiting) {
			t.Errorf("Go got %v", err)
		}
		return err
	})
	ext.Func("size", func(s string) int { return len(s) }).Params("s")
	ext.Func("run", func(f func() (any, error)) (any, error) { return f() }).Params("f")
	for _, tt := range []struct {
		code, want string
		exit       int
	}{
		{`huge(20000000);`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`many(2000000);`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`run(fn () => str_repeat("x", 20000000));`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`run(fn () => huge(20000000));`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`$a = range(1, 1000); $b = array_fill(0, 1000, $a); size_of($b);`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`try { huge(20000000); } catch (Throwable) { echo "caught"; } finally { echo "finally"; }`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`ask_big();`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`run(fn () => size(str_repeat("x", 5000000)));`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`echo function_exists("many2") ? 1 : 2, size("abc"), "never" === 1;`, "23", 0},
		{`register_shutdown_function(function () { echo "then ", size("ab"); }); huge(20000000);`, "then 2", 255},
		{`register_shutdown_function(function () { echo "then"; huge(20000000); }); huge(20000000);`, "then", 255},
		{`register_shutdown_function(fn () => many(2000000)); register_shutdown_function(function () { echo "last ", size("ab"); }); huge(20000000);`, "Allowed memory size", 255},
		{`set_error_handler(fn () => huge(20000000)); echo $undefined;`, "Allowed memory size of 8388608 bytes exhausted", 255},
		{`ob_start(fn ($s) => huge(20000000)); echo "x"; ob_end_flush();`, "Allowed memory size of 8388608 bytes exhausted", 255},
	} {
		released = 0
		var out strings.Builder
		exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
			Args: []string{"-d", "memory_limit=8M", "-d", "error_log=/dev/null", "-r", "$b = new Box; " + tt.code}, Stdout: &out, Extensions: []*gophper.Extension{ext},
		})
		if err != nil || exit != tt.exit || !strings.Contains(out.String(), tt.want) || released != 1 {
			t.Errorf("%s: exit %d, %v, released %d, %q", tt.code, exit, err, released, out.String())
		}
	}
	for _, setting := range []string{"disable_functions=huge,many"} {
		var out strings.Builder
		exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
			Args: []string{"-d", setting, "-r", `var_dump(function_exists("huge")); echo size("abc");`}, Stdout: &out, Extensions: []*gophper.Extension{ext},
		})
		if err != nil || exit != 0 || out.String() != "bool(false)\n3" {
			t.Errorf("%s: exit %d, %v, %q", setting, exit, err, out.String())
		}
	}
}
