package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/urfave/cli/v3"
	"golang.org/x/crypto/acme/autocert"

	"github.com/mpyw/gophper/server"
)

//declscope:shared // build.go, main.go
func serveFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{
			Name:    "listen",
			Aliases: []string{"l"},
			Usage:   "address to listen on (default: 127.0.0.1:8080, or :443 with --domain)",
			Sources: env("LISTEN"),
		},
		&cli.StringFlag{
			Name:    "root",
			Aliases: []string{"r"},
			Value:   ".",
			Usage:   "document root; it must be inside a --mount",
			Sources: env("ROOT"),
		},
		&cli.StringFlag{
			Name:    "router",
			Usage:   "script that runs for every request, as with php -S; returning false runs the script or sends the file the path names",
			Sources: env("ROUTER"),
		},
		&cli.StringSliceFlag{
			Name:    "index",
			Usage:   "file a directory runs (repeatable, default: index.php)",
			Sources: env("INDEX"),
		},
		&cli.StringFlag{
			Name:    "front-controller",
			Value:   "index.php",
			Usage:   `script for paths that are not files, or "off" for 404`,
			Sources: env("FRONT_CONTROLLER"),
		},
		&cli.StringSliceFlag{
			Name:    "split-path",
			Usage:   "suffix that ends a script's path, before PATH_INFO (repeatable, default: .php)",
			Sources: env("SPLIT_PATH"),
		},
		&cli.BoolFlag{
			Name:    "no-static",
			Usage:   "answer files other than scripts with 404",
			Sources: env("NO_STATIC"),
		},
		&cli.StringFlag{
			Name:    "max-body",
			Value:   "64M",
			Usage:   `request body limit, such as 64M or 1G ("0" = no limit)`,
			Sources: env("MAX_BODY"),
		},
		&cli.StringSliceFlag{
			Name:    "domain",
			Usage:   "domain to serve with a Let's Encrypt certificate (repeatable); also listens on :80 for the challenge",
			Sources: env("DOMAIN"),
		},
		&cli.StringFlag{
			Name:    "tls-cert",
			Usage:   "certificate file; serves HTTPS with --tls-key",
			Sources: env("TLS_CERT"),
		},
		&cli.StringFlag{
			Name:    "tls-key",
			Usage:   "private key file for --tls-cert",
			Sources: env("TLS_KEY"),
		},
	}
}

//declscope:shared // main.go
func serveAction(ctx context.Context, cmd *cli.Command) (err error) {
	cert, key, domains := cmd.String("tls-cert"), cmd.String("tls-key"), cmd.StringSlice("domain")
	switch {
	case (cert == "") != (key == ""):
		return errors.New("--tls-cert and --tls-key go together")
	case len(domains) > 0 && cert != "":
		return errors.New("--domain gets its own certificate; drop --tls-cert and --tls-key")
	}
	maxBody, err := parseSize(cmd.String("max-body"))
	if err != nil {
		return fmt.Errorf("--max-body: %w", err)
	}

	setServerGC(os.Getenv("GOGC"))
	php, closeLog, err := serverConfig(cmd)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeLog()) }()
	cfg := server.HTTPConfig{
		PHPConfig:   php,
		Root:        cmd.String("root"),
		Router:      cmd.String("router"),
		Index:       cmd.StringSlice("index"),
		SplitPath:   cmd.StringSlice("split-path"),
		NoStatic:    cmd.Bool("no-static"),
		MaxBodySize: maxBody,
	}
	if fc := cmd.String("front-controller"); fc == "off" {
		cfg.NoFrontController = true
	} else {
		cfg.FrontController = fc
	}

	engine, err := newEngine(ctx, cmd)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, engine.Close(context.Background())) }()
	h, err := server.NewHTTPHandler(engine, cfg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, h.Close()) }()

	servers, err := serveServers(h, cmd.String("listen"), domains, cert, key)
	if err != nil {
		return err
	}
	return serveRun(ctx, cfg.Root, servers)
}

// serveListen is a var so that a test can give serveRun a listener that
// fails.
var serveListen = net.Listen

// serveRun serves root with each of servers until one fails or ctx is
// done, and then shuts them all down.
func serveRun(ctx context.Context, root string, servers []*http.Server) error {
	errs := make(chan error, len(servers))
	for i, s := range servers {
		l, err := serveListen("tcp", s.Addr)
		if err != nil {
			// The ones serving already stop too. Their Close errors would
			// only hide why.
			for _, started := range servers[:i] {
				_ = started.Close()
			}
			return err
		}
		scheme := "http"
		if s.TLSConfig != nil {
			scheme = "https"
		}
		logf(os.Stderr, "gophper: serving %s on %s://%s\n", root, scheme, l.Addr())
		go func() {
			if s.TLSConfig != nil {
				errs <- s.ServeTLS(l, "", "")
			} else {
				errs <- s.Serve(l)
			}
		}()
	}

	// Nothing shuts a server down before the select ends, so an error from
	// Serve is never http.ErrServerClosed: it is a failure.
	var err error
	select {
	case err = <-errs:
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// A timeout here means requests were cut off, which the caller hears of.
	for _, s := range servers {
		err = errors.Join(err, s.Shutdown(shutdownCtx))
	}
	return err
}

// serveServers returns the servers serve runs, unstarted: h on listen,
// with TLS from cert and key, or from Let's Encrypt for domains. That one
// comes with a server on :80 for the ACME challenge.
func serveServers(h http.Handler, listen string, domains []string, cert, key string) ([]*http.Server, error) {
	switch {
	case listen != "":
	case len(domains) > 0:
		listen = ":443"
	default:
		listen = "127.0.0.1:8080"
	}
	srv := &http.Server{Addr: listen, Handler: h, ReadHeaderTimeout: 30 * time.Second}
	var servers []*http.Server
	switch {
	case len(domains) > 0:
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(domains...),
			Cache:      autocert.DirCache(filepath.Join(cacheDir(), "autocert")),
		}
		srv.TLSConfig = m.TLSConfig()
		// :80 answers the ACME challenge and redirects everything else to HTTPS.
		servers = append(servers, &http.Server{Addr: ":80", Handler: m.HTTPHandler(nil), ReadHeaderTimeout: 30 * time.Second})
	case cert != "":
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil {
			return nil, err
		}
		srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{pair}}
	}
	return append(servers, srv), nil
}
