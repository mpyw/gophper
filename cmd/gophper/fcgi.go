package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mpyw/gophper/server"
)

//declscope:shared // main.go
func fcgiFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:    "listen",
			Aliases: []string{"l"},
			Value:   "127.0.0.1:9000",
			Usage:   `TCP address, or "unix:/path/to.sock"`,
			Sources: env("LISTEN"),
		},
		&cli.StringFlag{
			Name:    "listen-mode",
			Value:   "0660",
			Usage:   "permissions of a Unix socket, like php-fpm's listen.mode",
			Sources: env("LISTEN_MODE"),
		},
		&cli.StringSliceFlag{
			Name:    "allowed-clients",
			Usage:   "address or prefix that may connect over TCP, like php-fpm's listen.allowed_clients (repeatable, default: any)",
			Sources: env("ALLOWED_CLIENTS"),
		},
		&cli.StringSliceFlag{
			Name:    "limit-extensions",
			Usage:   "extension a script may have, like php-fpm's security.limit_extensions (repeatable, default: .php .phar)",
			Sources: env("LIMIT_EXTENSIONS"),
		},
		&cli.StringFlag{
			Name:    "ping-path",
			Usage:   `path that answers "pong", like php-fpm's ping.path`,
			Sources: env("PING_PATH"),
		},
		&cli.StringFlag{
			Name:    "status-path",
			Usage:   "path that answers counters, like php-fpm's pm.status_path",
			Sources: env("STATUS_PATH"),
		},
	}
}

//declscope:shared // main.go
func fcgiAction(ctx context.Context, cmd *cli.Command) (err error) {
	setServerGC(os.Getenv("GOGC"))
	php, closeLog, err := serverConfig(cmd)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeLog()) }()
	cfg := server.FastCGIConfig{
		PHPConfig:       php,
		LimitExtensions: cmd.StringSlice("limit-extensions"),
		AllowedClients:  cmd.StringSlice("allowed-clients"),
		PingPath:        cmd.String("ping-path"),
		StatusPath:      cmd.String("status-path"),
	}
	mode, err := strconv.ParseUint(cmd.String("listen-mode"), 8, 32)
	if err != nil {
		return fmt.Errorf("--listen-mode: %w", err)
	}
	listen := cmd.String("listen")
	// Linux takes unix:@name for an abstract socket. It has no file, so no
	// --listen-mode: any process could connect. And the stale-socket
	// Remove below would delete a file of that name here.
	if strings.HasPrefix(listen, "unix:@") && (runtime.GOOS == "linux" || runtime.GOOS == "android") {
		return fmt.Errorf("--listen %s: an abstract socket has no permissions; use a path", listen)
	}
	// Linux would bind an abstract socket of its own choosing for no path.
	if listen == "unix:" {
		return errors.New("--listen unix: needs a socket path")
	}

	engine, err := newEngine(ctx, cmd)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, engine.Close(context.Background())) }()
	srv, err := server.NewFastCGIServer(engine, cfg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, srv.Close()) }()

	l, err := fcgiListen(listen, os.FileMode(mode))
	if err != nil {
		return err
	}
	logf(os.Stderr, "gophper: FastCGI on %s\n", l.Addr())
	return srv.Serve(ctx, l)
}

// fcgiChmod is a var so that a test can see the chmod fail, as a security
// module or a FUSE filesystem may refuse it.
var fcgiChmod = os.Chmod

// fcgiListen listens on a TCP address, or on unix:path with mode.
func fcgiListen(listen string, mode os.FileMode) (net.Listener, error) {
	network, address := "tcp", listen
	if path, ok := strings.CutPrefix(listen, "unix:"); ok {
		network, address = "unix", path
		// A stale socket from an earlier run. If it cannot go, Listen says why.
		_ = os.Remove(path)
	}
	l, err := net.Listen(network, address)
	if err != nil {
		return nil, err
	}
	if network == "unix" {
		if err := fcgiChmod(address, mode); err != nil {
			return nil, errors.Join(err, l.Close())
		}
	}
	return l, nil
}
