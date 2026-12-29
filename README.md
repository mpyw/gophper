<div align="center">

<img src=".github/assets/icon.png" width="200" alt="A Go gopher riding a purple elephant out of a hexagon">

# gophper

Run PHP from Go with no cgo.

<!-- site:skip -->
**[Documentation](https://mpyw.github.io/gophper/)**
<!-- /site:skip -->

[![Build](https://github.com/mpyw/gophper/actions/workflows/test.yml/badge.svg)](https://github.com/mpyw/gophper/actions/workflows/test.yml)
[![Coverage](https://codecov.io/gh/mpyw/gophper/graph/badge.svg)](https://codecov.io/gh/mpyw/gophper)
[![Go Reference](https://pkg.go.dev/badge/github.com/mpyw/gophper.svg)](https://pkg.go.dev/github.com/mpyw/gophper)

</div>

gophper runs php-src itself, translated to Go by way of WebAssembly.
It is the real Zend Engine, so the language behaves exactly like PHP.

> [!WARNING]
> This is an experiment. The API will change.

PHP comes from [gophper-wasm](https://github.com/mpyw/gophper-wasm), a Go module that holds it as Go code.
Its README lists the versions of PHP and of every library inside.
Only Go is needed, with no C compiler.

## Install

| Way | How |
| --- | --- |
| A release binary | Download the archive for your OS and CPU from [Releases](https://github.com/mpyw/gophper/releases). Put `gophper` on your `PATH`. `checksums.txt` has their SHA-256. |
| [mise](https://mise.jdx.dev/) | `mise use -g github:mpyw/gophper` |
| From source | `CGO_ENABLED=0 go install github.com/mpyw/gophper/cmd/gophper@latest` |

Releases cover macOS, Linux and Windows, each on amd64 and arm64.

`gophper --version` names what is inside too. Put it in a bug report:

```console
$ gophper --version
gophper version v0.2.0 (PHP 8.6.0, gophper-wasm v0.3.0, go1.27.3 darwin/arm64)
```

## Usage: As a Library

```sh
go get github.com/mpyw/gophper
```

```go
engine, err := gophper.NewEngine(ctx, gophper.EngineConfig{})
if err != nil {
	return err
}
defer engine.Close(ctx)

code, err := engine.RunCLI(ctx, gophper.Options{
	Args:   []string{"-r", "echo 1 + 1;"},
	Stdout: os.Stdout,
	Stderr: os.Stderr,
})
```

To serve a PHP app from your own `http.Server`:

```go
h, err := server.NewHTTPHandler(engine, server.HTTPConfig{Root: "public"})
if err != nil {
	return err
}
defer h.Close()
return http.ListenAndServe("127.0.0.1:8080", h)
```

PHP can use functions and classes written in Go. Their PHP signatures come from the Go types:

```go
ext := gophper.NewExtension("myapp")
ext.Func("repeat", strings.Repeat).Params("s", "times = 2") // repeat(string $s, int $times = 2): string

code, err := engine.RunCLI(ctx, gophper.Options{
	Args:       []string{"-r", `echo repeat("ab"), "\n";`},
	Stdout:     os.Stdout,
	Extensions: []*gophper.Extension{ext},
})
```

See [Extensions in Go](docs/extensions.md).

> [!IMPORTANT]
> PHP gets nothing of the host unless `Options` says so: no files, no processes, no network.
> See [Sandbox](docs/engine.md#sandbox).

> [!NOTE]
> PHP is a lot of code. It adds about 180 MB to your program, or 150 MB with `-ldflags "-s -w"`, and the first `go build` takes a few minutes.
> Later builds take it from Go's build cache.

## Usage: As a Tool

Run PHP:

```sh
gophper php -r 'echo "Hello from PHP ", PHP_VERSION, "\n";'
```

```
Hello from PHP 8.6.0
```

Serve a Laravel app over HTTP, from the project directory:

```sh
cd my-app
gophper serve --root public
```

Or run a FastCGI server, like php-fpm, for nginx or Caddy:

```sh
gophper fcgi --listen unix:/run/gophper.sock --mount /var/www -d max_execution_time=30
```

Or make [one executable](docs/build.md) of an app and gophper, to run where neither is installed:

```sh
gophper build -o site ./my-app serve --root public
./site --listen :8080
```

> [!TIP]
> A symlink named `php` that points to `gophper` behaves like `gophper php`.

## Documentation

<!-- site:skip -->
The [documentation site](https://mpyw.github.io/gophper/) has these pages for each version.
<!-- /site:skip -->

### Extensions in Go

| Page | What it is about |
| --- | --- |
| [Overview](docs/extensions.md) | A first extension, and everything one can define |
| [Functions](docs/functions.md) | Parameters, defaults, references, and the types that reflection shows |
| [Types](docs/types.md) | Which PHP type each Go type becomes |
| [Classes](docs/classes.md) | Constructors, methods, properties, inheritance, `clone`, and cleanup |
| [Interfaces and enums](docs/interfaces.md) | Interfaces that PHP classes implement for Go, and backed enums |
| [Errors](docs/errors.md) | Which exception a Go error becomes |
| [Calling PHP](docs/calling-php.md) | Callbacks, iterators, streams, and PHP's own functions and objects |
| [In production](docs/production.md) | HTTP servers, concurrency, tests, IDE stubs, and limits |

### Go library

| Page | What it is about |
| --- | --- |
| [Engine](docs/engine.md) | The packages, the methods, and the sandbox around PHP |

### Command line

| Page | What it is about |
| --- | --- |
| [The gophper command](docs/command.md) | The subcommands, the global options, and `gophper php` |
| [One executable](docs/build.md) | `gophper build`: an app and gophper in one file |
| [gophper serve](docs/serve.md) | A PHP app over HTTP or HTTPS |
| [gophper fcgi](docs/fcgi.md) | A FastCGI server behind nginx or Caddy |
| [Options for serve and fcgi](docs/server-options.md) | Mounts, workers, memory, opcache, and php.ini |

### PHP

| Page | What it is about |
| --- | --- |
| [What works in PHP](docs/php.md) | The built-in extensions, and what differs from native PHP |
| [PHP packages](docs/packages.md) | The test suites of Laravel, Symfony and others, against native PHP |
| [Windows](docs/windows.md) | Paths, processes and users on Windows |

## Examples

[`examples/`](examples) is a Go module of its own. It uses the gophper in this repository.

| Example | What it shows |
| --- | --- |
| `fibonacci` | A function of a Go extension, against the same recursion in PHP |
| `todos` | A Laravel 13 app with Blade only |
| `todos-serve` | `todos` over HTTP, with `server.HTTPHandler` |
| `todos-fcgi` | `todos` as a FastCGI server, with FrankenPHP in front as the web server |

## Performance

On an Apple Silicon Mac:

| Benchmark | Native PHP 8.5 (`php -n`) | gophper |
| --- | --- | --- |
| `testdata/bench.php` | 185 ms | 424 ms |

gophper is about 2.3 times slower. There is no JIT.
`gophper php -r 'echo 1;'` takes 17 ms.

A small JSON page with `gophper serve`, measured with `ab`:

| Mode | One request at a time | 8 at once, 4 instances |
| --- | --- | --- |
| Workers (the default) | 0.2 ms | 8,700 requests per second |
| A fresh instance per request (`--no-workers`) | 7 ms | 460 requests per second |

Laravel 13's welcome page with `gophper serve`, one request at a time:

| Mode | Time per request |
| --- | --- |
| Workers, with opcache's shared memory and file cache (the default) | 24 ms |
| Fresh instances, with the file cache | 97 ms |
| Fresh instances, without opcache | 133 ms |

## License

gophper's own code is under the [MIT License](LICENSE).

A gophper binary also contains PHP and the libraries built into it, from gophper-wasm, and Go modules.
Each keeps its own license. `gophper licenses` prints them all, with the license of each Go module linked in.

> [!IMPORTANT]
> To distribute a gophper binary, pass on what `gophper licenses` prints.
> PHP's mbstring and bcmath contain two libraries under the LGPL 2.1, libmbfl and libbcmath.
> Whoever gets your binary must be able to change them and build the program again.

The mascot shows a Go gopher riding an elephant in the style of PHP's ElePHPant.
The Go gopher was designed by Renée French, under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
The ElePHPant was designed by Vincent Pontier.
