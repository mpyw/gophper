package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mpyw/gophper/server"
)

// serverFlags are the options serve and fcgi share: how PHP runs.
//
//declscope:shared // build.go, main.go
func serverFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringSliceFlag{
			Name:    "mount",
			Usage:   "directory PHP may access, at the same path inside PHP; DIR or DIR:ro (repeatable, default: the current directory)",
			Sources: env("MOUNT"),
		},
		&cli.BoolFlag{
			Name:    "no-workers",
			Usage:   "start a fresh PHP instance for each request, instead of reusing workers as php-fpm does",
			Sources: env("NO_WORKERS"),
		},
		&cli.IntFlag{
			Name:    "max-requests",
			Usage:   "requests a worker serves before it is replaced, like php-fpm's pm.max_requests (0 = 500)",
			Sources: env("MAX_REQUESTS"),
		},
		&cli.StringFlag{
			Name:    "opcache-dir",
			Usage:   "where opcache keeps compiled scripts between requests (default: the user cache directory)",
			Sources: env("OPCACHE_DIR"),
		},
		&cli.BoolFlag{
			Name:    "no-opcache",
			Usage:   "leave opcache off",
			Sources: env("NO_OPCACHE"),
		},
		&cli.BoolFlag{
			Name:    "no-processes",
			Usage:   "stop PHP from starting host programs (proc_open, exec and the rest)",
			Sources: env("NO_PROCESSES"),
		},
		&cli.BoolFlag{
			Name:    "no-network",
			Usage:   "stop PHP from using TCP, UDP and DNS (Unix sockets still work)",
			Sources: env("NO_NETWORK"),
		},
		&cli.StringFlag{
			Name:    "memory-max",
			Usage:   "cap each PHP instance's memory, such as 512M, which memory_limit cannot lift (default: none)",
			Sources: env("MEMORY_MAX"),
		},
		&cli.StringFlag{
			Name:    "temp-dir",
			Usage:   "directory mounted at /tmp inside PHP (default: the system's)",
			Sources: env("TEMP_DIR"),
		},
		&cli.IntFlag{
			Name:    "concurrency",
			Usage:   "max PHP instances running at once, like php-fpm's pm.max_children (0 = number of CPUs)",
			Sources: env("CONCURRENCY"),
		},
		&cli.DurationFlag{
			Name:    "max-wait-time",
			Usage:   "how long a request waits for a free instance before 503 (0 = no limit)",
			Sources: env("MAX_WAIT_TIME"),
		},
		&cli.StringFlag{
			Name:    "php-ini",
			Aliases: []string{"c"},
			Usage:   "php.ini file to load; -d entries come after it",
			Sources: env("PHP_INI"),
		},
		&cli.StringSliceFlag{
			Name:      "define",
			Aliases:   []string{"d"},
			Usage:     "php.ini entry as key=value, such as max_execution_time=30 (repeatable)",
			Sources:   env("DEFINE"),
			Validator: serverEntries("define"),
		},
		&cli.StringSliceFlag{
			Name:      "env",
			Aliases:   []string{"e"},
			Usage:     "environment variable for PHP as KEY=VALUE; the host's are not passed (repeatable)",
			Sources:   env("ENV"),
			Validator: serverEntries("env"),
		},
		&cli.StringFlag{
			Name:    "access-log",
			Usage:   `file to append an access log to, or "-" for stdout`,
			Sources: env("ACCESS_LOG"),
		},
	}
}

func serverEntries(flag string) func([]string) error {
	return func(entries []string) error {
		for _, e := range entries {
			if !strings.Contains(e, "=") {
				return fmt.Errorf("--%s: want key=value, got %q", flag, e)
			}
		}
		return nil
	}
}

// serverConfig reads the options in serverFlags. The returned function closes
// the access log.
//
//declscope:shared // fcgi.go, serve.go
func serverConfig(cmd *cli.Command) (server.PHPConfig, func() error, error) {
	cfg := server.PHPConfig{
		NoProcesses: cmd.Bool("no-processes"),
		NoNetwork:   cmd.Bool("no-network"),
		OpcacheDir:  cmd.String("opcache-dir"),
		NoWorkers:   cmd.Bool("no-workers"),
		MaxRequests: cmd.Int("max-requests"),
		NoOpcache:   cmd.Bool("no-opcache"),
		Concurrency: cmd.Int("concurrency"),
		MaxWaitTime: cmd.Duration("max-wait-time"),
		Env:         cmd.StringSlice("env"),
	}
	if dir := cmd.String("temp-dir"); dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return cfg, nil, err
		}
		cfg.TempDir = abs
	}
	if s := cmd.String("memory-max"); s != "" {
		n, err := parseSize(s)
		if err != nil {
			return cfg, nil, fmt.Errorf("--memory-max: %w", err)
		}
		// "0" is parseSize's no limit, which MemoryLimit spells 0.
		cfg.MemoryLimit = max(n, 0)
	}
	mounts := cmd.StringSlice("mount")
	if len(mounts) == 0 {
		mounts = []string{"."}
	}
	for _, m := range mounts {
		dir, ro := strings.CutSuffix(m, ":ro")
		abs, err := filepath.Abs(dir)
		if err != nil {
			return cfg, nil, err
		}
		cfg.Mounts = append(cfg.Mounts, server.Mount{Dir: abs, ReadOnly: ro})
	}
	cfg.INI = cmd.StringSlice("define")
	if file := cmd.String("php-ini"); file != "" {
		var err error
		cfg.INI, err = server.MergeINIFile(file, cfg.INI)
		if err != nil {
			return cfg, nil, err
		}
	}

	closeLog := func() error { return nil }
	switch path := cmd.String("access-log"); path {
	case "":
	case "-":
		cfg.AccessLog = os.Stdout
	default:
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return cfg, nil, err
		}
		cfg.AccessLog = f
		closeLog = f.Close
	}
	return cfg, closeLog, nil
}

// serverGCPercent is a server's GOGC. PHP's memory is outside the Go heap,
// which stays near 10 MB. At Go's 100, a busy server collects it over a
// hundred times a second. On Linux that halved the small requests per second.
const serverGCPercent = 400

// setServerGC sets how often a server collects garbage, unless gogc, the
// user's own GOGC, says it. A program that embeds gophper decides for itself.
//
//declscope:shared // fcgi.go, serve.go
func setServerGC(gogc string) {
	if gogc == "" {
		debug.SetGCPercent(serverGCPercent)
	}
}
