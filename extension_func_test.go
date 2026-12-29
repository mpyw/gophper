//declscope:namespace extension

package gophper_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper"
)

// extensionRun runs PHP code with the extensions, and returns what it printed.
//
//declscope:shared // fiber_test.go has functions in Go too
func extensionRun(t *testing.T, e *gophper.Engine, code string, exts ...*gophper.Extension) string {
	t.Helper()
	var out bytes.Buffer
	exit, err := e.RunCLI(context.Background(), gophper.Options{
		Args: []string{"-r", code}, Stdout: &out, Stderr: &out, Extensions: exts,
	})
	if err != nil || exit != 0 {
		t.Errorf("exit %d, %v", exit, err)
	}
	return strings.TrimSpace(out.String())
}

type extensionRow struct {
	ID    int      `json:"id"`
	Title string   `json:"title"`
	Tags  []string `json:"tags,omitempty"`
}

func extensionTwins() *gophper.Extension {
	ext := gophper.NewExtension("twins").Version("1.2")
	ext.Func("go_greet", func(name string, times int) string { return strings.Repeat("hi "+name+" ", times) }).
		Params("name", "times = 1").Doc("Greets someone.")
	ext.Func("go_sum", func(ns []int) map[string]float64 {
		sum := 0
		for _, n := range ns {
			sum += n
		}
		return map[string]float64{"sum": float64(sum)}
	}).Params("ns")
	ext.Func("go_row", func(r extensionRow) extensionRow { return r }).Params("row")
	ext.Func("go_total", func(ns ...int) int {
		sum := 0
		for _, n := range ns {
			sum += n
		}
		return sum
	}).Params("ns").Doc("@param int ...$ns")
	ext.Func("go_maybe", func(s *string, n *int) *string {
		if s == nil || n == nil {
			return s
		}
		joined := fmt.Sprint(*s, *n)
		return &joined
	}).Params("s", "n = null")
	ext.Func("go_any", func(id, x any) any {
		if x == false {
			return false
		}
		return id
	}).Params("int|string $id", "x = [1, 'a' => PHP_INT_MAX]").Returns("int|string|false")
	ext.Func("go_nothing", func(string, bool, float64) {}).Params("#[SensitiveParameter] secret", "flag = true", "f = M_PI")
	ext.Func("go_old", func() bool { return true }).Deprecated("use greet")
	return ext
}

// The functions look and fail as the same ones written in PHP do.
func TestExtensionTwins(t *testing.T) {
	ext := extensionTwins()
	var out bytes.Buffer
	exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args: []string{"-d", "error_reporting=8191", "/t/twins.php"}, Stdout: &out, Stderr: &out,
		FS:         gophper.NewFSConfig().WithFSMount(extensionSub(t), "/t").WithDirMount(t.TempDir(), "/tmp"),
		Extensions: []*gophper.Extension{ext},
	})
	if err != nil || exit != 0 {
		t.Errorf("exit %d, %v\n%s", exit, err, out.String())
	}
}

func extensionSub(t *testing.T) fs.FS {
	t.Helper()
	return os.DirFS("testdata/extension")
}

func TestExtensionModule(t *testing.T) {
	ext := extensionTwins()
	ext.Const("GO_LIMIT", 100).Const(`Go\ITEMS`, []any{1, "two", map[string]any{"k": 1.5}}).Const("GO_NULL", nil)
	ext.Func(`Go\Sub\hello`, func(ctx context.Context) error { return ctx.Err() })
	got := extensionRun(t, newTestEngine(t), `
		echo json_encode([extension_loaded("TWINS"), phpversion("twins"), GO_LIMIT, Go\ITEMS, GO_NULL,
			Go\Sub\hello(), (new ReflectionFunction("go_greet"))->getExtensionName(),
			count((new ReflectionExtension("twins"))->getFunctions()),
			(new ReflectionExtension("twins"))->getConstants()["GO_LIMIT"]]);
	`, ext)
	want := `[true,"1.2",100,[1,"two",{"k":1.5}],null,null,"twins",9,100]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestExtensionReferences(t *testing.T) {
	ext := gophper.NewExtension("refs")
	ext.Func("go_match", func(s string, out *[]string) bool { *out = strings.Split(s, ","); return s != "" }).Params("s", "&out = null")
	ext.Func("go_push", func(items *[]any) error {
		*items = append(*items, "new")
		if len(*items) > 3 {
			return errors.New("full")
		}
		return nil
	}).Params("array &items")
	got := extensionRun(t, newTestEngine(t), `
		go_match("a,b", $undefined); echo json_encode($undefined), json_encode(go_match("")), "\n";
		$a = [1]; go_push($a); echo json_encode($a), "\n";
		$b = [1, 2, 3]; try { go_push($b); } catch (RuntimeException $e) { echo $e->getMessage(), json_encode($b), "\n"; }
		class P { public int $n = 1; public array $xs = []; }
		$p = new P;
		try { go_match("x", $p->n); } catch (TypeError $e) { echo $e->getMessage(), " $p->n\n"; }
		go_push($p->xs); echo json_encode($p->xs), "\n";
		$r = new ReflectionFunction("go_match");
		echo $r->getParameters()[1], "\n", $r->getDocComment(), "\n", (new ReflectionFunction("go_push"))->getParameters()[0], "\n";
	`, ext)
	want := strings.TrimSpace(`
["a","b"]false
[1,"new"]
full[1,2,3]
Cannot assign array to reference held by property P::$n of type int 1
["new"]
Parameter #1 [ <optional> &$out = null ]
/**
 * @param-out list<string> $out
 */
Parameter #0 [ <required> array &$items ]`)
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Values inside arrays are checked by Go, strictly and with their place.
func TestExtensionArrayErrors(t *testing.T) {
	ext := gophper.NewExtension("arrays")
	ext.Func("names", func([]string) {}).Params("names")
	ext.Func("rows", func([]extensionRow) {}).Params("rows")
	ext.Func("ages", func(map[string]uint8) {}).Params("ages")
	ext.Func("pair", func([2]float64) {}).Params("pair")
	ext.Func("byte", func(uint8) {}).Params("b")
	ext.Func("small", func() (uint64, error) { return 1 << 63, nil })
	ext.Func("wrong", func() any { return "text" }).Returns("int")
	ext.Func("chan", func() any { return make(chan int) })
	ext.Func("throws", func(class string) error { return fmt.Errorf("wrapped: %w", gophper.Throw(class, "inner")) }).Params("class")
	got := extensionRun(t, newTestEngine(t), `
		foreach ([
			fn () => names(["a", "b", 3]), fn () => names(["x" => "a"]), fn () => rows([["id" => 1, "title" => "t", "more" => 1]]),
			fn () => rows([["id" => 1]]), fn () => rows([["id" => "1", "title" => "t"]]), fn () => ages(["a" => 1, "b" => 256]),
			fn () => pair([1, 2.5]), fn () => pair([1]), fn () => byte(-1), fn () => small(), fn () => wrong(), fn () => chan(),
			fn () => throws("DomainException"), fn () => throws("Nope"), fn () => throws("stdClass"), fn () => names([], 1),
		] as $f) {
			try { echo json_encode($f()), "\n"; } catch (Throwable $e) { echo $e::class, ": ", $e->getMessage(), "\n"; }
		}
	`, ext)
	want := strings.TrimSpace(`
TypeError: names(): Argument #1 ($names)[2] must be of type string, int given
ValueError: names(): Argument #1 ($names) must be a list
null
TypeError: rows(): Argument #1 ($rows)[0]["title"] must be of type string, none given
TypeError: rows(): Argument #1 ($rows)[0]["id"] must be of type int, string given
ValueError: ages(): Argument #1 ($ages)["b"] must be between 0 and 255
null
ValueError: pair(): Argument #1 ($pair) must have 2 elements, 1 given
ValueError: byte(): Argument #1 ($b) must be between 0 and 255
ValueError: small(): Return value: 9223372036854775808 does not fit in a PHP int; return a string or a float
TypeError: wrong(): Return value must be of type int, string returned
Error: chan(): Return value: chan int has no PHP type; give it one with ext.Convert
DomainException: wrapped: inner
Error: Go threw "Nope", which is not a class of exceptions: wrapped: inner
Error: Go threw "stdClass", which is not a class of exceptions: wrapped: inner
ArgumentCountError: names() expects exactly 1 argument, 2 given`)
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

type extensionUUID [2]byte

func (u extensionUUID) String() string { return fmt.Sprintf("%x", u[:]) }

func extensionDuration() time.Duration { return 0 }

func TestExtensionConvert(t *testing.T) {
	ext := gophper.NewExtension("conv")
	ext.Convert(extensionUUID.String, func(s string) (extensionUUID, error) {
		var u extensionUUID
		if n, err := fmt.Sscanf(s, "%02x%02x", &u[0], &u[1]); n != 2 {
			return u, fmt.Errorf("must be a UUID: %w", err)
		}
		return u, nil
	})
	ext.Func("ids", func(u extensionUUID, more *extensionUUID) []extensionUUID { return []extensionUUID{u, *more} }).Params("u", "more")
	got := extensionRun(t, newTestEngine(t), `
		echo json_encode(ids("0a0b", "ffff")), (new ReflectionFunction("ids"))->getParameters()[1]->getType(), "\n";
		try { ids("zz", null); } catch (ValueError $e) { echo $e->getMessage(); }
	`, ext)
	if want := "[\"0a0b\",\"ffff\"]?string\nids(): Argument #1 ($u) must be a UUID: expected integer"; got != want {
		t.Errorf("got %s", got)
	}
}

// Mistakes come back together, each with its line.
func TestExtensionErr(t *testing.T) {
	type plain struct{ A int }
	ok := func(int) {}
	for want, define := range map[string]func(*gophper.Extension){
		"function a-b: not a name":                            func(e *gophper.Extension) { e.Func("a-b", ok).Params("n") },
		"not a Go function":                                   func(e *gophper.Extension) { e.Func("f", 1) },
		"takes 1 arguments, but Params names 0":               func(e *gophper.Extension) { e.Func("f", ok) },
		`"times =": nothing after =`:                          func(e *gophper.Extension) { e.Func("f", ok).Params("times =") },
		"cannot use new":                                      func(e *gophper.Extension) { e.Func("f", ok).Params("n = new Foo") },
		"int cannot be nil; use a pointer":                    func(e *gophper.Extension) { e.Func("f", ok).Params("n = null") },
		"int cannot hold every value of int|string":           func(e *gophper.Extension) { e.Func("f", ok).Params("int|string $n") },
		"needs a Go pointer, not int":                         func(e *gophper.Extension) { e.Func("f", ok).Params("&n") },
		"has no type to make nullable":                        func(e *gophper.Extension) { e.Func("f", func(*int) {}).Params("?&n") },
		"not variadic":                                        func(e *gophper.Extension) { e.Func("f", ok).Params("...n") },
		"two parameters have the name $n":                     func(e *gophper.Extension) { e.Func("f", func(int, int) {}).Params("n", "n") },
		"$m needs a default":                                  func(e *gophper.Extension) { e.Func("f", func(int, int) {}).Params("n = 1", "m") },
		"is not a class; register it with ext.Class[plain]":   func(e *gophper.Extension) { e.Func("f", func() *plain { return nil }) },
		"chan int has no PHP type":                            func(e *gophper.Extension) { e.Func("f", func() chan int { return nil }) },
		"time.Duration has no PHP type; use ext.Convert(time": func(e *gophper.Extension) { e.Func("f", extensionDuration) },
		"returns 3 values":                                    func(e *gophper.Extension) { e.Func("f", func() (int, int, error) { return 0, 0, nil }) },
		`Returns("string"): int never gives all of these`:     func(e *gophper.Extension) { e.Func("f", func() int { return 0 }).Returns("string") },
		"the Go function returns nothing":                     func(e *gophper.Extension) { e.Func("f", func() {}).Returns("int") },
		"function F: defined at":                              func(e *gophper.Extension) { e.Func("f", func() {}); e.Func("F", func() {}) },
		"constant C: defined at":                              func(e *gophper.Extension) { e.Const("C", 1).Const("C", 2) },
		"intersection types are not supported":                func(e *gophper.Extension) { e.Func("f", func(any) {}).Params("A&B $x") },
	} {
		ext := gophper.NewExtension("bad")
		define(ext)
		err := ext.Err()
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "extension_func_test.go:") {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	ext := gophper.NewExtension("two")
	ext.Func("a", 1)
	ext.Func("b", 2)
	if _, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{Extensions: []*gophper.Extension{ext}}); err == nil || strings.Count(err.Error(), "\n") != 1 {
		t.Errorf("a run returned %v", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a definition after a run did not panic")
		}
	}()
	ext.Const("LATE", 1)
}

// PHP finds the rest as it starts, before the script.
func TestExtensionErrInPHP(t *testing.T) {
	e := newTestEngine(t)
	for want, define := range map[string]func(*gophper.Extension){
		"function StrLen: PHP already has a function":     func(e *gophper.Extension) { e.Func("StrLen", func() {}) },
		"constant E_ALL: PHP already has a constant":      func(e *gophper.Extension) { e.Const("E_ALL", 1) },
		`f: default of $n: Undefined constant "NOPE"`:     func(e *gophper.Extension) { e.Func("f", func(int) {}).Params("n = NOPE") },
		"f: default of $n is string, but the type is int": func(e *gophper.Extension) { e.Func("f", func(int) {}).Params("n = 'x'") },
	} {
		ext := gophper.NewExtension("clash")
		define(ext)
		var out bytes.Buffer
		_, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", "echo 'ran';"}, Stdout: &out, Extensions: []*gophper.Extension{ext}})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "extension_func_test.go:") || out.Len() > 0 {
			t.Errorf("want %q, got %v, output %q", want, err, out.String())
		}
	}
	_, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", ""}, Extensions: []*gophper.Extension{gophper.NewExtension("json")}})
	if err == nil || !strings.Contains(err.Error(), "extension json: PHP already has") {
		t.Errorf("module clash: %v", err)
	}
}
