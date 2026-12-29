//go:build unix

package hostsys

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

// rangeGuest is an instance, as its host functions see it.
type rangeGuest struct {
	*Range
	x     rangeExports
	m     wasi.Module
	files map[int32]*os.File
}

// newRangeGuest returns an instance that sees every host path as itself,
// except those under /unmapped. It may only read those that end in ".ro".
func newRangeGuest(t *testing.T) *rangeGuest {
	t.Helper()
	g := &rangeGuest{m: newGuest(t), files: map[int32]*os.File{}}
	g.Range = NewRange(func(p string) (string, bool, bool) {
		return p, !strings.HasSuffix(p, ".ro"), !strings.HasPrefix(p, "/unmapped")
	}, func(fd int32) (uintptr, bool) {
		if f := g.files[fd]; f != nil {
			return f.Fd(), true
		}
		return 0, false
	})
	host := wasi.Exports{}
	ExportRange(host, func(context.Context) *Range { return g.Range })
	if len(host) != 3 {
		t.Fatalf("%d host functions", len(host))
	}
	g.x = rangeExports{from: func(context.Context) *Range { return g.Range }}
	t.Cleanup(g.Close)
	return g
}

// open gives the instance a file of the host as fd.
func (g *rangeGuest) open(t *testing.T, fd int32, path string, flag int) {
	t.Helper()
	f, err := os.OpenFile(path, flag, 0)
	if err != nil {
		t.Fatal(err)
	}
	g.files[fd] = f
	t.Cleanup(func() { _ = f.Close() }) // The test may have closed it.
}

func (g *rangeGuest) lock(fd int32, path string, kind int32, start, length int64) int32 {
	ptr, n := g.path(path)
	return g.x.lock(context.Background(), g.m, fd, ptr, n, kind, start, length)
}

func (g *rangeGuest) path(path string) (ptr, n uint32) {
	g.m.Memory().WriteString(100, path)
	return 100, uint32(len(path))
}

// test returns errno and what file_range_test wrote.
func (g *rangeGuest) test(fd int32, path string, kind int32, start, length int64) (int32, [4]int64) {
	const out = 8192
	ptr, n := g.path(path)
	errno := g.x.test(context.Background(), g.m, fd, ptr, n, kind, start, length, out)
	b, _ := g.m.Memory().Read(out, 32)
	var v [4]int64
	for i := range v {
		v[i] = int64(binary.LittleEndian.Uint64(b[i*8:]))
	}
	return errno, v
}

// rangeProcess is another process that takes POSIX locks, as SQLite does.
type rangeProcess struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

const rangeProcessFile = "GOPHPER_TEST_RANGE_FILE"

func newRangeProcess(t *testing.T, path string) *rangeProcess {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRangeProcess$")
	cmd.Env = append(os.Environ(), rangeProcessFile+"="+path)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close() // It ends the process.
		_ = cmd.Wait() // The test may have killed it.
	})
	return &rangeProcess{cmd: cmd, in: in, out: bufio.NewReader(out)}
}

// lock reports whether the process got the lock.
func (p *rangeProcess) lock(t *testing.T, kind int32, start, length int64) bool {
	t.Helper()
	if _, err := fmt.Fprintln(p.in, kind, start, length); err != nil {
		t.Fatal(err)
	}
	line, err := p.out.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return line == "ok\n"
}

// TestRangeProcess is the other process, not a test.
func TestRangeProcess(t *testing.T) {
	path := os.Getenv(rangeProcessFile)
	if path == "" {
		t.Skip("only for the other tests")
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		var kind int32
		var start, length int64
		if _, err := fmt.Sscan(in.Text(), &kind, &start, &length); err != nil {
			t.Fatal(err)
		}
		l, _ := rangeLockOf(kind, start, length)
		answer := "ok"
		if _, _, err := rangeFcntl(f, syscall.F_SETLK, l); err != nil {
			answer = err.Error()
		}
		if _, err := fmt.Println(answer); err != nil {
			t.Fatal(err)
		}
	}
	os.Exit(0) // Prints no "PASS".
}

func rangeTestFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func wantRangeErrno(t *testing.T, what string, got, want int32) {
	t.Helper()
	if got != want {
		t.Errorf("%s: errno %d, want %d", what, got, want)
	}
}

// TestRangeExcludes takes the locks of SQLite against another instance and
// another process.
func TestRangeExcludes(t *testing.T) {
	const pending, reserved, shared, sharedLen = 0x40000000, 0x40000001, 0x40000002, 510
	path := rangeTestFile(t, "db")
	a, b, p := newRangeGuest(t), newRangeGuest(t), newRangeProcess(t, path)
	for _, g := range []*rangeGuest{a, b} {
		g.open(t, 3, path, os.O_RDWR)
	}
	b.files = nil // Its files are none of the host's, which leaves the path.

	wantRangeErrno(t, "a reads", a.lock(3, path, rangeRead, shared, sharedLen), 0)
	wantRangeErrno(t, "b reads", b.lock(3, path, rangeRead, shared, sharedLen), 0)
	if !p.lock(t, rangeRead, shared, sharedLen) {
		t.Error("the process cannot read")
	}
	wantRangeErrno(t, "a reserves", a.lock(3, path, rangeWrite, reserved, 1), 0)
	wantRangeErrno(t, "b reserves", b.lock(3, path, rangeWrite, reserved, 1), wasi.EAGAIN)
	if p.lock(t, rangeWrite, reserved, 1) {
		t.Error("the process reserved it too")
	}
	wantRangeErrno(t, "a excludes b and the process", a.lock(3, path, rangeWrite, shared, sharedLen), wasi.EAGAIN)
	wantRangeErrno(t, "b ends", b.lock(3, path, rangeUnlock, 0, 0), 0)
	wantRangeErrno(t, "a excludes the process", a.lock(3, path, rangeWrite, shared, sharedLen), wasi.EAGAIN)
	if !p.lock(t, rangeUnlock, 0, 0) {
		t.Error("the process cannot unlock")
	}
	wantRangeErrno(t, "a excludes all", a.lock(3, path, rangeWrite, shared, sharedLen), 0)
	if p.lock(t, rangeRead, shared, sharedLen) || p.lock(t, rangeRead, shared+9, 1) {
		t.Error("the process reads what a writes")
	}
	wantRangeErrno(t, "b reads what a writes", b.lock(3, path, rangeRead, shared, sharedLen), wasi.EAGAIN)

	// SQLite goes back to reading, and then lets go of two locks at once.
	wantRangeErrno(t, "a reads again", a.lock(3, path, rangeRead, shared, sharedLen), 0)
	wantRangeErrno(t, "a unlocks two", a.lock(3, path, rangeUnlock, pending, 2), 0)
	if !p.lock(t, rangeWrite, reserved, 1) || !p.lock(t, rangeRead, shared, sharedLen) {
		t.Error("the process gets nothing after a")
	}
	wantRangeErrno(t, "b reserves after the process", b.lock(3, path, rangeWrite, reserved, 1), wasi.EAGAIN)

	// The end of a process leaves no lock behind.
	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = p.cmd.Wait() // It was killed.
	wantRangeErrno(t, "b reserves after the kill", b.lock(3, path, rangeWrite, reserved, 1), 0)
	wantRangeErrno(t, "b excludes a", b.lock(3, path, rangeWrite, shared, sharedLen), wasi.EAGAIN)
	a.Close()
	wantRangeErrno(t, "b after a", b.lock(3, path, rangeWrite, shared, sharedLen), 0)
}

// TestRangeInstance has one owner for all fds of an instance.
func TestRangeInstance(t *testing.T) {
	path := rangeTestFile(t, "db")
	a, b := newRangeGuest(t), newRangeGuest(t)
	// The first only reads, and the lock to write comes through the second.
	a.open(t, 3, path, os.O_RDONLY)
	a.open(t, 4, path, os.O_RDWR)
	wantRangeErrno(t, "read through 3", a.lock(3, path, rangeRead, 0, 10), 0)
	wantRangeErrno(t, "write through 4", a.lock(4, path, rangeWrite, 0, 10), 0)
	if len(a.Range.files) != 1 {
		t.Errorf("%d files for one", len(a.Range.files))
	}
	wantRangeErrno(t, "b", b.lock(3, path, rangeRead, 9, 1), wasi.EAGAIN)
	wantRangeErrno(t, "unlock the middle through 3", a.lock(3, path, rangeUnlock, 4, 2), 0)
	wantRangeErrno(t, "b before", b.lock(3, path, rangeRead, 3, 1), wasi.EAGAIN)
	wantRangeErrno(t, "b in the middle", b.lock(3, path, rangeWrite, 4, 2), 0)
	wantRangeErrno(t, "b after", b.lock(3, path, rangeRead, 6, 1), wasi.EAGAIN)

	// A child that fork made has nothing, and its end takes nothing.
	child := newRangeGuest(t)
	child.files = map[int32]*os.File{3: a.files[3]}
	child.Range = a.Fork(child.descriptor)
	child.open(t, 5, path, os.O_RDWR)
	wantRangeErrno(t, "the child", child.lock(5, path, rangeRead, 0, 1), wasi.EAGAIN)
	child.Close()
	wantRangeErrno(t, "b after the child", b.lock(3, path, rangeRead, 0, 1), wasi.EAGAIN)

	ctx := context.Background()
	wantRangeErrno(t, "close without a lock", a.x.close(ctx, 9), 0)
	wantRangeErrno(t, "b after another fd", b.lock(3, path, rangeRead, 0, 1), wasi.EAGAIN)
	wantRangeErrno(t, "close", a.x.close(ctx, 3), 0)
	wantRangeErrno(t, "b after the close", b.lock(3, path, rangeWrite, 0, 0), 0)
	wantRangeErrno(t, "lock after the close", a.lock(4, path, rangeRead, 0, 1), wasi.EAGAIN)
}

// TestRangeClosedDescriptor keeps the locks when another instance closes the
// file. The locks of a process would be gone.
func TestRangeClosedDescriptor(t *testing.T) {
	path := rangeTestFile(t, "db")
	a, b, p := newRangeGuest(t), newRangeGuest(t), newRangeProcess(t, path)
	a.open(t, 3, path, os.O_RDWR)
	b.open(t, 3, path, os.O_RDWR)
	wantRangeErrno(t, "a", a.lock(3, path, rangeWrite, 0, 1), 0)
	wantRangeErrno(t, "b", b.lock(3, path, rangeRead, 5, 1), 0)
	if err := b.files[3].Close(); err != nil {
		t.Fatal(err)
	}
	wantRangeErrno(t, "b closes", b.x.close(context.Background(), 3), 0)
	if p.lock(t, rangeRead, 0, 1) {
		t.Error("the lock of a is gone")
	}
	if !p.lock(t, rangeWrite, 5, 1) {
		t.Error("the lock of b stayed")
	}
}

func TestRangeTest(t *testing.T) {
	path := rangeTestFile(t, "db")
	a, b, p := newRangeGuest(t), newRangeGuest(t), newRangeProcess(t, path)
	free := func(g *rangeGuest, what string, start, length int64) {
		t.Helper()
		if errno, v := g.test(3, path, rangeWrite, start, length); errno != 0 || int32(v[0]) != rangeUnlock {
			t.Errorf("%s: errno %d, %v", what, errno, v)
		}
	}
	free(a, "nothing", 0, 0)
	wantRangeErrno(t, "a", a.lock(3, path, rangeRead, 128, 1), 0)
	wantRangeErrno(t, "a to the end", a.lock(3, path, rangeWrite, 1000, 0), 0)
	free(a, "its own", 0, 0)
	free(b, "beside", 0, 128)
	if errno, v := b.test(3, path, rangeWrite, 120, 9); errno != 0 || v[0] != int64(rangeRead) || v[1] != 128 || v[2] != 1 {
		t.Errorf("a reads: errno %d, %v", errno, v)
	}
	if errno, v := b.test(3, path, rangeRead, 2000, 1); errno != 0 || v[0] != int64(rangeWrite) || v[1] != 1000 || v[2] != 0 {
		t.Errorf("a writes: errno %d, %v", errno, v)
	}
	if errno, v := b.test(3, path, rangeRead, 128, 1); errno != 0 || v[0] != int64(rangeUnlock) {
		t.Errorf("both read: errno %d, %v", errno, v)
	}
	if !p.lock(t, rangeWrite, 50, 2) {
		t.Fatal("the process got no lock")
	}
	want := [4]int64{int64(rangeWrite), 50, 2, int64(p.cmd.Process.Pid)}
	if errno, v := a.test(3, path, rangeWrite, 0, 100); errno != 0 || v != want {
		t.Errorf("the process: errno %d, %v, want %v", errno, v, want)
	}
}

func TestRangeRefused(t *testing.T) {
	g := newRangeGuest(t)
	path := rangeTestFile(t, "db")
	for _, tt := range []struct {
		what          string
		kind          int32
		start, length int64
	}{
		{"a type too low", -1, 0, 1},
		{"a type too high", 3, 0, 1},
		{"a negative start", rangeRead, -1, 1},
		{"a negative length", rangeRead, 0, -1},
	} {
		wantRangeErrno(t, tt.what, g.lock(3, path, tt.kind, tt.start, tt.length), wasi.EINVAL)
		errno, _ := g.test(3, path, tt.kind, tt.start, tt.length)
		wantRangeErrno(t, "test of "+tt.what, errno, wasi.EINVAL)
	}
	errno, _ := g.test(3, path, rangeUnlock, 0, 1)
	wantRangeErrno(t, "test of an unlock", errno, wasi.EINVAL)
	ptr, n := g.path(path)
	wantRangeErrno(t, "out of the memory", g.x.test(context.Background(), g.m, 3, ptr, n, rangeRead, 0, 1, math.MaxUint32), wasi.EINVAL)
	wantRangeErrno(t, "no host file", g.lock(3, "/unmapped/db", rangeRead, 0, 1), wasi.ENOENT)
	wantRangeErrno(t, "a missing file", g.lock(3, path+".missing", rangeRead, 0, 1), wasi.ENOENT)
	errno, _ = g.test(3, "/unmapped/db", rangeRead, 0, 1)
	wantRangeErrno(t, "test of no host file", errno, wasi.ENOENT)

	// The shared memory of SQLite's WAL mode.
	shm := rangeTestFile(t, "db-shm")
	want := int32(0)
	if rangeLosesLocks {
		want = wasi.EIO
	}
	wantRangeErrno(t, "shared memory", g.lock(3, shm, rangeRead, 0, 1), want)
	g.x.close(context.Background(), 3)

	// The descriptor is gone.
	g.descriptor = func(int32) (uintptr, bool) { return math.MaxInt32, true }
	wantRangeErrno(t, "a bad descriptor", g.lock(4, path, rangeRead, 0, 1), wasi.EBADF)
	wantRangeErrno(t, "a bad descriptor with no path", g.lock(4, "/unmapped/db", rangeRead, 0, 1), wasi.EBADF)
	// The file of the locks is.
	g.descriptor = func(int32) (uintptr, bool) { return 0, false }
	wantRangeErrno(t, "a lock", g.lock(5, path, rangeRead, 0, 1), 0)
	if err := g.Range.files[0].handle.file.Close(); err != nil {
		t.Fatal(err)
	}
	wantRangeErrno(t, "a closed file", g.lock(5, path, rangeRead, 0, 1), wasi.EIO)
	wantRangeErrno(t, "an unlock of a closed file", g.lock(5, path, rangeUnlock, 0, 1), wasi.EIO)
	errno, _ = g.test(5, path, rangeRead, 0, 1)
	wantRangeErrno(t, "test of a closed file", errno, wasi.EIO)
	if got := rangeErrno(errors.New("other")); got != wasi.EIO {
		t.Errorf("another error: %d", got)
	}
}

// TestRangeReadOnly refuses to write where the instance may only read.
func TestRangeReadOnly(t *testing.T) {
	g := newRangeGuest(t)
	path := rangeTestFile(t, "db.ro")
	wantRangeErrno(t, "read", g.lock(3, path, rangeRead, 0, 1), 0)
	wantRangeErrno(t, "write", g.lock(3, path, rangeWrite, 0, 1), wasi.EBADF)

	if os.Getuid() == 0 {
		t.Skip("root may write every file")
	}
	path = rangeTestFile(t, "db")
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	wantRangeErrno(t, "read what the host may not write", g.lock(4, path, rangeRead, 0, 1), 0)
	wantRangeErrno(t, "write it", g.lock(4, path, rangeWrite, 0, 1), wasi.EBADF)
	path = rangeTestFile(t, "db")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	wantRangeErrno(t, "what the host may not open", g.lock(5, path, rangeRead, 0, 1), wasi.ENOENT)
}

// TestRangeMoved locks the file that the instance has open, and not another
// one that has its path now.
func TestRangeMoved(t *testing.T) {
	path := rangeTestFile(t, "db")
	a, b := newRangeGuest(t), newRangeGuest(t)
	a.open(t, 3, path, os.O_RDWR)
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantRangeErrno(t, "a", a.lock(3, path, rangeWrite, 0, 1), 0)
	wantRangeErrno(t, "the new file", b.lock(3, path, rangeWrite, 0, 1), 0)
	wantRangeErrno(t, "the old file", b.lock(4, path+".old", rangeWrite, 0, 1), wasi.EAGAIN)
	// The guest's own descriptor stays open, but the lock goes.
	wantRangeErrno(t, "a closes", a.x.close(context.Background(), 3), 0)
	wantRangeErrno(t, "the old file after a", b.lock(4, path+".old", rangeWrite, 0, 1), 0)

	// A pipe has no record locks, and opening one must not wait.
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	wantRangeErrno(t, "a named pipe", a.lock(6, pipe, rangeRead, 0, 1), wasi.ENOENT)
}
