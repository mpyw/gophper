# Extensions in Go

PHP can use functions, classes, interfaces, enums, exceptions and constants written in Go.
Their PHP signatures come from the Go types. Reflection and IDEs see real types, not `mixed`.

## Quick start

```go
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
```

It prints:

```
hello-from-go
```

PHP sees `function slug(string $title): string`.

| Step | What to know |
| --- | --- |
| Define | An `Extension` becomes one PHP module. `extension_loaded("myapp")` is true. |
| Check | A mistake in a definition is an error with its Go file and line. The run returns all of them before PHP starts. |
| Run | Pass it in `Options.Extensions`, or in `PHPConfig.Extensions` for [an HTTP server](production.md#an-http-server). |

> [!IMPORTANT]
> The first run that uses an `Extension` fixes it. A definition after that panics.
> Any number of runs and requests may then share it.

## What an extension holds

| Call | What it defines |
| --- | --- |
| [`Func(name, fn)`](functions.md) | A function |
| [`Class[T](name)`](classes.md) | A class whose objects are values of the Go struct `T` |
| [`Interface[T](name)`](interfaces.md#interfaces) | An interface for the Go interface `T` |
| [`Enum[T](name)`](interfaces.md#enums) | A backed enum for a named string or integer type |
| [`Exception(name)`](errors.md) | An exception class with only a message |
| `Const(name, value)` | A constant: a scalar or an array |
| [`Convert(to, from)`](types.md#a-type-of-your-own) | How another Go type appears in PHP |
| `Version(version)` | What `phpversion("myapp")` returns |
| [`Err()`, `Stub()`](production.md) | The mistakes in the definitions, and PHP declarations for IDEs |

> [!TIP]
> In `ext.Class[Account]("Account")`, the brackets hold the Go type. The string is the name in PHP.
> A name may have a namespace, as in `"MyApp\\Account"`.

Extensions passed together share their classes, interfaces and enums, in any order.
Only `Convert` stays within its own extension.
