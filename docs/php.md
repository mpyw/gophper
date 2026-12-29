# What works in PHP

## Built-in extensions

Every extension is built in. No other can be loaded, so `dl()` fails.
To add your own, write [an extension in Go](extensions.md).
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

## Features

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
| The JIT compilers of PHP and PCRE | Absent. They write machine code at run time, which the translated PHP cannot run. For heavy computation, write a [function in Go](extensions.md). |
| Fibers | Throws `Fibers are not supported on this platform`. |
| `proc_open`, `exec`, `shell_exec`, `system`, `passthru`, `popen` | Works. Children are host processes, started with Go's `os/exec`. Pipes, `socket` descriptors, files, the environment and the working directory are passed. |
| `PHP_BINARY` | Runs `gophper php` again, with the same global options. Composer and `artisan` start PHP this way. A library user who sets no `EngineConfig.PHPBinary` gets it empty, never another PHP from `PATH`. |
| `posix_*`, users and groups | Works. They are the host's: the uid gophper runs as, and its user database. |
| `flock`, `chmod`, `chown`, `fileperms`, `fileowner`, `is_executable` | Works, on the host file. WASI itself has no permissions or locks. |
| `dns_get_record`, `checkdnsrr`, `getmxrr` | Works. The host queries the name servers in `/etc/resolv.conf`. |
| The other [extensions](#built-in-extensions) | Work |
| Loading other extensions, `dl()` | Fails |
| Endless recursion | Ends with PHP's error `Maximum call stack size ... reached`. Freeing an array or an object nested over about 100,000 levels deep ends the run with an error. |

> [!NOTE]
> A script blocked reading a socket is not stopped by `max_execution_time`.
> Native PHP on Linux behaves the same, since it counts CPU time.

> [!NOTE]
> Go cannot preempt the translated code. PHP gives the Go scheduler a turn every so many VM instructions.
> A long loop inside one C function, such as a huge `preg_match`, holds its thread until it returns.
