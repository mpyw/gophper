//declscope:namespace extension

package gophper_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/mpyw/gophper"
)

// ExtensionShape is implemented by Go and by PHP.
type ExtensionShape interface {
	Area() (float64, error)
	Name() string
}

type extensionCircle struct{ r float64 }

func (c *extensionCircle) Area() (float64, error) {
	if c.r < 0 {
		return 0, errors.New("negative")
	}
	return c.r * c.r * 3, nil
}
func (c *extensionCircle) Name() string { return "circle" }

type extensionSuit string

const (
	extensionHearts extensionSuit = "h"
	extensionSpades extensionSuit = "s"
)

func (s extensionSuit) Label() string          { return "suit " + string(s) }
func (s extensionSuit) Area() (float64, error) { return 1, nil }
func (s extensionSuit) Name() string           { return string(s) }

type extensionStatus uint8

func TestExtensionInterface(t *testing.T) {
	ext := gophper.NewExtension("shapes")
	shape := ext.Interface[ExtensionShape]("Shape").Doc("A shape.").Const("SIDES", 4)
	shape.Method("area", ExtensionShape.Area)
	shape.Method("name", ExtensionShape.Name).Doc("The name.")
	shape.Adapt(func(o *gophper.Object) ExtensionShape { return &extensionAdapted{o} })
	circle := ext.Class[extensionCircle]("Circle").Implements("Shape", "JsonSerializable")
	circle.Constructor(func(r float64) *extensionCircle { return &extensionCircle{r} }).Params("r")
	circle.Method("area", (*extensionCircle).Area)
	circle.Method("name", (*extensionCircle).Name)
	circle.Method("jsonSerialize", func(c *extensionCircle) any { return []any{"circle", c.r} })
	suit := ext.Enum[extensionSuit]("Suit").Case("Hearts", extensionHearts).Case("Spades", extensionSpades).Implements("Shape")
	suit.Method("area", extensionSuit.Area)
	suit.Method("name", extensionSuit.Name)
	ext.Func("describe", func(ctx context.Context, s ExtensionShape) (string, error) {
		if a, ok := s.(*extensionAdapted); ok {
			v, err := a.o.Call(ctx, "area")
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("php %v %T", v, s), nil
		}
		a, err := s.Area()
		return fmt.Sprintf("%s %v", s.Name(), a), err
	}).Params("s")
	ext.Func("same_shape", func(a, b ExtensionShape) bool { return a == b }).Params("a", "b")
	ext.Func("shape_back", func(s ExtensionShape) ExtensionShape { return s }).Params("s")
	ext.Func("shape_any", func(s ExtensionShape) any { return s }).Params("s")
	ext.Func("shapes", func(s []ExtensionShape) []ExtensionShape { return s }).Params("s")
	ext.Func("maybe_shape", func(s ExtensionShape) bool { return s != nil }).Params("s = null")
	ext.Func("foreign", func() ExtensionShape { return extensionForeign{} })
	ext.Func("nil_shape", func() ExtensionShape { return nil })
	ext.Func("nil_shape_ok", func() ExtensionShape { return nil }).Returns("?Shape")
	sealed := ext.Interface[extensionSealed]("Sealed")
	sealed.Method("name", extensionSealed.Name)
	ext.Class[extensionSealedImpl]("Impl").Implements("Sealed").Method("name", (*extensionSealedImpl).Name)
	extensionCheck(t, `
		class Square implements Shape { function __construct(private $a) {} function area(): float { return $this->a ** 2; } function name(): string { return "square"; } }
		class Broken implements Shape { function area(): float { throw new DomainException("no area"); } function name(): string { return "b"; } }
	`, []extensionCase{
		{`describe(new Circle(2))`, `"circle 12"`},
		{`describe(new Circle(-1))`, `RuntimeException: negative`},
		{`describe(new Square(3))`, `"php 9 *gophper_test.extensionAdapted"`},
		{`describe(new Broken)`, `DomainException: no area`},
		{`describe(Suit::Hearts)`, `"h 1"`},
		{`describe(new stdClass)`, `TypeError: describe(): Argument #1 ($s) must be of type Shape, stdClass given`},
		{`$s = new Square(1); return [same_shape($s, $s), same_shape($s, new Square(1)), same_shape(Suit::Hearts, Suit::Hearts)]`, `[true,false,true]`},
		{`$s = new Square(1); return [shape_back($s) === $s, shape_any($s) === $s, shapes([$s, $s])[1] === $s]`, `[true,true,true]`},
		{`$s = new Circle(1); return [shape_back($s) === $s, shape_any($s) === $s, shapes([$s])[0] === $s]`, `[true,true,true]`},
		{`[shape_back(Suit::Spades), shape_any(Suit::Spades)]`, `["s","s"]`},
		{`shapes([1])`, `TypeError: shapes(): Argument #1 ($s)[0] must be of type Shape, int given`},
		{`[maybe_shape(), maybe_shape(null), maybe_shape(new Circle(1))]`, `[false,false,true]`},
		{`foreign()`, `Error: foreign(): Return value: a gophper_test.extensionForeign is not a value of a registered class`},
		{`nil_shape()`, `TypeError: nil_shape(): Return value must be of type Shape, null returned`},
		{`nil_shape_ok()`, `null`},
		{`new Circle(2)`, `["circle",2.0]`},
		{`[Shape::SIDES, Circle::SIDES]`, `[4,4]`},
		{`$r = new ReflectionClass("Shape"); return [$r->isInterface(), $r->getDocComment(), sign($r->getMethod("area")), $r->getMethod("area")->isAbstract()]`, `[true,"/**\n * A shape.\n */","(): float",true]`},
		{`(new ReflectionClass("Impl"))->getInterfaceNames()`, `["Sealed"]`},
	}, ext)
	for code, want := range map[string]string{
		`class X implements Sealed { function name(): string { return ""; } }`:          "Sealed",
		`class X implements Shape {}`:                                                   "contains 2 abstract methods",
		`class X extends Circle {}`:                                                     "final class",
		`class X extends Suit {}`:                                                       "cannot extend enum Suit",
		`enum E: string implements Sealed { case A = "a"; function name(): string {} }`: "Sealed",
	} {
		var out strings.Builder
		exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{Args: []string{"-r", code + " echo 'ran';"}, Stdout: &out, Extensions: []*gophper.Extension{ext}})
		if err != nil || exit != 255 || !strings.Contains(out.String(), "Fatal error") || !strings.Contains(out.String(), want) || strings.Contains(out.String(), "ran") {
			t.Errorf("%s: exit %d, %v, %s", code, exit, err, out.String())
		}
	}
}

type extensionAdapted struct{ o *gophper.Object }

func (a *extensionAdapted) Area() (float64, error) { return 0, errors.New("needs a ctx") }
func (a *extensionAdapted) Name() string           { return "adapted" }

func extensionDescribe(v any) string {
	if o, ok := v.(*gophper.Object); ok {
		return "object " + o.Class()
	}
	return fmt.Sprintf("%T %v", v, v)
}

type extensionForeign struct{}

func (extensionForeign) Area() (float64, error) { return 0, nil }
func (extensionForeign) Name() string           { return "" }

type extensionSealed interface{ Name() string }
type extensionSealedImpl struct{ _ int }

func (*extensionSealedImpl) Name() string { return "sealed" }

func TestExtensionEnum(t *testing.T) {
	ext := gophper.NewExtension("enums")
	suit := ext.Enum[extensionSuit]("Suit").Case("Hearts", extensionHearts).Case("Spades", extensionSpades).Doc("A suit.").Const("WILD", "x")
	suit.Method("label", extensionSuit.Label)
	suit.Static("best", func() extensionSuit { return extensionSpades })
	ext.Enum[extensionStatus](`App\Status`).Case("On", 1).Case("Off", 0)
	ext.Func("suit", func(s extensionSuit) extensionSuit { return s }).Params("s = Suit::Hearts")
	ext.Func("maybe_suit", func(s *extensionSuit) *extensionSuit { return s }).Params("s = null")
	ext.Func("suits", func(s ...extensionSuit) []extensionSuit { return s }).Params("s")
	ext.Func("count_suits", func(s map[string]extensionSuit) map[string]extensionSuit { return s }).Params("s")
	ext.Func("bad_suit", func() extensionSuit { return "q" })
	ext.Func("bad_status", func() extensionStatus { return 9 })
	ext.Func("status", func(s extensionStatus) uint8 { return uint8(s) }).Params("s")
	ext.Func("any_enum", func(v any) (string, error) { return extensionDescribe(v), nil }).Params("v")
	ext.Func("any_back", func(v any) any { return v }).Params("v")
	ext.Func("object", func(o *gophper.Object) *gophper.Object { return o }).Params("o")
	ext.Func("suit_label", func(ctx context.Context, o *gophper.Object) (any, error) { return o.Call(ctx, "label") }).Params("o")
	extensionCheck(t, `enum Mine: string { case A = "a"; }`, []extensionCase{
		{`suit()`, `"h"`},
		{`suit() === Suit::Hearts`, `true`},
		{`suit(Suit::Spades)->name`, `"Spades"`},
		{`suit("h")`, `TypeError: suit(): Argument #1 ($s) must be of type Suit, string given`},
		{`suit(Mine::A)`, `TypeError: suit(): Argument #1 ($s) must be of type Suit, Mine given`},
		{`[maybe_suit(), maybe_suit(Suit::Spades)]`, `[null,"s"]`},
		{`suits(Suit::Hearts, Suit::Spades)`, `["h","s"]`},
		{`count_suits(["a" => Mine::A])`, `TypeError: count_suits(): Argument #1 ($s)["a"] must be of type Suit, Mine given`},
		{`bad_suit()`, `ValueError: bad_suit(): Return value: "q" is not a valid backing value for enum Suit`},
		{`bad_status()`, `ValueError: bad_status(): Return value: 9 is not a valid backing value for enum App\Status`},
		{`status(App\Status::On)`, `1`},
		{`App\Status::from(0)`, `0`},
		{`App\Status::tryFrom(5)`, `null`},
		{`Suit::from("s")->label()`, `"suit s"`},
		{`Suit::best()`, `"s"`},
		{`Suit::cases()`, `["h","s"]`},
		{`Suit::WILD`, `"x"`},
		{`any_enum(Suit::Hearts)`, `"gophper_test.extensionSuit h"`},
		{`any_enum(Mine::A)`, `"object Mine"`},
		{`[any_back(Suit::Hearts) === Suit::Hearts, any_back(Mine::A) === Mine::A, object(Suit::Hearts) === Suit::Hearts, object(Mine::A) === Mine::A]`, `[true,true,true,true]`},
		{`suit_label(Suit::Hearts)`, `"suit h"`},
		{`$r = new ReflectionEnum("Suit"); return [(string) $r->getBackingType(), $r->isBacked(), $r->getDocComment(), $r->getExtensionName(), sign($r->getMethod("best"))]`, `["string",true,"/**\n * A suit.\n */","enums","(): Suit"]`},
		{`(string) (new ReflectionEnum('App\Status'))->getBackingType()`, `"int"`},
		{`(new ReflectionFunction("suit"))->getParameters()[0]->getDefaultValue()`, `"h"`},
		{`match (suit()) { Suit::Hearts => "yes", Suit::Spades => "no" }`, `"yes"`},
		{`unserialize(serialize(Suit::Hearts)) === Suit::Hearts`, `true`},
		{`var_export(Suit::Hearts, true)`, `"\\Suit::Hearts"`},
	}, ext)
}

type extensionKeyError struct {
	Key string `php:"key"`
	why error
}

func (e *extensionKeyError) Error() string { return "no key " + e.Key }
func (e *extensionKeyError) Unwrap() error { return e.why }

func TestExtensionExceptions(t *testing.T) {
	errGone, errOther := errors.New("gone"), errors.New("other")
	ext := gophper.NewExtension("fails")
	ext.Class[extensionKeyError](`Cache\KeyError`).Extends("InvalidArgumentException").Fields("key").Open().
		Constructor(func(key string) (*extensionKeyError, error) {
			if key == "" {
				return nil, errors.New("empty key")
			}
			return &extensionKeyError{Key: key}, nil
		}).Params("key")
	notFound := ext.Exception("NotFound").Match(sql.ErrNoRows, errGone).Doc("Nothing there.")
	ext.Exception("DeepNotFound").Extends("NotFound")
	ext.Exception("Fatal").Extends("Error")
	other := gophper.NewExtension("fails2")
	other.Exception("Other").Match(errOther, errGone)
	other.Func("other_gone", func() error { return errGone })
	shared := &extensionKeyError{Key: "shared"}
	fail := map[string]error{
		"plain": errors.New("plain"), "throw": gophper.Throw("DomainException", "d"), "new": notFound.New("user 1"),
		"new wrapped": fmt.Errorf("ctx: %w", notFound.New("user 1")), "match": sql.ErrNoRows, "match wrapped": fmt.Errorf("query: %w", sql.ErrNoRows),
		"class": &extensionKeyError{Key: "k"}, "class wrapped": fmt.Errorf("outer: %w", &extensionKeyError{Key: "k"}),
		"joined": errors.Join(errors.New("x"), &extensionKeyError{Key: "j"}), "throw beats class": errors.Join(&extensionKeyError{Key: "j"}, gophper.Throw("LogicException", "l")),
		"class beats match": &extensionKeyError{Key: "k", why: sql.ErrNoRows}, "other": errOther, "gone": errGone, "typed nil": (*extensionKeyError)(nil),
		"nope": gophper.Throw("Nope", "n"), "not throwable": gophper.Throw("ArrayObject", "n"), "abstract": gophper.Throw("Throwable", "n"),
		"shared": shared, "error": gophper.Throw("Error", "e"), "fatal": gophper.Throw("Fatal", "f"), "nul": errors.New("a\x00b"), "utf8": errors.New("日本"),
	}
	ext.Func("fail", func(name string) (int, error) { return 1, fail[name] }).Params("name")
	ext.Func("unwrap", func(f func() error) string {
		err := f()
		k, ok := errors.AsType[*extensionKeyError](err)
		if !ok {
			return fmt.Sprintf("%T", err)
		}
		return fmt.Sprint(k.Key, " ", k == shared)
	}).Params("f")
	ext.Func("key_of", func(e *extensionKeyError) string { return e.Key }).Params("e")
	extensionCheck(t, `
		class MyKey extends Cache\KeyError { public $more = 1; }
		class NoParent extends Cache\KeyError { function __construct() {} }
	`, []extensionCase{
		{`fail("nothing")`, `1`},
		{`fail("plain")`, `RuntimeException: plain`},
		{`fail("throw")`, `DomainException: d`},
		{`fail("new")`, `NotFound: user 1`},
		{`fail("new wrapped")`, `NotFound: ctx: user 1`},
		{`fail("match")`, `NotFound: sql: no rows in result set`},
		{`fail("match wrapped")`, `NotFound: query: sql: no rows in result set`},
		{`fail("class")`, `Cache\KeyError: no key k`},
		{`fail("class wrapped")`, `Cache\KeyError: no key k`},
		{`fail("joined")`, `Cache\KeyError: no key j`},
		{`fail("throw beats class")`, "LogicException: no key j\nl"},
		{`fail("class beats match")`, `Cache\KeyError: no key k`},
		{`fail("other")`, `Other: other`},
		{`fail("gone")`, `NotFound: gone`},
		{`other_gone()`, `Other: gone`},
		{`fail("nope")`, `Error: Go threw "Nope", which is not a class of exceptions: n`},
		{`fail("not throwable")`, `Error: Go threw "ArrayObject", which is not a class of exceptions: n`},
		{`fail("abstract")`, `Error: Go threw "Throwable", which is not a class of exceptions: n`},
		{`fail("error")`, `Error: e`},
		{`fail("fatal")`, `Fatal: f`},
		{`fail("utf8")`, `RuntimeException: 日本`},
		{`try { fail("nul"); } catch (Exception $e) { return bin2hex($e->getMessage()); }`, `"610062"`},
		{`try { fail("class"); } catch (InvalidArgumentException $e) { return [$e->key, $e->getCode(), $e->getLine() > 0, $e->getPrevious(), key_of($e)]; }`, `["k",0,true,null,"k"]`},
		{`$a = []; for ($i = 0; $i < 2; $i++) { try { fail("shared"); } catch (Exception $e) { $a[] = $e; } } return $a[0] === $a[1]`, `true`},
		{`$e = new Cache\KeyError("z"); return [$e->getMessage(), $e->key, $e instanceof InvalidArgumentException]`, `["no key z","z",true]`},
		{`throw new Cache\KeyError("z")`, `Cache\KeyError: no key z`},
		{`new Cache\KeyError("")`, `RuntimeException: empty key`},
		{`$e = new MyKey("q"); return [$e->getMessage(), $e->more, key_of($e)]`, `["no key q",1,"q"]`},
		{`key_of(new NoParent)`, `Error: The object of class NoParent is not ready, because its constructor failed or was not called`},
		{`unwrap(fn () => fail("shared"))`, `"shared true"`},
		{`unwrap(function () { throw new MyKey("m"); })`, `"m false"`},
		{`unwrap(function () { throw new Exception; })`, `"*gophper.Exception"`},
		{`throw new NotFound("php", 5, new Exception("p"))`, `NotFound: php <- Exception: p`},
		{`[is_subclass_of("DeepNotFound", "NotFound"), is_subclass_of("NotFound", "RuntimeException"), is_subclass_of("Fatal", "Error")]`, `[true,true,true]`},
		{`(new ReflectionClass("NotFound"))->getDocComment()`, `"/**\n * Nothing there.\n */"`},
		{`strlen((string) new Cache\KeyError("z")) > 10`, `true`},
		{`clone new Cache\KeyError("z")`, `Error: Trying to clone an uncloneable object of class Cache\KeyError`},
	}, ext, other)
}

type extensionAll struct {
	I8   int8           `php:"i8"`
	U    uint           `php:"u"`
	F    float32        `php:"f"`
	B    []byte         `php:"b"`
	P    *int           `php:"p"`
	M    map[int]string `php:"m"`
	Any  any            `php:"any"`
	Skip string         `php:"-"`
	Old  string         `json:"old,omitempty"`
	Bare bool
	Sub  struct {
		X int `php:"x"`
	} `php:"sub"`
	private int //nolint:unused // PHP must not see it
}

func TestExtensionValues(t *testing.T) {
	type userID int64
	ext := gophper.NewExtension("vals")
	ext.Func("all", func(a extensionAll) extensionAll { return a }).Params("a")
	ext.Func("i8", func(v int8) int8 { return v }).Params("v")
	ext.Func("u64", func(v uint64) uint64 { return v }).Params("v")
	ext.Func("f32", func(v float32) float32 { return v }).Params("v")
	ext.Func("f64", func(v float64) float64 { return v }).Params("v")
	ext.Func("bytes", func(v []byte) []byte { return v }).Params("v")
	ext.Func("id", func(v userID) userID { return v }).Params("v")
	ext.Func("grid", func(v [][]int) [][]int { return v }).Params("v")
	ext.Func("by_int", func(v map[int]string) map[int]string { return v }).Params("v")
	ext.Func("by_name", func(v map[string]int) map[string]int { return v }).Params("v")
	ext.Func("ptrs", func(v []*string) []*string { return v }).Params("v")
	ext.Func("mix", func(v any) any { return v }).Params("v = null")
	ext.Func("nils", func() ([]int, error) { return nil, nil })
	ext.Func("nil_map", func() map[string]int { return nil })
	ext.Func("inf", func() []float64 { return []float64{math.Inf(1), math.MaxFloat64, math.Copysign(0, -1)} })
	ext.Func("union", func(v any) any { return v }).Params("int|float|null $v").Returns("int|float|string|null")
	ext.Func("big_int", func() int { return 1 << 31 })
	ext.Func("big_uint", func() uint32 { return math.MaxUint32 })
	ext.Func("big_key", func() map[int64]int { return map[int64]int{math.MinInt32 - 1: 0} })
	ext.Func("ints", func() []int { return []int{math.MinInt32, math.MaxInt32} })
	ext.Func("deep", func(n int) any {
		var v any
		for range n {
			v = []any{v}
		}
		return v
	}).Params("n")
	const all = `["i8" => 1, "u" => 2, "f" => 0.5, "b" => "x", "m" => [3 => "c", 1 => "a"], "any" => [1], "Bare" => true, "sub" => ["x" => 5]]`
	extensionCheck(t, ``, []extensionCase{
		{`all(` + all + `)`, `{"i8":1,"u":2,"f":0.5,"b":"x","p":null,"m":{"1":"a","3":"c"},"any":[1],"old":"","Bare":true,"sub":{"x":5}}`},
		{`all(["i8" => 200] + ` + all + `)`, `ValueError: all(): Argument #1 ($a)["i8"] must be between -128 and 127`},
		{`all(["u" => -1] + ` + all + `)`, `ValueError: all(): Argument #1 ($a)["u"] must be greater than or equal to 0`},
		{`all(["sub" => ["x" => "5"]] + ` + all + `)`, `TypeError: all(): Argument #1 ($a)["sub"]["x"] must be of type int, string given`},
		{`all([])`, `TypeError: all(): Argument #1 ($a)["i8"] must be of type int, none given`},
		{`[i8(127), i8(-128)]`, `[127,-128]`},
		{`i8(128)`, `ValueError: i8(): Argument #1 ($v) must be between -128 and 127`},
		{`u64(PHP_INT_MAX)`, `2147483647`},
		{`big_int()`, `ValueError: big_int(): Return value: 2147483648 does not fit in a PHP int, which has 32 bits; return a string or a float`},
		{`big_uint()`, `ValueError: big_uint(): Return value: 4294967295 does not fit in a PHP int, which has 32 bits; return a string or a float`},
		{`big_key()`, `ValueError: big_key(): Return value: -2147483649 does not fit in a PHP int, which has 32 bits; return a string or a float`},
		{`[ints()[0], ints()[1]]`, `[-2147483648,2147483647]`},
		{`[f32(0.5), f64(0.1), f64(1), f64(NAN) != f64(NAN), f64(INF) === INF]`, `[0.5,0.1,1.0,true,true]`},
		{`bin2hex(bytes("\x00\xff\xfe"))`, `"00fffe"`},
		{`strlen(bytes(str_repeat("x", 5000000)))`, `5000000`},
		{`id(5)`, `5`},
		{`grid([[1], [], [2, 3]])`, `[[1],[],[2,3]]`},
		{`grid([[1], [2, "3"]])`, `TypeError: grid(): Argument #1 ($v)[1][1] must be of type int, string given`},
		{`by_int([5 => "a", -1 => "b"])`, `{"-1":"b","5":"a"}`},
		{`by_int(["k" => "a"])`, `ValueError: by_int(): Argument #1 ($v) must have int keys only`},
		{`by_name(["b" => 1, "a" => 2, 7 => 3])`, `{"7":3,"a":2,"b":1}`},
		{`ptrs(["a", null])`, `["a",null]`},
		{`mix()`, `null`},
		{`mix([1 => 1, 0 => 2])`, `[2,1]`},
		{`mix(["a" => ["b" => [1.0, "", false]]])`, `{"a":{"b":[1.0,"",false]}}`},
		{`$x = 5; $a = [&$x]; $b = mix($a); $x = 6; return $b`, `[5]`},
		{`[nils(), nil_map()]`, `[[],[]]`},
		{`inf()[0] === INF`, `true`},
		{`union(1.5)`, `1.5`},
		{`union("5")`, `5`},
		{`union("x")`, `TypeError: union(): Argument #1 ($v) must be of type int|float|null, string given`},
		{`$v = deep(500); for ($i = 0; is_array($v); $i++) { $v = $v[0]; } return $i`, `500`},
		{`deep(513)`, `Error: deep(): Return value: the value is nested too deeply`},
		{`$v = 1; for ($i = 0; $i < 500; $i++) { $v = [$v]; } return mix($v) === $v`, `true`},
		{`$a = []; $a[0] = &$a; return mix($a)`, `Error: Value nested too deeply for a Go function`},
	}, ext)
}

// Definitions that the compiler lets pass, one mistake at a time.
func TestExtensionClassErr(t *testing.T) {
	type a struct{ N int }
	type b struct {
		a2 int //nolint:unused // Fields must refuse it
		N  int
	}
	type empty struct{}
	newA := func() *a { return &a{} }
	for want, define := range map[string]func(*gophper.Extension){
		"class Empty: gophper_test.empty has no size":                    func(e *gophper.Extension) { e.Class[empty]("Empty") },
		"class X: int is not a struct":                                   func(e *gophper.Extension) { e.Class[int]("X") },
		"class int: not a name PHP can use":                              func(e *gophper.Extension) { e.Class[a]("int") },
		`class App\Int: not a name PHP can use`:                          func(e *gophper.Extension) { e.Class[a](`App\Int`) },
		"class Match: not a name PHP can use":                            func(e *gophper.Extension) { e.Class[a]("Match") },
		"function list: not a name PHP can use":                          func(e *gophper.Extension) { e.Func("list", func() {}) },
		`function a\\b: not a name PHP can use`:                          func(e *gophper.Extension) { e.Func(`a\\b`, func() {}) },
		`constant App\True: not a name PHP can use`:                      func(e *gophper.Extension) { e.Const(`App\True`, 1) },
		"class a-b: not a name PHP can use":                              func(e *gophper.Extension) { e.Class[a]("a-b") },
		"class B: gophper_test.a is class A already":                     func(e *gophper.Extension) { e.Class[a]("A"); e.Class[a]("B") },
		"class a: defined at":                                            func(e *gophper.Extension) { e.Class[a]("A"); e.Class[b]("a") },
		"a second constructor":                                           func(e *gophper.Extension) { c := e.Class[a]("A"); c.Constructor(newA); c.Constructor(newA) },
		"must return *gophper_test.a":                                    func(e *gophper.Extension) { e.Class[a]("A").Constructor(func() a { return a{} }) },
		"a constructor has no Returns":                                   func(e *gophper.Extension) { e.Class[a]("A").Constructor(newA).Returns("A") },
		"the first parameter of the Go function must be *gophper_test.a": func(e *gophper.Extension) { e.Class[a]("A").Method("m", func() {}) },
		"method M: defined at":                                           func(e *gophper.Extension) { c := e.Class[a]("A"); c.Method("m", func(*a) {}); c.Static("M", func() {}) },
		"method __get: of the names in __":                               func(e *gophper.Extension) { e.Class[a]("A").Method("__get", func(*a) {}) },
		"method __construct: use Constructor":                            func(e *gophper.Extension) { e.Class[a]("A").Method("__construct", func(*a) {}) },
		"method 1x: not a name PHP can use":                              func(e *gophper.Extension) { e.Class[a]("A").Method("1x", func(*a) {}) },
		`has no field with the name "x"`:                                 func(e *gophper.Extension) { e.Class[a]("A").Fields("x") },
		`has no field with the name "a2"`:                                func(e *gophper.Extension) { e.Class[b]("B").Fields("a2") },
		"property $N: defined at":                                        func(e *gophper.Extension) { e.Class[a]("A").Fields("N").WritableFields("N") },
		"property $x: the Go function must return a value":               func(e *gophper.Extension) { e.Class[a]("A").Property("x", func(*a) {}) },
		"Set: the first parameter":                                       func(e *gophper.Extension) { e.Class[a]("A").Property("x", func(*a) int { return 0 }).Set(func(int) {}) },
		"Set must return nothing": func(e *gophper.Extension) {
			e.Class[a]("A").Property("x", func(*a) int { return 0 }).Set(func(*a, int) int { return 0 })
		},
		"constant class: not a name":                                 func(e *gophper.Extension) { e.Class[a]("A").Const("class", 1) },
		"constant C: a constant can only be a scalar":                func(e *gophper.Extension) { e.Class[a]("A"); e.Const("C", &a{}) },
		"must embed gophper_test.a, the struct of A":                 func(e *gophper.Extension) { e.Class[a]("A").Open(); e.Class[b]("B").Extends("A") },
		"so *gophper_test.a must be an error":                        func(e *gophper.Extension) { e.Class[a]("A").Extends("Exception") },
		"Serialize needs both functions":                             func(e *gophper.Extension) { e.Class[a]("A").Serialize[int](nil, nil) },
		"is the class A; use *gophper_test.a":                        func(e *gophper.Extension) { e.Class[a]("A"); e.Func("f", func(a) {}).Params("a") },
		"function f: result: gophper_test.a is the class A":          func(e *gophper.Extension) { e.Class[a]("A"); e.Func("f", func() []a { return nil }) },
		"interface I: gophper_test.a is not an interface":            func(e *gophper.Extension) { e.Interface[a]("I") },
		"interface I: interface {} is not an interface with methods": func(e *gophper.Extension) { e.Interface[any]("I") },
		"class A: it implements Shape, so its Go type must be a":     func(e *gophper.Extension) { e.Interface[ExtensionShape]("Shape"); e.Class[a]("A").Implements("Shape") },
		"class A: it cannot extend interface Shape; use Implements":  func(e *gophper.Extension) { e.Interface[ExtensionShape]("Shape"); e.Class[a]("A").Extends("Shape") },
		"interface I: it extends itself": func(e *gophper.Extension) {
			e.Interface[ExtensionShape]("I").Extends("J")
			e.Interface[extensionSealed]("J").Extends("I")
		},
		"enum E: string is a type of Go itself": func(e *gophper.Extension) { e.Enum[string]("E") },
		"case B: the case at":                   func(e *gophper.Extension) { e.Enum[extensionSuit]("E").Case("A", "x").Case("B", "x") },
		"case A: the case at":                   func(e *gophper.Extension) { e.Enum[extensionSuit]("E").Case("A", "x").Case("A", "y") },
		"case class: not a name":                func(e *gophper.Extension) { e.Enum[extensionSuit]("E").Case("class", "x") },
		"constant A: defined at":                func(e *gophper.Extension) { e.Enum[extensionSuit]("E").Case("A", "x").Const("A", 1) },
		"method cases: PHP gives every enum":    func(e *gophper.Extension) { e.Enum[extensionSuit]("E").Method("cases", func(extensionSuit) {}) },
		"class X: PHP cannot clone an exception, so Clone does nothing": func(e *gophper.Extension) {
			e.Class[extensionCloneErr]("X").Extends("Exception").Clone(func(x *extensionCloneErr) (*extensionCloneErr, error) { return x, nil })
		},
		"class X: it extends itself":                                  func(e *gophper.Extension) { e.Exception("X").Extends("Y"); e.Exception("Y").Extends("X") },
		"the last result of func(int) int must be an error":           func(e *gophper.Extension) { e.Func("f", func(func(int) int) {}).Params("f") },
		"returns more than a value and an error":                      func(e *gophper.Extension) { e.Func("f", func(func() (int, int, error)) {}).Params("f") },
		"parameter of func(chan int) error: chan int has no PHP type": func(e *gophper.Extension) { e.Func("f", func(func(chan int) error) {}).Params("f") },
		"value of iter.Seq[chan int]: chan int has no PHP type":       func(e *gophper.Extension) { e.Func("f", func() func(func(chan int) bool) { return nil }) },
		"Convert of int: there is one already":                        func(e *gophper.Extension) { f := func(int) string { return "" }; e.Convert(f, nil).Convert(f, nil) },
		"Convert of int: to is nil":                                   func(e *gophper.Extension) { e.Convert[int, string](nil, nil) },
	} {
		ext := gophper.NewExtension("bad")
		define(ext)
		err := ext.Err()
		if want == "value of iter.Seq[chan int]: chan int has no PHP type" {
			want = "chan int has no PHP type"
		}
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "extension_types_test.go:") {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

// PHP finds these as it starts.
func TestExtensionClassErrInPHP(t *testing.T) {
	type a struct{ N int }
	e := newTestEngine(t)
	for want, define := range map[string]func(*gophper.Extension){
		"class ArrayObject: PHP already has a class":                     func(e *gophper.Extension) { e.Class[a]("ArrayObject") },
		"class A: there is no interface Nope":                            func(e *gophper.Extension) { e.Class[a]("A").Implements("Nope") },
		"class A: there is no interface ArrayObject":                     func(e *gophper.Extension) { e.Class[a]("A").Implements("ArrayObject") },
		"Class A must implement interface Traversable as part of either": func(e *gophper.Extension) { e.Class[a]("A").Implements("Traversable") },
		"Class A contains 9 abstract methods":                            func(e *gophper.Extension) { e.Class[a]("A").Implements("DateTimeInterface") },
		"implement the remaining method (Countable::count)":              func(e *gophper.Extension) { e.Class[a]("A").Implements("Countable") },
		"Countable::count(): int": func(e *gophper.Extension) {
			e.Class[a]("A").Implements("Countable").Method("count", func(*a) string { return "" })
		},
		"class A: there is no class Nope to extend":          func(e *gophper.Extension) { e.Class[extensionKeyError]("A").Extends("Nope") },
		"class A: it cannot extend ArrayObject":              func(e *gophper.Extension) { e.Class[extensionKeyError]("A").Extends("ArrayObject") },
		"__toString":                                         func(e *gophper.Extension) { e.Class[a]("A").Method("__toString", func(*a) int { return 0 }) },
		"A::m: default of $n: Undefined constant self::NOPE": func(e *gophper.Extension) { e.Class[a]("A").Method("m", func(*a, int) {}).Params("n = self::NOPE") },
		"class A: it cannot extend B":                        func(e *gophper.Extension) { e.Class[ExtensionBase]("B"); e.Class[ExtensionAdmin]("A").Extends("B") },
		"must be compatible with B::hello(): string": func(e *gophper.Extension) {
			e.Class[ExtensionBase]("B").Open().Method("hello", (*ExtensionBase).Hello)
			e.Class[ExtensionAdmin]("A").Extends("B").Method("hello", func(*ExtensionAdmin, int) string { return "" }).Params("n")
		},
	} {
		ext := gophper.NewExtension("clash")
		define(ext)
		var out strings.Builder
		_, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", "echo 'ran';"}, Stdout: &out, Stderr: &out, Extensions: []*gophper.Extension{ext}})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "extension_types_test.go:") || out.Len() > 0 {
			t.Errorf("want %q, got %v, output %q", want, err, out.String())
		}
	}
}

type extensionCloneErr struct{ s string }

func (e *extensionCloneErr) Error() string { return e.s }
