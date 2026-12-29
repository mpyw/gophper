//declscope:namespace extension

package gophper_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper"
)

// extensionConn is a value that must be closed once, when PHP is done.
type extensionConn struct{ id, closed int }

type extensionRead func(p []byte) (int, error)

func (r extensionRead) Read(p []byte) (int, error) { return r(p) }

type extensionWrite func(p []byte) (int, error)

func (w extensionWrite) Write(p []byte) (int, error) { return w(p) }

type extensionCloser struct {
	extensionWrite
	close func() error
}

func (c extensionCloser) Close() error { return c.close() }

type extensionLifeShape interface{ Area() float64 }

type extensionLifeShapeObject struct{ o *gophper.Object }

func (extensionLifeShapeObject) Area() float64 { return 1 }

type ExtensionLifeBase struct{ N int }

type extensionLifeChild struct {
	ExtensionLifeBase
	X int
}

// extensionLife has functions that let PHP code run at awkward moments, and
// a log of what Go saw.
func extensionLife(log func(string)) *gophper.Extension {
	ext := gophper.NewExtension("life")
	n := 0
	conn := ext.Class[extensionConn]("Conn").Open().OnRelease(func(c *extensionConn) {
		c.closed++
		log(fmt.Sprintf("close %d", c.id))
	})
	conn.Constructor(func(f func() error) (*extensionConn, error) {
		n++
		c := &extensionConn{id: n}
		if f != nil {
			return c, f()
		}
		return c, nil
	}).Params("f = null")
	conn.Method("id", func(c *extensionConn) int { return c.id })
	conn.Method("closed", func(c *extensionConn) int { return c.closed })
	conn.Method("peek", func(_ *extensionConn, ctx context.Context, o *gophper.Object, p string) (any, error) {
		return o.Get(ctx, p)
	}).Params("o", "p")
	conn.Property("number", func(c *extensionConn) int { return c.id })
	ext.Func("get", func(ctx context.Context, o *gophper.Object, p string) (any, error) { return o.Get(ctx, p) }).Params("o", "p")
	ext.Func("set", func(ctx context.Context, o *gophper.Object, p string) error { return o.Set(ctx, p, 2) }).Params("o", "p")
	ext.Func("call", func(ctx context.Context, o *gophper.Object, m string) (any, error) { return o.Call(ctx, m) }).Params("o", "m")
	ext.Func("make", func(ctx context.Context, class string) (*gophper.Object, error) { return gophper.New(ctx, class) }).Params("class")
	ext.Func("run", func(f func() (any, error)) (any, error) { return f() }).Params("f")
	ext.Func("out", func(f func() (any, error), x *any) (any, error) {
		v, err := f()
		*x = "new"
		return v, err
	}).Params("f", "&x")
	ext.Func("ignore", func(f func() (any, error), x *any) string {
		_, _ = f()
		*x = "new"
		return "ignored"
	}).Params("f", "&x")
	ext.Func("out_conn", func(x *string) *extensionConn {
		*x = "str"
		n++
		return &extensionConn{id: n}
	}).Params("&x")
	ext.Func("take_first", func(s iter.Seq[any]) (out any) {
		for v := range s {
			return v
		}
		return nil
	}).Params("s")
	ext.Func("take_first_err", func(s iter.Seq2[any, error]) (any, error) {
		for v, err := range s {
			return v, err
		}
		return nil, nil
	}).Params("s")
	ext.Func("nullary", func() func() string { return func() string { return "none" } })
	ext.Func("unary", func() func(int) int { return func(i int) int { return i + 1 } })
	// It asks PHP for more, so PHP gets back what it can.
	ext.Func("first", func(f func() (*extensionConn, error)) (*extensionConn, error) {
		c, err := f()
		for range 2 {
			if err == nil {
				_, err = f()
			}
		}
		return c, err
	}).Params("f")
	ext.Func("sum", func(s iter.Seq[*extensionConn]) (sum int) {
		for c := range s {
			sum += c.id
		}
		return sum
	}).Params("s")
	var saved *extensionConn
	ext.Func("save", func(c *extensionConn) { saved = c }).Params("c")
	ext.Func("saved", func() *extensionConn { return saved })
	ext.Func("take", func(any) {}).Params("v")
	ext.Func("swallow", func(f func() (any, error)) string {
		_, err := f()
		return fmt.Sprint(err)
	}).Params("f")
	ext.Func("gc", func() {
		for range 3 {
			runtime.GC()
			time.Sleep(5 * time.Millisecond)
		}
	})
	ext.Func("mark", func(s string) { log(s) }).Params("s")
	ext.Func("reader", func(f func() error) io.Reader {
		return extensionRead(func(p []byte) (int, error) { return copy(p, "data"), f() })
	}).Params("f")
	ext.Func("writer", func(f func(string) error) io.Writer {
		return extensionWrite(func(p []byte) (int, error) { return len(p), f(string(p)) })
	}).Params("f")
	ext.Func("closer", func(f func() error) io.WriteCloser {
		return extensionCloser{func(p []byte) (int, error) { return len(p), nil }, f}
	}).Params("f")
	ext.Func("shut", func(c io.Closer) error { return c.Close() }).Params("c")
	ext.Func("seq", func(n int, f func(int) (any, error)) iter.Seq2[any, error] {
		return func(yield func(any, error) bool) {
			for i := range n {
				if v, err := f(i); !yield(v, err) || err != nil {
					return
				}
			}
		}
	}).Params("n", "f")
	ext.Func("closers", func(f func() error) iter.Seq[any] {
		return func(yield func(any) bool) {
			for range 2 {
				if !yield([]io.WriteCloser{extensionCloser{nil, f}, extensionCloser{nil, f}}) {
					return
				}
			}
		}
	}).Params("f")
	shape := ext.Interface[extensionLifeShape]("Shape").Adapt(func(o *gophper.Object) extensionLifeShape { return extensionLifeShapeObject{o} })
	shape.Method("area", extensionLifeShape.Area)
	ext.Func("area", func(s extensionLifeShape) extensionLifeShape { return s }).Params("s")
	base := ext.Class[ExtensionLifeBase]("Base").Open()
	base.Constructor(func(n int) *ExtensionLifeBase { return &ExtensionLifeBase{n} }).Params("n = 1")
	base.Method("n", func(b *ExtensionLifeBase) int { return b.N })
	child := ext.Class[extensionLifeChild]("Child").Extends("Base").Open()
	child.Method("x", func(c *extensionLifeChild) int { return c.X })
	return ext
}

func TestExtensionLifetime(t *testing.T) {
	extensionCheck(t, `
		class Sub extends Conn { public $tag = "mine"; }
		class Gone { public function __construct(public string $name = "x") {} public function __destruct() { mark("gone " . $this->name); $GLOBALS["gone"][] = $this->name; } }
		function gone(): array { $g = $GLOBALS["gone"] ?? []; $GLOBALS["gone"] = []; return $g; }
		class Impl implements Shape { public function area(): float { return 2.0; } }
	`, []extensionCase{
		// A value that Go returns is not closed, though PHP let go of its object.
		{`$c = first(fn () => new Conn); return [$c->id(), $c->closed()]`, `[1,0]`},
		// And it is the same object, if PHP code added to it.
		{`$c = first(function () { static $n = 0; $s = new Sub; $s->tag = "n" . $n++; return $s; }); return [get_class($c), $c->tag, $c->closed()]`, `["Sub","n0",0]`},
		{`$w = null; $c = first(function () use (&$w) { $s = new Sub; $w ??= WeakReference::create($s); return $s; }); return $w->get() === $c`, `true`},
		{`$w = null; first(function () use (&$w) { $s = new Sub; $w = WeakReference::create($s); return $s; }); return $w->get()`, `null`},
		{`sum((function () { for ($i = 0; $i < 3; $i++) yield new Conn; })()) > 0`, `true`},

		// What Go did not get, because the encoding failed, goes away.
		{`$f = fopen("php://memory", "r"); fclose($f); $e = null; try { take([new Gone("a"), new Gone("b"), $f]); } catch (TypeError $e) { $m = $e->getMessage(); } unset($e); return [gone(), $m]`,
			`[["a","b"],"A Go function can take a resource only if it is an open stream"]`},
		{`$f = fopen("php://memory", "r"); fclose($f); return [swallow(fn () => [new Gone("c"), $f]), gone()]`,
			`["A Go function can take a resource only if it is an open stream",["c"]]`},
		// An object that Go has from before stays.
		{`$f = fopen("php://memory", "r"); fclose($f); $o = new Gone("d"); try { take([$o, $o, $f]); } catch (TypeError) {} $left = gone(); unset($o); return [$left, gone()]`, `[[],["d"]]`},

		// An object made by Adapt does not stay longer than Go needs it.
		{`$w = []; for ($i = 0; $i < 500; $i++) { $o = new Impl; $w[] = WeakReference::create($o); if (area($o) !== $o) return "another"; } unset($o); gc(); gc(); return count(array_filter($w, fn ($r) => $r->get()))`, `0`},
	}, extensionLife(func(string) {}))
}

// PHP's memory_limit counts what Go holds, so Go's garbage collector has to
// keep up.
func TestExtensionMemory(t *testing.T) {
	extensionCheckWith(t, gophper.Options{Args: []string{"-d", "memory_limit=64M"}}, `
		class Big { public string $s; public $self; function __construct() { $this->s = str_repeat("x", 1 << 20); } }
		class BigError extends Exception { public string $s; function __construct() { $this->s = str_repeat("x", 1 << 20); } }
		class BigConn extends Conn { public string $s; function __construct() { parent::__construct(); $this->s = str_repeat("x", 1 << 20); } }
	`, []extensionCase{
		{`for ($i = 0; $i < 300; $i++) { $big = str_repeat("x", 1 << 20); run(function () use ($big) { return strlen($big); }); } return "ok"`, `"ok"`},
		{`for ($i = 0; $i < 300; $i++) { take(new Big); } return "ok"`, `"ok"`},
		// All of them inside one Go call, and while PHP is inside another.
		{`run(function () { for ($i = 0; $i < 300; $i++) { take(new Big); } return "ok"; })`, `"ok"`},
		{`foreach (seq(300, fn () => new Big) as $v) {} return "ok"`, `"ok"`},
		{`for ($i = 0; $i < 300; $i++) { swallow(function () { throw new BigError; }); } return "ok"`, `"ok"`},
		// A PHP subclass of a Go class, which Go keeps for as long as a function runs.
		{`run(function () { for ($i = 0; $i < 300; $i++) { save(new BigConn); } return "ok"; })`, `"ok"`},
		{`run(function () { foreach (seq(300, fn () => new BigConn) as $v) {} return "ok"; })`, `"ok"`},
		// What is in use stays.
		{`$keep = []; for ($i = 0; $i < 30; $i++) { $keep[] = $b = new Big; take($b); } return count(array_filter($keep, fn ($b) => strlen($b->s) === 1 << 20))`, `30`},
	}, extensionLife(func(string) {}))
}

// The value that a reference had may have a destructor, and that may call Go.
// The rest of the result is not lost.
func TestExtensionReferenceDestructor(t *testing.T) {
	var log []string
	extensionCheck(t, `
		class O { public $o = 1; }
		class Busy { function __destruct() { for ($j = 0; $j < 20; $j++) { take(str_repeat("x", 1 << 18)); gc(); } } }
		class Fails { function __destruct() { throw new LogicException("dtor"); } }
		class T { public int $i = 1; }
	`, []extensionCase{
		{`$x = new Busy; $r = out(fn () => new O, $x); return [$r, $x]`, `[{"o":1},"new"]`},
		{`$x = new Fails; $r = null; try { $r = out(fn () => new O, $x); } catch (LogicException $e) { return [$e->getMessage(), $r, $x]; }`, `["dtor",null,"new"]`},
		// The connection is closed at once.
		{`$t = new T; try { out_conn($t->i); } catch (TypeError $e) { mark("failed"); return $e->getMessage(); }`, `"Cannot assign string to reference held by property T::$i of type int"`},
	}, extensionLife(func(s string) { log = append(log, s) }))
	if got := strings.Join(log, ","); got != "close 1,failed" {
		t.Errorf("the log is %s", got)
	}
}

// An exception of a generator's finally is not lost when Go stops early.
func TestExtensionStopsEarly(t *testing.T) {
	extensionCheck(t, `
		class A implements IteratorAggregate { function __construct(private $fail = true) {} function getIterator(): Iterator { try { yield 1; yield 2; } finally { if ($this->fail) { throw new LogicException("commit failed"); } mark("done"); } } }
		class Debug extends Conn { function __debugInfo() { return ["dbg" => 1]; } }
	`, []extensionCase{
		{`take_first(new A)`, `LogicException: commit failed`},
		{`take_first_err(new A)`, `LogicException: commit failed`},
		{`[take_first(new A(false)), take_first_err(new A(false))]`, `[1,1]`},

		{`ob_start(); var_dump(new Debug); return str_contains(ob_get_clean(), "dbg")`, `true`},

		{`$that = (new ReflectionFunction(nullary()))->getClosureThis(); (unary()->bindTo($that))(1)`, `Error: Cannot call a Go function through the Closure of another`},
		{`$that = (new ReflectionFunction(unary()))->getClosureThis(); (nullary()->bindTo($that))()`, `Error: Cannot call a Go function through the Closure of another`},
		{`$f = unary(); $that = (new ReflectionFunction($f))->getClosureThis(); return ($f->bindTo($that))(1)`, `2`},
	}, extensionLife(func(string) {}))
}

// A panic of OnRelease ends the run with an error, and only the run.
func TestExtensionReleasePanics(t *testing.T) {
	released := 0
	ext := gophper.NewExtension("panics")
	ext.Class[extensionConn]("Conn").OnRelease(func(c *extensionConn) { released++; panic(fmt.Sprint("release ", released)) }).
		Constructor(func() *extensionConn { return &extensionConn{} })
	for _, code := range []string{
		`$a = new Conn; $b = new Conn; $c = new Conn; $a = null; echo "never";`,
		`$a = new Conn; $b = new Conn; $c = new Conn;`,
	} {
		released = 0
		var out bytes.Buffer
		_, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{Args: []string{"-r", code}, Stdout: &out, Extensions: []*gophper.Extension{ext}})
		p, ok := errors.AsType[*gophper.PanicError](err)
		if !ok || p.Value != "release 1" || released != 3 || out.String() != "" {
			t.Errorf("%s: %v after %d, output %q", code, err, released, out.String())
		}
	}
}

func TestExtensionConstructorTwice(t *testing.T) {
	const ready = `Error: Conn::__construct() was called on an object that is ready already`
	var log []string
	extensionCheck(t, `
		class Twice extends Conn {
			public $m = "S";
			function __construct() { parent::__construct(function () { parent::__construct(); save($this); }); }
		}
		class Skip extends Child { function __construct() { Base::__construct(7); } }
		class Deep extends Base { function __construct() { Base::__construct(8); } }
	`, []extensionCase{
		{`new Twice`, ready},
		{`$o = (new ReflectionClass("Conn"))->newInstanceWithoutConstructor(); try { $o->__construct(fn () => $o->__construct()); } catch (Error $e) { return [$e->getMessage(), $o->id()]; }`,
			`["` + strings.TrimPrefix(ready, "Error: ") + `",4]`},
		// The memory of the first object is gone. The value makes a new one.
		{`gc(); $s = saved(); return [get_class($s), $s === saved()]`, `["Conn",true]`},
		{`new Skip`, `Error: Base::__construct() cannot make an object of class Skip, because it is a Child in Go`},
		{`(new Deep)->n()`, `8`},
		{`$c = (new ReflectionClass("Child"))->newInstanceWithoutConstructor(); (new ReflectionMethod("Base", "__construct"))->invoke($c, 5)`,
			`Error: Base::__construct() cannot make an object of class Child, because it is a Child in Go`},
	}, extensionLife(func(s string) { log = append(log, s) }))
	seen := map[string]int{}
	for _, l := range log {
		if seen[l]++; seen[l] > 1 && l != "close 2" {
			t.Errorf("%s twice: %v", l, log)
		}
	}
	for _, id := range []int{1, 2, 3, 4} {
		if seen[fmt.Sprint("close ", id)] == 0 {
			t.Errorf("connection %d was never closed: %v", id, log)
		}
	}
}

// Go sees what PHP code outside the class sees, whoever calls the Go function.
func TestExtensionScope(t *testing.T) {
	extensionCheck(t, `
		class P {
			private $x = 1; protected $y = 2; public $z = 3; public private(set) int $w = 4;
			private function m() { return "private"; } protected function n() { return "protected"; } public function o() { return "public"; }
			function go(string $f, string $name) { return $f($this, $name); }
			function peek(Conn $c, string $name) { return $c->peek($this, $name); }
			static function make(string $class) { return make($class); }
		}
		class Hidden extends P { private function __construct() {} static function own() { return make("Hidden"); } }
		class Magic { private $a = 1; private function b() { return "b"; } function __get($n) { return "get $n " . $this->a; } function __call($n, $a) { return "call $n " . $this->b(); } function go() { return [get($this, "a"), call($this, "b")]; } }
	`, []extensionCase{
		{`(new P)->go("get", "x")`, `Error: Cannot access private property P::$x`},
		{`(new P)->go("get", "y")`, `Error: Cannot access protected property P::$y`},
		{`(new P)->go("get", "z")`, `3`},
		{`(new P)->peek(new Conn, "x")`, `Error: Cannot access private property P::$x`},
		{`(new P)->go("set", "x")`, `Error: Cannot access private property P::$x`},
		{`(new P)->go("call", "m")`, `Error: Call to undefined method P::m()`},
		{`(new P)->go("call", "n")`, `Error: Call to undefined method P::n()`},
		{`(new P)->go("call", "o")`, `"public"`},
		{`get_class(P::make("P"))`, `"P"`},
		{`(new Magic)->go()`, `["get a 1","call b b"]`},
	}, extensionLife(func(string) {}))
}

// var_dump and the like show what Go declares, and run no hook of PHP.
func TestExtensionDump(t *testing.T) {
	extensionCheck(t, `
		class Hooks extends Conn { public string $pub { get { throw new LogicException("ran"); } } private string $priv { get => throw new LogicException("ran"); } public $plain = 1; }
		function dump($v) { ob_start(); var_dump($v); return preg_replace('/\s+/', " ", preg_replace('/#\d+/', "", ob_get_clean())); }
	`, []extensionCase{
		{`dump(new Hooks)`, `"object(Hooks) (2) { [\"plain\"]=> int(1) [\"number\"]=> int(1) } "`},
		{`(array) new Hooks`, `{"plain":1,"number":2}`},
		{`dump(new Conn)`, `"object(Conn) (1) { [\"number\"]=> int(3) } "`},
		{`new Conn`, `{"number":4}`},
		// These do run public hooks, for any class.
		{`json_encode(new Hooks)`, `LogicException: ran`},
	}, extensionLife(func(string) {}))
}

func TestExtensionReentry(t *testing.T) {
	const running = `Cannot resume an already running iterator`
	extensionCheck(t, `
		function junk() { return array_map(fn ($i) => str_repeat("j", 100 + $i * 4), range(0, 200)); }
	`, []extensionCase{
		{`global $it; $out = []; $it = seq(4, function ($i) use (&$out) { global $it; if ($i == 1) { try { $it->next(); } catch (Error $e) { $out[] = $e->getMessage(); } } return $i; }); foreach ($it as $v) { $out[] = $v; } return $out`,
			`[0,"` + running + `",1,2,3]`},
		{`global $it; $it = seq(2, function ($i) { global $it; if ($i == 1) $it->next(); return $i; }); foreach ($it as $v) {}`, `Error: ` + running},
		// Only the iterator has these streams, so next() closes them.
		{`global $it, $got; $got = []; $it = closers(function () { global $it, $got; if ($it) { $got[] = $it->current(); } }); $it->current(); $it->next(); $n = count($got); $j = junk(); $it = null; return [$n, $got]`, `[2,[null,null]]`},

		// fclose() of the stream whose Go code runs is refused, as for a stream
		// written in PHP.
		{`$r = reader(function () use (&$r) { $GLOBALS["ok"] = @fclose($r); $GLOBALS["j"] = junk(); }); return [fread($r, 100), $GLOBALS["ok"], fclose($r)]`, `["data",false,true]`},
		{`$r = reader(function () use (&$r) { @fclose($r); $GLOBALS["j"] = junk(); throw new LogicException("stop"); }); fgets($r)`, `LogicException: stop`},
		{`$w = writer(function () use (&$w) { $GLOBALS["ok"] = @fclose($w); $GLOBALS["j"] = junk(); }); return [fwrite($w, "abc"), $GLOBALS["ok"], fclose($w)]`, `[3,false,true]`},
		{`$w = writer(function () use (&$w) { shut($w); }); fwrite($w, "abc")`, `Error: The stream is in use, and cannot be closed now`},
		{`$m = []; $r = reader(function () use (&$r, &$m) { foreach (["fread", "fgets", "stream_get_contents"] as $f) { try { $m[] = $f($r, 9000); } catch (Error $e) { $m[] = $e->getMessage(); } } }); return [fread($r, 4), $m]`, `["data",["Cannot use a stream while its Go code runs",false,""]]`},
		{`$c = closer(function () use (&$c) { fclose($c); }); return fclose($c)`, `TypeError: fclose(): Argument #1 ($stream) must be an open stream resource`},
	}, extensionLife(func(string) {}))
}

// PHP frees streams while an exception unwinds the stack. The Go code of the
// stream can call PHP then, and the exception goes on.
func TestExtensionUnwinding(t *testing.T) {
	extensionCheck(t, `
		$log = [];
		function through(string $filter, ?string $fail = null) {
			$w = writer(function ($s) use ($fail) { $GLOBALS["log"][] = strlen($s) > 0; if ($fail) { throw new RuntimeException($fail); } });
			stream_filter_append($w, $filter);
			fwrite($w, "a");
			throw new LogicException("orig");
		}
		function closing(?string $fail = null) {
			$c = closer(function () use ($fail) { $GLOBALS["log"][] = "closed"; if ($fail) { throw new RuntimeException($fail); } });
			throw new LogicException("orig");
		}
		function logged() { $l = $GLOBALS["log"]; $GLOBALS["log"] = []; return $l; }
	`, []extensionCase{
		{`through("convert.base64-encode")`, `LogicException: orig`},
		{`logged()`, `[true]`},
		{`through("zlib.deflate")`, `LogicException: orig`},
		{`logged()`, `[true]`},
		{`through("convert.base64-encode", "write")`, `RuntimeException: write <- LogicException: orig`},
		{`logged()`, `[true]`},
		{`closing()`, `LogicException: orig`},
		{`logged()`, `["closed"]`},
		{`closing("close")`, `RuntimeException: close <- LogicException: orig`},
		{`logged()`, `["closed"]`},
		{`try { closing(); } finally { $x = run(fn () => 1); }`, `LogicException: orig`},
	}, extensionLife(func(string) {}))
}

// The end of a script closes what is open, while PHP code can still run.
func TestExtensionEndOfScript(t *testing.T) {
	const php = `class D { public $x; function __construct(public string $n = "D") {} function __destruct() { mark("gone $this->n"); } }
		function session($write) { ob_start(); ini_set("session.use_cookies", 0); session_set_save_handler(fn ($p, $n) => true, fn () => true, fn ($i) => "", $write, fn ($i) => true, fn ($m) => 0); session_id("abc"); session_start(); $_SESSION["a"] = 1; ob_end_clean(); }
	`
	for name, tt := range map[string]struct {
		code string
		exit int
		log  string
	}{
		"open stream":     {`$w = closer(function () { mark("cb"); take(new D); });`, 0, "cb,gone D"},
		"in a cycle":      {`$c = new stdClass; $c->c = $c; $c->w = closer(function () { mark("cb"); new D; }); unset($c);`, 0, "cb,gone D"},
		"in a static":     {`function f() { static $w; $w = closer(fn () => mark("cb")); } f();`, 0, "cb"},
		"newest first":    {`$a = closer(fn () => mark("a")); $b = closer(fn () => mark("b"));`, 0, "b,a"},
		"after exit":      {`$w = closer(fn () => mark("cb")); exit(3);`, 3, "cb"},
		"fails":           {`$a = closer(fn () => mark("a")); $b = closer(function () { throw new Exception("b"); });`, 255, "a"},
		"fatal":           {`$a = closer(fn () => mark("a")); $b = closer(function () { mark("b"); str_repeat("x", 1 << 30); });`, 255, "b"}, // PHP runs no code after that
		"by a destructor": {`class E { function __destruct() { $GLOBALS["w"] = closer(fn () => mark("late")); } } $e = new E;`, 0, "late"},
		"session":         {`session(function ($i, $d) { mark("write"); $o = new D; take($o); $o = null; for ($i = 0; $i < 3000; $i++) { $l[] = new ArrayObject; } take($l); return true; });`, 0, "write,gone D"},
		"session stream":  {`$w = closer(fn () => mark("cb")); session(function ($i, $d) { mark("write"); $GLOBALS["v"] = closer(fn () => mark("cb2")); return true; });`, 0, "write,cb2,cb"},
		"session fails":   {`$w = closer(fn () => mark("cb")); session(function ($i, $d) { throw new Exception("no"); });`, 255, "cb"},
		"session exits":   {`$w = closer(fn () => mark("cb")); session(function ($i, $d) { mark("write"); run(function () { exit(4); }); return true; });`, 4, "write,cb"},
		"exit, then Go":   {`class X { function __destruct() { mark("a"); mark("b"); run(fn () => mark("c")); } } function f() { $x = new X; ignore(function () { exit(3); }, $x); mark("never"); } f();`, 3, "a,b,c"},
		"exit, stream":    {`$r = reader(function () { static $n = 0; if (!$n++) { exit(6); } }); class X { function __construct(public $r) {} function __destruct() { mark("a"); try { fread($this->r, 1); } catch (Throwable $e) { mark(get_class($e)); } mark("b"); } } function f($r) { $x = new X($r); fread($r, 1); } f($r);`, 6, "a,b"},
		"held":            {`take($d = new D("held")); unset($d); $c = new Conn; mark("end");`, 0, "end,close 1,gone held"},
		"generator":       {`function g() { try { yield new Conn; } finally { run(fn () => mark("finally")); } } $g = g(); take($g); $g->current(); mark("end");`, 0, "end,finally,close 1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var log []string
			var out bytes.Buffer
			exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
				Args:   []string{"-d", "error_log=/dev/null", "-d", "display_errors=0", "-r", php + tt.code + ` echo "end";`},
				Stdout: &out, Extensions: []*gophper.Extension{extensionLife(func(s string) { log = append(log, s) })},
			})
			if err != nil || exit != tt.exit {
				t.Errorf("exit %d, %v, %s", exit, err, out.String())
			}
			if got := strings.Join(log, ","); got != tt.log {
				t.Errorf("got  %s\nwant %s", got, tt.log)
			}
		})
	}
}
