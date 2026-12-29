package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mpyw/gophper"
)

// phpAction mounts the host file system at "/" and starts in the current directory.
//
//declscope:shared // main.go
func phpAction(ctx context.Context, cmd *cli.Command) (err error) {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	// Getwd prefers $PWD, which may go through a symbolic link. PHP's
	// getcwd() is the kernel's. Windows has no such difference.
	if runtime.GOOS != "windows" {
		if wd, err = filepath.EvalSymlinks(wd); err != nil {
			return err
		}
	}
	engine, err := newEngine(ctx, cmd)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, engine.Close(context.Background())) }()
	// Signals go to PHP, as to a native php: pcntl handlers run, and the
	// rest end the script as their default action would. So the run does
	// not stop with ctx, which main cancels on the first SIGINT.
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, phpSignals...)
	defer signal.Stop(signals)
	var died os.Signal
	code, err := engine.RunCLI(context.WithoutCancel(ctx), gophper.Options{
		Args:   phpArgs(cmd.Args().Slice()),
		Env:    phpEnv(os.Environ()),
		Dir:    gophper.HostToGuest(wd),
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		// The whole host, at the same paths, or under /c and so on on Windows.
		FS:        gophper.HostFS(),
		HostPath:  gophper.HostPaths,
		Processes: true,
		Network:   true,
		Signals:   signals,
		Died:      func(sig os.Signal) { died = sig },
	})
	if err != nil {
		return err
	}
	if code != 0 {
		return phpExit{cli.Exit("", code), died}
	}
	return nil
}

// phpExit is the exit code of PHP, and the signal that ended it, or nil.
//
//declscope:shared // main.go
type phpExit struct {
	cli.ExitCoder
	signal os.Signal
}

// phpArgs writes host paths in the arguments as PHP sees them, so that
// php C:\app\run.php opens /c/app/run.php. Only on Windows do the two differ.
func phpArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		switch {
		case filepath.IsAbs(a):
			out[i] = gophper.HostToGuest(a)
		case filepath.Separator != '/' && strings.ContainsRune(a, filepath.Separator) && phpExists(a):
			// A relative path stays relative, in PHP's separators.
			out[i] = filepath.ToSlash(a)
		default:
			out[i] = a
		}
	}
	return out
}

func phpExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// phpEnv sets TMPDIR, which sys_get_temp_dir() reads, if the host has
// none. PHP falls back to /tmp, which Windows has no drive for.
func phpEnv(env []string) []string {
	if slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "TMPDIR=") }) {
		return env
	}
	return append(env, "TMPDIR="+gophper.HostToGuest(os.TempDir()))
}
