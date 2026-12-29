# gophper serve

```sh
gophper serve --root public --listen 127.0.0.1:8080
```

Workers serve the requests, as php-fpm's children do.
Each is a long-lived PHP instance that serves one request at a time.
PHP resets its state between them.

## Routing

Requests are routed like Caddy's `php_server`:

| Request | Result |
| --- | --- |
| A file ending in `.php`, such as `/admin.php/users/1` | Runs it. The rest of the path is `PATH_INFO`. |
| Another existing file | Sent as is |
| A directory | Runs its index file |
| Anything else | Runs the front controller, `index.php` |
| A path with a segment that starts with `.`, such as `/.env` | 404, except `/.well-known` |

## Options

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

[Options for serve and fcgi](server-options.md) lists the rest.

## Laravel and similar apps

For a Laravel-style layout, run from the project directory.
`--mount` defaults to the current directory, so PHP reaches `vendor/` and `storage/` outside `public/`.
[`examples/todos`](https://github.com/mpyw/gophper/tree/main/examples) is a Laravel 13 app that runs this way.

## Behind a web server

> [!TIP]
> For HTTP/3, compression or several sites in one server, put a web server in front.
> Caddy's `reverse_proxy` can point at `gophper serve`.
> Caddy's `php_fastcgi` and nginx's `fastcgi_pass` can point at `gophper fcgi`.
