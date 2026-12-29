package gophper

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"sync"

	phpwasm "github.com/mpyw/gophper-wasm"
	"github.com/mpyw/gophper-wasm/php"
	"github.com/mpyw/gophper-wasm/php/base"

	"github.com/mpyw/gophper/internal/hostfn"
	"github.com/mpyw/gophper/internal/hostfs"
	"github.com/mpyw/gophper/internal/hostipc"
	"github.com/mpyw/gophper/internal/hostnet"
	"github.com/mpyw/gophper/internal/hostpath"
	"github.com/mpyw/gophper/internal/hostproc"
	"github.com/mpyw/gophper/internal/hostsig"
	"github.com/mpyw/gophper/internal/hostsys"
	"github.com/mpyw/gophper/internal/hosttty"
	"github.com/mpyw/gophper/internal/hostvm"
	"github.com/mpyw/gophper/internal/wasi"
)

// engineABIVersion is the phpwasm.ABIVersion this host implements.
const engineABIVersion = 5

// engineWASMABIVersion is a var so that a test can be a gophper-wasm of
// another version.
var engineWASMABIVersion = phpwasm.ABIVersion

// Engine runs PHP many times. It is safe for concurrent use. Each run gets
// a fresh PHP instance.
type Engine struct {
	newGuest  guestNew
	phpBinary string
	// Close cancels runs through closing, and waits for them with runs.
	closing   context.Context
	closeRuns context.CancelFunc
	mu        sync.Mutex
	closed    bool
	runs      sync.WaitGroup
}

// ErrEngineClosed is returned by a run that starts after Close.
var ErrEngineClosed = errors.New("gophper: the engine is closed")

// NewEngine prepares the host functions. ctx is not kept.
func NewEngine(_ context.Context, cfg EngineConfig) (*Engine, error) {
	if engineWASMABIVersion != engineABIVersion {
		return nil, fmt.Errorf("github.com/mpyw/gophper-wasm has ABI version %d, but this gophper implements %d; use matching versions", engineWASMABIVersion, engineABIVersion)
	}
	e := &Engine{phpBinary: cfg.PHPBinary}
	e.closing, e.closeRuns = context.WithCancel(context.Background())
	host := wasi.Exports{}
	hostvm.ExportVM(host, engineFrom(func(i *engineInstance) *hostvm.VM { return i.vm }))
	hostsig.ExportSignals(host, engineFrom(func(i *engineInstance) *hostsig.Signals { return i.signals }))
	hostnet.ExportSockets(host, engineFrom(func(i *engineInstance) *hostnet.Sockets { return i.sockets }))
	hostproc.ExportProcesses(host, engineFrom(func(i *engineInstance) *hostproc.Processes { return i.processes }))
	hostipc.ExportIPC(host, engineFrom(func(i *engineInstance) *hostipc.IPC { return i.ipc }))
	hosttty.ExportTTY(host, engineFrom(func(i *engineInstance) *hosttty.TTY { return i.tty }))
	hostsys.ExportSystem(host, engineFrom(func(i *engineInstance) *hostsys.System { return i.system }))
	hostsys.ExportRange(host, engineFrom(func(i *engineInstance) *hostsys.Range { return i.ranges }))
	hostfn.Export(host, engineFrom(func(i *engineInstance) *hostfn.Session { return i.functions }))
	hostnet.ExportDNS(host, engineFrom(func(i *engineInstance) *hostnet.Sockets { return i.sockets }))
	e.newGuest = guestNewWith(host)
	return e, nil
}

// BuildID identifies the build of PHP this Engine runs. Two builds of the
// same PHP release differ in it, while opcache's own system id stays the
// same. A cache of compiled scripts belongs under it.
func (e *Engine) BuildID() string {
	return phpwasm.Digest
}

// Close cancels the runs in progress and waits for them. A run that starts
// after it returns ErrEngineClosed.
func (e *Engine) Close(context.Context) error {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.closeRuns()
	e.runs.Wait()
	return nil
}

// RunCLI runs the PHP CLI SAPI and returns its exit code.
func (e *Engine) RunCLI(ctx context.Context, opts Options) (int, error) {
	return e.run(ctx, "php", opts)
}

// RunCGI runs php-cgi once in CGI mode and returns its exit code.
// The request comes from CGI variables in opts.Env and the body from opts.Stdin.
// The raw CGI response, headers included, goes to opts.Stdout.
func (e *Engine) RunCGI(ctx context.Context, opts Options) (int, error) {
	return e.run(ctx, "php-cgi", opts)
}

func (e *Engine) run(ctx context.Context, argv0 string, opts Options) (code int, err error) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return 0, ErrEngineClosed
	}
	e.runs.Add(1)
	e.mu.Unlock()
	defer e.runs.Done()
	if opts.MemoryLimit < 0 {
		return 0, fmt.Errorf("gophper: MemoryLimit %d is negative", opts.MemoryLimit)
	}

	if need := int64(php.InitialMemoryBytes); opts.MemoryLimit > 0 && opts.MemoryLimit < need {
		return 0, fmt.Errorf("gophper: MemoryLimit %d is below the %d bytes PHP starts with", opts.MemoryLimit, need)
	}
	for _, x := range opts.Extensions {
		if x != nil {
			x.fixed.Store(true)
		}
	}
	extensions, err := setCompile(opts.Extensions)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(e.closing, cancel)()
	// PHPBinary's directory holds "php" for child processes too.
	binDir := ""
	if e.phpBinary != "" {
		binDir = filepath.Dir(e.phpBinary)
	}
	files, err := hostfs.Open(e.fsConfig(opts.FS).mounts)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, files.Close()) }()
	// The instances and their child processes may write at the same time.
	opts.Stdout, opts.Stderr = hostproc.ProcessOutputs(opts.Stdout, opts.Stderr)
	family := &engineFamily{engine: e, opts: opts, ctx: ctx, live: map[*base.WasiStubs]*engineInstance{}}
	create := &hostsys.SystemCreate{}
	created := hostfs.WithModes(files, hostsys.SystemUmask, create.Mode)
	config := e.wasiConfig(argv0, opts, created)
	config.TakeSignal = family.raise
	inst := newEngineInstance(ctx, cancel, binDir, family, base.NewWASI(config), extensions, create)
	defer inst.processes.Close()
	m := e.newGuest(context.WithValue(ctx, engineInstanceKey{}, inst), inst.wasi, inst.vm)
	defer php.ReleaseMemory(m)
	if opts.MemoryLimit > 0 {
		// A memory.grow past it fails, so PHP's allocator reports "Out of
		// memory" and the script ends, as it would at the module's maximum.
		m.MaxMem = uint64(opts.MemoryLimit)
	}
	if err := guestAttach(m, inst.vm); err != nil {
		return 0, errors.Join(err, inst.close())
	}
	if err := ctx.Err(); err != nil {
		return 0, errors.Join(err, inst.close())
	}
	family.add(inst)
	if opts.Signals != nil {
		done := make(chan struct{})
		defer close(done)
		go family.forwardSignals(inst, opts.Signals, done)
	}
	code, err = inst.run(ctx, m, func(m *base.Module) int { php.Start(m); return 0 })
	terminated := inst.signals.Terminated()
	inst.processes.Exit(terminated)
	family.forks.Wait()
	err = errors.Join(append([]error{err}, family.errs...)...)
	if terminated != 0 {
		// Ended by a signal's default action, as a shell reports it.
		if sig, ok := hostproc.ProcessHostSignal(terminated); ok && opts.Died != nil {
			opts.Died(sig)
		}
		return 128 + int(terminated), err
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if len(inst.extensions.problems) > 0 {
		// PHP stopped before the script.
		return 0, errors.Join(inst.extensions.problems...)
	}
	return code, err
}

// run runs PHP to its end, from start, and lets go of all the instance had.
// It returns the exit code.
func (i *engineInstance) run(ctx context.Context, m *base.Module, start func(*base.Module) int) (code int, err error) {
	defer func() {
		i.family.remove(i)
		err = errors.Join(err, i.close())
	}()
	defer i.fibers.close()
	// Canceling stops the script the same way a timeout does.
	done := make(chan struct{})
	defer close(done)
	defer context.AfterFunc(ctx, func() { i.vm.InterruptUntil(done) })()
	code, err = engineStart(m, start)
	if i.signals.Terminated() != 0 {
		err = nil // It ended PHP, whatever that looked like.
	}
	return code, err
}

// engineStart runs PHP to its end, and returns its exit code.
func engineStart(m *base.Module, start func(*base.Module) int) (code int, err error) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case *base.WasiExitError:
			code = int(uint32(r.Code))
		case error:
			err = fmt.Errorf("php: %w", r)
		default:
			err = fmt.Errorf("php: %v", r)
		}
	}()
	return start(m), nil
}

// wasiConfig configures one run: its arguments, stdio, environment and
// file system.
func (e *Engine) wasiConfig(argv0 string, opts Options, files base.FS) base.WASIConfig {
	c := base.WASIConfig{
		Args:   append([]string{e.guestArgv0(argv0)}, opts.Args...),
		Stdin:  opts.Stdin,
		Stdout: opts.Stdout,
		Stderr: opts.Stderr,
		FS:     files,
	}
	for _, kv := range opts.Env {
		// GOPHPER_CWD is Dir's, never Env's: php-cgi looks for php.ini in
		// the working directory too, so it could load another one.
		if k, _, ok := strings.Cut(kv, "="); ok && k != "GOPHPER_CWD" {
			c.Env = append(c.Env, kv)
		}
	}
	if opts.Dir != "" {
		// Read by a constructor in gophper-wasm's compat/, before main().
		c.Env = append(c.Env, "GOPHPER_CWD="+opts.Dir)
	}
	// Which of the two SAPIs runs, whatever argv[0] is.
	c.Env = append(c.Env, "GOPHPER_SAPI="+argv0)
	return c
}

// fsConfig adds what every run sees to fs, the caller's file system.
func (e *Engine) fsConfig(fs FSConfig) FSConfig {
	fs = fs.WithFSMount(hostnet.SocketPlaceholderFS, hostnet.SocketPlaceholderDir).
		// OPENSSLDIR: openssl.cnf and the CA bundle.
		WithFSMount(phpwasm.SSL, "/etc/gophper/ssl").
		// Where ICU looks for its data.
		WithFSMount(phpwasm.ICU, "/etc/gophper/icu")
	if e.phpBinary != "" {
		// PHP_BINARY is checked from inside, so its directory must be visible.
		dir := filepath.Dir(e.phpBinary)
		fs = fs.WithReadOnlyDirMount(dir, hostpath.Guest(dir))
	}
	return fs
}

// guestArgv0 is PHP's argv[0], from which it finds PHP_BINARY.
func (e *Engine) guestArgv0(argv0 string) string {
	if e.phpBinary != "" {
		return hostpath.Guest(e.phpBinary)
	}
	// A bare name sends PHP looking in PATH, where it found the host's own
	// php: Composer would then run another PHP. A path to nothing leaves
	// PHP_BINARY empty.
	return path.Join(hostnet.SocketPlaceholderDir, argv0)
}

// EngineConfig configures an Engine.
type EngineConfig struct {
	// PHPBinary is a host program that runs PHP, such as a script that
	// runs "gophper php". PHP_BINARY reports it, so that a script starting
	// PHP again, as Composer and Laravel do, runs it. Empty leaves
	// PHP_BINARY empty.
	PHPBinary string
}
