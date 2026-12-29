# gophper fcgi

```sh
gophper fcgi --listen unix:/run/gophper.sock --mount /var/www -d max_execution_time=30
```

The web server chooses the script, as with php-fpm.

## Options

| Option | Meaning | php-fpm equivalent |
| --- | --- | --- |
| `--listen ADDR` | TCP address, or `unix:/path/to.sock`. Default: `127.0.0.1:9000`. Linux abstract sockets (`unix:@name`) are refused, as they have no permissions. | `listen` |
| `--listen-mode MODE` | Permissions of a Unix socket. Default: `0660` | `listen.mode` |
| `--allowed-clients ADDR` | An address or prefix that may connect over TCP. Repeatable. Default: any | `listen.allowed_clients` |
| `--limit-extensions EXT` | An extension a script may have. Repeatable. Default: `.php` and `.phar` | `security.limit_extensions` |
| `--ping-path PATH` | Answers `pong` | `ping.path` |
| `--status-path PATH` | Answers counters as text | `pm.status_path` |

[Options for serve and fcgi](server-options.md) lists the rest.

## Web server configuration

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
