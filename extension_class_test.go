//declscope:namespace extension

package gophper_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mpyw/gophper"
)

type extensionUser struct {
	ID   int64    `json:"id"`
	Name string   `json:"name"`
	Tags []string `json:"tags"`
	Note *string  `json:"note"`
	r    float64
}

func (u *extensionUser) Rename(name string) *extensionUser { u.Name = name; return u }
func (u *extensionUser) Greet(ctx context.Context, greeting string, times int) (string, error) {
	if times < 0 {
		return "", errors.New("negative")
	}
	return strings.Repeat(greeting+" "+u.Name+"!", times), ctx.Err()
}
func (u extensionUser) Value() int64                    { return u.ID }
func (u *extensionUser) Same(other *extensionUser) bool { return u == other }
func (u *extensionUser) R() float64                     { return u.r }
func (u *extensionUser) SetR(r float64) error {
	if r < 0 {
		return errors.New("r is negative")
	}
	u.r = r
	return nil
}
func (u *extensionUser) String() string { return "user " + u.Name }

func extensionNewUser(id int64, name string) (*extensionUser, error) {
	if name == "" {
		return nil, errors.New("no name")
	}
	return &extensionUser{ID: id, Name: name}, nil
}

func extensionUserClass(ext *gophper.Extension) *gophper.Class[extensionUser] {
	c := ext.Class[extensionUser]("User").Doc("A user.")
	c.Constructor(extensionNewUser).Params("id", "name = 'anon'").Doc("Makes one.")
	c.Method("rename", (*extensionUser).Rename).Params("name").Returns("self")
	c.Method("greet", (*extensionUser).Greet).Params("greeting", "times = self::TIMES")
	c.Method("value", (*extensionUser).Value)
	c.Method("same", (*extensionUser).Same).Params("?other")
	c.Method("__toString", (*extensionUser).String)
	c.Method("__invoke", func(u *extensionUser, n int) int { return int(u.ID) * n }).Params("n")
	c.Static("make", func(name string) *extensionUser { return &extensionUser{ID: 9, Name: name} }).Params("name").Returns("User")
	c.Static("none", func() *extensionUser { return nil })
	c.Static("sum", func(us ...*extensionUser) (n int64) {
		for _, u := range us {
			n += u.ID
		}
		return n
	}).Params("us")
	c.Const("TIMES", 1).Const("LIST", []int{1, 2})
	c.Property("r", (*extensionUser).R).Set((*extensionUser).SetR).Doc("The radius.")
	c.Property("area", func(u *extensionUser, ctx context.Context) (float64, error) {
		if u.r > 100 {
			return 0, errors.New("too big")
		}
		return u.r * u.r * 3, ctx.Err()
	})
	return c.Fields("id", "tags").WritableFields("name", "note")
}

func TestExtensionClass(t *testing.T) {
	ext := gophper.NewExtension("users")
	extensionUserClass(ext).Implements("Countable").Method("count", func(u *extensionUser) int { return len(u.Tags) })
	kept := &extensionUser{ID: 7, Name: "kept", Tags: []string{"a", "b"}}
	ext.Func("kept", func() *extensionUser { return kept })
	ext.Func("kept_twice", func() []*extensionUser { return []*extensionUser{kept, kept, nil} })
	ext.Func("kept_map", func() map[string]*extensionUser { return map[string]*extensionUser{"k": kept} })
	ext.Func("name_of", func(u *extensionUser) string { return u.Name }).Params("u")
	ext.Func("names_of", func(us []*extensionUser) string {
		names := make([]string, len(us))
		for i, u := range us {
			names[i] = u.Name
		}
		return strings.Join(names, ",")
	}).Params("us")
	ext.Func("mixed", func(v any) any { return v }).Params("v")
	extensionCheck(t, `function user(int $id = 1, string $name = "bob") { return new User($id, $name); }`, []extensionCase{
		{`user()->name`, `"bob"`},
		{`(new User(1))->name`, `"anon"`},
		{`(new User(name: "n", id: 3))->id`, `3`},
		{`new User(1, "")`, `RuntimeException: no name`},
		{`new User("x")`, `TypeError: User::__construct(): Argument #1 ($id) must be of type int, string given`},
		{`new User()`, `ArgumentCountError: Too few arguments to function User::__construct(), 0 passed and at least 1 expected`},
		{`user()->greet("hi")`, `"hi bob!"`},
		{`user()->greet("hi", 2)`, `"hi bob!hi bob!"`},
		{`user()->greet("hi", -1)`, `RuntimeException: negative`},
		{`user()->greet([])`, `TypeError: User::greet(): Argument #1 ($greeting) must be of type string, array given`},
		{`user(5)->value()`, `5`},
		{`$u = user(); return $u->rename("al") === $u && $u->name === "al"`, `true`},
		{`$u = user(); return [$u->same($u), $u->same(user()), $u->same(null)]`, `[true,false,false]`},
		{`(string) user()`, `"user bob"`},
		{`user() instanceof Stringable`, `true`},
		{`user(4)(3)`, `12`},
		{`array_map(user(4), [1, 2])`, `[4,8]`},
		{`User::make("m")->name`, `"m"`},
		{`User::none()`, `null`},
		{`User::sum(user(1), user(2), user(3))`, `6`},
		{`User::sum()`, `0`},
		{`User::sum(user(1), 2)`, `TypeError: User::sum(): Argument #2 must be of type User, int given`},
		{`[User::TIMES, User::LIST]`, `[1,[1,2]]`},
		{`count(kept())`, `2`},
		{`kept() === kept()`, `true`},
		{`$a = kept_twice(); return [$a[0] === $a[1], $a[0] === kept(), $a[2]]`, `[true,true,null]`},
		{`kept_map()["k"] === kept()`, `true`},
		{`name_of(kept())`, `"kept"`},
		{`name_of(null)`, `TypeError: name_of(): Argument #1 ($u) must be of type User, null given`},
		{`name_of(new stdClass)`, `TypeError: name_of(): Argument #1 ($u) must be of type User, stdClass given`},
		{`names_of([user(), kept()])`, `"bob,kept"`},
		{`names_of([user(), new stdClass])`, `TypeError: names_of(): Argument #1 ($us)[1] must be of type User, stdClass given`},
		{`mixed(kept()) === kept()`, `true`},

		// Properties.
		{`$u = user(); $u->r = 2; return [$u->r, $u->area]`, `[2.0,12.0]`},
		{`$u = user(); $u->r = "2.5"; return $u->r`, `2.5`},
		{`$u = user(); $u->r = "x"`, `TypeError: User::$r::set(): Argument #1 ($value) must be of type float, string given`},
		{`$u = user(); $u->r = -1`, `RuntimeException: r is negative`},
		{`$u = user(); $u->r += 3; $u->r *= 2; $u->r++; return $u->r`, `7.0`},
		{`$u = user(); $u->r = 200; return $u->area`, `RuntimeException: too big`},
		{`$u = user(); $u->area = 1`, `Error: Cannot write to get-only virtual property User::$area`},
		{`$u = user(); $u->id = 1`, `Error: Cannot write to get-only virtual property User::$id`},
		{`$u = user(); $u->name = "z"; $u->note = "n"; return [$u->name, $u->note]`, `["z","n"]`},
		{`$u = user(); $u->note = "n"; $u->note = null; return $u->note`, `null`},
		{`$u = user(); $u->name = null`, `TypeError: User::$name::set(): Argument #1 ($value) must be of type string, null given`},
		{`$u = user(); $u->nope = 1`, `Error: Cannot create dynamic property User::$nope`},
		{`$u = user(); return [isset($u->name), isset($u->note), isset($u->nope), empty($u->tags), $u->note ?? "d"]`, `[true,false,false,true,"d"]`},
		{`$u = user(); unset($u->name)`, `Error: Cannot unset hooked property User::$name`},
		{`$u = user(); $u->tags[] = "x"`, `Error: Indirect modification of User::$tags is not allowed`},
		{`$u = user(); $r = &$u->name`, `Error: Indirect modification of User::$name is not allowed`},

		// What shows the object.
		{`kept()`, `{"id":7,"tags":["a","b"],"name":"kept","note":null,"r":0.0,"area":0.0}`},
		{`$out = []; foreach (kept() as $k => $v) { $out[$k] = $v; } return $out`, `{"id":7,"tags":["a","b"],"name":"kept","note":null,"r":0.0,"area":0.0}`},
		{`ob_start(); var_dump(kept()); return preg_replace('/#\d+|\s+/', "", ob_get_clean())`,
			`"object(User)(6){[\"id\"]=>int(7)[\"tags\"]=>array(2){[0]=>string(1)\"a\"[1]=>string(1)\"b\"}[\"name\"]=>string(4)\"kept\"[\"note\"]=>NULL[\"r\"]=>float(0)[\"area\"]=>float(0)}"`},
		{`get_object_vars(kept())["name"]`, `"kept"`},
		{`(array) kept()`, `{"id":7,"tags":["a","b"],"name":"kept","note":null,"r":0.0,"area":0.0}`},

		// What it refuses.
		{`clone user()`, `Error: Trying to clone an uncloneable object of class User`},
		{`serialize(user())`, `Exception: Serialization of 'User' is not allowed`},
		{`unserialize('O:4:"User":0:{}')`, `Exception: Unserialization of 'User' is not allowed`},
		{`[user() == user(), kept() == kept()]`, `[false,true]`},
		{`user() < user()`, `false`},
		{`$u = user(); $u->__construct(2, "again")`, `Error: User::__construct() was called on an object that is ready already`},
		{`(new ReflectionClass("User"))->newInstanceWithoutConstructor()->value()`, `Error: The object of class User is not ready, because its constructor failed or was not called`},
		{`(new ReflectionMethod("User", "value"))->invoke(new stdClass)`, `ReflectionException: Given object is not an instance of the class this method was declared in`},
		{`$u = user(); $w = WeakReference::create($u); unset($u); return $w->get()`, `null`},
		{`$m = new WeakMap; $m[kept()] = 1; return count($m)`, `0`},

		// Reflection.
		{`array_map(fn ($m) => $m->getName() . sign($m), (new ReflectionClass("User"))->getMethods())`,
			`["__construct(int $id, string $name): -","rename(string $name): User","greet(string $greeting, int $times): string","value(): int","same(?User $other): bool","__toString(): string","__invoke(int $n): int","make(string $name): User","none(): ?User","sum(User ...$us): int","count(): int"]`},
		{`array_map(fn ($p) => type($p->getType()) . " " . $p->getName(), (new ReflectionClass("User"))->getProperties())`,
			`["int id","array tags","string name","?string note","float r","float area"]`},
		{`$c = new ReflectionClass("User"); return [$c->isFinal(), $c->isInstantiable(), $c->isCloneable(), $c->getDocComment(), $c->getExtensionName(), $c->getInterfaceNames()]`,
			`[true,true,false,"/**\n * A user.\n */","users",["Stringable","Countable"]]`},
		{`(new ReflectionProperty("User", "r"))->getDocComment()`, `"/**\n * The radius.\n */"`},
		{`(new ReflectionProperty("User", "tags"))->getDocComment()`, `"/**\n * @var list<string>\n */"`},
		{`(new ReflectionMethod("User", "__construct"))->getDocComment()`, `"/**\n * Makes one.\n */"`},
		{`(new ReflectionMethod("User", "greet"))->getParameters()[1]->getDefaultValue()`, `1`},
		{`(new ReflectionMethod("User", "greet"))->getParameters()[1]->getDefaultValueConstantName()`, `"self::TIMES"`},
		{`(string) (new ReflectionClassConstant("User", "LIST"))->getType()`, `"array"`},
		{`(new ReflectionMethod("User", "make"))->isStatic()`, `true`},
		{`$f = user()->value(...); return $f()`, `1`},
		{`$f = User::make(...); return $f("q")->name`, `"q"`},
	}, ext)
}

// A class without a constructor is made by Go only.
func TestExtensionClassFromGo(t *testing.T) {
	type token struct{ v int }
	ext := gophper.NewExtension("tokens")
	c := ext.Class[token]("Token")
	c.Method("get", func(t *token) int { return t.v })
	ext.Func("token", func() *token { return &token{5} }).Returns("Token")
	extensionCheck(t, ``, []extensionCase{
		{`token()->get()`, `5`},
		{`new Token`, `Error: Call to private Token::__construct() from global scope`},
		{`(new ReflectionClass("Token"))->isInstantiable()`, `false`},
		{`(new ReflectionFunction("token"))->getReturnType()->allowsNull()`, `false`},
		{`(new ReflectionClass("Token"))->newInstanceWithoutConstructor()->get()`, `Error: The object of class Token is not ready, because its constructor failed or was not called`},
		{`token()`, `{}`},
	}, ext)
}

// ExtensionBase is embedded, so its field must be exported.
type ExtensionBase struct {
	Name string `php:"name"`
}

func (b *ExtensionBase) Hello() string { return "hello " + b.Name }

type extensionRoot struct {
	ExtensionAdmin
	Keys int `php:"keys"`
}

// ExtensionAdmin is in the middle of three classes.
type ExtensionAdmin struct {
	ExtensionBase
	Level int `php:"level"`
}

func TestExtensionInheritance(t *testing.T) {
	ext := gophper.NewExtension("people")
	var released []string
	base := ext.Class[ExtensionBase]("Base").Open().Fields("name").OnRelease(func(b *ExtensionBase) { released = append(released, "base "+b.Name) })
	base.Constructor(func(name string) *ExtensionBase { return &ExtensionBase{name} }).Params("name")
	base.Method("hello", (*ExtensionBase).Hello)
	base.Method("me", func(b *ExtensionBase) *ExtensionBase { return b }).Returns("self")
	admin := ext.Class[ExtensionAdmin]("Admin").Extends("Base").Open().WritableFields("level").OnRelease(func(b *ExtensionAdmin) { released = append(released, "admin "+b.Name) })
	admin.Constructor(func(name string, level int) (*ExtensionAdmin, error) {
		if level < 0 {
			return nil, errors.New("bad level")
		}
		return &ExtensionAdmin{ExtensionBase{name}, level}, nil
	}).Params("name", "level = 1")
	admin.Method("hello", func(a *ExtensionAdmin) string { return fmt.Sprintf("admin %s %d", a.Name, a.Level) })
	ext.Class[extensionRoot]("Root").Extends("Admin").Fields("keys").Constructor(func() *extensionRoot { return &extensionRoot{ExtensionAdmin{ExtensionBase{"root"}, 9}, 3} })
	ext.Func("base_name", func(b *ExtensionBase) string { return b.Name }).Params("b")
	ext.Func("base_back", func(b *ExtensionBase) *ExtensionBase { return b }).Params("b")
	ext.Func("admin_level", func(a *ExtensionAdmin) int { return a.Level }).Params("a")
	ext.Func("as_any", func(b *ExtensionBase) any { return b }).Params("b")
	extensionCheck(t, `
		class Sub extends Admin {
			public $extra = [1];
			public function __construct(string $name, public string $own = "o") { parent::__construct($name, 5); }
			public function hello(): string { return "sub " . parent::hello(); }
		}
		class Lazy extends Base { public function __construct() {} }
	`, []extensionCase{
		{`(new Admin("a"))->hello()`, `"admin a 1"`},
		{`(new Admin("a", 3)) instanceof Base`, `true`},
		{`base_name(new Admin("a"))`, `"a"`},
		{`$a = new Admin("a"); return [base_back($a) === $a, $a->me() === $a, as_any($a) === $a]`, `[true,true,true]`},
		{`$r = new Root; return [base_back($r) === $r, $r->name, $r->level, $r->keys, $r->hello(), admin_level($r)]`, `[true,"root",9,3,"admin root 9",9]`},
		{`admin_level(new Base("b"))`, `TypeError: admin_level(): Argument #1 ($a) must be of type Admin, Base given`},
		{`$a = new Admin("a"); $a->level = 4; return $a`, `{"name":"a","level":4}`},
		{`$s = new Sub("s"); return [$s->hello(), $s->name, $s->own, $s->level, $s->extra, base_back($s) === $s]`, `["sub admin s 5","s","o",5,[1],true]`},
		{`new Sub("s")`, `{"name":"s","level":5,"extra":[1],"own":"o"}`},
		{`(new Lazy)->hello()`, `Error: The object of class Lazy is not ready, because its constructor failed or was not called`},
		{`base_name(new Lazy)`, `Error: The object of class Lazy is not ready, because its constructor failed or was not called`},
		{`(new Lazy)->name`, `Error: The object of class Lazy is not ready, because its constructor failed or was not called`},
		{`ob_start(); var_dump(new Lazy); return str_contains(ob_get_clean(), "Lazy")`, `true`},
		{`$b = (new ReflectionClass("Base"))->newInstanceWithoutConstructor(); return $b->hello()`, `Error: The object of class Base is not ready, because its constructor failed or was not called`},
		{`$b = (new ReflectionClass("Base"))->newInstanceWithoutConstructor(); $b->__construct("late"); return $b->hello()`, `"hello late"`},
		{`new Admin("a", -1)`, `RuntimeException: bad level`},
	}, ext)
	if n := len(released); n == 0 || released[0] != "admin a" || released[1] != "base a" {
		t.Errorf("released %q", released)
	}
	count := map[string]int{}
	for _, r := range released {
		count[r]++
	}
	// Each Root releases as three classes.
	if count["base root"] != 1 || count["admin root"] != 1 || count["admin s"] != 2 || count["base s"] != 2 || count["base late"] != 1 {
		t.Errorf("released %v", count)
	}
}

type extensionCounter struct {
	n    int
	copy bool
}

func TestExtensionCloneSerialize(t *testing.T) {
	ext := gophper.NewExtension("copies")
	c := ext.Class[extensionCounter]("Counter").Open()
	c.Constructor(func(n int) *extensionCounter { return &extensionCounter{n: n} }).Params("n = 0")
	c.Method("inc", func(c *extensionCounter) int { c.n++; return c.n })
	c.Clone(func(c *extensionCounter) (*extensionCounter, error) {
		switch c.n {
		case 13:
			return nil, errors.New("unlucky")
		case 14:
			return nil, nil
		case 15:
			return c, nil
		}
		return &extensionCounter{c.n, true}, nil
	})
	c.Serialize(func(c *extensionCounter) (map[string]int, error) {
		if c.n == 13 {
			return nil, errors.New("unlucky")
		}
		return map[string]int{"n": c.n}, nil
	}, func(m map[string]int) (*extensionCounter, error) {
		if m["n"] < 0 {
			return nil, errors.New("negative")
		}
		return &extensionCounter{n: m["n"]}, nil
	})
	extensionCheck(t, `
		class Named extends Counter { public $name = "x"; public $cloned = 0; public function __clone() { $this->cloned++; } }
	`, []extensionCase{
		{`$a = new Counter(1); $b = clone $a; $b->inc(); $b->inc(); return [$a->inc(), $b->inc()]`, `[2,4]`},
		{`clone new Counter(13)`, `RuntimeException: unlucky`},
		{`clone new Counter(14)`, `Error: Counter: Clone returned nil`},
		{`clone new Counter(15)`, `Error: the Go function returned a *gophper_test.extensionCounter that has an object already`},
		{`$a = new Named(1); $a->name = "y"; $b = clone $a; return [$b->name, $b->cloned, $a->cloned, $b->inc(), $b::class]`, `["y",1,0,2,"Named"]`},
		{`serialize(new Counter(3))`, `"O:7:\"Counter\":1:{i:0;a:1:{s:1:\"n\";i:3;}}"`},
		{`unserialize(serialize(new Counter(3)))->inc()`, `4`},
		{`serialize(new Counter(13))`, `RuntimeException: unlucky`},
		{`unserialize('O:7:"Counter":1:{i:0;a:1:{s:1:"n";i:-3;}}')`, `RuntimeException: negative`},
		{`unserialize('O:7:"Counter":1:{i:0;a:1:{s:1:"n";s:1:"x";}}')`, `TypeError: Counter::__unserialize(): Argument #1 ($data)[0]["n"] must be of type int, string given`},
		{`unserialize('O:7:"Counter":0:{}')`, `ValueError: Counter::__unserialize(): Argument #1 ($data) must have 1 elements, 0 given`},
		{`$c = new Counter(1); $c->__unserialize([["n" => 5]])`, `Error: Counter::__unserialize() was called on an object that is ready already`},
		{`(new ReflectionClass("Counter"))->isCloneable()`, `true`},
		{`$a = [new Counter(1)]; $a[] = $a[0]; $b = unserialize(serialize($a)); return $b[0] === $b[1]`, `true`},
	}, ext)
}

// OnRelease runs once for each object, in order, whatever ends the request.
func TestExtensionRelease(t *testing.T) {
	type thing struct{ id int }
	for name, tt := range map[string]struct {
		code string
		exit int
		want []int
	}{
		"in order":            {`$a = new Thing(1); $b = new Thing(2); unset($b); unset($a); new Thing(3);`, 0, []int{2, 1, 3}},
		"at the end":          {`$a = new Thing(1); $b = new Thing(2);`, 0, []int{2, 1}},
		"in a cycle":          {`$a = new stdClass; $a->a = $a; $a->t = new Thing(1); unset($a); gc_collect_cycles(); new Thing(2);`, 0, []int{1, 2}},
		"exit":                {`$a = new Thing(1); exit(3);`, 3, []int{1}},
		"fatal error":         {`$a = new Thing(1); ini_set("memory_limit", "8M"); str_repeat("x", 1 << 28);`, 255, []int{1}},
		"uncaught":            {`$a = new Thing(1); throw new Exception("x");`, 255, []int{1}},
		"static":              {`function f() { static $t; $t = new Thing(1); } f();`, 0, []int{1}},
		"failed constructor":  {`try { new Thing(-1); } catch (Exception) {} new Thing(1);`, 0, []int{1}},
		"inside a function":   {`with(new Thing(1), function ($t) { unset($t); new Thing(2); return 5; });`, 0, []int{2, 1}},
		"in a destructor":     {`class D { public $t; function __destruct() { new Thing(2); } } $d = new D; $d->t = new Thing(1);`, 0, []int{2, 1}},
		"returned twice":      {`$x = shared(); unset($x); $x = shared(); $y = shared();`, 0, []int{100, 100}},
		"shutdown function":   {`register_shutdown_function(function () { new Thing(5); }); $a = new Thing(1); exit;`, 0, []int{5, 1}},
		"released by timeout": {`set_time_limit(1); $a = new Thing(1); while (true);`, 255, []int{1}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var released []int
			shared := &thing{100}
			ext := gophper.NewExtension("things")
			ext.Class[thing]("Thing").OnRelease(func(v *thing) { released = append(released, v.id) }).
				Constructor(func(id int) (*thing, error) {
					if id < 0 {
						return nil, errors.New("negative")
					}
					return &thing{id}, nil
				}).Params("id")
			ext.Func("shared", func() *thing { return shared })
			ext.Func("with", func(v *thing, f func(*thing) (int, error)) (int, error) { return f(v) }).Params("v", "f")
			exit, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{Args: []string{"-r", tt.code}, Extensions: []*gophper.Extension{ext}})
			if err != nil || exit != tt.exit || !slices.Equal(released, tt.want) {
				t.Errorf("exit %d, %v, released %v, want %v", exit, err, released, tt.want)
			}
		})
	}
}
