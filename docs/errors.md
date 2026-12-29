# Errors and exceptions

A Go function that returns an `error` throws an exception.

```go
type KeyError struct {
	Key string `json:"key"`
}

func (e *KeyError) Error() string { return "no such key: " + e.Key }
```

```go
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
```

```php
foreach (["plain", "match", "class", "other"] as $how) {
	try {
		fail($how);
	} catch (Exception $e) {
		echo get_class($e), ": ", $e->getMessage(), "\n";
	}
}
```

```
RuntimeException: something broke
NotFound: user 1: sql: no rows in result set
KeyError: no such key: color
InvalidArgumentException: bad value: other
```

## Which exception is thrown

The first row that fits decides:

| Go returns | PHP catches |
| --- | --- |
| The `*gophper.Exception` of a [callback](calling-php.md), unwrapped | The same exception object |
| `gophper.Throw(class, message)`, or `New(message)` of an `Exception` | That class |
| A `*T` whose class extends an exception | That object, with its properties |
| An error that matches `Exception(name).Match(errs...)`, by `errors.Is` | That class |
| Any other error | `RuntimeException` |

| Topic | Behavior |
| --- | --- |
| A wrapped error | Works in every row but the first. The message is that of the outermost error, except for a `*T`, which keeps its own. |
| An exception of PHP inside a wrapped error | `getPrevious()` returns it |
| The parent of an `Exception` | `RuntimeException`. `Extends` changes it. |

## Panics

A panic is a bug, not an exception, so PHP cannot catch it.
The run ends, and returns a `*gophper.PanicError` with the stack.
An HTTP server answers that request with 500, and goes on.
