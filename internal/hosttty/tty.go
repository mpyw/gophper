// Package hosttty lets the guest's line editor use the terminal: it turns raw
// mode on and off, and asks for the size. gophper-wasm's
// compat/gophper_readline.c is the guest side.
//
// A program that ends in raw mode leaves its user with a shell that echoes
// nothing. So the terminal is restored when the run ends or is canceled, and
// not only when the guest asks for it.
package hosttty

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"sync"

	"github.com/mpyw/gophper/internal/wasi"
)

// ExportTTY adds the host functions to b, the "gophper" host module. from
// returns the state of the instance a call comes from.
func ExportTTY(b wasi.Exports, from func(context.Context) *TTY) {
	x := ttyExports{from: from}
	b["tty_mode"] = x.mode
	b["tty_size"] = x.size
}

// ttyENOTTY is the errno for a descriptor that is no terminal.
const ttyENOTTY int32 = 59

// errNoTTY is what the functions for each system return for a file that is no
// terminal.
var errNoTTY = errors.New("not a terminal")

type ttyExports struct {
	from func(context.Context) *TTY
}

// mode turns raw mode on, or restores what was there before it.
func (x ttyExports) mode(ctx context.Context, _ wasi.Module, fd, raw int32) int32 {
	return ttyErrno(x.from(ctx).setRaw(fd, raw != 0))
}

// size writes the columns and the rows, each an i32.
func (x ttyExports) size(ctx context.Context, m wasi.Module, fd int32, outPtr uint32) int32 {
	f := x.from(ctx).file(fd)
	if f == nil {
		return ttyENOTTY
	}
	cols, rows, err := ttySize(f)
	if err != nil {
		return ttyErrno(err)
	}
	var out [8]byte
	binary.LittleEndian.PutUint32(out[:4], uint32(cols))
	binary.LittleEndian.PutUint32(out[4:], uint32(rows))
	if !m.Memory().Write(outPtr, out[:]) {
		return wasi.EINVAL
	}
	return 0
}

func ttyErrno(err error) int32 {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errNoTTY):
		return ttyENOTTY
	default:
		return wasi.EIO
	}
}

// TTY is the state of one PHP instance: the terminals it has in raw mode.
type TTY struct {
	files [3]*os.File
	// stop ends the wait for the context.
	stop func() bool

	mu     sync.Mutex
	raw    [3]*ttyHold
	closed bool
}

// NewTTY returns the state for one PHP instance. streams are what PHP has as
// its descriptors 0, 1 and 2. One that is no *os.File is no terminal.
//
// The caller closes it when the run ends, however it does.
func NewTTY(run wasi.Run, streams [3]any) *TTY {
	t := &TTY{}
	for i, s := range streams {
		// A nil *os.File is no terminal either.
		if f, ok := s.(*os.File); ok && f != nil {
			t.files[i] = f
		}
	}
	// The guest may be blocked in a read, and end long after the cancel.
	t.stop = context.AfterFunc(run.Context(), t.restore)
	return t
}

// Fork returns the state for a copy of the instance, which has the same
// terminals. Whoever turned raw mode on turns it off.
func (t *TTY) Fork(run wasi.Run) *TTY {
	c := &TTY{files: t.files}
	c.stop = context.AfterFunc(run.Context(), c.restore)
	return c
}

// Close restores the terminal. Calls fail from then on.
func (t *TTY) Close() {
	t.stop()
	t.restore()
}

func (t *TTY) restore() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	for i, hold := range t.raw {
		if hold != nil {
			_ = hold.release() // The terminal may be gone, and no one is left to tell.
			t.raw[i] = nil
		}
	}
}

func (t *TTY) file(fd int32) *os.File {
	if fd < 0 || int(fd) >= len(t.files) {
		return nil
	}
	return t.files[fd]
}

func (t *TTY) setRaw(fd int32, raw bool) error {
	f := t.file(fd)
	if f == nil {
		return errNoTTY
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch hold := t.raw[fd]; {
	case t.closed:
		return os.ErrClosed
	case raw && hold == nil:
		hold, err := ttyAcquire(f, t.files[1])
		t.raw[fd] = hold
		return err
	case !raw && hold != nil:
		t.raw[fd] = nil
		return hold.release()
	}
	return nil
}

// ttyHolds has the terminals in raw mode by their file. Instances can share
// one. The mode from before the first is restored after the last.
var (
	ttyHoldsMu sync.Mutex
	ttyHolds   = map[*os.File]*ttyHold{}
)

type ttyHold struct {
	file    *os.File
	restore func() error
	count   int
}

// ttyAcquire puts a terminal in raw mode. out is where the output goes, which
// needs a mode of its own on Windows.
func ttyAcquire(in, out *os.File) (*ttyHold, error) {
	ttyHoldsMu.Lock()
	defer ttyHoldsMu.Unlock()
	if hold := ttyHolds[in]; hold != nil {
		hold.count++
		return hold, nil
	}
	restore, err := ttyRaw(in, out)
	if err != nil {
		return nil, err
	}
	hold := &ttyHold{file: in, restore: restore, count: 1}
	ttyHolds[in] = hold
	return hold, nil
}

func (h *ttyHold) release() error {
	ttyHoldsMu.Lock()
	defer ttyHoldsMu.Unlock()
	h.count--
	if h.count > 0 {
		return nil
	}
	delete(ttyHolds, h.file)
	return h.restore()
}

// ttyControl calls do with the descriptor of a file.
func ttyControl(f *os.File, do func(fd uintptr) error) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var result error
	if err := conn.Control(func(fd uintptr) { result = do(fd) }); err != nil {
		return err
	}
	return result
}
