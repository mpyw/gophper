# In production

## An HTTP server

`server.PHPConfig` has `Extensions` too, for `NewHTTPHandler` and the FastCGI server.

```go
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
```

> [!IMPORTANT]
> Workers run at the same time and share the extension.
> Its functions must be safe for concurrent use, as an `http.Handler` must.

| Topic | Behavior |
| --- | --- |
| `ctx` | In a server, it is the context of the HTTP request, with its values |
| Cancellation | `ctx` ends with the request, when the client goes away, and at `max_execution_time` |
| A function that ignores `ctx` | PHP leaves it behind after `hard_timeout`. Its goroutine stays until it returns. |
| State between requests | None in PHP. Every object of a request is released at its end. Go variables stay. |
| `memory_limit` | Does not count Go's memory |

## Tests

`Err` returns every mistake in the definitions. A test finds them without running PHP.

```go
// In the package that defines the extension.
func TestExtension(t *testing.T) {
	if err := functions().Err(); err != nil {
		t.Fatal(err)
	}
}
```

These two definitions are wrong:

```go
ext.Func("greet", func(name string, times int) string { return "" }).Params("name")
ext.Func("find", func(id int) *Todo { return nil }).Params("id")
```

`Err` says this, with the Go file and line before each:

```
function greet: the Go function takes 2 arguments, but Params names 1
function find: result: *docs_test.Todo is not a class; register it with ext.Class[Todo], or use docs_test.Todo for an array
```

An extension that uses the classes of another needs it: `ext.Err(other)`.

## Stubs for IDEs

`Stub` returns PHP declarations of the whole extension, with doc comments.
Write them to a file, and point PhpStorm or PHPStan at it. PHP itself must not load the file.

The declarations in these pages come from `Stub`.

## Memory

PHP cannot see how much memory Go holds for it, and Go cannot see PHP's.

| Case | Behavior |
| --- | --- |
| Go got a PHP value | Go's garbage collector frees it. PHP asks for a collection when its own memory has grown. |
| An object of a PHP subclass of a Go class | It stays until the Go function that got it returns. For a long loop over such objects, take `iter.Seq[*gophper.Object]`. |

## Limits

| Not available | Use instead |
| --- | --- |
| Extending a built-in class that is no exception | Hold its object in a `*gophper.Object` |
| `__get`, `__set`, `__call` and other magic methods | `Property` and `Method`, which have types |
| Static properties | Static methods and Go variables |
| Abstract classes, traits | [Interfaces](interfaces.md) |
| Intersection types, such as `A&B` | `*gophper.Object`, checked in Go |
| Resources other than streams | Objects of a class |
| `new` in a default value | `null`, filled in by Go |
| Fibers | PHP has none here |
