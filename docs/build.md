# gophper build

`gophper build` puts a PHP app and gophper into one file.
The file runs where neither PHP nor gophper is installed.
It needs no Go and no C compiler to make.

## Build a command-line tool

```sh
gophper build -o tool ./tool php bin/console
```

| Part | Meaning |
| --- | --- |
| `-o tool` | The executable to write |
| `./tool` | The directory of the app, with its `vendor` |
| `php bin/console` | How the app runs. The script is relative to the directory. |

The arguments of the executable go to the script. It starts in the current directory, as any tool does.

```sh
./tool cache:clear --env=prod
```

The options `-d KEY=VALUE`, `-c FILE` and `-n` of PHP go before the script:

```sh
gophper build -o tool ./tool php -d memory_limit=512M bin/console
```

## Build a web app

```sh
gophper build -o site ./site serve --root public
```

After `serve` come the [options of gophper serve](server-options.md). `--root`, `--mount` and `--php-ini` are relative to the directory of the app.
More options may follow when it runs. A later one wins, and one that may repeat is added.

```sh
./site --listen :8080 -e APP_ENV=production
```

`php` as the first argument runs the php CLI in the directory of the app:

```sh
./site php artisan migrate --force
```

## Options

| Option | Meaning |
| --- | --- |
| `-o FILE`, `--output FILE` | The executable to write |
| `--exclude PATTERN` | Leaves out files. Repeatable. |
| `--gophper FILE` | The gophper to build on. Default: the one that runs. |

They go before the directory.

| Pattern | What it leaves out |
| --- | --- |
| `node_modules` | Everything of that name, in any directory |
| `storage/logs/*` | What is in that directory of the app |
| `.git` | Always left out |

> [!WARNING]
> Every other file goes in, and anyone who has the executable can read it.
> Leave out secrets with `--exclude .env`, and pass them as environment variables or with `-e`.

## Build for another OS

Download the gophper of the other system, and build on it:

```sh
gophper build --gophper ./linux/gophper -o site ./site serve --root public
```

This works for Linux, macOS and Windows, from any of them.

| System | Signature |
| --- | --- |
| macOS | The executable has an ad-hoc signature, as Go programs do. `codesign --force --sign IDENTITY` replaces it. |
| Windows | It has none. `signtool` can add one. |

## Where the app is unpacked

The first run unpacks the app. Later runs use the same files.

| What | Where |
| --- | --- |
| The directory | `apps/NAME-HASH` in gophper's cache directory. Each build has another hash. |
| Another cache directory | `GOPHPER_CACHE_DIR=DIR` |
| No cache directory | A private one in the system's temporary directory |

> [!IMPORTANT]
> The next version of an app starts with fresh files. Keep a database, uploads and logs somewhere else.

A server reaches its own files only, so name the other directory with `--mount`:

```sh
./site --mount /var/lib/site -e DB_DATABASE=/var/lib/site/database.sqlite
```

Old directories stay until you delete them.

## Run gophper from the executable

`--gophper` as the first argument runs gophper instead of the app:

```sh
./tool --gophper licenses
```

> [!IMPORTANT]
> To distribute the executable, pass on what this prints.

## Limits

| Limit | Instead |
| --- | --- |
| `gophper fcgi` cannot be built in, since the web server needs the files too | `serve` |
| A symbolic link that leads out of the app is an error | Leave it out with `--exclude` |
| Extensions written in Go are no part of the gophper command | [Write a Go program](extensions.md) that runs PHP |
| An executable for macOS holds less than 4 GB | Leave out large files |
