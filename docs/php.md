# PHP features

## Built-in extensions

Every extension is built in. No other can be loaded, so `dl()` fails.
To add your own, write [an extension in Go](extensions.md).
A php.ini may still have a line such as `extension=intl` or `zend_extension=xdebug`. It does nothing.

| Area | Extensions |
| --- | --- |
| Text and data | bcmath, calendar, ctype, dba, ds, exif, fileinfo, filter, gettext, gmp, iconv, igbinary, mbstring, msgpack, tokenizer, yaml |
| Compression | bz2, Phar, zip, zlib. zip has AES encryption. |
| Images | gd, with AVIF, BMP, GIF, JPEG, PNG, WebP and TrueType fonts |
| Languages | intl, with ICU's data for every language |
| Cryptography | openssl, sodium. `password_hash()` has Argon2. |
| XML and HTML | dom, simplexml, soap, tidy, xml, xmlreader, xmlwriter, xsl |
| Databases | mysqli, PDO with `pdo_mysql`, `pdo_pgsql` and `pdo_sqlite`, pgsql, redis with `session.save_handler=redis`, sqlite3 |
| Network | curl with HTTP/2, ftp, ldap, memcached with `session.save_handler=memcached`, sockets. All use the same OpenSSL and CA bundle. |
| System | pcntl, posix, readline, session, shmop, sysvmsg, sysvsem, sysvshm |
| Tools | apcu, ast, pcov, Xdebug |

> [!NOTE]
> pcov and Xdebug slow every script down, so they are off until you ask for them.
> Pass `-d pcov.enabled=1`, or a mode such as `-d xdebug.mode=debug`. `XDEBUG_MODE` works too.

> [!NOTE]
> ldap and memcached have no SASL. A simple bind works, and so does LDAP over TLS.

## Status of each feature

| Feature | Status |
| --- | --- |
| Language (enums, generators, property hooks, pipe operator, ...) | Works |
| Fatal errors, `exit()`, shutdown functions | Works |
| `max_execution_time`, `set_time_limit()` | Works. The timer runs in Go, since WASI has no signals. |
| `pcntl`: signals, `pcntl_alarm()`, `pcntl_waitpid()` | Works. `gophper php` passes `SIGINT`, `SIGTERM`, `SIGHUP`, `SIGUSR1` and others to PHP, so `artisan queue:work` stops cleanly. A signal without a handler ends `gophper php` by that signal, so a parent process sees it. `pcntl_exec()` runs the program as a child and exits with its status. |
| `pcntl_fork()` | Works in `gophper php`, on Unix and Windows. See [its limits](#limits-of-pcntl_fork). |
| opcache | In `serve` and `fcgi`, each worker keeps compiled scripts in its own shared memory, 64 MB. A file cache keeps them between workers, and for fresh instances. Raise the size with `-d opcache.memory_consumption=128`. The CLI leaves opcache off, as native PHP does. |
| APCu | In `serve` and `fcgi`, each worker has a cache of its own, 32 MB. Workers do not share entries. |
| Sockets | Works: TCP, UDP, Unix and raw sockets, IPv4 and IPv6, multicast, `stream_select`, and the `http://` wrapper. An option that the host's system lacks fails. |
| DNS | Works, through Go's resolver |
| Input from a terminal | Works. A signal such as Ctrl-C ends the wait. Ctrl-Z stops gophper, and gives the shell its terminal back. `readline()` has the emacs keys, history and completion. It reads no `inputrc`. |
| `setlocale()` | Knows every locale of ICU, in UTF-8 |
| System V shared memory, semaphores and queues | Works between a script and its forks. Two `gophper php` processes do not share them. |
| gmp | Works, for numbers up to 2^31 bits. A larger result ends the run. |
| `date`, `pcre`, `hash`, `json`, `random`, `spl`, `uri`, `lexbor` | Works |
| `openssl`, including HTTPS with certificate checks | Works. The CA bundle is Mozilla's, from gophper-wasm. |
| `dom`, `xml`, `simplexml`, `xmlreader`, `xmlwriter` | Works |
| PDO with `pdo_mysql`, `pdo_pgsql` and `pdo_sqlite` | Works. Tested over TCP, Unix sockets and TLS, with MySQL's `caching_sha2_password` and PostgreSQL's SCRAM. |
| `sqlite3` | Works, with the locks of native SQLite. See [WAL mode](#sqlite). |
| `mysqli`, `zlib` | Works |
| The JIT compilers of PHP and PCRE | Absent. They write machine code at run time, which the translated PHP cannot run. For heavy computation, write a [function in Go](extensions.md). |
| Fibers | Work. Each one has a goroutine for its stack. |
| `proc_open`, `exec`, `shell_exec`, `system`, `passthru`, `popen` | Works. Children are host processes, started with Go's `os/exec`. Pipes, `socket` descriptors, files, the environment and the working directory are passed. A child shares the position of an open file with PHP. Its `PATH` starts with a directory where `php` is gophper. |
| `posix_kill()` | Works for children, forks and any other process of the host. Without `Options.Processes`, only for the script and its forks. |
| Signals that PHP ignores or blocks | A child process ignores them too, on Unix |
| `PHP_BINARY` | Runs `gophper php` again, with the same global options. Composer and `artisan` start PHP this way. A library user who sets no `EngineConfig.PHPBinary` gets it empty, never another PHP from `PATH`. |
| `posix_*`, users and groups | Works. They are the host's: the uid gophper runs as, and its user database. |
| `flock`, `chmod`, `chown`, `umask`, `fileperms`, `fileowner`, `is_executable` | Works, on the host file. WASI itself has no permissions or locks. |
| `disk_free_space()`, `getrusage()` | Works. `getrusage()` counts the whole host process. On the BSDs other than FreeBSD, `disk_free_space()` fails. |
| `posix_mkfifo()` | Works, except on Windows |
| Integers | 64 bits, as on any other server. One string or array holds less than 4 GB, and so does a whole instance. |
| `PHP_OS`, `PHP_OS_FAMILY`, `php_uname()` | The host's, such as `Linux` or `Darwin`. On Windows they say `WASI`, since PHP sees Unix paths there. |
| `cli_set_process_title` | PHP remembers the title. `ps` does not show it, since the process is the host program. |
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

## Limits of pcntl_fork()

The child gets a copy of PHP's memory, and goes on after `pcntl_fork()`.
The more memory the script uses, the longer the copy takes. On an Apple Silicon Mac it is about 4 ms for a small script, and 20 ms with 200 MiB.
C code cannot be copied while it runs, so `pcntl_fork()` returns -1 with a warning in these places:

| Place | Example |
| --- | --- |
| A callback of a built-in function | Inside `array_map()` or `usort()`. `call_user_func()` and `ReflectionMethod::invoke()` are fine. |
| A function that PHP calls by itself | A destructor, an autoloader or an error handler |
| A generator or a fiber | A suspended fiber is fine, unless it waits in such a place itself |
| A function that runs at the end | A shutdown function |
| A server | `gophper serve` and `gophper fcgi` |
| A run with pcov or Xdebug on | `-d pcov.enabled=1`, `-d xdebug.mode=debug` |

> [!NOTE]
> The child is part of the same host process. `ps` does not show it.
> `SIGSTOP` and `SIGCONT` cannot stop and resume it.

## Small differences

PHP's own test suite found these. Few programs meet them.

| Area | Difference |
| --- | --- |
| Error numbers | `posix_errno()`, `socket_last_error()` and messages have WASI's numbers. For example, `EPERM` is 63 and not 1. The constants `SOCKET_*` and the texts match. |
| `proc_nice()` | Returns `true` and changes nothing. `pcntl_getpriority()` and `pcntl_setpriority()` are absent. |
| `pcntl_waitpid()` with `WUNTRACED` | Reports the end of a child only, and never a stop |
| `setlocale()` | Knows UTF-8 locales only, so `de_DE.ISO8859-1` fails |
| `syslog()` | Writes a line to stderr, with the name and process ID that `openlog()` sets |
| Memory | Pointers have 32 bits, so arrays take less memory. An array holds about 33 million elements at most. |
| `gmp_random_seed()` | The same seed gives other numbers than libgmp |
| `sodium_crypto_aead_aes256gcm_*` | Absent, as on a CPU without AES instructions. `openssl_encrypt()` has AES-256-GCM. |
| opcache in a fork | The child has its own copy of the cache. The parent does not see what the child compiled. |

## SQLite

| Rule | Reason |
| --- | --- |
| On the BSDs, `PRAGMA journal_mode=WAL` keeps the old mode | WAL needs shared memory that gophper has on Linux, macOS and Windows only |
| Open a connection after `pcntl_fork()`, not before | SQLite forbids it in native PHP too |
| Do not open one database with gophper 0.3 at the same time | 0.3 has other locks, and the two would not see each other's |

> [!WARNING]
> On Windows, do not let gophper and another program use one database in WAL mode at the same time.
