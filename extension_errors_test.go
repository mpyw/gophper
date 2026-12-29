//declscope:namespace extension

package gophper_test

import (
	"context"
	"fmt"
	"io"
	"iter"
	"math"
	"math/rand/v2"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper"
)

// Values of a wrong type inside an array, which PHP does not check: for every
// type of Go, and every kind of PHP value.
func TestExtensionMismatches(t *testing.T) {
	type point struct{ X int }
	ext := gophper.NewExtension("deep")
	ext.Class[extensionCircle]("Circle").Constructor(func(r float64) *extensionCircle { return &extensionCircle{r} }).Params("r")
	ext.Class[extensionKeyError]("KeyError").Extends("LogicException")
	ext.Interface[ExtensionShape]("Shape")
	ext.Enum[extensionSuit]("Suit").Case("Hearts", extensionHearts)
	ext.Enum[extensionStatus]("Status").Case("On", 1)
	ext.Func("bools", func([]bool) {}).Params("v")
	ext.Func("ints", func([]int) {}).Params("v")
	ext.Func("uints", func([]uint8) {}).Params("v").Doc("bytes")
	ext.Func("uint16s", func([]uint16) {}).Params("v")
	ext.Func("floats", func([]float64) {}).Params("v")
	ext.Func("strings", func([]string) {}).Params("v")
	ext.Func("blobs", func([][]byte) {}).Params("v")
	ext.Func("lists", func([][]int) {}).Params("v")
	ext.Func("maps", func([]map[string]int) {}).Params("v")
	ext.Func("int_maps", func([]map[int8]int) {}).Params("v")
	ext.Func("points", func([]point) {}).Params("v")
	ext.Func("circles", func([]*extensionCircle) {}).Params("v")
	ext.Func("shapes", func([]ExtensionShape) {}).Params("v")
	ext.Func("suits", func([]extensionSuit) {}).Params("v")
	ext.Func("times", func([]time.Time) {}).Params("v")
	ext.Func("objects", func(v []*gophper.Object) []*gophper.Object { return v }).Params("v")
	ext.Func("funcs", func([]func() error) {}).Params("v")
	ext.Func("seqs", func([]iter.Seq[int]) {}).Params("v")
	ext.Func("streams", func([]io.Reader) {}).Params("v")
	ext.Func("ptrs", func([]*int) {}).Params("v")
	values := []struct{ code, name string }{
		{`null`, "null"}, {`false`, "false"}, {`true`, "true"}, {`1`, "int"}, {`1.5`, "float"}, {`"x"`, "string"}, {`[]`, "array"},
		{`$s`, "stdClass"}, {`new Circle(1)`, "Circle"}, {`Suit::Hearts`, "Suit"}, {`Status::On`, "Status"},
		{`new DateTime`, "DateTime"}, {`fopen("php://memory", "r")`, "resource"}, {`strlen(...)`, "Closure"},
	}
	// takes are the values each type takes besides its own name.
	takes := map[string]struct {
		want string
		ok   []string
	}{
		"bools": {"bool", []string{"true", "false"}}, "ints": {"int", nil}, "uint16s": {"int", nil}, "floats": {"float", []string{"int"}},
		"strings": {"string", nil}, "blobs": {"string", nil}, "lists": {"array", nil}, "maps": {"array", nil}, "int_maps": {"array", nil},
		"circles": {"Circle", nil}, "shapes": {"Shape", []string{"Circle", "Suit"}}, "suits": {"Suit", nil}, "times": {"DateTimeInterface", []string{"DateTime"}},
		"funcs": {"callable", []string{"Closure"}},
		"seqs":  {"iterable", []string{"array"}}, "streams": {"resource", nil}, "ptrs": {"?int", []string{"int", "null"}},
	}
	var cases []extensionCase
	for f, take := range takes {
		for _, v := range values {
			want := `null`
			if v.name != take.want && !strings.Contains(" "+strings.Join(take.ok, " ")+" ", " "+v.name+" ") {
				want = `TypeError: ` + f + `(): Argument #1 ($v)[0] must be of type ` + take.want + `, ` + v.name + ` given`
			}
			cases = append(cases, extensionCase{f + `([` + v.code + `])`, want})
		}
	}
	extensionCheck(t, ``, cases, ext)

	extensionCheck(t, `class Sub extends stdClass {} class Call { function __invoke() {} }`, []extensionCase{
		{`uints([1])`, `TypeError: uints(): Argument #1 ($v) must be of type string, array given`},
		{`uint16s([65536])`, `ValueError: uint16s(): Argument #1 ($v)[0] must be between 0 and 65535`},
		{`maps([[5 => 1]])`, `null`},
		{`int_maps([[128 => 1]])`, `ValueError: int_maps(): Argument #1 ($v)[0] has the key 128, which is out of range`},
		{`int_maps([["x" => 1]])`, `ValueError: int_maps(): Argument #1 ($v)[0] must have int keys only`},
		{`lists([["a" => 1]])`, `ValueError: lists(): Argument #1 ($v)[0] must be a list`},
		{`points([[]])`, `TypeError: points(): Argument #1 ($v)[0]["X"] must be of type int, none given`},
		{`points([["X" => 1, "more" => new Circle(1)]])`, `null`},
		{`points([["X" => 1, 7 => 1]])`, `null`},
		{`points([1])`, `TypeError: points(): Argument #1 ($v)[0] must be of type array, int given`},
		{`$c = new Circle(2); $o = [$s, $c, Suit::Hearts, new Sub]; return objects($o) === $o`, `true`},
		{`objects([1])`, `TypeError: objects(): Argument #1 ($v)[0] must be of type object, int given`},
		{`objects([fopen("php://memory", "r")])`, `TypeError: objects(): Argument #1 ($v)[0] must be of type object, resource given`},
		{`circles([new Circle(1), $s])`, `TypeError: circles(): Argument #1 ($v)[1] must be of type Circle, stdClass given`},
		{`funcs([new Call, fn () => 1])`, `null`},
		{`seqs([new ArrayObject, (fn () => yield 1)()])`, `null`},
		{`circles([new LogicException])`, `TypeError: circles(): Argument #1 ($v)[0] must be of type Circle, LogicException given`},
	}, ext)
}

// An object that stands for a Go value, in the hands of Go code that takes any
// object of PHP.
func TestExtensionObjectOfGoValue(t *testing.T) {
	ext := gophper.NewExtension("both")
	circle := ext.Class[extensionCircle]("Circle").Open()
	circle.Constructor(func(r float64) *extensionCircle { return &extensionCircle{r} }).Params("r")
	circle.Method("area", (*extensionCircle).Area)
	ext.Interface[ExtensionShape]("Shape")
	ext.Func("class_of", func(o *gophper.Object) string { return o.Class() }).Params("o")
	ext.Func("same", func(o *gophper.Object) *gophper.Object { return o }).Params("o")
	ext.Func("twice", func(a, b *gophper.Object) bool { return a == b }).Params("a", "b")
	ext.Func("get", func(ctx context.Context, o *gophper.Object, p string) (any, error) { return o.Get(ctx, p) }).Params("o", "p")
	ext.Func("set", func(ctx context.Context, o *gophper.Object, p string, v any) error { return o.Set(ctx, p, v) }).Params("o", "p", "v")
	ext.Func("call", func(ctx context.Context, o *gophper.Object, m string) (any, error) { return o.Call(ctx, m) }).Params("o", "m")
	var kept *gophper.Object
	ext.Func("keep", func(o *gophper.Object) { kept = o }).Params("o")
	ext.Func("kept", func() *gophper.Object { return kept })
	ext.Func("make", func(ctx context.Context, class string) (*gophper.Object, error) { return gophper.New(ctx, class, 3.0) }).Params("class")
	ext.Func("typed_nil", func() ExtensionShape { return (*extensionCircle)(nil) })
	ext.Func("typed_nil_any", func() any { return (*extensionCircle)(nil) })
	extensionCheck(t, `class Ring extends Circle { public $hole = 1; function name() { return "ring"; } }`, []extensionCase{
		{`[class_of(new Circle(1)), class_of(new Ring(1)), class_of($s)]`, `["Circle","Ring","stdClass"]`},
		{`$c = new Ring(1); return same($c) === $c`, `true`},
		{`$c = new Ring(1); return [twice($c, $c), twice($c, new Ring(1))]`, `[true,false]`},
		{`$c = new Ring(1); set($c, "hole", 5); return [get($c, "hole"), $c->hole, call($c, "name"), call($c, "area")]`, `[5,5,"ring",3.0]`},
		{`$c = new Ring(2); $c->hole = 7; keep($c); unset($c); gc_collect_cycles(); return [kept()->hole, kept()->area(), kept() === kept()]`, `[7,12.0,true]`},
		{`[make("Ring")::class, make("Ring")->area(), make("ArrayObject")]`, `TypeError: ArrayObject::__construct(): Argument #1 ($array) must be of type array, float given`},
		{`make("Nope")`, `Error: Class "Nope" not found`},
		{`make("Shape")`, `Error: Cannot instantiate interface Shape`},
		{`typed_nil()`, `TypeError: typed_nil(): Return value must be of type Shape, null returned`},
		{`typed_nil_any()`, `null`},
	}, ext)
}

// extensionRandom makes a value that is the same after a trip through PHP.
func extensionRandom(r *rand.Rand, depth int) any {
	n := r.IntN(9)
	if depth == 0 {
		n = r.IntN(6)
	}
	switch n {
	case 0:
		return nil
	case 1:
		return r.IntN(2) == 0
	case 2:
		return int64(int32(r.Uint32())) >> r.IntN(32)
	case 3:
		return math.Ldexp(r.Float64()-0.5, r.IntN(2000)-1000)
	case 4, 5:
		b := make([]byte, r.IntN(40))
		for i := range b {
			b[i] = byte(r.Uint32())
		}
		return string(b)
	case 6:
		// Not a list, whatever the keys are.
		m := map[string]any{"k": extensionRandom(r, depth-1)}
		for range r.IntN(5) {
			m[strconv.Itoa(int(int32(r.Uint32())>>r.IntN(32)))] = extensionRandom(r, depth-1)
			m[fmt.Sprintf("%q", rune(r.IntN(0x3000)))] = extensionRandom(r, depth-1)
		}
		return m
	}
	l := make([]any, r.IntN(6))
	for i := range l {
		l[i] = extensionRandom(r, depth-1)
	}
	return l
}

// Random values survive the way to PHP and back, in either direction.
func TestExtensionRandom(t *testing.T) {
	seed := rand.Uint64()
	r := rand.New(rand.NewPCG(seed, 0))
	var sent any
	trips := 0
	ext := gophper.NewExtension("trips")
	ext.Func("next_value", func() any { sent = extensionRandom(r, 5); return sent })
	ext.Func("took", func(v any) (any, error) {
		trips++
		if !reflect.DeepEqual(v, sent) {
			return nil, fmt.Errorf("seed %d: sent %#v, got %#v", seed, sent, v)
		}
		return v, nil
	}).Params("v")
	ext.Func("through", func(f func(any) (any, error), v any) (any, error) { return f(v) }).Params("f", "v")
	extensionCheck(t, ``, []extensionCase{
		{`for ($i = 0; $i < 3000; $i++) { $v = next_value(); $w = took($v); if ($w !== $v || through(fn ($x) => $x, $v) !== $v || unserialize(serialize($v)) !== $v) { throw new Exception("differs: " . serialize($v)); } } return $i`, `3000`},
	}, ext)
	if trips != 3000 {
		t.Errorf("seed %d: %d trips", seed, trips)
	}
}

// Mistakes in the names of parameters and in types.
func TestExtensionParamErr(t *testing.T) {
	for want, define := range map[string]func(*gophper.Extension){
		`the only attribute a parameter can have is #[SensitiveParameter]`: func(e *gophper.Extension) { e.Func("f", func(int) {}).Params("#[Pure] a") },
		`nothing after =`:                              func(e *gophper.Extension) { e.Func("f", func(int) {}).Params("a =") },
		`a default cannot use new`:                     func(e *gophper.Extension) { e.Func("f", func(any) {}).Params("a = new Foo") },
		`no parameter name`:                            func(e *gophper.Extension) { e.Func("f", func(int) {}).Params("  ") },
		`"1a" is not a parameter name`:                 func(e *gophper.Extension) { e.Func("f", func(int) {}).Params("1a") },
		`"this" is not a parameter name`:               func(e *gophper.Extension) { e.Func("f", func(int) {}).Params("$this") },
		`write the ? before the type, as in "?int $a"`: func(e *gophper.Extension) { e.Func("f", func(*int) {}).Params("int ?a") },
		`"int||string" is not a PHP type`:              func(e *gophper.Extension) { e.Func("f", func(any) {}).Params("int||string a") },
		`write class names without the leading \`:      func(e *gophper.Extension) { e.Func("f", func(any) {}).Params(`\Foo a`) },
		`int|INT: int is there twice`:                  func(e *gophper.Extension) { e.Func("f", func(any) {}).Params("int|INT a") },
		`mixed|int: mixed stands alone`:                func(e *gophper.Extension) { e.Func("f", func(any) {}).Params("mixed|int a") },
		`bool|true: bool includes true and false`:      func(e *gophper.Extension) { e.Func("f", func(any) {}).Params("bool|true a") },
		`?int|string: ? goes before a single type`:     func(e *gophper.Extension) { e.Func("f", func(any) {}).Params("?int|string a") },
		`never is not supported`:                       func(e *gophper.Extension) { e.Func("f", func() any { return nil }).Returns("never") },
		`a variadic parameter cannot have a default`:   func(e *gophper.Extension) { e.Func("f", func(...int) {}).Params("a = 1") },
		`a variadic parameter cannot be a reference`:   func(e *gophper.Extension) { e.Func("f", func(...*int) {}).Params("&a") },
		`extension "1x": not a name PHP can use`:       func(e *gophper.Extension) { *e = *gophper.NewExtension("1x") },
		`the keys of a PHP array are strings and ints`: func(e *gophper.Extension) { e.Func("f", func(map[float64]int) {}).Params("a") },
		`*[]int has no PHP type: []int can be nil`:     func(e *gophper.Extension) { e.Func("f", func([]*[]int) {}).Params("a") },
		`has no exported fields to make an array of`:   func(e *gophper.Extension) { e.Func("f", func([]struct{ a int }) {}).Params("a") },
		`is a function, which an array cannot hold`:    func(e *gophper.Extension) { e.Func("f", func(struct{ F func() }) {}).Params("a") },
		`field C of`:                            func(e *gophper.Extension) { e.Func("f", func(struct{ C chan int }) {}).Params("a") },
		`register it with ext.Interface[error]`: func(e *gophper.Extension) { e.Func("f", func([]error) {}).Params("a") },
		`key of iter.Seq2[chan int,int]`:        func(e *gophper.Extension) { e.Func("f", func() iter.Seq2[chan int, int] { return nil }) },
		`result of func() chan int`:             func(e *gophper.Extension) { e.Func("f", func(func() chan int) {}).Params("a") },
		`Convert: string becomes int, which is converted itself`: func(e *gophper.Extension) {
			e.Convert(func(string) int { return 0 }, func(int) (string, error) { return "", nil })
			e.Convert(func(int) bool { return false }, func(bool) (int, error) { return 0, nil })
			e.Func("f", func(string) {}).Params("a")
		},
		`becomes chan int has no PHP type`: func(e *gophper.Extension) {
			e.Convert[string, chan int](func(string) chan int { return nil }, nil)
			e.Func("f", func() string { return "" })
		},
		`string is for results only`: func(e *gophper.Extension) {
			e.Convert[string, int](func(string) int { return 0 }, nil)
			e.Func("f", func(string) {}).Params("a")
		},
		`class A: property $1x: not a name`: func(e *gophper.Extension) {
			e.Class[extensionCircle]("A").Property("1x", func(*extensionCircle) int { return 0 })
		},
		`which has a Go value`: func(e *gophper.Extension) {
			e.Class[extensionCircle]("B").Open()
			e.Exception("X").Extends("KeyErr")
			e.Class[extensionKeyError]("KeyErr").Extends("Exception").Open()
		},
	} {
		t.Run(want, func(t *testing.T) {
			ext := gophper.NewExtension("bad")
			define(ext)
			if err := ext.Err(); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "extension_errors_test.go:") {
				t.Error(err)
			}
		})
	}
	if err := gophper.NewExtension("x").Err(nil); err == nil || err.Error() != "gophper: a nil Extension" {
		t.Error(err)
	}
}

// Property.Type narrows what reflection says.
func TestExtensionPropertyType(t *testing.T) {
	ext := gophper.NewExtension("props")
	c := ext.Class[extensionCircle]("Circle")
	c.Constructor(func() *extensionCircle { return &extensionCircle{} })
	var held any = 1
	c.Property("any", func(*extensionCircle) any { return held }).Set(func(_ *extensionCircle, v any) { held = v }).Type("int|string|null").Doc("Text.")
	c.Property("list", func(*extensionCircle) []int { return []int{1} }).Doc("Numbers.")
	extensionCheck(t, ``, []extensionCase{
		{`(string) (new ReflectionProperty("Circle", "any"))->getType()`, `"string|int|null"`},
		{`(new ReflectionProperty("Circle", "list"))->getDocComment()`, `"/**\n * Numbers.\n *\n * @var list<int>\n */"`},
		{`$c = new Circle; $c->any = "x"; return $c->any`, `"x"`},
		{`$c = new Circle; $c->any = null; return $c->any`, `null`},
		{`$c = new Circle; $c->any = []`, `TypeError: Circle::$any::set(): Argument #1 ($value) must be of type string|int|null, array given`},
	}, ext)
}
