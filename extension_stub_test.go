//declscope:namespace extension

package gophper_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"iter"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper"
)

// extensionStubbed is an extension with one of everything.
func extensionStubbed() *gophper.Extension {
	ext := gophper.NewExtension("stubbed")
	ext.Const("TOP", 1.0)
	ext.Const(`App\ITEMS`, []any{1, "it's \\ \n", nil, true, map[string]any{"k": 1.5, "0": -3}})
	ext.Const("LOWEST", int64(math.MinInt64))
	ext.Const("ENDLESS", []float64{math.Inf(1), math.Inf(-1), 1e30, 0.1})
	ext.Func("plain", func() {})
	ext.Func(`App\Text\slug`, func(s, sep string, max *int, rest ...string) (string, error) { return s, nil }).
		Params("s", "sep = '-'", "max = null", "rest").Doc("Makes a slug.\n\nOf anything.")
	ext.Func("defaults", func(string, extensionSuit, int, []int, map[string]int, float64, any) {}).
		Params("a = PHP_EOL . \"App\\\\x\" . 'y'", "b = Suit::Spades", `c = \E_ALL | App\Status::BIT`, "d = [1, 2]", "e = ['a' => TOP ? 1 : 2]", "f = 1e3", "g = NULL")
	ext.Func("refs", func(*[]int, *string) (int, error) { return 0, nil }).Params("&list", "&out = null")
	ext.Func("secret", func(string) {}).Params("#[SensitiveParameter] password").Deprecated("use defaults()")
	ext.Func("special", func(func(int) (string, error), iter.Seq[int], io.Reader, time.Time, *gophper.Object) (func(), error) {
		return nil, nil
	}).
		Params("f", "i", "r", "t", "?Countable $o = null")
	ext.Func("union", func(any) any { return nil }).Params("int|Suit|null $v").Returns("Shape|false")
	ext.Enum[extensionSuit]("Suit").Case("Hearts", extensionHearts).Case("Spades", extensionSpades).Doc("A suit.").Const("WILD", "x").Implements("Shape").
		Method("area", extensionSuit.Area)
	ext.Enum[extensionStatus](`App\Status`).Case("On", 1).Case("Off", 0).Const("BIT", 4)
	shape := ext.Interface[ExtensionShape]("Shape").Doc("A shape.").Const("SIDES", 4)
	shape.Method("area", ExtensionShape.Area)
	circle := ext.Class[extensionCircle]("App\\Circle").Implements("Shape", "Countable").Const("PI", 3.0)
	circle.Constructor(func(r float64) *extensionCircle { return &extensionCircle{r} }).Params("r = 1.0")
	circle.Method("area", (*extensionCircle).Area)
	circle.Method("count", func(*extensionCircle) int { return 1 })
	circle.Static("unit", func() *extensionCircle { return &extensionCircle{1} }).Deprecated("no")
	circle.Property("r", func(c *extensionCircle) float64 { return c.r }).Set(func(c *extensionCircle, r float64) { c.r = r }).Doc("The radius.")
	circle.Property("twice", func(c *extensionCircle) float64 { return c.r * 2 })
	ext.Class[ExtensionBase]("Base").Open().Fields("name").Method("hello", (*ExtensionBase).Hello)
	ext.Class[ExtensionAdmin]("Admin").Extends("Base").WritableFields("level")
	ext.Class[extensionKeyError]("KeyError").Extends("LogicException").Fields("key")
	ext.Exception(`App\NotFound`).Extends("OutOfRangeException").Match(sql.ErrNoRows).Doc("Nothing.")
	ext.Exception("Deeper").Extends(`App\NotFound`)
	return ext
}

// extensionStubDump prints all that reflection says of what the stub declares.
const extensionStubDump = `
	function expr(ReflectionParameter $p) {
		if (!$p->isDefaultValueAvailable()) { return "-"; }
		return var_export($p->getDefaultValue(), true);
	}
	function func(ReflectionFunctionAbstract $f, bool $method = false) {
		echo $f->getName(), " ", $f->getDocComment(), " ", $f->isDeprecated() ? "deprecated " : "", $f->getReturnType() ?? "-", $f->returnsReference() ? "&" : "", "\n";
		if ($method) { echo "  ", implode(" ", Reflection::getModifierNames($f->getModifiers() & ~ReflectionMethod::IS_FINAL)), "\n"; }
		foreach ($f->getParameters() as $p) {
			echo "  ", $p->getType() ?? "-", " ", $p->isPassedByReference() ? "&" : "", $p->isVariadic() ? "..." : "", $p->getName(), " ", $p->isOptional() ? "optional" : "required", " ", expr($p), " ",
				count($p->getAttributes(SensitiveParameter::class)), "\n";
		}
	}
	foreach (["TOP", 'App\ITEMS', "LOWEST", "ENDLESS"] as $c) { echo $c, " "; var_dump(constant($c)); }
	foreach (["plain", 'App\Text\slug', "defaults", "refs", "secret", "special", "union"] as $f) { func(new ReflectionFunction($f)); }
	foreach (["Suit", 'App\Status', "Shape", 'App\Circle', "Base", "Admin", "KeyError", 'App\NotFound', "Deeper"] as $c) {
		$c = new ReflectionClass($c);
		$i = $c->getInterfaceNames(); sort($i);
		echo "== ", $c->getName(), " ", $c->getDocComment(), " ", $c->getParentClass() ? $c->getParentClass()->getName() : "-", " ", implode(",", $i), " ",
			$c->isFinal() ? "final " : "", $c->isInterface() ? "interface " : "", $c->isEnum() ? (new ReflectionEnum($c->getName()))->getBackingType() : "", "\n";
		foreach ($c->getReflectionConstants() as $k) { echo "const ", $k->getName(), " ", $k->getType() ?? "-", " ", var_export($k->getValue(), true), "\n"; }
		$own = fn ($m) => $m->getDeclaringClass()->getName() === $c->getName();
		foreach (array_filter($c->getMethods(), $own) as $m) { if (!in_array($m->getName(), ["cases", "from", "tryFrom"])) { func($m, true); } }
		foreach (array_filter($c->getProperties(), $own) as $p) {
			if ($c->isEnum()) { continue; }
			echo "prop ", $p->getType() ?? "-", " ", $p->getName(), " ", $p->getDocComment(), " ", implode(" ", Reflection::getModifierNames($p->getModifiers())), " ",
				$p->isVirtual() ? "virtual " : "", implode(",", array_keys($p->getHooks())), "\n";
		}
	}
`

func extensionRunFile(t *testing.T, code string, exts ...*gophper.Extension) string {
	t.Helper()
	var out bytes.Buffer
	exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args:  []string{"-d", "error_reporting=-1", "-d", "display_errors=1", "-d", "html_errors=0", "-d", "opcache.enable_cli=0"},
		Stdin: strings.NewReader(code), Stdout: &out, Stderr: &out, Extensions: exts,
	})
	if err != nil || exit != 0 {
		t.Fatalf("exit %d, %v, %s\n%s", exit, err, out.String(), code)
	}
	return out.String()
}

// PHP reads the stub, and then has what the extension gives it.
func TestExtensionStub(t *testing.T) {
	ext := extensionStubbed()
	if err := ext.Err(); err != nil {
		t.Fatal(err)
	}
	stub := ext.Stub()
	// A doc comment in a class is indented.
	got := strings.Split(strings.ReplaceAll(extensionRunFile(t, stub+"\nnamespace {"+extensionStubDump+"}"), "\n     *", "\n *"), "\n")
	want := strings.Split(extensionRunFile(t, "<?php"+extensionStubDump, ext), "\n")
	for i := range max(len(got), len(want)) {
		if i >= len(got) || i >= len(want) || got[i] != want[i] {
			t.Fatalf("line %d\nstub      %q\nextension %q\n%s", i, got[i:min(i+4, len(got))], want[i:min(i+4, len(want))], stub)
		}
	}
	if stub != ext.Stub() {
		t.Error("the stub changes")
	}
}

// Another extension's classes are named, and not declared.
func TestExtensionStubOthers(t *testing.T) {
	base := gophper.NewExtension("base")
	base.Class[ExtensionBase]("Base").Open()
	more := gophper.NewExtension("more")
	more.Class[ExtensionAdmin](`App\Admin`).Extends("Base")
	stub := more.Stub(base)
	if !strings.Contains(stub, `class Admin extends \Base`) || strings.Contains(stub, "class Base") {
		t.Error(stub)
	}
	extensionRunFile(t, base.Stub(more)+strings.TrimPrefix(stub, "<?php"))
}

func TestExtensionStubErr(t *testing.T) {
	ext := gophper.NewExtension("bad")
	ext.Func("f", func(chan int) {}).Params("c")
	defer func() {
		if err, _ := recover().(error); err == nil || err.Error() != ext.Err().Error() || errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("panic %v", err)
		}
	}()
	_ = ext.Stub()
}
