<div align="center">

<img src=".github/assets/icon.png" width="200" alt="A Go gopher riding a purple elephant out of a hexagon">

# gophper

Run PHP from Go with no cgo.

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

See [Extensions in Go](#extensions-in-go).

> [!IMPORTANT]
> PHP gets nothing of the host unless `Options` says so: no files, no processes, no network.
> See [Sandbox](#sandbox).

> [!NOTE]
> PHP is a lot of code. It adds about 140 MB to your program, and the first `go build` takes a few minutes.
> Later builds take it from Go's build cache.

## Usage: As a Tool

Install with [mise](https://mise.jdx.dev/), or see [Install](#install) for other ways:

```sh
mise use -g github:mpyw/gophper
```

Run PHP:

```sh
gophper php -r 'echo "Hello from ", PHP_OS, "\n";'
```

```
Hello from WASI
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

> [!TIP]
> A symlink named `php` that points to `gophper` behaves like `gophper php`.

## Examples

[`examples/`](examples) is a Go module of its own. It uses the gophper in this repository.

| Example | What it shows |
| --- | --- |
| `fibonacci` | A function of a Go extension, against the same recursion in PHP |
| `todos` | A Laravel 13 app with Blade only |
| `todos-serve` | `todos` over HTTP, with `server.HTTPHandler` |
| `todos-fcgi` | `todos` as a FastCGI server, with FrankenPHP in front as the web server |

## References

- Library: [Packages](#packages), [Engine](#engine), [Extensions in Go](#extensions-in-go), [Sandbox](#sandbox)
- Tool: [Install](#install), [Commands](#commands), [Global options](#global-options), [gophper php](#gophper-php), [gophper serve](#gophper-serve), [gophper fcgi](#gophper-fcgi), [Options for serve and fcgi](#options-for-serve-and-fcgi)
- Both: [Extensions](#extensions), [What works](#what-works), [Windows](#windows)

### Packages

| Package | Contents |
| --- | --- |
| `github.com/mpyw/gophper` | `Engine`. It runs the CLI or the CGI SAPI once per call. |
| `github.com/mpyw/gophper/server` | `HTTPHandler`, an `http.Handler`, and `FastCGIServer`. Both take a `PHPConfig`. |

`HTTPConfig` and `FastCGIConfig` have the same settings as the [`serve`](#gophper-serve) and [`fcgi`](#gophper-fcgi) options.

### Engine

| Call | What it does |
| --- | --- |
| `NewEngine(ctx, cfg)` | Prepares an engine. It is safe for concurrent use. |
| `Engine.RunCLI(ctx, opts)` | Runs the PHP CLI SAPI and returns its exit code |
| `Engine.RunCGI(ctx, opts)` | Runs php-cgi once in CGI mode and returns its exit code. The request comes from CGI variables in `Env`, and the body from `Stdin`. The raw response goes to `Stdout`, headers included. |
| `Engine.Close(ctx)` | Cancels the runs in progress and waits for them. A later run returns `ErrEngineClosed`. |

### Extensions in Go

An `Extension` holds functions, classes, interfaces, enums, exceptions and constants written in Go.
Pass it in `Options.Extensions`, or in `PHPConfig.Extensions` for `server`.

```go
type User struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func (u *User) Greet(times int) string { return "Hi " + u.Name + strings.Repeat("!", times) }

type UserRepository struct{ all map[int]*User }

func (r *UserRepository) Find(ctx context.Context, id int) (*User, error) {
	if user := r.all[id]; user != nil {
		return user, nil
	}
	return nil, fmt.Errorf("user %d: %w", id, sql.ErrNoRows)
}

repo := &UserRepository{all: map[int]*User{1: {1, "Ann"}}}

ext := gophper.NewExtension("myapp")
ext.Func("user_repository", func() *UserRepository { return repo }).Returns("UserRepository")
ext.Class[UserRepository]("UserRepository").Method("find", (*UserRepository).Find).Params("id").Returns("User")
ext.Class[User]("User").Fields("id", "name").Method("greet", (*User).Greet).Params("times = 1")
ext.Exception("NotFound").Match(sql.ErrNoRows)
```

PHP then has this, in reflection too:

```php
function user_repository(): UserRepository {}

final class UserRepository {
    public function find(int $id): User {}
}

final class User {
    final public int $id { get {} }
    final public string $name { get {} }
    public function greet(int $times = 1): string {}
}

class NotFound extends RuntimeException {}
```

| Call | What it defines |
| --- | --- |
| `Func(name, fn)` | A function. `fn` is `func([ctx,] args...) ([T,] [error])`. |
| `Class[T](name)` | A class whose objects are `*T`. See the next table. |
| `Interface[T](name)` | An interface. `Adapt` lets PHP classes implement it for Go. Its result must hold the object. |
| `Enum[T](name)` | A backed enum for a named string or integer type |
| `Exception(name)` | An exception class with a message. `Match` ties it to Go errors. |
| `Const(name, value)` | A constant |
| `Convert(to, from)` | How a Go type appears in PHP, such as `ext.Convert(uuid.UUID.String, uuid.Parse)` |
| `Err()` | Every mistake in the definitions, each with its Go file and line. Check it in a test. |
| `Stub()` | PHP declarations of everything, for IDEs and static analysis |

| A class has | Call |
| --- | --- |
| `new` | `Constructor(fn)`. Without it, only Go makes objects. |
| Methods | `Method(name, fn)`, `Static(name, fn)` |
| Properties | `Fields(names...)`, `WritableFields(names...)`, `Property(name, get).Set(set)` |
| A parent, interfaces, constants | `Extends`, `Implements`, `Const` |
| Subclasses in PHP | `Open()`. A class is `final` otherwise. |
| `clone`, `serialize` | `Clone(fn)`, `Serialize(to, from)`. Both throw otherwise. PHP cannot clone exceptions. |
| A cleanup | `OnRelease(fn)`. It runs once PHP lets go of the object, at the end of the request at the latest. It does not run for a value that the Go function returns. |

#### Parameters

Go has no names for parameters at run time, so `Params` gives them, in PHP's own syntax:

| Written | Means |
| --- | --- |
| `"name"` | The type comes from Go |
| `"times = 1"` | A default. It is a constant expression of PHP. |
| `"int\|string $id"` | A more exact type than the Go type gives, here for an `any` |
| `"?user"`, `"fn = null"` | `null` is allowed. Go gets `nil`. |
| `"&count"` | By reference. The Go parameter is a pointer. |
| `"#[SensitiveParameter] password"` | Stack traces hide the value |

`Returns` does the same for the result.

#### Types

| Go | PHP |
| --- | --- |
| `bool`, `string`, `[]byte` | `bool`, `string`, `string` |
| Every integer type, `float32`, `float64` | `int`, `float` |
| `[]T`, `map[string]T`, `map[int]T` | `array`, with the exact type in the doc comment |
| A struct | `array`, with a key for each field. `php` and `json` tags name the keys. |
| `*T` of a class | The class. As a result, `null` is allowed too. |
| `*string` and other pointers | `?string` |
| `time.Time` | `DateTimeInterface`. As a result, `DateTimeImmutable`. |
| `func(...) (T, error)` | `callable`. As a result, `Closure`. |
| `iter.Seq[T]`, `iter.Seq2[K, V]` | `iterable`. As a result, `Iterator`. |
| `io.Reader`, `io.Writer` and their kin | A stream |
| `*gophper.Object` | `object` |
| `any` | `mixed` |

> [!WARNING]
> `int` has 32 bits, because PHP runs as a 32-bit program here. `PHP_INT_MAX` is 2147483647.
> A Go integer outside that range throws a `ValueError`. Return a `string` or a `float64` for one.

#### Errors

| Go | PHP |
| --- | --- |
| A returned `error` | A `RuntimeException`, or the class that `Match` ties to it |
| `gophper.Throw("DomainException", "...")` | An exception of that class |
| A returned error that is a `*T` of a class | That object, for a class that `Extends` an exception |
| An exception from a callback | It reaches Go as an `error`. Return it, wrapped or not, and PHP gets it back. |
| A panic | The run ends, and returns a `*gophper.PanicError`. `server` answers 500. |

#### Calling PHP

| Call | What it does |
| --- | --- |
| A `func` parameter | Calls the PHP callable |
| `gophper.Call(ctx, "strlen", s)` | Calls a PHP function |
| `gophper.New(ctx, "PDO", dsn)` | Makes an object |
| `Object.Call`, `Object.Get`, `Object.Set` | Use an object |

> [!IMPORTANT]
> Use them only while PHP waits for a Go function of the same request, and pass on its `ctx`.
> Any goroutine may, but once the function has returned they fail with `ErrNotInCall`.

`ctx` ends at the end of the request, at a timeout of PHP, or when the client goes away.
Runs and requests share the extension, so its functions must be safe for concurrent use.

### Sandbox

PHP gets nothing of the host unless `Options` says so:

| Field | Meaning | Zero value |
| --- | --- | --- |
| `FS` | The directories PHP sees, from `NewFSConfig` | No file system |
| `HostPath` | Maps a path inside PHP to its host file, for permissions, owners, locks and child processes | No path has a host file |
| `Processes` | PHP may start host programs. A child shares a `Stdin` that is a file. For any other, it reads nothing, so PHP keeps it all. | `proc_open` and the rest fail |
| `Network` | PHP may use TCP, UDP and DNS, as the Go process can. Unix sockets go through `HostPath` instead. | Connections and servers fail with "Permission denied", and lookups fail |
| `MemoryLimit` | Caps PHP's memory in bytes, its own code and data included. `memory_limit` cannot lift it. At the cap, PHP prints `Out of memory` and aborts, and the run returns an error. Set `memory_limit` below the cap to get PHP's own fatal error instead. | WebAssembly's 4 GiB |
| `Signals` | Signals for PHP, as from `signal.Notify`. Handled ones run the `pcntl` handler. The rest end the run with exit code 128 plus the signal number. | No signals |

> [!IMPORTANT]
> PHP cannot leave a mounted directory.
> A symbolic link in it that leads outside does not open. Mount the link's target too, at its own path.

### Install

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

### Commands

| Command | What it does |
| --- | --- |
| `gophper php [php options] [file] [args...]` | The php CLI. Every argument goes to PHP. |
| `gophper serve [options]` | Serves a PHP app over HTTP or HTTPS, with no web server in front |
| `gophper fcgi [options]` | A FastCGI server, like php-fpm |
| `gophper licenses` | Prints the licenses of gophper and everything in it |

### Global options

These go before the subcommand:

```sh
gophper --cache-dir DIR serve
```

| Option | Meaning |
| --- | --- |
| `--cache-dir DIR` | Where the program that `PHP_BINARY` names is kept. Default: the user cache directory. |
| `--no-cache` | Keep that program in a temporary directory instead |

Each option of every command also reads an environment variable: `GOPHPER_` and its name in upper snake case.
For example, `--max-wait-time` reads `GOPHPER_MAX_WAIT_TIME`.

### gophper php

The CLI mounts the host file system at `/`. It starts in the current directory.

| php.ini from | How |
| --- | --- |
| `/etc/gophper/php.ini` on the host | Read when it exists, as native PHP reads its own |
| A file | `gophper php -c FILE`, or `PHPRC=FILE` |
| A directory of `.ini` files | `PHP_INI_SCAN_DIR=DIR` |
| One setting | `gophper php -d KEY=VALUE` |

> [!TIP]
> `gophper php -S localhost:8000 router.php` runs PHP's built-in development server.
> It serves one request at a time, in a single instance. Use `gophper serve` for anything more.

### gophper serve

```sh
gophper serve --root public --listen 127.0.0.1:8080
```

Workers serve the requests, as php-fpm's children do.
Each is a long-lived PHP instance that serves one request at a time.
PHP resets its state between them.

Requests are routed like Caddy's `php_server`:

| Request | Result |
| --- | --- |
| A file ending in `.php`, such as `/admin.php/users/1` | Runs it. The rest of the path is `PATH_INFO`. |
| Another existing file | Sent as is |
| A directory | Runs its index file |
| Anything else | Runs the front controller, `index.php` |
| A path with a segment that starts with `.`, such as `/.env` | 404, except `/.well-known` |

| Option | Meaning |
| --- | --- |
| `--listen ADDR` | Default: `127.0.0.1:8080`, or `:443` with `--domain` |
| `--root DIR` | The document root. It must be inside a `--mount`. Default: `.` |
| `--router FILE` | Runs for every request, as with `php -S`. If it returns `false`, the script the path names runs, or the file is sent. |
| `--index FILE` | A file a directory runs. Repeatable. Default: `index.php` |
| `--front-controller FILE` | Runs for paths that are not files. `off` answers 404. Default: `index.php` |
| `--split-path SUFFIX` | Ends a script's path, before `PATH_INFO`. Repeatable. Default: `.php` |
| `--no-static` | Answers files other than scripts with 404 |
| `--max-body SIZE` | Limits request bodies, such as `64M`. `0` means no limit. Default: `64M`. |
| `--domain NAME` | Serves HTTPS with a Let's Encrypt certificate. Repeatable. Also listens on `:80` for the challenge. |
| `--tls-cert FILE`, `--tls-key FILE` | Serves HTTPS with these files |

> [!NOTE]
> A request body is read in full before PHP runs, as nginx does.
> Beyond 1 MiB, it waits in a file in the system's temporary directory.
> With `--max-body 0`, that file can grow without limit.

For a Laravel-style layout, run from the project directory.
`--mount` defaults to the current directory, so PHP reaches `vendor/` and `storage/` outside `public/`.
[`examples/todos`](examples) is a Laravel 13 app that runs this way.

> [!TIP]
> For HTTP/3, compression or several sites in one server, put a web server in front.
> Caddy's `reverse_proxy` can point at `gophper serve`.
> Caddy's `php_fastcgi` and nginx's `fastcgi_pass` can point at `gophper fcgi`.

### gophper fcgi

```sh
gophper fcgi --listen unix:/run/gophper.sock --mount /var/www -d max_execution_time=30
```

The web server chooses the script, as with php-fpm.

| Option | Meaning | php-fpm equivalent |
| --- | --- | --- |
| `--listen ADDR` | TCP address, or `unix:/path/to.sock`. Default: `127.0.0.1:9000`. Linux abstract sockets (`unix:@name`) are refused, as they have no permissions. | `listen` |
| `--listen-mode MODE` | Permissions of a Unix socket. Default: `0660` | `listen.mode` |
| `--allowed-clients ADDR` | An address or prefix that may connect over TCP. Repeatable. Default: any | `listen.allowed_clients` |
| `--limit-extensions EXT` | An extension a script may have. Repeatable. Default: `.php` and `.phar` | `security.limit_extensions` |
| `--ping-path PATH` | Answers `pong` | `ping.path` |
| `--status-path PATH` | Answers counters as text | `pm.status_path` |

nginx:

```nginx
location ~ \.php(/|$) {
    fastcgi_split_path_info ^(.+\.php)(/.*)$;
    fastcgi_pass unix:/run/gophper.sock;
    include fastcgi_params;
    fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
    fastcgi_param PATH_INFO $fastcgi_path_info;
}
```

Caddy:

```caddyfile
example.com {
	root * /var/www/public
	php_fastcgi unix//run/gophper.sock
	file_server
}
```

> [!NOTE]
> Every FastCGI param reaches `$_SERVER` unchanged, including `SCRIPT_NAME` and `PATH_INFO`.
> `SCRIPT_FILENAME` must be inside a `--mount`.

### Options for serve and fcgi

| Option | Meaning | php-fpm equivalent |
| --- | --- | --- |
| `--mount DIR[:ro]` | A directory PHP may access, at the same path. Repeatable. Default: the current directory | |
| `--temp-dir DIR` | Mounted at `/tmp` inside PHP. Default: the system's. In Go, `TempDir` must be an absolute path. | |
| `--no-processes` | Stops PHP from starting host programs (`proc_open`, `exec` and the rest) | `disable_functions` |
| `--no-network` | Stops PHP from using TCP, UDP and DNS. Unix sockets inside the mounts still work. | |
| `--memory-max SIZE` | Caps each PHP instance's memory, such as `512M`. `memory_limit` cannot lift it. At the cap, PHP aborts, and serve and fcgi replace the worker. A worker's opcache takes 64 MB of it, so a worker needs about 96M. serve and fcgi refuse a cap PHP cannot start under. Default: none | |
| `--no-workers` | Starts a fresh PHP instance for each request | |
| `--max-requests N` | Requests a worker serves before it is replaced. Default: 500 | `pm.max_requests` |
| `--opcache-dir DIR` | Where opcache keeps compiled scripts between requests. Default: the user cache directory | |
| `--no-opcache` | Leaves opcache off | `opcache.enable=0` |
| `--concurrency N` | PHP instances at once. Default: the number of CPUs | `pm.max_children` |
| `--max-wait-time DURATION` | How long a request waits for a free instance before 503. Default: no limit | |
| `-c FILE` | A php.ini file. `-d` entries come after it. | |
| `-d KEY=VALUE` | A php.ini entry. Repeatable. | `php_admin_value` |
| `-e KEY=VALUE` | An environment variable for PHP. Repeatable. | `env[KEY]` |
| `--access-log FILE` | Appends an access log. `-` means stdout. | `access.log` |

> [!IMPORTANT]
> PHP sees only `--mount` directories, `/tmp` and its own php.ini.
> The host environment is not passed to PHP, as with php-fpm's `clear_env`.
> The default php.ini sets `variables_order=GPCS`, as `php.ini-production` does.

> [!WARNING]
> A child process runs outside the mounts, with the rights of the server.
> PHP may start one by default, as with php-fpm. Use `--no-processes` to stop it.
> PHP may also reach the server's network by default, as with php-fpm. Use `--no-network` to stop it.

### Extensions

Every extension is built in. No other can be loaded, so `dl()` fails.
A php.ini may still have a line such as `extension=intl`. It does nothing.

| Area | Extensions |
| --- | --- |
| Text and data | bcmath, calendar, ctype, exif, fileinfo, filter, iconv, mbstring, tokenizer |
| Compression | bz2, Phar, zip, zlib. zip has AES encryption. |
| Images | gd, with PNG and JPEG |
| Languages | intl, with ICU's data for English and Japanese |
| Cryptography | openssl, sodium |
| XML | dom, simplexml, xml, xmlreader, xmlwriter |
| Databases | mysqli, PDO with `pdo_mysql`, `pdo_pgsql` and `pdo_sqlite`, pgsql, redis with `session.save_handler=redis`, sqlite3 |
| Network | curl, with the same OpenSSL and CA bundle |
| System | pcntl, posix, session |

> [!NOTE]
> There is no gmp. GMP is under the LGPL, and every program that uses gophper would have to comply with it.
> bcmath has big numbers too.

### What works

| Feature | Status |
| --- | --- |
| Language (enums, generators, property hooks, pipe operator, ...) | Works |
| Fatal errors, `exit()`, shutdown functions | Works |
| `max_execution_time`, `set_time_limit()` | Works. The timer runs in Go, since WASI has no signals. |
| `pcntl`: signals, `pcntl_alarm()`, `pcntl_waitpid()` | Works. `gophper php` passes `SIGINT`, `SIGTERM`, `SIGHUP`, `SIGUSR1` and others to PHP, so `artisan queue:work` stops cleanly. `pcntl_fork()` fails. `pcntl_exec()` runs the program as a child and exits with its status. |
| opcache | In `serve` and `fcgi`, each worker keeps compiled scripts in its own shared memory, 64 MB. A file cache keeps them between workers, and for fresh instances. Raise the size with `-d opcache.memory_consumption=128`. The CLI leaves opcache off, as native PHP does. |
| Sockets | Tested: TCP clients and servers, UDP and Unix clients, `stream_select`, and the `http://` wrapper |
| DNS | Works, through Go's resolver |
| `date`, `pcre`, `hash`, `json`, `random`, `spl`, `uri`, `lexbor` | Works |
| `openssl`, including HTTPS with certificate checks | Works. The CA bundle is Mozilla's, from gophper-wasm. |
| `dom`, `xml`, `simplexml`, `xmlreader`, `xmlwriter` | Works |
| PDO with `pdo_mysql`, `pdo_pgsql` and `pdo_sqlite` | Works. Tested over TCP, Unix sockets and TLS, with MySQL's `caching_sha2_password` and PostgreSQL's SCRAM. |
| `sqlite3`, `mysqli`, `zlib` | Works |
| Fibers | Throws `Fibers are not supported on this platform`. |
| `proc_open`, `exec`, `shell_exec`, `system`, `passthru`, `popen` | Works. Children are host processes, started with Go's `os/exec`. Pipes, `socket` descriptors, files, the environment and the working directory are passed. |
| `PHP_BINARY` | Runs `gophper php` again, with the same global options. Composer and `artisan` start PHP this way. A library user who sets no `EngineConfig.PHPBinary` gets it empty, never another PHP from `PATH`. |
| `posix_*`, users and groups | Works. They are the host's: the uid gophper runs as, and its user database. |
| `flock`, `chmod`, `chown`, `fileperms`, `fileowner`, `is_executable` | Works, on the host file. WASI itself has no permissions or locks. |
| `dns_get_record`, `checkdnsrr`, `getmxrr` | Works. The host queries the name servers in `/etc/resolv.conf`. |
| The other [extensions](#extensions) | Work |
| Loading other extensions, `dl()` | Fails |
| Endless recursion | Ends with PHP's error `Maximum call stack size ... reached`. Freeing an array or an object nested over about 100,000 levels deep ends the run with an error. |

> [!NOTE]
> A script blocked reading a socket is not stopped by `max_execution_time`.
> Native PHP on Linux behaves the same, since it counts CPU time.

> [!NOTE]
> Go cannot preempt the translated code. PHP gives the Go scheduler a turn every so many VM instructions.
> A long loop inside one C function, such as a huge `preg_match`, holds its thread until it returns.

### Windows

gophper runs on Windows too. These differ from Unix:

| Topic | On Windows |
| --- | --- |
| Paths | PHP sees each drive at `/c`, `/d` and so on. `C:\app\index.php` is `/c/app/index.php`. `gophper php` converts absolute path arguments. In Go, convert with `gophper.HostToGuest`. |
| Temporary files | `gophper php` sets `TMPDIR` to the host's temporary directory, if unset. |
| The working directory | Without `Options.Dir`, PHP starts at `/`, which is no drive. Programs then cannot start. `gophper php` sets it to the current directory. |
| `proc_open` and the like | Commands run with `sh` from `PATH`, as Git for Windows provides. Without one, they run with `cmd.exe /s /c`. A program by name is found in `PATH` with the extensions of `PATHEXT`. A `.bat` or `.cmd` file gets no argument that cmd.exe would read, such as one with `&` or `%`. |
| `PHP_BINARY` | A `php.exe` that runs `gophper php`. It is gophper itself, linked or copied into the cache directory, with the global options in a file beside it. With `--no-cache`, it goes in the user's local application data. |
| Users and groups | The uid and gid are 1000. Every file is owned by them. |
| `stream_socket_pair` | Two loopback TCP sockets, as Windows has no `socketpair`. |
| `flock` | Converting a lock between shared and exclusive unlocks it first. Another process can take it in between. |
| `is_writable` | Only the read-only attribute counts. |

## Performance

On an Apple Silicon Mac:

| Benchmark | Native PHP 8.5 (`php -n`) | gophper |
| --- | --- | --- |
| `testdata/bench.php` | 185 ms | 417 ms |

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

The mascot shows a Go gopher riding an elephant in the style of PHP's ElePHPant.
The Go gopher was designed by Renée French, under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
The ElePHPant was designed by Vincent Pontier.
