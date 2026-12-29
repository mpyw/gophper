//declscope:namespace extension

package gophper_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mpyw/gophper"
)

func TestExtensionCallbacks(t *testing.T) {
	ext := gophper.NewExtension("callbacks")
	ext.Func("map_all", func(in []string, fn func(string) (string, error)) ([]string, error) {
		out := make([]string, len(in))
		for i, s := range in {
			var err error
			if out[i], err = fn(s); err != nil {
				return nil, err
			}
		}
		return out, nil
	}).Params("in", "fn")
	ext.Func("maybe", func(fn func() error) bool { return fn != nil }).Params("fn = null")
	ext.Func("twice", func(ctx context.Context, fn func(context.Context, int, ...int) (int, error)) (int, error) {
		n, err := fn(ctx, 1)
		if err != nil {
			return 0, err
		}
		return fn(ctx, n, 1, 2, 3)
	}).Params("fn")
	ext.Func("other_ctx", func(fn func(context.Context) error) error { return fn(context.Background()) }).Params("fn")
	ext.Func("swallow", func(fn func() error) string {
		if err := fn(); err != nil {
			return "go: " + err.Error()
		}
		return "ok"
	}).Params("fn")
	ext.Func("wrap", func(fn func() error) error {
		if err := fn(); err != nil {
			return fmt.Errorf("wrapped: %w", err)
		}
		return nil
	}).Params("fn")
	ext.Func("replace", func(fn func() error) error { return errors.Join(gophper.Throw("LogicException", "mine"), fn()) }).Params("fn")
	ext.Func("rethrow", func(fn func() error) error { return fn() }).Params("fn")
	ext.Func("caught", func(ctx context.Context, fn func() error) ([]any, error) {
		x, ok := errors.AsType[*gophper.Exception](fn())
		if !ok {
			return nil, errors.New("not an exception")
		}
		code, err := x.Object().Call(ctx, "getCode")
		return []any{x.Object().Class(), x.Error(), code, x.Object()}, err
	}).Params("fn")
	ext.Func("bool", func(fn func() (bool, error)) (bool, error) { return fn() }).Params("fn")
	ext.Func("ints", func(fn func() ([]int, error)) ([]int, error) { return fn() }).Params("fn")
	ext.Func("anything", func(fn func(any) (any, error), v any) (any, error) { return fn(v) }).Params("fn", "v")
	ext.Func("adder", func(n int) func(int) int { return func(m int) int { return n + m } }).Params("n")
	ext.Func("joiner", func(sep string) func(context.Context, ...string) (string, error) {
		return func(ctx context.Context, s ...string) (string, error) {
			if len(s) == 0 {
				return "", gophper.Throw("LengthException", "nothing")
			}
			return strings.Join(s, sep), ctx.Err()
		}
	}).Params("sep")
	ext.Func("no_func", func() func() { return nil })
	ext.Func("maybe_func", func() func() { return nil }).Returns("?Closure")
	ext.Func("any_func", func() any { return func(a any) any { return a } })
	ext.Func("compose", func(f, g func(int) (int, error)) func(int) (int, error) {
		return func(n int) (int, error) {
			n, err := f(n)
			if err != nil {
				return 0, err
			}
			return g(n)
		}
	}).Params("f", "g")
	var saved func(int) (int, error)
	ext.Func("save", func(f func(int) (int, error)) { saved = f }).Params("f")
	ext.Func("saved", func(n int) (int, error) { return saved(n) }).Params("n")
	extensionCheck(t, `
		class K { private int $k = 3; private function hidden(string $s) { return $s . $this->k; }
			function run() { return map_all(["a"], [$this, "hidden"]); } static function up(string $s) { return strtoupper($s); } }
		class Child extends K { static function up(string $s) { return map_all([$s], "parent::up")[0] . "!"; } }
	`, []extensionCase{
		{`map_all(["a", "b"], "strtoupper")`, `["A","B"]`},
		{`map_all(["a", "b"], fn ($s) => $s . $s)`, `["aa","bb"]`},
		{`map_all(["a"], ["K", "up"])`, `["A"]`},
		{`map_all(["a"], "K::up")`, `["A"]`},
		{`map_all(["a"], strrev(...))`, `["a"]`},
		{`(new K)->run()`, `["a3"]`},
		{`map_all(["a"], "nope")`, `TypeError: map_all(): Argument #2 ($fn) must be of type callable, string given`},
		{`map_all(["a"], fn ($s) => 5)`, `["5"]`},
		{`map_all(["a"], fn ($s) => [])`, `TypeError: The callback must return string, array returned`},
		{`map_all(["a"], fn ($s) => null)`, `TypeError: The callback must return string, null returned`},
		{`map_all(["a"], fn (int $s) => "x")`, `TypeError: {closure:{closure:Standard input code:37}:37}(): Argument #1 ($s) must be of type int, string given`},
		{`map_all(["a", "b"], function ($s) { throw new DomainException("no $s", 5); })`, `DomainException: no a`},
		{`map_all(["a"], fn ($s) => implode(",", map_all([$s, "z"], "strtoupper")))`, `["A,Z"]`},
		{`[maybe(), maybe(null), maybe(fn () => 1)]`, `[false,false,true]`},
		{`twice(fn (int ...$n) => array_sum($n))`, `7`},
		{`other_ctx(fn () => 1)`, `RuntimeException: gophper: PHP can be used only while it waits for a Go function of the same request`},
		{`swallow(function () { throw new Error("e"); })`, `"go: e"`},
		{`swallow(fn () => 1)`, `"ok"`},
		{`wrap(function () { throw new DomainException("inner"); })`, `RuntimeException: wrapped: inner <- DomainException: inner`},
		{`replace(function () { throw new DomainException("inner", 1, new Exception("root")); })`, "LogicException: mine\ninner <- DomainException: inner <- Exception: root"},
		{`$x = new DomainException("same"); try { rethrow(function () use ($x) { throw $x; }); } catch (Exception $e) { return $e === $x; }`, `true`},
		{`$x = new DomainException("m", 7); $r = caught(function () use ($x) { throw $x; }); return [$r[0], $r[1], $r[2], $r[3] === $x]`, `["DomainException","m",7,true]`},
		{`bool(fn () => "yes")`, `true`},
		{`ints(fn () => [1, 2])`, `[1,2]`},
		{`ints(fn () => [1, "2"])`, `TypeError: The value the callback returned[1] must be of type int, string given`},
		{`ints(fn () => ["a" => 1])`, `ValueError: The value the callback returned must be a list`},
		{`anything(fn ($v) => $v, [1, ["a" => 1.5], null])`, `[1,{"a":1.5},null]`},
		{`$o = new stdClass; return anything(fn ($v) => $v, $o) === $o`, `true`},
		{`$f = fn () => 1; return anything(fn ($v) => $v, $f) === $f`, `true`},

		// Functions of Go.
		{`adder(3)(4)`, `7`},
		{`adder(3) instanceof Closure`, `true`},
		{`adder(3)("x")`, `TypeError: Gophper\Function::{closure}(): Argument #1 ($arg1) must be of type int, string given`},
		{`adder(3)()`, `ArgumentCountError: Too few arguments to function Gophper\Function::{closure}(), 0 passed and exactly 1 expected`},
		{`array_map(adder(10), [1, 2])`, `[11,12]`},
		{`map_all(["1"], adder(1))`, `["2"]`},
		{`joiner("-")("a", "b")`, `"a-b"`},
		{`joiner("-")()`, `LengthException: nothing`},
		{`no_func()`, `TypeError: no_func(): Return value must be of type Closure, null returned`},
		{`maybe_func()`, `null`},
		{`any_func()("x")`, `"x"`},
		{`sign(new ReflectionFunction(adder(1)))`, `"(int $arg1): int"`},
		{`sign(new ReflectionFunction(joiner("")))`, `"(string ...$arg1): string"`},
		{`sign(new ReflectionFunction("adder"))`, `"(int $n): Closure"`},
		{`(new ReflectionFunction("map_all"))->getDocComment()`, `"/**\n * @param list<string> $in\n * @param callable(string): string $fn\n * @return list<string>\n */"`},
		{`(new ReflectionFunction("adder"))->getDocComment()`, `"/**\n * @return Closure(int): int\n */"`},
		{`compose(adder(1), fn ($n) => $n * 2)(4)`, `10`},
		{`compose("intdiv", adder(1))(4)`, `ArgumentCountError: intdiv() expects exactly 2 arguments, 1 given`},
		{`save(fn ($n) => $n + 1); return saved(4)`, `5`},
		{`save(fn ($n) => $n + 1); gc_collect_cycles(); return saved(4)`, `5`},
		{`$f = adder(1); $g = clone $f; return $g(1)`, `2`},
		{`$f = adder(1); return @$f->call(new stdClass, 1)`, `null`},
	}, ext)
}

func TestExtensionCallPHP(t *testing.T) {
	ext := gophper.NewExtension("caller")
	ext.Func("call", func(ctx context.Context, f string, args ...any) (any, error) { return gophper.Call(ctx, f, args...) }).Params("f", "args")
	ext.Func("make", func(ctx context.Context, class string, args ...any) (any, error) {
		return gophper.New(ctx, class, args...)
	}).Params("class", "args")
	ext.Func("method", func(ctx context.Context, o *gophper.Object, name string, args ...any) (any, error) {
		return o.Call(ctx, name, args...)
	}).Params("o", "name", "args")
	ext.Func("get", func(ctx context.Context, o *gophper.Object, name string) (any, error) { return o.Get(ctx, name) }).Params("o", "name")
	ext.Func("set", func(ctx context.Context, o *gophper.Object, name string, v any) error { return o.Set(ctx, name, v) }).Params("o", "name", "v")
	ext.Func("class_of", func(o *gophper.Object) string { return o.Class() }).Params("o")
	ext.Func("same", func(a, b *gophper.Object) bool { return a == b }).Params("a", "b")
	ext.Func("maybe_object", func(o *gophper.Object) *gophper.Object { return o }).Params("?o")
	ext.Func("only_countable", func(ctx context.Context, o *gophper.Object) (any, error) { return o.Call(ctx, "count") }).Params("Countable $o")
	ext.Func("type_of", func(v any) string { return fmt.Sprintf("%T", v) }).Params("v")
	ext.Func("bad_arg", func(ctx context.Context) (any, error) { return gophper.Call(ctx, "strlen", make(chan int)) })
	ext.Func("no_ctx", func() error { _, err := gophper.Call(context.Background(), "time"); return err })
	ext.Func("parallel", func(ctx context.Context) (int, error) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		sum := 0
		var failed error
		for i := range 50 {
			wg.Go(func() {
				v, err := gophper.Call(ctx, "abs", -i)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					failed = err
					return
				}
				n, ok := v.(int64)
				if !ok {
					failed = fmt.Errorf("%T is not an int", v)
					return
				}
				sum += int(n)
			})
		}
		wg.Wait()
		return sum, failed
	})
	late := make(chan error, 1)
	ext.Func("late", func(ctx context.Context) {
		go func() {
			time.Sleep(20 * time.Millisecond)
			_, err := gophper.Call(ctx, "time")
			late <- err
		}()
	})
	ext.Func("wait_late", func() string { return (<-late).Error() })
	extensionCheck(t, `
		class P { public $a = 1; private $b = 2; public int $n = 3; public readonly int $ro; private function priv() {} static function st() { return "st"; }
			function __construct() { $this->ro = 1; } }
		class Magic { function __get($n) { return "got $n"; } function __call($n, $a) { return [$n, $a]; } function __set($n, $v) { echo "set $n "; } }
		class ThrowingCtor { function __construct() { throw new Exception("ctor"); } }
		function byref(&$x) { $x = 1; return $x; }
		function &refret() { static $x = [1]; return $x; }
		abstract class Abs {}
	`, []extensionCase{
		{`call("strtoupper", "a")`, `"A"`},
		{`call("str_replace", "a", "b", "aa")`, `"bb"`},
		{`call("nope")`, `Error: Call to undefined function nope()`},
		{`call("P::st")`, `"st"`},
		{`call("strlen")`, `ArgumentCountError: strlen() expects exactly 1 argument, 0 given`},
		{`call("strlen", [])`, `TypeError: strlen(): Argument #1 ($string) must be of type string, array given`},
		{`call("array_sum", [1, 2.5])`, `3.5`},
		{`call("refret")`, `[1]`},
		{`call("call", "call", "strrev", "ab")`, `"ba"`},
		{`make("DateInterval", "P1D")->d`, `1`},
		{`make("Nope")`, `Error: Class "Nope" not found`},
		{`make("Abs")`, `Error: Cannot instantiate abstract class Abs`},
		{`make("Countable")`, `Error: Cannot instantiate interface Countable`},
		{`make("ThrowingCtor")`, `Exception: ctor`},
		{`make("stdClass")`, `{}`},
		{`make("stdClass", 1)`, `Error: Class stdClass has no constructor to pass arguments to`},
		{`make("Closure")`, `Error: Instantiation of class Closure is not allowed`},
		{`method(new ArrayObject([1, 2]), "count")`, `2`},
		{`method(new P, "priv")`, `Error: Call to undefined method P::priv()`},
		{`method(new P, "nope")`, `Error: Call to undefined method P::nope()`},
		{`method(new P, "st")`, `"st"`},
		{`method(new Magic, "x", 1)`, `["x",[1]]`},
		{`get(new P, "a")`, `1`},
		{`get(new P, "b")`, `Error: Cannot access private property P::$b`},
		{`get(new Magic, "q")`, `"got q"`},
		{`$p = new P; set($p, "a", [1]); return $p->a`, `[1]`},
		{`$p = new P; set($p, "n", "x")`, `TypeError: Cannot assign string to property P::$n of type int`},
		{`$p = new P; set($p, "ro", 2)`, `Error: Cannot modify readonly property P::$ro`},
		{`$p = new stdClass; set($p, "dyn", $p); return $p->dyn === $p`, `true`},
		{`class_of(new P)`, `"P"`},
		{`class_of(fn () => 1)`, `"Closure"`},
		{`$p = new P; return [same($p, $p), same($p, new P)]`, `[true,false]`},
		{`[maybe_object(null), maybe_object($s) === $s]`, `[null,true]`},
		{`only_countable(new ArrayObject([1]))`, `1`},
		{`only_countable(new P)`, `TypeError: only_countable(): Argument #1 ($o) must be of type Countable, P given`},
		{`class_of(1)`, `TypeError: class_of(): Argument #1 ($o) must be of type object, int given`},
		{`array_map("type_of", [null, true, 1, 1.5, "s", [1], ["a" => 1], [], new P, new DateTime, STDIN])`,
			`["<nil>","bool","int64","float64","string","[]interface {}","map[string]interface {}","[]interface {}","*gophper.Object","time.Time","*gophper.Stream"]`},
		{`bad_arg()`, `RuntimeException: gophper: argument 1: chan int has no PHP type; give it one with ext.Convert`},
		{`no_ctx()`, `RuntimeException: gophper: PHP can be used only while it waits for a Go function of the same request`},
		{`parallel()`, `1225`},
		{`late(); usleep(60000); return wait_late()`, `"gophper: PHP can be used only while it waits for a Go function of the same request"`},
	}, ext)
}

func TestExtensionIterators(t *testing.T) {
	ext := gophper.NewExtension("iters")
	var log []string
	ext.Func("ups", func(n int) iter.Seq[int] {
		return func(yield func(int) bool) {
			defer func() { log = append(log, fmt.Sprint("stop ", n)) }()
			for i := range n {
				if !yield(i) {
					return
				}
			}
		}
	}).Params("n")
	ext.Func("pairs", func() iter.Seq2[string, float64] {
		return func(yield func(string, float64) bool) { _ = yield("a", 1) && yield("b", 2) }
	})
	ext.Func("failing", func() iter.Seq2[int, error] {
		return func(yield func(int, error) bool) {
			_ = yield(1, nil) && yield(2, nil) && yield(0, gophper.Throw("DomainException", "third")) && yield(9, nil)
		}
	})
	ext.Func("bad_values", func() iter.Seq[any] { return func(yield func(any) bool) { _ = yield(1) && yield(make(chan int)) } })
	ext.Func("big_values", func() iter.Seq[uint64] { return func(yield func(uint64) bool) { yield(1 << 63) } })
	ext.Func("nil_iter", func() iter.Seq[int] { return nil })
	ext.Func("maybe_iter", func() iter.Seq[int] { return nil }).Returns("?Iterator")
	ext.Func("sum", func(in iter.Seq[int]) (sum int) {
		for v := range in {
			sum += v
		}
		return sum
	}).Params("in")
	ext.Func("first", func(in iter.Seq2[string, any]) []any {
		for k, v := range in {
			return []any{k, v}
		}
		return nil
	}).Params("in")
	ext.Func("keys", func(in iter.Seq2[any, any]) (out []any) {
		for k := range in {
			out = append(out, k)
		}
		return out
	}).Params("in")
	ext.Func("until_error", func(in iter.Seq2[int, error]) string {
		var out []string
		for v, err := range in {
			if err != nil {
				out = append(out, err.Error())
				break
			}
			out = append(out, fmt.Sprint(v))
		}
		return strings.Join(out, "|")
	}).Params("in")
	ext.Func("sum_and_fail", func(in iter.Seq[int]) error {
		for range in {
		}
		return errors.New("go failed")
	}).Params("in")
	ext.Func("lazy_map", func(in iter.Seq[int], f func(int) (int, error)) iter.Seq2[int, error] {
		return func(yield func(int, error) bool) {
			for v := range in {
				if !yield(f(v)) {
					return
				}
			}
		}
	}).Params("in", "f")
	ext.Func("mapped", func(f func(int) (int, error)) iter.Seq2[int, error] {
		return func(yield func(int, error) bool) {
			for v := range 3 {
				if !yield(f(v)) {
					return
				}
			}
		}
	}).Params("f")
	ext.Func("twice", func(in iter.Seq[int]) (n int) {
		for range in {
			n++
		}
		for range in {
			n++
		}
		return n
	}).Params("in")
	ext.Func("take_log", func() []string { l := log; log = nil; return l })
	extensionCheck(t, `
		function gen(...$v) { try { foreach ($v as $k => $x) { if ($x instanceof Exception) throw $x; yield $k => $x; } } finally { $GLOBALS["fin"] = true; } }
		class Agg implements IteratorAggregate { function getIterator(): Iterator { return new ArrayIterator([4, 5]); } }
		class BadAgg implements IteratorAggregate { function getIterator(): Iterator { throw new Exception("agg"); } }
	`, []extensionCase{
		{`iterator_to_array(ups(3))`, `[0,1,2]`},
		{`take_log()`, `["stop 3"]`},
		{`foreach (ups(5) as $k => $v) { if ($v == 1) break; } return [$k, $v, take_log()]`, `[1,1,["stop 5"]]`},
		{`$i = ups(5); $i->current(); unset($i); return take_log()`, `["stop 5"]`},
		{`$i = ups(5); unset($i); return take_log()`, `[]`},
		{`iterator_to_array(ups(0))`, `[]`},
		{`iterator_to_array(pairs())`, `{"a":1.0,"b":2.0}`},
		{`$i = ups(2); return [$i->valid(), $i->key(), $i->current(), $i->next(), $i->current(), $i->next(), $i->valid(), $i->current(), $i->key()]`, `[true,0,0,null,1,null,false,null,null]`},
		{`$i = ups(2); foreach ($i as $_); foreach ($i as $_)`, `Exception: Cannot traverse an already closed generator`},
		{`$i = ups(3); $i->next(); $i->rewind()`, `Exception: Cannot rewind a generator that was already run`},
		{`$i = ups(3); $i->rewind(); $i->rewind(); return $i->current()`, `0`},
		{`ups(1) instanceof Iterator`, `true`},
		{`get_class(ups(1))`, `"Gophper\\Iterator"`},
		{`clone ups(1)`, `Error: Trying to clone an uncloneable object of class Gophper\Iterator`},
		{`$out = []; try { foreach (failing() as $v) $out[] = $v; } catch (DomainException $e) { $out[] = $e->getMessage(); } return $out`, `[1,2,"third"]`},
		{`foreach (bad_values() as $v)`, `Error: The value of the iterator: chan int has no PHP type; give it one with ext.Convert`},
		{`foreach (big_values() as $v)`, `ValueError: The value of the iterator: 9223372036854775808 does not fit in a PHP int, which has 32 bits; return a string or a float`},
		{`nil_iter()`, `TypeError: nil_iter(): Return value must be of type Iterator, null returned`},
		{`maybe_iter()`, `null`},
		{`sign(new ReflectionFunction("ups"))`, `"(int $n): Iterator"`},
		{`sign(new ReflectionFunction("sum"))`, `"(iterable $in): int"`},
		{`(new ReflectionFunction("first"))->getDocComment()`, `"/**\n * @param iterable<string, mixed> $in\n * @return list<mixed>\n */"`},

		{`sum([1, 2, 3])`, `6`},
		{`sum([])`, `0`},
		{`sum(gen(1, 2))`, `3`},
		{`sum(new Agg)`, `9`},
		{`sum(new BadAgg)`, `Exception: agg`},
		{`sum(new ArrayIterator([1]))`, `1`},
		{`sum(ups(4))`, `6`},
		{`sum([1, "2"])`, `TypeError: sum(): Argument #1 ($in)[1] must be of type int, string given`},
		{`sum(gen(1, "2"))`, `TypeError: The value of the iterator[1] must be of type int, string given`},
		{`sum(gen(1, new DomainException("mid")))`, `DomainException: mid`},
		{`sum(5)`, `TypeError: sum(): Argument #1 ($in) must be of type Traversable|array, int given`},
		{`sum(new stdClass)`, `TypeError: sum(): Argument #1 ($in) must be of type Traversable|array, stdClass given`},
		{`sum_and_fail(gen(new DomainException("mid")))`, `RuntimeException: go failed <- DomainException: mid`},
		{`first(gen("x", "y"))`, `["0","x"]`},
		{`first(["1" => "x"])`, `["1","x"]`},
		{`keys((function () { yield [1] => 1; yield "k" => 2; yield 1.5 => 3; })())`, `[[1],"k",1.5]`},
		{`until_error(gen(1, 2, new Exception("stop")))`, `"1|2|stop"`},
		{`until_error(gen(1, "x"))`, `"1|The value of the iterator[1] must be of type int, string given"`},
		{`twice([1, 2])`, `4`},
		{`twice(new ArrayIterator([1, 2]))`, `4`},
		{`twice(gen(1, 2))`, `Exception: Cannot traverse an already closed generator`},

		// An iterator argument is over once the function has returned.
		{`iterator_to_array(lazy_map([1, 2], fn ($n) => $n))`, `[]`},
		{`iterator_to_array(mapped(fn ($n) => $n * 2))`, `[0,2,4]`},
		{`iterator_to_array(mapped(function ($n) { if ($n == 1) throw new LogicException("cb"); return $n; }))`, `LogicException: cb`},
		{`$i = null; $i = mapped(function ($n) use (&$i) { $i->next(); return 1; }); return iterator_to_array($i)`, `Error: Cannot resume an already running iterator`},
		{`$i = (function () { yield from ups(2); yield 9; })(); return iterator_to_array($i, false)`, `[0,1,9]`},
	}, ext)
}

type extensionRecorder struct {
	strings.Builder
	closed int
	fail   error
}

func (r *extensionRecorder) Write(p []byte) (int, error) {
	if r.fail != nil {
		return 0, r.fail
	}
	return r.Builder.Write(p)
}
func (r *extensionRecorder) Close() error { r.closed++; return r.fail }

type extensionReadCloser struct {
	io.Reader
	closed *int
}

func (r extensionReadCloser) Close() error { *r.closed++; return nil }

func TestExtensionStreams(t *testing.T) {
	ext := gophper.NewExtension("streams")
	closed := 0
	sink := &extensionRecorder{}
	big := strings.Repeat("0123456789", 100000)
	ext.Func("reader", func(s string) io.Reader { return strings.NewReader(s) }).Params("s")
	ext.Func("closer", func(s string) io.ReadCloser { return extensionReadCloser{strings.NewReader(s), &closed} }).Params("s")
	ext.Func("closed", func() int { n := closed; closed = 0; return n })
	ext.Func("sink", func() io.WriteCloser { sink = &extensionRecorder{}; return sink })
	ext.Func("sunk", func() []any { return []any{sink.String(), sink.closed} })
	ext.Func("bad_sink", func() io.WriteCloser { return &extensionRecorder{fail: errors.New("disk full")} })
	ext.Func("bad_reader", func() io.Reader {
		return io.MultiReader(strings.NewReader("ab"), extensionErrReader{errors.New("broken pipe")})
	})
	ext.Func("big", func() io.Reader { return strings.NewReader(big) })
	more := make(chan struct{})
	ext.Func("more", func() { more <- struct{}{} })
	ext.Func("pipe", func() io.Reader {
		r, w := io.Pipe()
		go func() {
			_, _ = io.WriteString(w, "one\n") // PHP reads it
			<-more
			_, _ = io.WriteString(w, "two\n")
			_ = w.Close()
		}()
		return r
	})
	ext.Func("no_stream", func() io.Reader { return nil })
	ext.Func("host_file", func(ctx context.Context, path string) (*gophper.Stream, error) {
		f, err := os.Create(path)
		return &gophper.Stream{ReadWriteCloser: f}, err
	}).Params("path")
	ext.Func("read_all", func(r io.Reader) (string, error) { b, err := io.ReadAll(r); return string(b), err }).Params("r")
	ext.Func("write_to", func(w io.Writer, s string) (int, error) { return io.WriteString(w, s) }).Params("w", "s")
	ext.Func("copy_to", func(r io.Reader, w io.Writer) (int64, error) { return io.Copy(w, r) }).Params("r", "w")
	ext.Func("tail", func(r io.ReadSeeker, n int64) (string, error) {
		if _, err := r.Seek(-n, io.SeekEnd); err != nil {
			return "", err
		}
		b, err := io.ReadAll(r)
		return string(b), err
	}).Params("r", "n")
	ext.Func("close", func(c io.ReadCloser) error { return c.Close() }).Params("c")
	ext.Func("maybe", func(r io.Reader) bool { return r != nil }).Params("r = null")
	ext.Func("back", func(r io.Reader) io.Reader { return r }).Params("r")
	ext.Func("any_back", func(v any) any { return v }).Params("v")
	var saved io.Reader
	ext.Func("save", func(r io.Reader) { saved = r }).Params("r")
	ext.Func("saved", func() (string, error) { b, err := io.ReadAll(saved); return string(b), err })
	dir := t.TempDir()
	path := gophper.HostToGuest(filepath.Join(dir, "file.txt"))
	host := filepath.Join(dir, "host.txt")
	_, missing := os.Create("/nope/x") // each OS has words of its own for it
	if missing == nil {
		t.Fatal("/nope exists")
	}
	extensionCheckWith(t, gophper.Options{FS: gophper.NewFSConfig().WithDirMount(dir, gophper.HostToGuest(dir)).WithDirMount(t.TempDir(), "/tmp")},
		fmt.Sprintf(`define("PATH", %q); define("HOST", %q); function mem(string $s) { $f = fopen("php://memory", "w+"); fwrite($f, $s); rewind($f); return $f; }`, path, host), []extensionCase{
			{`stream_get_contents(reader("hello"))`, `"hello"`},
			{`$r = reader("hello"); return [fread($r, 2), fread($r, 10), feof($r), fread($r, 1), feof($r)]`, `["he","llo",true,"",true]`},
			{`$r = reader("a\nb\n"); return [fgets($r), fgets($r), fgets($r)]`, `["a\n","b\n",false]`},
			{`$r = reader("hello"); fseek($r, 3); $a = fgets($r); rewind($r); return [$a, fgets($r), ftell($r), fseek($r, -1), fseek($r, -2, SEEK_END), fgets($r)]`, `["lo","hello",5,-1,0,"lo"]`},
			{`strlen(stream_get_contents(big()))`, `1000000`},
			{`md5(stream_get_contents(big())) === md5(str_repeat("0123456789", 100000))`, `true`},
			{`$r = closer("x"); fclose($r); return closed()`, `1`},
			{`$r = closer("x"); unset($r); return closed()`, `1`},
			{`$r = closer("abc"); return @fseek($r, 1)`, `-1`},
			{`get_resource_type(reader(""))`, `"stream"`},
			{`stream_get_meta_data(reader(""))["mode"]`, `"rb"`},
			{`no_stream()`, `null`},
			{`$w = sink(); return [fwrite($w, "ab"), fwrite($w, "c"), fclose($w), sunk()]`, `[2,1,true,["abc",1]]`},
			{`$w = sink(); fwrite($w, str_repeat("x", 100000)); return strlen(sunk()[0])`, `100000`},
			{`$w = bad_sink(); foreach ([fn () => fwrite($w, "a"), fn () => fclose($w)] as $f) { try { $f(); } catch (RuntimeException $e) { $m[] = $e->getMessage(); } }; return [$m, is_resource($w)]`, `[["disk full","disk full"],false]`},
			{`$p = pipe(); $a = fgets($p); more(); return [$a, fgets($p), fgets($p), feof($p)]`, `["one\n","two\n",false,true]`},
			{`$r = bad_reader(); return [fread($r, 2), fread($r, 2)]`, `RuntimeException: broken pipe`},
			{`$r = reader("a"); return @fwrite($r, "b")`, `false`},
			{`$f = host_file(HOST); $r = [fwrite($f, "hello\nworld"), fseek($f, 2), ftell($f), fgets($f), fseek($f, -3, SEEK_END), fread($f, 9), feof($f), rewind($f), fseek($f, -1), fclose($f), is_resource($f)]; return $r`,
				`[11,0,2,"llo\n",0,"rld",false,true,-1,true,false]`},
			{`host_file("/nope/x")`, "RuntimeException: " + missing.Error()},
			{`(new ReflectionFunction("reader"))->getReturnType()`, `null`},
			{`(new ReflectionFunction("read_all"))->getDocComment()`, `"/**\n * @param resource $r\n */"`},

			{`read_all(mem("hello"))`, `"hello"`},
			{`read_all(mem(str_repeat("ab", 1 << 20))) === str_repeat("ab", 1 << 20)`, `true`},
			{`$f = fopen(PATH, "w+"); return [write_to($f, "written"), file_get_contents(PATH), fseek($f, 0), read_all($f)]`, `[7,"written",0,"written"]`},
			{`$f = mem(""); copy_to(reader("xyz"), $f); rewind($f); return fgets($f)`, `"xyz"`},
			{`tail(mem("abcdef"), 2)`, `"ef"`},
			{`$p = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0); stream_set_blocking($p[0], false); fwrite($p[1], "ab"); return read_all($p[0])`, `RuntimeException: multiple Read calls return no data or error`},
			{`@read_all(sink())`, `RuntimeException: gophper: reading the PHP stream failed`},
			{`tail(reader("abcdef"), 2)`, `"ef"`},
			{`$f = mem("x"); close($f); return is_resource($f)`, `false`},
			{`$f = mem("x"); fclose($f); return read_all($f)`, `TypeError: A Go function can take a resource only if it is an open stream`},
			{`read_all("x")`, `TypeError: read_all(): Argument #1 ($r) must be of type resource, string given`},
			{`read_all(new stdClass)`, `TypeError: read_all(): Argument #1 ($r) must be of type resource, stdClass given`},
			{`read_all(null)`, `TypeError: read_all(): Argument #1 ($r) must be of type resource, null given`},
			{`@read_all(fopen(PATH, "w"))`, `RuntimeException: gophper: reading the PHP stream failed`},
			{`@write_to(fopen(PATH, "r"), "x")`, `RuntimeException: gophper: writing to the PHP stream failed`},
			{`[maybe(), maybe(null), maybe(mem(""))]`, `[false,false,true]`},
			{`$f = mem("x"); return back($f) === $f`, `true`},
			{`$f = mem("x"); return any_back($f) === $f`, `true`},
			{`$f = reader("x"); return any_back($f) === $f`, `true`},
			{`$f = mem("kept"); save($f); unset($f); return saved()`, `"kept"`},
		}, ext)
}

type extensionErrReader struct{ err error }

func (r extensionErrReader) Read([]byte) (int, error) { return 0, r.err }

func TestExtensionTime(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	ext := gophper.NewExtension("times")
	ext.Func("tokyo", func() time.Time { return time.Date(2024, 2, 29, 1, 2, 3, 123456789, tokyo) })
	ext.Func("fixed", func(seconds int) time.Time { return time.Date(2024, 1, 1, 0, 0, 0, 0, time.FixedZone("JST", seconds)) }).Params("seconds")
	ext.Func("zero", func() time.Time { return time.Time{} })
	ext.Func("local", func() time.Time { return time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local) })
	ext.Func("back", func(v time.Time) time.Time { return v }).Params("v")
	ext.Func("show_time", func(v time.Time) string {
		return v.Format("2006-01-02T15:04:05.999999999Z07:00 ") + v.Location().String()
	}).Params("v")
	ext.Func("many", func(v []time.Time) map[string]time.Time { return map[string]time.Time{"last": v[len(v)-1]} }).Params("v")
	ext.Func("maybe", func(v *time.Time) *time.Time { return v }).Params("v = null")
	ext.Func("only_mutable", func(v time.Time) time.Time { return v }).Params("DateTime $v")
	const f = `->format("Y-m-d H:i:s.u e")`
	extensionCheck(t, `class MyDate extends DateTimeImmutable {} class BadDate extends DateTime { function __construct() {} }`, []extensionCase{
		{`tokyo()` + f, `"2024-02-29 01:02:03.123456 Asia/Tokyo"`},
		{`get_class(tokyo())`, `"DateTimeImmutable"`},
		{`fixed(32400)` + f, `"2024-01-01 00:00:00.000000 +09:00"`},
		{`fixed(-12600)` + f, `"2024-01-01 00:00:00.000000 -03:30"`},
		{`fixed(3661)` + f, `"2024-01-01 00:00:00.000000 +01:01:01"`},
		{`fixed(0)` + f, `"2024-01-01 00:00:00.000000 +00:00"`},
		{`zero()` + f, `"0001-01-01 00:00:00.000000 UTC"`},
		{`local()->format("Y-m-d H:i:s")`, `"2024-01-01 00:00:00"`},
		{`show_time(new DateTime("2024-07-01 12:00:00.5", new DateTimeZone("America/New_York")))`, `"2024-07-01T12:00:00.5-04:00 America/New_York"`},
		{`show_time(new DateTimeImmutable("2024-07-01 12:00:00 EDT"))`, `"2024-07-01T12:00:00-04:00 "`},
		{`show_time(new DateTimeImmutable("2024-07-01 12:00:00+05:30"))`, `"2024-07-01T12:00:00+05:30 "`},
		{`show_time(new DateTimeImmutable("1900-01-01 00:00:00.000001 UTC"))`, `"1900-01-01T00:00:00.000001Z UTC"`},
		{`$d = new DateTime("2024-07-01 12:00:00.123456", new DateTimeZone("Europe/Paris")); return back($d) == $d`, `true`},
		{`back(new MyDate("2024-01-01 UTC"))` + f, `"2024-01-01 00:00:00.000000 UTC"`},
		{`back(new BadDate)`, `Error: The BadDate object has not been correctly initialized by its constructor`},
		{`back("2024-01-01")`, `TypeError: back(): Argument #1 ($v) must be of type DateTimeInterface, string given`},
		{`many([new DateTime, new DateTimeImmutable("@5")])["last"]->getTimestamp()`, `5`},
		{`many([1])`, `TypeError: many(): Argument #1 ($v)[0] must be of type DateTimeInterface, int given`},
		{`maybe()`, `null`},
		{`sign(new ReflectionFunction("maybe"))`, `"(?DateTimeInterface $v): ?DateTimeImmutable"`},
		{`sign(new ReflectionFunction("only_mutable"))`, `"(DateTime $v): DateTimeImmutable"`},
		{`only_mutable(new DateTimeImmutable)`, `TypeError: only_mutable(): Argument #1 ($v) must be of type DateTime, DateTimeImmutable given`},
	}, ext)
}

// PHP values that Go lets go of go away in PHP too, and what Go holds stays.
func TestExtensionHeldValues(t *testing.T) {
	var kept []*gophper.Object
	ext := gophper.NewExtension("held")
	ext.Func("keep", func(o *gophper.Object) { kept = append(kept, o) }).Params("o")
	ext.Func("drop", func() { kept = nil })
	ext.Func("look", func(o *gophper.Object) string { return o.Class() }).Params("o")
	ext.Func("get", func(i int) *gophper.Object { return kept[i] }).Params("i")
	ext.Func("gc", func() {
		// The cleanups run on a goroutine of their own, some time after.
		for range 3 {
			runtime.GC()
			time.Sleep(10 * time.Millisecond)
		}
	})
	extensionCheck(t, ``, []extensionCase{
		{`$o = new stdClass; $w = WeakReference::create($o); keep($o); unset($o); gc(); gc(); return [$w->get() === get(0), $w->get() !== null]`, `[true,true]`},
		{`drop(); $o = new ArrayObject; $w = WeakReference::create($o); keep($o); unset($o); drop(); gc(); gc(); return $w->get()`, `null`},
		{`$o = new stdClass; for ($i = 0; $i < 100; $i++) { look($o); } keep($o); gc(); gc(); $w = WeakReference::create($o); unset($o); return get(0) === $w->get()`, `true`},
		{`$before = memory_get_usage(); for ($i = 0; $i < 20; $i++) { for ($j = 0; $j < 2000; $j++) { look(new stdClass); } gc(); } gc(); return memory_get_usage() - $before < 1000000`, `true`},
	}, ext)
}

// Values from a run or request that is over are refused.
func TestExtensionStaleValues(t *testing.T) {
	var fn func() (int, error)
	var object *gophper.Object
	var ctx context.Context
	var stream io.Reader
	ext := gophper.NewExtension("stale")
	ext.Func("keep", func(c context.Context, f func() (int, error), o *gophper.Object, r io.Reader) {
		ctx, fn, object, stream = c, f, o, r
	}).Params("f", "o", "r")
	ext.Func("use_all", func(c context.Context) []string {
		var out []string
		_, err := fn()
		out = append(out, fmt.Sprint(errors.Is(err, gophper.ErrNotInCall)))
		_, err = object.Call(c, "count")
		out = append(out, fmt.Sprint(errors.Is(err, gophper.ErrNotInCall)))
		_, err = object.Call(ctx, "count")
		out = append(out, fmt.Sprint(errors.Is(err, gophper.ErrNotInCall)))
		_, err = gophper.Call(ctx, "time")
		out = append(out, fmt.Sprint(errors.Is(err, gophper.ErrNotInCall)))
		_, err = stream.Read(make([]byte, 1))
		out = append(out, fmt.Sprint(errors.Is(err, gophper.ErrNotInCall)))
		return append(out, fmt.Sprint(ctx.Err() != nil))
	})
	ext.Func("back", func() *gophper.Object { return object })
	e := newTestEngine(t)
	extensionRun(t, e, `keep(fn () => 1, new ArrayObject, STDIN);`, ext)
	if _, err := fn(); !errors.Is(err, gophper.ErrNotInCall) {
		t.Errorf("between runs: %v", err)
	}
	got := extensionRun(t, e, `echo json_encode(use_all()); try { back(); } catch (Error $e) { echo $e->getMessage(); }`, ext)
	if want := `["true","true","true","true","true","true"]back(): Return value: the PHP value belongs to another request`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// exit, a fatal error and a timeout inside a callback let the Go function
// return, and then end PHP.
func TestExtensionEndsInCallback(t *testing.T) {
	for name, tt := range map[string]struct {
		code string
		exit int
		out  string
		errs []error
	}{
		"exit":              {`cb(function () { echo "a"; exit(4); }); echo "never";`, 4, "a", []error{gophper.ErrExiting, gophper.ErrExiting}},
		"exit, nested":      {`cb(function () { cb(function () { exit(5); }); echo "never"; }); echo "never";`, 5, "", []error{gophper.ErrExiting, gophper.ErrExiting, gophper.ErrExiting, gophper.ErrExiting}},
		"exit, finally":     {`try { cb(function () { exit(4); }); } finally { echo "never"; }`, 4, "", []error{gophper.ErrExiting, gophper.ErrExiting}},
		"exit, with output": {`register_shutdown_function(function () { echo "s"; cb(function () { echo "c"; }); }); cb(function () { exit; });`, 0, "sc", []error{gophper.ErrExiting, gophper.ErrExiting, nil, nil}},
		"memory":            {`ini_set("memory_limit", "8M"); ini_set("display_errors", 0); cb(function () { str_repeat("x", 1 << 28); }); echo "never";`, 255, "", []error{gophper.ErrExiting, gophper.ErrExiting}},
		"timeout":           {`ini_set("display_errors", 0); set_time_limit(1); cb(function () { while (true); }); echo "never";`, 255, "", []error{gophper.ErrExiting, gophper.ErrExiting}},
		"error":             {`cb(function () { trigger_error("w", E_USER_WARNING); echo "a"; });`, 0, "a", []error{nil, nil}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var errs []error
			ext := gophper.NewExtension("ends")
			ext.Func("cb", func(ctx context.Context, f func() error) error {
				err := f()
				_, again := gophper.Call(ctx, "time")
				if err == nil || errors.Is(err, gophper.ErrExiting) {
					errs = append(errs, err, again)
				}
				return nil // PHP ends all the same.
			}).Params("f")
			var out bytes.Buffer
			exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
				Args: []string{"-d", "error_log=/dev/null", "-r", tt.code}, Stdout: &out, Extensions: []*gophper.Extension{ext},
			})
			if err != nil || exit != tt.exit || strings.TrimSpace(strings.ReplaceAll(out.String(), "\nWarning: w in Command line code on line 1\n", "")) != tt.out {
				t.Errorf("exit %d, %v, output %q", exit, err, out.String())
			}
			if len(errs) != len(tt.errs) {
				t.Fatalf("errors %v", errs)
			}
			for i, err := range errs {
				if !errors.Is(err, tt.errs[i]) {
					t.Errorf("error %d: %v, want %v", i, err, tt.errs[i])
				}
			}
		})
	}
}

// A Go function sees the timeout in its ctx. One that does not return is
// left behind.
func TestExtensionTimeout(t *testing.T) {
	t.Parallel()
	causes := make(chan error, 2)
	release := make(chan struct{})
	defer close(release)
	ext := gophper.NewExtension("slow")
	ext.Func("polite", func(ctx context.Context) error { <-ctx.Done(); causes <- context.Cause(ctx); return ctx.Err() })
	ext.Func("stuck", func() { <-release })
	e := newTestEngine(t)
	run := func(ctx context.Context, code string) (int, string, error) {
		var out bytes.Buffer
		exit, err := e.RunCLI(ctx, gophper.Options{Args: []string{"-r", code}, Stdout: &out, Extensions: []*gophper.Extension{ext}})
		return exit, out.String(), err
	}
	exit, out, err := run(context.Background(), `register_shutdown_function(function () { echo "shutdown"; }); set_time_limit(1); polite(); echo "never";`)
	if err != nil || exit != 255 || !strings.Contains(out, "Maximum execution time") || !strings.Contains(out, "shutdown") || strings.Contains(out, "never") {
		t.Errorf("polite: exit %d, %v, %q", exit, err, out)
	}
	if cause := <-causes; !errors.Is(cause, context.DeadlineExceeded) {
		t.Errorf("the cause is %v", cause)
	}
	start := time.Now()
	exit, out, err = run(context.Background(), `set_time_limit(1); stuck(); echo "never";`)
	if err != nil || exit != 255 || strings.Contains(out, "never") || time.Since(start) > 10*time.Second {
		t.Errorf("stuck: exit %d, %v, %q, %v", exit, err, out, time.Since(start))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, out, err = run(ctx, `polite(); echo "never";`); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(out, "never") {
		t.Errorf("canceled: %v, %q", err, out)
	}
}

// A panic ends the run with the value, wherever it is.
func TestExtensionPanics(t *testing.T) {
	type thing struct{ _ int } // not of size 0
	boom := errors.New("boom")
	ext := gophper.NewExtension("panics")
	ext.Func("direct", func() { panic(boom) })
	ext.Func("goexit", func() { runtime.Goexit() })
	ext.Func("iterate", func() iter.Seq[int] { return func(yield func(int) bool) { yield(1); panic(boom) } })
	ext.Func("closure", func() func() { return func() { panic(boom) } })
	ext.Func("around", func(f func() error) error { return f() }).Params("f")
	ext.Class[thing]("Thing").OnRelease(func(*thing) { panic(boom) }).Constructor(func() *thing { return &thing{} })
	e := newTestEngine(t)
	for _, code := range []string{
		`direct();`, `foreach (iterate() as $x);`, `closure()();`, `around(fn () => direct());`, `$t = new Thing; unset($t); echo 1;`, `$t = new Thing;`,
		`try { direct(); } catch (Throwable) {} echo "never";`,
	} {
		var out bytes.Buffer
		_, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", code}, Stdout: &out, Extensions: []*gophper.Extension{ext}})
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "extension_php_test.go") || strings.Contains(out.String(), "never") {
			t.Errorf("%s: %v, output %q", code, err, out.String())
		}
	}
	if _, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", "goexit();"}, Extensions: []*gophper.Extension{ext}}); err == nil || !strings.Contains(err.Error(), "Goexit") {
		t.Errorf("Goexit: %v", err)
	}
}

// Runs at the same time share the definitions and nothing else.
func TestExtensionConcurrent(t *testing.T) {
	type thing struct{ n int }
	var mu sync.Mutex
	released := map[int]int{}
	ext := gophper.NewExtension("many")
	c := ext.Class[thing]("Thing").OnRelease(func(v *thing) { mu.Lock(); released[v.n]++; mu.Unlock() })
	c.Constructor(func(n int) *thing { return &thing{n} }).Params("n")
	c.Method("map", func(v *thing, f func(int) (any, error)) (any, error) { return f(v.n) }).Params("f")
	ext.Func("dyn", func(n int) any { return map[int]any{n: []*thing{{n}}} }).Params("n")
	e := newTestEngine(t)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			var out bytes.Buffer
			code := fmt.Sprintf(`for ($i = 0; $i < 50; $i++) { $t = new Thing(%d); echo $t->map(fn ($n) => dyn($n))[%d][0]->map(fn ($n) => $n), ","; }`, i, i)
			if _, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", code}, Stdout: &out, Extensions: []*gophper.Extension{ext}}); err != nil {
				t.Error(err)
			}
			if want := strings.Repeat(fmt.Sprint(i, ","), 50); out.String() != strings.ReplaceAll(want, " ", "") {
				t.Errorf("run %d: %s", i, out.String())
			}
		})
	}
	wg.Wait()
	if len(released) != 16 || slices.ContainsFunc(slices.Collect(maps.Values(released)), func(n int) bool { return n != 100 }) {
		t.Errorf("released %v", released)
	}
}
