//declscope:core

// Command gophper runs PHP, translated to Go.
//
//	gophper php [php options] [file] [args...]   the php CLI
//	gophper serve [options]                      an HTTP(S) server for a PHP app
//	gophper fcgi [options]                       a FastCGI server, like php-fpm
//	gophper build -o FILE DIR COMMAND...         one executable of an app and gophper
//
// Every option can also come from an environment variable: GOPHPER_ and
// the option's name in upper snake case, such as GOPHPER_MAX_WAIT_TIME.
// Invoked under the name "php" (through a symlink, for example), it behaves
// like "gophper php".
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/urfave/cli/v3"

	"github.com/mpyw/gophper"
)

func main() {
	args := os.Args
	if strings.TrimSuffix(filepath.Base(args[0]), ".exe") == "php" {
		// The global options of a php.exe that phpBinaryScript made.
		global := append([]string{args[0]}, phpBinaryArgs()...)
		args = append(append(global, "php"), args[1:]...)
	} else {
		var err error
		if args, err = appArgs(args); err != nil {
			logf(os.Stderr, "gophper: %v\n", err)
			os.Exit(1)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, the next ends gophper at once, as a stuck
	// shutdown would otherwise leave only SIGKILL.
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := newRootCommand().Run(ctx, args)
	stop()

	exit, isExit := errors.AsType[cli.ExitCoder](err)
	switch {
	case isExit:
		// err, not exit: a teardown error may be joined to the exit code.
		if msg := strings.TrimSpace(err.Error()); msg != "" {
			logf(os.Stderr, "gophper: %s\n", msg)
		}
		if php, ok := errors.AsType[phpExit](err); ok && php.signal != nil {
			dieOf(php.signal)
		}
		os.Exit(exit.ExitCode())
	case err != nil:
		logf(os.Stderr, "gophper: %v\n", err)
		os.Exit(1)
	}
}

// logf writes a diagnostic. A failed write to stderr has nowhere to be
// reported, so its error is dropped here.
//
//declscope:shared // build.go, fcgi.go, serve.go
func logf(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

// cacheDir is gophper's directory in the user's cache, or empty when
// the user has none.
//
//declscope:shared // app.go, serve.go
func cacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gophper")
}

//declscope:shared(test) // licenses_test.go
func newRootCommand() *cli.Command {
	return &cli.Command{
		Name:    "gophper",
		Usage:   "run PHP inside Go, with no cgo",
		Version: versionText(),
		// main prints errors and exits; urfave/cli must not do it as well.
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "cache-dir",
				Value:   cacheDir(),
				Usage:   "where the program that PHP_BINARY names is kept",
				Sources: env("CACHE_DIR"),
			},
			&cli.BoolFlag{
				Name:    "no-cache",
				Usage:   "keep that program in a temporary directory instead",
				Sources: env("NO_CACHE"),
			},
			&cli.BoolFlag{
				Name:   appBypass,
				Usage:  "in an executable that gophper build made: run gophper and not the app",
				Hidden: true,
			},
		},
		Commands: []*cli.Command{
			{
				Name:      "php",
				Aliases:   []string{"cli"},
				Usage:     "run the php CLI; every argument goes to PHP",
				ArgsUsage: "[php options] [file] [args...]",
				Description: "The host file system is mounted at /, and PHP starts in the current directory.\n" +
					"php -S runs PHP's built-in development server, in a single instance.",
				// "-r", "-d" and the rest belong to PHP, not to gophper.
				SkipFlagParsing: true,
				Action:          phpAction,
			},
			{
				Name:  "serve",
				Usage: "serve a PHP app over HTTP or HTTPS, with no web server in front",
				Description: "Without --router: .php files run, other files are sent as they are,\n" +
					"directories run their index file, and every other path runs the front controller.\n" +
					"Paths with a segment that starts with \".\" are not found, except /.well-known.",
				Flags:  append(serveFlags(), serverFlags()...),
				Action: serveAction,
			},
			buildSubcommand(),
			{
				Name:   "licenses",
				Usage:  "print the licenses of gophper and everything it contains",
				Action: licensesAction,
			},
			{
				Name:  "fcgi",
				Usage: "serve PHP over FastCGI, like php-fpm",
				Description: "The web server chooses the script through SCRIPT_FILENAME, which must be\n" +
					"inside a --mount and end in one of --limit-extensions.",
				Flags:  append(fcgiFlags(), serverFlags()...),
				Action: fcgiAction,
			},
		},
	}
}

// env names an option's environment variable.
//
//declscope:shared // fcgi.go, serve.go, server.go
func env(name string) cli.ValueSourceChain {
	return cli.EnvVars("GOPHPER_" + name)
}

//declscope:shared // fcgi.go, php.go, serve.go
func newEngine(ctx context.Context, cmd *cli.Command) (*gophper.Engine, error) {
	cfg, err := engineConfig(cmd)
	if err != nil {
		return nil, err
	}
	return gophper.NewEngine(ctx, cfg)
}

// engineConfig reads the global options.
func engineConfig(cmd *cli.Command) (gophper.EngineConfig, error) {
	cacheDir := cmd.String("cache-dir")
	// The global options again, for PHP_BINARY's script.
	var global []string
	if appHeld {
		global = append(global, "--"+appBypass)
	}
	if cmd.Bool("no-cache") {
		cacheDir = ""
		global = append(global, "--no-cache")
	} else if cacheDir != "" {
		abs, err := filepath.Abs(cacheDir)
		if err != nil {
			return gophper.EngineConfig{}, err
		}
		cacheDir = abs
		global = append(global, "--cache-dir", abs)
	}
	bin, err := phpBinaryScript(cacheDir, global)
	if err != nil {
		// PHP still runs. Only PHP_BINARY is empty.
		bin = ""
		logf(cmd.Root().ErrWriter, "gophper: PHP_BINARY: %v\n", err)
	}
	return gophper.EngineConfig{PHPBinary: bin}, nil
}
