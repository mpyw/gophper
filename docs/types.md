# Types

| Go | PHP parameter | PHP result |
| --- | --- | --- |
| `string`, `[]byte` | `string` | `string` |
| `bool` | `bool` | `bool` |
| Every integer type | `int` | `int` |
| `float32`, `float64` | `float` | `float` |
| `*string` and other pointers to plain values | `?string` | `?string` |
| `[]T`, `[N]T` | `array` | `array` |
| `map[string]T`, `map[int]T` | `array` | `array`, sorted by key |
| A struct | `array` | `array` |
| `*T` of a [class](classes.md) | `T` | `?T` |
| An [interface or enum](interfaces.md) | Its name | Its name |
| `time.Time` | `DateTimeInterface` | `DateTimeImmutable` |
| `func(...) (T, error)` | `callable` | `Closure` |
| `iter.Seq[T]`, `iter.Seq2[K, V]` | `iterable` | `Iterator` |
| `io.Reader`, `io.Writer`, `io.Closer`, `io.Seeker`, and combinations | A stream, with no declared type | The same |
| `*gophper.Object` | `object` | `?object` |
| `any` | `mixed` | `mixed` |
| No result, or only an `error` | | `void` |

> [!WARNING]
> `int` has 32 bits, because PHP runs as a 32-bit program here. `PHP_INT_MAX` is 2147483647.
> A Go integer outside that range throws a `ValueError`. Return a `string` or a `float64` for one.

A type that is not in the table, such as `chan int`, is a mistake that `Err` reports.

## Arrays and structs

A struct is an array with a key for each exported field.

```go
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
```

```go
ext.Func("center", center).Params("points")
```

PHP can declare only `array`. The exact shape goes in the doc comment, for IDEs and static analysis:

```php
/**
 * @param list<array{x: float, y: float, label?: string}> $points
 * @return array{x: float, y: float, label?: string}
 */
function center(array $points): array {}
```

The elements are checked too, and an error says where the wrong one is:

```php
echo json_encode(center([["x" => 0, "y" => 0], ["x" => 4, "y" => 2]])), "\n";

try {
	center([["x" => 1, "y" => 1], ["x" => 1, "y" => "two"]]);
} catch (TypeError $e) {
	echo $e->getMessage(), "\n";
}
```

```
{"x":2,"y":1,"label":"center"}
center(): Argument #1 ($points)[1]["y"] must be of type float, string given
```

| Topic | Rule |
| --- | --- |
| The key | The `php` tag, or else the `json` tag, or else the field's name. `"-"` leaves the field out. |
| A missing key | A `TypeError`, unless the field is a pointer or has `omitempty` or `omitzero` |
| An extra key | Ignored |
| An element's type | Strict. Only an `int` for a `float` converts. |
| `[]T` | Needs a list, with the keys 0, 1, 2 and so on |
| A nil slice as a result | `[]` |

## A type of your own

`Convert` tells how a Go type appears in PHP.

```go
// A time.Duration is a float of seconds in PHP.
ext.Convert(time.Duration.Seconds, func(s float64) (time.Duration, error) {
	if s < 0 {
		return 0, gophper.Throw("ValueError", "a duration cannot be negative")
	}
	return time.Duration(s * float64(time.Second)), nil
})
ext.Func("double", func(d time.Duration) time.Duration { return 2 * d }).Params("d")
```

```php
var_dump(double(1.5));
echo new ReflectionFunction("double")->getReturnType(), "\n";
```

```
float(3)
float
```

A pair of existing functions is often enough: `ext.Convert(uuid.UUID.String, uuid.Parse)`.
With `nil` as the second argument, the type works only as a result.

## Values in an any

| PHP value | Go value |
| --- | --- |
| `null`, `bool`, `int`, `float`, `string` | `nil`, `bool`, `int64`, `float64`, `string` |
| A list | `[]any` |
| Another array | `map[string]any` |
| An object of a Go class | `*T` |
| A case of a Go enum | The value of the Go type |
| A date object | `time.Time` |
| A stream | `*gophper.Stream`, an `io.ReadWriteCloser` |
| Another object | `*gophper.Object` |

As a result, an `any` may hold a value of any type in the first table.
