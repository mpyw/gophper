// Package hostproc runs child processes for PHP. gophper-wasm's
// compat/gophper_proc.c implements posix_spawn, waitpid and kill with the
// host functions here, so proc_open, exec and the rest work.
//
// A child is a host process, started with os/exec. Its fds are what the
// guest described: host pipes and sockets, the instance's own stdio, or
// files opened again by path.
package hostproc

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/mpyw/gophper/internal/hostnet"
	"github.com/mpyw/gophper/internal/hostpath"
	"github.com/mpyw/gophper/internal/wasi"
)

// What a child fd stands for, and the open flags of a file. Keep in sync
// with gophper-wasm (ABI.md).
const (
	processChildHost  int32 = 1
	processChildStdio int32 = 2
	processChildFile  int32 = 3

	processOpenRead      int32 = 1
	processOpenWrite     int32 = 2
	processOpenAppend    int32 = 4
	processOpenCreate    int32 = 8
	processOpenTruncate  int32 = 16
	processOpenExclusive int32 = 32
)

// processChildFDSize is the size of one struct gophper_child_fd.
const processChildFDSize = 24

// ExportProcesses adds the process host functions to b, the "gophper" host module.
// from returns the processes of the instance a call comes from.
func ExportProcesses(b wasi.Exports, from func(context.Context) *Processes) {
	x := processExports{from: from}
	b["proc_spawn"] = x.spawn
	b["proc_wait"] = x.wait
	b["proc_kill"] = x.kill
	b["process_id"] = x.id
}

// ProcessesHostPath maps a path inside PHP to the host file behind it, and
// tells whether PHP may write it. See gophper.Options.HostPath.
type ProcessesHostPath func(path string) (host string, writable, ok bool)

// Processes holds the children of one PHP instance.
type Processes struct {
	run      wasi.Run
	sockets  *hostnet.Sockets
	allowed  bool
	hostPath ProcessesHostPath
	binDir   string
	// stdin is the instance's own, which a child shares only if it is a
	// file. Any other it could not give back what it did not read.
	stdin  io.Reader
	stdout *processGuardedWriter
	stderr *processGuardedWriter
	// Descriptor returns the host's descriptor behind a guest's fd, if it
	// has one. Nil means that none has.
	Descriptor func(fd int32) (host uintptr, ok bool)
	// Signals gets SIGCHLD, and what another instance of the family sends.
	// Nil means that nothing can.
	Signals ProcessesSignals

	pid    int32
	family *processFamily
	// parent is nil without one in the family. The family's lock guards it
	// and the next two.
	parent         *Processes
	group, session int32
	// forked means that there was a parent.
	forked bool

	mu       sync.Mutex
	children map[int32]*processChild
	// changed is closed when any child exits, then replaced.
	changed chan struct{}
}

// NewProcesses returns an empty table for one PHP instance. Unless allowed,
// every spawn fails with EPERM. stdin, stdout and stderr are the instance's
// own. A child given one that is a file shares it, as a real fd. A stdin
// that is no file it does not get: it reads the null device, as a php-fpm
// child does. A stdout or stderr that is no file it writes to until Close,
// even when it outlives the instance.
//
// binDir, if not empty, goes first in a child's PATH. It holds the
// command "php", so that a script started with "#!/usr/bin/env php" runs on
// this PHP too.
func NewProcesses(run wasi.Run, sockets *hostnet.Sockets, allowed bool, hostPath ProcessesHostPath, binDir string, stdin io.Reader, stdout, stderr io.Writer) *Processes {
	pid := int32(os.Getpid())
	p := &Processes{
		run:      run,
		pid:      pid,
		group:    pid,
		session:  pid,
		binDir:   binDir,
		sockets:  sockets,
		allowed:  allowed,
		hostPath: hostPath,
		stdin:    stdin,
		stdout:   &processGuardedWriter{w: stdout},
		stderr:   &processGuardedWriter{w: stderr},
		children: map[int32]*processChild{},
		changed:  make(chan struct{}),
	}
	p.family = &processFamily{members: map[int32]*Processes{pid: p}}
	return p
}

// ProcessOutputs returns the writers that the instances of a run and their
// children share. Any of them may write at any time, so each takes turns,
// also where both are one. A file needs none of that.
func ProcessOutputs(stdout, stderr io.Writer) (out, err io.Writer) {
	turn := &sync.Mutex{}
	guard := func(w io.Writer) io.Writer {
		switch w.(type) {
		case nil, *os.File:
			return w
		}
		return &processSharedWriter{turn, w}
	}
	return guard(stdout), guard(stderr)
}

type processSharedWriter struct {
	turn *sync.Mutex
	w    io.Writer
}

func (s *processSharedWriter) Write(p []byte) (int, error) {
	s.turn.Lock()
	defer s.turn.Unlock()
	return s.w.Write(p)
}

// Close detaches the children from the instance. They keep running, as
// children of an exited PHP would, and are reaped when they exit. A stdout
// or stderr that is a file stays theirs, as a real fd would. To any other,
// their writes are now dropped.
func (p *Processes) Close() {
	p.stdout.close()
	p.stderr.close()
}

type processChild struct {
	// One of these: a process of the host's, or a forked instance.
	cmd    *exec.Cmd
	forked *Processes

	done bool
	// status is a wait(2) status, as Linux and wasi-libc encode it.
	status int32
}

type processExports struct {
	from func(context.Context) *Processes
}

func (x processExports) spawn(ctx context.Context, m wasi.Module,
	pathPtr, pathLen uint32, search int32, argvPtr, argvLen, envpPtr, envpLen, cwdPtr, cwdLen uint32,
	fdsPtr uint32, nfds int32, ignored int64, pidPtr uint32,
) int32 {
	p := x.from(ctx)
	if !p.allowed {
		return wasi.EPERM
	}
	mem := m.Memory()
	argv := processSplitNUL(processReadString(mem, argvPtr, argvLen))
	env := processWithBinDir(processSplitNUL(processReadString(mem, envpPtr, envpLen)), p.binDir)
	guestCwd := processReadString(mem, cwdPtr, cwdLen)
	cwd, _, ok := p.hostPath(guestCwd)
	if !ok {
		// The working directory has no host directory behind it.
		return wasi.ENOENT
	}

	cmd, errno := p.command(processReadString(mem, pathPtr, pathLen), argv, env, guestCwd, cwd, search != 0)
	if errno != 0 {
		return errno
	}
	cmd.Env, cmd.Dir = env, cwd

	var release []func()
	defer func() {
		for _, r := range release {
			r()
		}
	}()
	for i := range nfds {
		done, errno := p.attachChildFD(cmd, mem, fdsPtr+uint32(i)*processChildFDSize)
		if done != nil {
			release = append(release, done)
		}
		if errno != 0 {
			return errno
		}
	}

	ready, err := processIgnoreSignals(cmd, ignored)
	if err != nil {
		return errnoFrom(err)
	}
	err = cmd.Start()
	ready()
	if err != nil {
		return errnoFrom(err)
	}
	pid := int32(cmd.Process.Pid)
	p.mu.Lock()
	p.children[pid] = &processChild{cmd: cmd}
	p.mu.Unlock()
	go func() {
		// The exit status is read from cmd.ProcessState below; the error
		// adds nothing the guest can see.
		_ = cmd.Wait()
		p.childEnded(pid, processWaitStatus(cmd.ProcessState))
	}()
	mem.WriteUint32Le(pidPtr, uint32(pid))
	return 0
}

// command returns what spawn starts for path: a shell, or the program path
// names. guestCwd is the working directory as PHP sees it, and cwd is the
// host directory behind it. On failure, it returns a WASI errno.
func (p *Processes) command(path string, argv, env []string, guestCwd, cwd string, search bool) (*exec.Cmd, int32) {
	if cmd, ok := processShell(path, argv); ok {
		return cmd, 0
	}
	name, errno := p.programPath(path, guestCwd, cwd, search, env)
	if errno != 0 {
		return nil, errno
	}
	// What Windows runs: os/exec would add an extension later, past
	// the check below.
	name, err := processFinalPath(name)
	if err != nil {
		return nil, errnoFrom(err)
	}
	if !processBatchSafe(name, argv) {
		return nil, wasi.EINVAL
	}
	cmd := &exec.Cmd{Path: name, Args: argv}
	if len(cmd.Args) == 0 {
		cmd.Args = []string{path}
	}
	return cmd, 0
}

// programPath finds the host program that path names.
func (p *Processes) programPath(path, guestCwd, cwd string, search bool, env []string) (string, int32) {
	if !strings.Contains(path, "/") {
		name, err := processResolve(path, search, cwd, env)
		if err != nil {
			return "", errnoFrom(err)
		}
		return name, 0
	}
	// A path, not a name to look up: PHP's, which is the host's only on
	// Unix. On Windows, /c/app/x.exe is C:\app\x.exe, which has no slash
	// to tell it from a name.
	if !strings.HasPrefix(path, "/") {
		path = pathpkg.Join(guestCwd, path)
	}
	if host, _, ok := p.hostPath(path); ok {
		return host, 0
	}
	// Outside what PHP may read, such as /bin/sh in serve. A child runs on
	// the host anyway, with gophper's rights, so it is found as the CLI
	// would find it.
	if host, ok := hostpath.Host(path); ok {
		return host, 0
	}
	return "", wasi.ENOENT
}

// attachChildFD connects one fd of cmd as the struct gophper_child_fd at
// base describes. done, if not nil, releases what it opened once the
// child has started, or failed to.
func (p *Processes) attachChildFD(cmd *exec.Cmd, mem wasi.Memory, base uint32) (done func(), errno int32) {
	fd := processReadI32(mem, base)
	kind := processReadI32(mem, base+4)
	value := processReadI32(mem, base+8)
	flags := processReadI32(mem, base+12)

	var r io.Reader
	var w io.Writer
	var f *os.File
	switch kind {
	case processChildHost:
		hf, release, err := p.sockets.ChildFile(value)
		if err != nil {
			return nil, wasi.EBADF
		}
		f, done = hf, release
	case processChildStdio:
		r, w, done, errno = p.childStdio(value)
		if errno != 0 {
			return done, errno
		}
	case processChildFile:
		// The guest's own open file, so that the child goes on where PHP is,
		// and two streams of the child in one file do not overwrite another.
		if h, ok := p.hostDescriptor(value); ok {
			of, err := processDup(h)
			if err != nil {
				return nil, errnoFrom(err)
			}
			f, done = of, func() { _ = of.Close() } // Only our copy; its error changes nothing.
			break
		}
		path := processReadString(mem, uint32(processReadI32(mem, base+16)), uint32(processReadI32(mem, base+20)))
		host, writable, ok := p.hostPath(path)
		switch {
		case !ok:
			return nil, wasi.EBADF
		case !writable && flags&processOpenWrite != 0:
			return nil, wasi.EACCES
		}
		of, err := os.OpenFile(host, processOpenFlags(flags), 0o666)
		if err != nil {
			return nil, errnoFrom(err)
		}
		f, done = of, func() { _ = of.Close() } // Only our copy; its error changes nothing.
	default:
		return nil, wasi.EINVAL
	}
	if f != nil {
		r, w = f, f
	}

	switch fd {
	case 0:
		cmd.Stdin = r
	case 1:
		cmd.Stdout = w
	case 2:
		cmd.Stderr = w
	default:
		if f == nil {
			// os/exec passes only files above stderr.
			return done, wasi.EBADF
		}
		for len(cmd.ExtraFiles) < int(fd)-2 {
			cmd.ExtraFiles = append(cmd.ExtraFiles, nil)
		}
		cmd.ExtraFiles[fd-3] = f
	}
	return done, 0
}

// childStdio returns what a child gets for the instance's stdio fd n.
func (p *Processes) childStdio(n int32) (r io.Reader, w io.Writer, done func(), errno int32) {
	switch n {
	case 0:
		if sf, ok := p.stdin.(*os.File); ok {
			return sf, nil, nil, 0
		}
		if p.stdin == nil {
			return nil, nil, nil, 0
		}
		// No file to share, as a real fd would be. Feeding a pipe from it
		// would take what the child never reads, and PHP would lose it. The
		// child reads nothing, as a php-fpm child does.
		null, err := os.Open(os.DevNull)
		if err != nil {
			return nil, nil, nil, errnoFrom(err)
		}
		return null, nil, func() { _ = null.Close() }, 0 // the child has its own copy
	case 1:
		return nil, p.stdout.writer(), nil, 0
	case 2:
		return nil, p.stderr.writer(), nil, 0
	default:
		return nil, nil, nil, wasi.EBADF
	}
}

// wants tells whether waitpid(pid) waits for the child c, whose PID is cpid.
// The host's processes are in the instance's own group, as far as PHP knows.
func (p *Processes) wants(pid, cpid int32, c *processChild) bool {
	if pid == -1 || pid == cpid {
		return true
	}
	if pid > 0 {
		return false
	}
	p.family.mu.Lock()
	defer p.family.mu.Unlock()
	group := p.group
	if c.forked != nil {
		group = c.forked.group
	}
	return group == -pid || pid == 0 && group == p.group
}

// The flags of the guest's proc_wait. See gophper-wasm's ABI.md.
const (
	processWaitNohang = 1
	processWaitKeep   = 2
)

// wait reaps a child, which pid names as waitpid(2) has it. It returns the pid, 0 with
// processWaitNohang and no child that has exited, or -errno.
func (x processExports) wait(ctx context.Context, m wasi.Module, pid, flags int32, statusPtr, usagePtr uint32) int32 {
	p := x.from(ctx)
	intr := p.run.Interruption()
	p.mu.Lock()
	defer p.mu.Unlock()
	interrupted := false
	for {
		found := false
		for cpid, c := range p.children {
			if !p.wants(pid, cpid, c) {
				continue
			}
			found = true
			if c.done {
				if flags&processWaitKeep == 0 {
					delete(p.children, cpid)
				}
				m.Memory().WriteUint32Le(statusPtr, uint32(c.status))
				processWriteUsage(m.Memory(), usagePtr, c.cmd)
				return cpid
			}
		}
		switch {
		case !found:
			return -wasi.ECHILD
		case flags&processWaitNohang != 0:
			return 0
		case interrupted:
			return -wasi.EINTR
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-changed:
			p.mu.Lock()
		case <-intr:
			// Perhaps by the SIGCHLD of the child that this waits for.
			p.mu.Lock()
			interrupted = true
		case <-p.run.Context().Done():
			// As with sockets: EINTR would make PHP retry forever.
			p.mu.Lock()
			return -wasi.EIO
		}
	}
}

// kill signals a child, instances of the family, or any process of the host's.
func (x processExports) kill(ctx context.Context, pid, sig int32) int32 {
	p := x.from(ctx)
	p.mu.Lock()
	c := p.children[pid]
	done := c != nil && c.done
	p.mu.Unlock()
	if c == nil {
		if errno := p.signalFamily(pid, sig); errno != wasi.ESRCH {
			return errno
		}
		return p.signalStranger(pid, sig)
	}
	if sig == 0 || done {
		return 0
	}
	if c.forked != nil {
		return p.signalFamily(pid, sig)
	}
	return c.signal(sig)
}

// signalStranger sends sig to a process of the host's that PHP did not start.
// A script that may run programs could run kill, so it may do this too.
func (p *Processes) signalStranger(pid, sig int32) int32 {
	// Not -1, which is every process of the user's: PHP means its own.
	if !p.allowed || pid == 0 || pid == -1 {
		return wasi.ESRCH
	}
	s, ok := ProcessHostSignal(sig)
	if !ok {
		s = syscall.Signal(0) // Only asks whether the process is there.
	}
	if errno := processSignalPID(int(pid), s); errno != 0 || ok || sig == 0 {
		return errno
	}
	return wasi.EINVAL // The host has no such signal.
}

// signal sends sig to a process of the host's.
func (c *processChild) signal(sig int32) int32 {
	s, ok := ProcessHostSignal(sig)
	if !ok {
		return wasi.EINVAL
	}
	if err := c.cmd.Process.Signal(s); err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			return 0
		}
		return errnoFrom(err)
	}
	return 0
}

// processWithBinDir puts dir first in env's PATH.
func processWithBinDir(env []string, dir string) []string {
	if dir == "" {
		return env
	}
	sep := string(filepath.ListSeparator)
	// The last: os/exec keeps it of two, as a script's putenv("PATH=...")
	// on Windows adds one to the host's Path.
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := processPathValue(env[i]); ok {
			// The key as it was: Windows spells it Path.
			env[i] = env[i][:len(env[i])-len(v)] + dir + sep + v
			return env
		}
	}
	// No PATH: the default a shell would use, after dir.
	if processDefaultPath == "" {
		return append(env, "PATH="+dir)
	}
	return append(env, "PATH="+dir+sep+processDefaultPath)
}

// processResolve finds a program by a name with no slash, as execvp
// would, or in cwd as execve would. spawn maps a path itself.
func processResolve(name string, search bool, cwd string, env []string) (string, error) {
	if !search {
		return filepath.Join(cwd, name), nil
	}
	dirs := os.Getenv("PATH")
	for _, kv := range env {
		if v, ok := processPathValue(kv); ok {
			dirs = v
		}
	}
	for _, dir := range filepath.SplitList(dirs) {
		if dir == "" {
			dir = "."
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(cwd, dir)
		}
		if path, ok := processExecutable(filepath.Join(dir, name)); ok {
			return path, nil
		}
	}
	return "", fs.ErrNotExist
}

func (p *Processes) hostDescriptor(fd int32) (host uintptr, ok bool) {
	if p.Descriptor == nil {
		return 0, false
	}
	return p.Descriptor(fd)
}

func processOpenFlags(f int32) int {
	var flags int
	switch {
	case f&processOpenRead != 0 && f&processOpenWrite != 0:
		flags = os.O_RDWR
	case f&processOpenWrite != 0:
		flags = os.O_WRONLY
	default:
		flags = os.O_RDONLY
	}
	if f&processOpenAppend != 0 {
		flags |= os.O_APPEND
	}
	if f&processOpenCreate != 0 {
		flags |= os.O_CREATE
	}
	if f&processOpenTruncate != 0 {
		flags |= os.O_TRUNC
	}
	if f&processOpenExclusive != 0 {
		flags |= os.O_EXCL
	}
	return flags
}

func processSplitNUL(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\x00"), "\x00")
}

// processReadString reads n bytes at ptr. A range outside memory reads as "".
func processReadString(mem wasi.Memory, ptr, n uint32) string {
	b, _ := mem.Read(ptr, n)
	return string(b)
}

func processReadI32(mem wasi.Memory, ptr uint32) int32 {
	v, _ := mem.ReadUint32Le(ptr)
	return int32(v)
}

// processWaitStatus encodes how a child ended, as wait(2) does on Linux.
func processWaitStatus(ps *os.ProcessState) int32 {
	if ps == nil {
		// It could not be waited for. Report a failure, as a shell would.
		return 127 << 8
	}
	if sig, ok := processExitSignal(ps); ok {
		return sig & 0x7f
	}
	return int32(ps.ExitCode()&0xff) << 8
}

// processWriteUsage writes what a child has used: its user and system time in
// microseconds, and its peak memory in KiB. A forked instance, which has no
// cmd, shares the host's process, so nothing tells its part.
func processWriteUsage(mem wasi.Memory, ptr uint32, cmd *exec.Cmd) {
	var usage [3]int64
	if cmd != nil && cmd.ProcessState != nil {
		ps := cmd.ProcessState
		usage = [3]int64{ps.UserTime().Microseconds(), ps.SystemTime().Microseconds(), processPeakKiB(ps)}
	}
	for i, v := range usage {
		mem.WriteUint32Le(ptr+uint32(i)*8, uint32(v))
		mem.WriteUint32Le(ptr+uint32(i)*8+4, uint32(v>>32))
	}
}

// processGuardedWriter is the instance's stdout or stderr as children see it. A
// child that outlives the instance must not write to, say, an HTTP
// response that is already finished.
type processGuardedWriter struct {
	mu     sync.Mutex
	w      io.Writer
	closed bool
}

func (g *processGuardedWriter) writer() io.Writer {
	if f, ok := g.w.(*os.File); ok {
		return f
	}
	if g.w == nil {
		return nil
	}
	return g
}

func (g *processGuardedWriter) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return len(p), nil
	}
	return g.w.Write(p)
}

func (g *processGuardedWriter) close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
}
