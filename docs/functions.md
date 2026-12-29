# Functions

`Func` takes any Go function of this shape:

| Part | Rule |
| --- | --- |
| First parameter | `ctx context.Context`, if you want it. PHP does not see it. |
| Other parameters | Any type in [Types](types.md). `...T` becomes a variadic parameter. |
| Results | Nothing, `T`, `error`, or `(T, error)` |

An existing function works as it is: `ext.Func("repeat", strings.Repeat).Params("s", "times")`.

## Parameters

Go has no parameter names at run time. `Params` gives them, in PHP's own syntax.

```go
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
```

PHP then has these declarations:

```php
/**
 * Says hello.
 */
function greet(string $name, int $times = 1): string {}

function concat(string $sep, string ...$parts): string {}

function describe(int|string $id): string {}

/**
 * @param callable(string): string|null $fn
 */
function change(string $s, ?callable $fn = null): string {}

/**
 * @param-out string $rest
 */
function parse(string $s, &$rest): int {}

function login(string $user, #[\SensitiveParameter] string $password): bool {}

#[\Deprecated('use greet() instead')]
function hello(): string {}
```

| Written | Means |
| --- | --- |
| `"name"` | The type comes from Go |
| `"times = 1"` | A default. It is a constant expression of PHP, such as `[]`, `PHP_INT_MAX` or `Suit::Hearts`. |
| `"int\|string $id"` | A more exact type than Go gives, here for an `any` |
| `"?user"`, `"fn = null"` | `null` is allowed, and Go gets `nil`. The Go type must have a `nil`. |
| `"&rest"` | By reference, for output only. The variable need not exist. Go gets a pointer to a zero value. |
| `"array &items"` | By reference, with the current value. Go gets a pointer to a copy. |
| `"#[SensitiveParameter] password"` | Stack traces hide the value |

> [!NOTE]
> References are written back only if the Go function returns no error.

## Calls from PHP

```php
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
```

```
Hello, Ann!
Hello, Bob!!
a-b-c
int64 string
abc ABC
42 px
greet(): Argument #1 ($name) must be of type string, array given, called in Command line code on line 10
```

A call follows the rules of a PHP function that you write yourself:

| Topic | Behavior |
| --- | --- |
| Types | Weak conversion, or strict with `strict_types=1`. The errors have PHP's classes and words. |
| Named arguments | Work |
| `null` for a type without `null` | A `TypeError` |
| Too many arguments | An `ArgumentCountError`, as for a built-in function |

## Return type, doc comment and deprecation

| Call | What it does |
| --- | --- |
| `Returns(type)` | States the result more exactly than Go does, such as `"int\|false"` or `"User"` |
| `Doc(text)` | Adds a doc comment. gophper adds the `@param` and `@return` lines itself. |
| `Deprecated(message)` | Adds `#[Deprecated]`, so PHP warns at each call |

## Untyped functions

A function may also take whatever comes: `func(ctx context.Context, args ...any) (any, error)`.
PHP then sees `mixed`. [Types](types.md#the-any-type) lists what an `any` holds.
