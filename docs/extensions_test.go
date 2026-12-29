// Package docs_test holds the code of the guides in this directory.
package docs_test

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper"
	"github.com/mpyw/gophper/server"
)

// ---- Helpers ----

// run runs PHP code with ext.
func run(ext *gophper.Extension, code string) {
	ctx := context.Background()
	engine, err := gophper.NewEngine(ctx, gophper.EngineConfig{})
	if err != nil {
		panic(err)
	}
	defer func() { _ = engine.Close(ctx) }()
	_, err = engine.RunCLI(ctx, gophper.Options{
		Args:       []string{"-d", "html_errors=0", "-r", code},
		Stdout:     os.Stdout,
		Stderr:     os.Stderr,
		Extensions: []*gophper.Extension{ext},
	})
	if err != nil {
		panic(err)
	}
}

// stub prints the declarations of ext, without the header.
func stub(ext *gophper.Extension) {
	s := ext.Stub()
	if err := ext.Err(); err != nil {
		panic(err)
	}
	s = s[strings.Index(s, "namespace {\n")+len("namespace {\n"):]
	_, _ = fmt.Print(strings.TrimSuffix(strings.TrimSpace(s), "\n}"))
}

// guideLines returns the lines of s with no indentation, comment marks or
// empty lines.
func guideLines(s string) []string {
	var out []string
	for l := range strings.Lines(s) {
		l = strings.TrimSpace(l)
		l = strings.TrimSpace(strings.TrimPrefix(l, "//"))
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Every code block of these pages is in this file, where it runs.
func TestGuideExtensions(t *testing.T) {
	src, err := os.ReadFile("extensions_test.go")
	if err != nil {
		t.Fatal(err)
	}
	have := "\n" + strings.Join(guideLines(string(src)), "\n") + "\n"
	for _, page := range []string{"extensions", "functions", "types", "classes", "interfaces", "errors", "calling-php", "production"} {
		doc, err := os.ReadFile(page + ".md")
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split("\n"+string(doc), "\n```")
		if len(parts) < 3 {
			t.Errorf("%s.md has no code", page)
		}
		for i := 1; i < len(parts); i += 2 {
			_, code, _ := strings.Cut(parts[i], "\n")
			if want := strings.Join(guideLines(code), "\n"); !strings.Contains(have, "\n"+want+"\n") {
				t.Errorf("this block of %s.md is not in extensions_test.go:\n%s", page, code)
			}
		}
	}
}

// ---- Quick start ----

func ExampleNewExtension() {
	ctx := context.Background()

	ext := gophper.NewExtension("myapp")
	ext.Func("slug", func(title string) string {
		return strings.ReplaceAll(strings.ToLower(title), " ", "-")
	}).Params("title")

	engine, err := gophper.NewEngine(ctx, gophper.EngineConfig{})
	if err != nil {
		panic(err)
	}
	defer func() { _ = engine.Close(ctx) }()

	_, err = engine.RunCLI(ctx, gophper.Options{
		Args:       []string{"-r", `echo slug("Hello from Go"), "\n";`},
		Stdout:     os.Stdout,
		Stderr:     os.Stderr,
		Extensions: []*gophper.Extension{ext},
	})
	if err != nil {
		panic(err)
	}
	// Output:
	// hello-from-go
}

// ---- Functions ----

func functions() *gophper.Extension {
	ext := gophper.NewExtension("myapp")

	ext.Func("greet", func(name string, times int) string {
		return "Hello, " + name + strings.Repeat("!", times)
	}).Params("name", "times = 1").Doc("Says hello.")

	ext.Func("concat", func(sep string, parts ...string) string {
		return strings.Join(parts, sep)
	}).Params("sep", "parts")

	ext.Func("describe", func(id any) string {
		return fmt.Sprintf("%T", id)
	}).Params("int|string $id")

	ext.Func("change", func(s string, fn func(string) (string, error)) (string, error) {
		if fn == nil {
			return s, nil
		}
		return fn(s)
	}).Params("s", "fn = null")

	ext.Func("parse", func(s string, rest *string) int {
		digits := strings.TrimLeft(s, "0123456789")
		*rest = digits
		n, _ := strconv.Atoi(strings.TrimSuffix(s, digits))
		return n
	}).Params("s", "&rest")

	ext.Func("login", func(user, password string) bool {
		return user == "ann" && password == "secret"
	}).Params("user", "#[SensitiveParameter] password")

	ext.Func("hello", func() string { return "Hello!" }).Deprecated("use greet() instead")
	return ext
}

func ExampleFunc_Params() {
	stub(functions())
	// Output:
	// /**
	//  * Says hello.
	//  */
	// function greet(string $name, int $times = 1): string {}
	//
	// function concat(string $sep, string ...$parts): string {}
	//
	// function describe(int|string $id): string {}
	//
	// /**
	//  * @param callable(string): string|null $fn
	//  */
	// function change(string $s, ?callable $fn = null): string {}
	//
	// /**
	//  * @param-out string $rest
	//  */
	// function parse(string $s, &$rest): int {}
	//
	// function login(string $user, #[\SensitiveParameter] string $password): bool {}
	//
	// #[\Deprecated('use greet() instead')]
	// function hello(): string {}
}

func ExampleFunc_Params_run() {
	run(functions(), `
		echo greet("Ann"), "\n";
		echo greet(times: 2, name: "Bob"), "\n";
		echo concat("-", "a", "b", "c"), "\n";
		echo describe(1), " ", describe("1"), "\n";
		echo change("abc"), " ", change("abc", strtoupper(...)), "\n";
		echo parse("42px", $rest), " ", $rest, "\n";

		try {
			greet([]);
		} catch (TypeError $e) {
			echo $e->getMessage(), "\n";
		}
	`)
	// Output:
	// Hello, Ann!
	// Hello, Bob!!
	// a-b-c
	// int64 string
	// abc ABC
	// 42 px
	// greet(): Argument #1 ($name) must be of type string, array given, called in Command line code on line 10
}

// ---- Types ----

type Point struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Label string  `json:"label,omitempty"`
}

func center(points []Point) Point {
	c := Point{Label: "center"}
	for _, p := range points {
		c.X += p.X / float64(len(points))
		c.Y += p.Y / float64(len(points))
	}
	return c
}

func ExampleExtension_struct() {
	ext := gophper.NewExtension("myapp")
	ext.Func("center", center).Params("points")

	stub(ext)
	// Output:
	// /**
	//  * @param list<array{x: float, y: float, label?: string}> $points
	//  * @return array{x: float, y: float, label?: string}
	//  */
	// function center(array $points): array {}
}

func ExampleExtension_struct_run() {
	ext := gophper.NewExtension("myapp")
	ext.Func("center", center).Params("points")
	run(ext, `
		echo json_encode(center([["x" => 0, "y" => 0], ["x" => 4, "y" => 2]])), "\n";

		try {
			center([["x" => 1, "y" => 1], ["x" => 1, "y" => "two"]]);
		} catch (TypeError $e) {
			echo $e->getMessage(), "\n";
		}
	`)
	// Output:
	// {"x":2,"y":1,"label":"center"}
	// center(): Argument #1 ($points)[1]["y"] must be of type float, string given
}

func ExampleExtension_Convert() {
	ext := gophper.NewExtension("myapp")

	// A time.Duration is a float of seconds in PHP.
	ext.Convert(time.Duration.Seconds, func(s float64) (time.Duration, error) {
		if s < 0 {
			return 0, gophper.Throw("ValueError", "a duration cannot be negative")
		}
		return time.Duration(s * float64(time.Second)), nil
	})
	ext.Func("double", func(d time.Duration) time.Duration { return 2 * d }).Params("d")

	run(ext, `
		var_dump(double(1.5));
		echo new ReflectionFunction("double")->getReturnType(), "\n";
	`)
	// Output:
	// float(3)
	// float
}

// ---- Classes ----

type Account struct {
	Owner   string `json:"owner"`
	Note    string `json:"note"`
	balance int
}

func NewAccount(owner string, balance int) (*Account, error) {
	if balance < 0 {
		return nil, gophper.Throw("ValueError", "the balance is negative")
	}
	return &Account{Owner: owner, balance: balance}, nil
}

func (a *Account) Deposit(amount int) { a.balance += amount }
func (a *Account) Balance() int       { return a.balance }

type SavingsAccount struct {
	Account
	Rate float64 `json:"rate"`
}

func NewSavingsAccount(owner string, rate float64) *SavingsAccount {
	return &SavingsAccount{Account{Owner: owner}, rate}
}

func accounts() *gophper.Extension {
	ext := gophper.NewExtension("bank")

	account := ext.Class[Account]("Account").
		Fields("owner").        // read-only
		WritableFields("note"). // read and write
		Const("CURRENCY", "JPY").
		Open() // PHP and Go classes may extend it
	account.Constructor(NewAccount).Params("owner", "balance = 0")
	account.Method("deposit", (*Account).Deposit).Params("amount")
	account.Property("balance", (*Account).Balance)

	savings := ext.Class[SavingsAccount]("SavingsAccount").Extends("Account").Fields("rate")
	savings.Constructor(NewSavingsAccount).Params("owner", "rate")

	ext.Func("total", func(accounts []*Account) (sum int) {
		for _, a := range accounts {
			sum += a.Balance()
		}
		return sum
	}).Params("accounts")
	return ext
}

func ExampleClass() {
	stub(accounts())
	// Output:
	// /**
	//  * @param list<Account> $accounts
	//  */
	// function total(array $accounts): int {}
	//
	// class Account
	// {
	//     const string CURRENCY = 'JPY';
	//
	//     final public string $owner { get {} }
	//
	//     final public string $note { get {} set {} }
	//
	//     final public int $balance { get {} }
	//
	//     public function __construct(string $owner, int $balance = 0) {}
	//
	//     public function deposit(int $amount): void {}
	// }
	//
	// final class SavingsAccount extends \Account
	// {
	//     final public float $rate { get {} }
	//
	//     public function __construct(string $owner, float $rate) {}
	// }
}

func ExampleClass_run() {
	run(accounts(), `
		$a = new Account("Ann", 100);
		$a->deposit(50);
		$a->note = "VIP";
		echo "$a->owner has $a->balance ", Account::CURRENCY, " ($a->note)\n";

		$s = new SavingsAccount("Bob", 0.5);
		$s->deposit(10);
		echo total([$a, $s]), "\n";
		var_dump($s instanceof Account);

		try {
			$a->balance = 1000000;
		} catch (Error $e) {
			echo $e->getMessage(), "\n";
		}
	`)
	// Output:
	// Ann has 150 JPY (VIP)
	// 160
	// bool(true)
	// Cannot write to get-only virtual property Account::$balance
}

type Money struct {
	Amount   int    `json:"amount"`
	Currency string `json:"currency"`
}

func (m *Money) String() string { return fmt.Sprintf("%d %s", m.Amount, m.Currency) }

func ExampleClass_Serialize() {
	ext := gophper.NewExtension("myapp")

	money := ext.Class[Money]("Money").Fields("amount", "currency").Implements("Stringable")
	money.Constructor(func(amount int, currency string) *Money { return &Money{amount, currency} }).
		Params("amount", "currency = 'JPY'")
	money.Method("__toString", (*Money).String)
	money.Clone(func(m *Money) (*Money, error) {
		c := *m
		return &c, nil
	})
	money.Serialize(
		func(m *Money) ([]string, error) { return []string{strconv.Itoa(m.Amount), m.Currency}, nil },
		func(s []string) (*Money, error) {
			if len(s) != 2 {
				return nil, errors.New("bad data")
			}
			amount, err := strconv.Atoi(s[0])
			return &Money{amount, s[1]}, err
		},
	)

	run(ext, `
		$m = new Money(500);
		$copy = clone $m;
		$back = unserialize(serialize($m));
		echo "$m, $copy, $back\n";
		var_dump($m === $copy);
	`)
	// Output:
	// 500 JPY, 500 JPY, 500 JPY
	// bool(false)
}

type TempFile struct{ f *os.File }

func (t *TempFile) Write(s string) error {
	_, err := t.f.WriteString(s)
	return err
}

func ExampleClass_OnRelease() {
	ext := gophper.NewExtension("myapp")

	file := ext.Class[TempFile]("TempFile")
	file.Constructor(func() (*TempFile, error) {
		f, err := os.CreateTemp("", "app-*")
		return &TempFile{f}, err
	})
	file.Method("write", (*TempFile).Write).Params("s")
	file.OnRelease(func(t *TempFile) {
		_ = t.f.Close()
		_ = os.Remove(t.f.Name())
		_, _ = fmt.Println("removed")
	})

	run(ext, `
		$t = new TempFile;
		$t->write("data");
		unset($t);
		echo "after\n";
	`)
	// Output:
	// removed
	// after
}

// ---- Interfaces ----

type Shape interface {
	Area(ctx context.Context) (float64, error)
}

type Circle struct {
	R float64 `json:"r"`
}

func (c *Circle) Area(context.Context) (float64, error) { return math.Pi * c.R * c.R, nil }

// phpShape makes an object of PHP a Shape.
type phpShape struct{ o *gophper.Object }

func (s phpShape) Area(ctx context.Context) (float64, error) {
	v, err := s.o.Call(ctx, "area")
	if err != nil {
		return 0, err
	}
	area, _ := v.(float64) // PHP has checked the return type.
	return area, nil
}

func ExampleInterface() {
	ext := gophper.NewExtension("shapes")

	shape := ext.Interface[Shape]("Shape").Adapt(func(o *gophper.Object) Shape { return phpShape{o} })
	shape.Method("area", Shape.Area)

	circle := ext.Class[Circle]("Circle").Implements("Shape")
	circle.Constructor(func(r float64) *Circle { return &Circle{r} }).Params("r")
	circle.Method("area", (*Circle).Area)

	ext.Func("total_area", func(ctx context.Context, shapes ...Shape) (sum float64, err error) {
		for _, s := range shapes {
			area, err := s.Area(ctx)
			if err != nil {
				return 0, err
			}
			sum += area
		}
		return sum, nil
	}).Params("shapes")

	run(ext, `
		class Square implements Shape {
			public function __construct(private float $side) {}
			public function area(): float { return $this->side ** 2; }
		}

		printf("%.2f\n", total_area(new Circle(1), new Square(2)));
	`)
	// Output:
	// 7.14
}

// ---- Enums ----

type Suit string

const (
	Hearts Suit = "H"
	Spades Suit = "S"
)

func (s Suit) Color() string {
	if s == Hearts {
		return "red"
	}
	return "black"
}

func ExampleEnum() {
	ext := gophper.NewExtension("cards")

	suit := ext.Enum[Suit]("Suit").Case("Hearts", Hearts).Case("Spades", Spades)
	suit.Method("color", Suit.Color)
	ext.Func("opposite", func(s Suit) Suit {
		if s == Hearts {
			return Spades
		}
		return Hearts
	}).Params("s = Suit::Hearts")

	run(ext, `
		echo Suit::Hearts->color(), "\n";
		var_dump(opposite(), opposite(Suit::from("S")));
	`)
	// Output:
	// red
	// enum(Suit::Spades)
	// enum(Suit::Hearts)
}

// ---- Errors ----

type KeyError struct {
	Key string `json:"key"`
}

func (e *KeyError) Error() string { return "no such key: " + e.Key }

func ExampleException() {
	ext := gophper.NewExtension("myapp")

	ext.Exception("NotFound").Match(sql.ErrNoRows)
	ext.Class[KeyError]("KeyError").Extends("OutOfBoundsException").Fields("key")

	ext.Func("fail", func(how string) error {
		switch how {
		case "plain":
			return errors.New("something broke")
		case "match":
			return fmt.Errorf("user 1: %w", sql.ErrNoRows)
		case "class":
			return &KeyError{"color"}
		}
		return gophper.Throw("InvalidArgumentException", "bad value: "+how)
	}).Params("how")

	run(ext, `
		foreach (["plain", "match", "class", "other"] as $how) {
			try {
				fail($how);
			} catch (Exception $e) {
				echo get_class($e), ": ", $e->getMessage(), "\n";
			}
		}
	`)
	// Output:
	// RuntimeException: something broke
	// NotFound: user 1: sql: no rows in result set
	// KeyError: no such key: color
	// InvalidArgumentException: bad value: other
}

// ---- Calling PHP ----

func ExampleExtension_callback() {
	ext := gophper.NewExtension("myapp")

	ext.Func("map_all", func(in []string, fn func(string) (string, error)) ([]string, error) {
		out := make([]string, len(in))
		for i, s := range in {
			v, err := fn(s)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			out[i] = v
		}
		return out, nil
	}).Params("in", "fn")

	ext.Func("counter", func() func() int {
		n := 0
		return func() int { n++; return n }
	})

	run(ext, `
		echo implode(",", map_all(["a", "b"], fn ($s) => $s . "!")), "\n";

		$next = counter();
		echo $next(), $next(), "\n";

		try {
			map_all(["a"], fn ($s) => throw new LogicException("no"));
		} catch (RuntimeException $e) {
			echo $e->getMessage(), " / ", get_class($e->getPrevious()), "\n";
		}
	`)
	// Output:
	// a!,b!
	// 12
	// item 0: no / LogicException
}

func ExampleExtension_iterator() {
	ext := gophper.NewExtension("myapp")

	ext.Func("lines", func(r io.Reader) iter.Seq2[string, error] {
		return func(yield func(string, error) bool) {
			s := bufio.NewScanner(r)
			for s.Scan() {
				if !yield(s.Text(), nil) {
					return
				}
			}
			if err := s.Err(); err != nil {
				yield("", err)
			}
		}
	}).Params("r")

	ext.Func("sum", func(numbers iter.Seq[int]) (total int) {
		for n := range numbers {
			total += n
		}
		return total
	}).Params("numbers")

	ext.Func("numbers", func() io.Reader { return strings.NewReader("1\n2\n3\n") })

	run(ext, `
		foreach (lines(numbers()) as $line) {
			echo "[$line]";
		}
		echo "\n";

		echo sum([1, 2, 3]), " ", sum((function () { yield 10; yield 20; })()), "\n";
	`)
	// Output:
	// [1][2][3]
	// 6 30
}

func ExampleCall() {
	ext := gophper.NewExtension("myapp")

	ext.Func("next_month", func(ctx context.Context, date string) (any, error) {
		d, err := gophper.New(ctx, "DateTimeImmutable", date)
		if err != nil {
			return nil, err
		}
		next, err := d.Call(ctx, "modify", "first day of next month")
		if err != nil {
			return nil, err
		}
		return gophper.Call(ctx, "date_format", next, "F Y")
	}).Params("date").Returns("string")

	run(ext, `echo next_month("2026-12-29"), "\n";`)
	// Output:
	// January 2027
}

// ---- Server ----

type Todo struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
}

func todoHandler(engine *gophper.Engine, db *sql.DB) (http.Handler, error) {
	ext := gophper.NewExtension("todos")
	ext.Func("todos", func(ctx context.Context, limit int) (todos []Todo, err error) {
		rows, err := db.QueryContext(ctx, "SELECT id, title FROM todos LIMIT ?", limit)
		if err != nil {
			return nil, err
		}
		defer func() { err = errors.Join(err, rows.Close()) }()
		for rows.Next() {
			var t Todo
			if err := rows.Scan(&t.ID, &t.Title); err != nil {
				return nil, err
			}
			todos = append(todos, t)
		}
		return todos, rows.Err()
	}).Params("limit = 20")

	return server.NewHTTPHandler(engine, server.HTTPConfig{
		PHPConfig: server.PHPConfig{Extensions: []*gophper.Extension{ext}},
		Root:      "public",
	})
}

var _ = todoHandler

func newExtension() *gophper.Extension {
	ext := gophper.NewExtension("myapp")
	ext.Func("slug", func(title string) string {
		return strings.ReplaceAll(strings.ToLower(title), " ", "-")
	}).Params("title")
	return ext
}

func TestExtension(t *testing.T) {
	if err := newExtension().Err(); err != nil {
		t.Fatal(err)
	}
}

func ExampleExtension_Err() {
	ext := gophper.NewExtension("myapp")
	ext.Func("greet", func(name string, times int) string { return "" }).Params("name")
	ext.Func("find", func(id int) *Todo { return nil }).Params("id")

	for l := range strings.Lines(ext.Err().Error()) {
		_, m, _ := strings.Cut(l, ": ")
		_, _ = fmt.Print(m)
	}
	_, _ = fmt.Println()
	// Output:
	// function greet: the Go function takes 2 arguments, but Params names 1
	// function find: result: *docs_test.Todo is not a class; register it with ext.Class[Todo], or use docs_test.Todo for an array
}
