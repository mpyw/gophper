# Engine

An `Engine` runs PHP from Go. It is safe for concurrent use.

## Packages

| Package | Contents |
| --- | --- |
| `github.com/mpyw/gophper` | `Engine`. It runs the CLI or the CGI SAPI once per call. |
| `github.com/mpyw/gophper/server` | `HTTPHandler`, an `http.Handler`, and `FastCGIServer`. Both take a `PHPConfig`. |

`HTTPConfig` and `FastCGIConfig` have the same settings as the [`serve`](serve.md) and [`fcgi`](fcgi.md) options.

## Methods

| Call | What it does |
| --- | --- |
| `NewEngine(ctx, cfg)` | Prepares an engine. It is safe for concurrent use. |
| `Engine.RunCLI(ctx, opts)` | Runs the PHP CLI SAPI and returns its exit code |
| `Engine.RunCGI(ctx, opts)` | Runs php-cgi once in CGI mode and returns its exit code. The request comes from CGI variables in `Env`, and the body from `Stdin`. The raw response goes to `Stdout`, headers included. |
| `Engine.Close(ctx)` | Cancels the runs in progress and waits for them. A later run returns `ErrEngineClosed`. |

## Sandbox

PHP gets nothing of the host unless `Options` says so:

| Field | Meaning | Zero value |
| --- | --- | --- |
| `FS` | The directories PHP sees, from `NewFSConfig` | No file system |
| `HostPath` | Maps a path inside PHP to its host file, for permissions, owners, locks and child processes | No path has a host file |
| `Processes` | PHP may start host programs. A child shares a `Stdin` that is a file. For any other, it reads nothing, so PHP keeps it all. | `proc_open` and the rest fail |
| `Network` | PHP may use TCP, UDP and DNS, as the Go process can. Unix sockets go through `HostPath` instead. | Connections and servers fail with "Permission denied", and lookups fail |
| `MemoryLimit` | Caps PHP's memory in bytes, its own code and data included. `memory_limit` cannot lift it. At the cap, PHP prints `Out of memory` and aborts, and the run returns an error. Set `memory_limit` below the cap to get PHP's own fatal error instead. A server needs 136 MiB to start: opcache takes 64 of them, and APCu 32. | WebAssembly's 4 GiB |
| `Signals` | Signals for PHP, as from `signal.Notify`. Handled ones run the `pcntl` handler. The rest end the run with exit code 128 plus the signal number. | No signals |
| `Died` | A function that gets the signal that ended PHP. An `exit(143)` does not call it. | |

> [!IMPORTANT]
> PHP cannot leave a mounted directory.
> A symbolic link in it that leads outside does not open. Mount the link's target too, at its own path.
