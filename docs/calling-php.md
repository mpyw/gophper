# Calling PHP

## Callbacks

A `callable` arrives as a Go function. Its last result must be an `error`, which carries an exception of PHP.
A Go function that is returned becomes a `Closure`.

```go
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
```

```php
echo implode(",", map_all(["a", "b"], fn ($s) => $s . "!")), "\n";

$next = counter();
echo $next(), $next(), "\n";

try {
	map_all(["a"], fn ($s) => throw new LogicException("no"));
} catch (RuntimeException $e) {
	echo $e->getMessage(), " / ", get_class($e->getPrevious()), "\n";
}
```

```
a!,b!
12
item 0: no / LogicException
```

Return the error of a callback as it is, and PHP gets the same exception back.
Here it is wrapped, so it becomes the previous exception.

## Iterators and streams

`iter.Seq` hands over one value at a time, so a large result never sits in memory as a whole.

```go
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
```

```php
foreach (lines(numbers()) as $line) {
	echo "[$line]";
}
echo "\n";

echo sum([1, 2, 3]), " ", sum((function () { yield 10; yield 20; })()), "\n";
```

```
[1][2][3]
6 30
```

| Topic | Behavior |
| --- | --- |
| `iter.Seq2[T, error]` | A sequence of `T`. An error ends it, as an exception. |
| `iter.Seq2[K, V]` | Keys and values |
| A result | A PHP `Iterator` that runs once. If PHP stops early, `yield` returns false. |
| A parameter | An array, a generator, or another `Traversable` |
| An exception in a parameter's generator | The loop ends, and the exception goes on once the Go function returns. With `iter.Seq2[T, error]`, Go sees it at once. |
| A Go stream | `fclose()` or the end of the request calls its `Close`, if it has one |

## Functions and objects of PHP

```go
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
```

`next_month("2026-12-29")` returns `January 2027`.

| Call | What it does |
| --- | --- |
| `gophper.Call(ctx, function, args...)` | Calls a PHP function |
| `gophper.New(ctx, class, args...)` | Makes an object |
| `Object.Call`, `Object.Get`, `Object.Set` | Use it, from outside the class. Private members stay out of reach. |
| `Object.Class()` | The name of its class |

## When Go may call PHP

> [!IMPORTANT]
> Call PHP only while it waits for a Go function of the same request, and pass on the `ctx` of that function.
> Any goroutine may do so. At any other time, the call fails with `ErrNotInCall`.

| Topic | Behavior |
| --- | --- |
| Keeping a callback or an object | Fine until the request ends. After it, each use fails with `ErrNotInCall`. |
| `exit()` or a fatal error in a callback | Go gets `ErrExiting`. PHP ends once the Go function has returned. |
| Several goroutines | PHP takes their calls one at a time |
