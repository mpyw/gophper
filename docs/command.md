# The gophper command

| Command | What it does |
| --- | --- |
| `gophper php [php options] [file] [args...]` | The php CLI. Every argument goes to PHP. |
| `gophper serve [options]` | Serves a PHP app over HTTP or HTTPS, with no web server in front |
| `gophper fcgi [options]` | A FastCGI server, like php-fpm |
| `gophper build -o FILE DIR COMMAND...` | Makes [one executable](build.md) of an app and gophper |
| `gophper licenses` | Prints the licenses of gophper and everything in it |

## Global options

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

## gophper php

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
