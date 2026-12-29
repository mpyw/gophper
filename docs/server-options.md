# Options for serve and fcgi

Both [`gophper serve`](serve.md) and [`gophper fcgi`](fcgi.md) take these options.
In Go, they are the fields of `server.PHPConfig`.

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

> [!TIP]
> PHP's memory is outside the Go heap, so the Go heap of a server is small.
> Go then collects garbage very often. Both commands set `GOGC` to 400 to prevent this.
> The `GOGC` environment variable overrides it.
> In your own Go program, call `debug.SetGCPercent(400)` from `runtime/debug` for the same effect.
