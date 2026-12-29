// Package appfile puts an app into a copy of an executable, and finds it
// there again. The copy is still a valid executable of its system: macOS can
// check its signature, and codesign and signtool can sign it anew.
package appfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// appMagic starts the trailer after an app. The 1 is the version of the
// format. An executable without these bytes in its code cannot read an app.
const appMagic = "\x00gophper app\x001\r\n"

// The trailer is the magic, the length of the app as a big-endian u64, and
// its SHA-256. Zeros may follow it, up to the alignment of a signature.
const (
	appTrailer = len(appMagic) + 8 + sha256.Size
	appAlign   = 16
)

// App is the app in an executable.
type App struct {
	*io.SectionReader
	// Sum is the SHA-256 of the content, from when it was made.
	Sum [sha256.Size]byte
}

// FindApp returns the app in an executable of size bytes, or nil if it has none.
func FindApp(exe io.ReaderAt, size int64) (*App, error) {
	l, err := layoutOf(exe, size)
	if err != nil {
		return nil, err
	}
	tail := make([]byte, min(l.end, int64(appTrailer+appAlign)))
	if _, err := exe.ReadAt(tail, l.end-int64(len(tail))); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	i := bytes.LastIndex(tail, []byte(appMagic))
	if i < 0 || len(tail)-i < appTrailer || len(bytes.Trim(tail[i+appTrailer:], "\x00")) > 0 {
		return nil, nil
	}
	end := l.end - int64(len(tail)-i)
	n := binary.BigEndian.Uint64(tail[i+len(appMagic):])
	if n > uint64(end) {
		return nil, errors.New("the app in the executable is damaged")
	}
	app := &App{SectionReader: io.NewSectionReader(exe, end-int64(n), int64(n))}
	copy(app.Sum[:], tail[i+len(appMagic)+8:])
	return app, nil
}

// WriteApp writes to out a copy of the executable exe, of size bytes, that holds
// what app writes. out is empty.
func WriteApp(out *os.File, exe io.ReaderAt, size int64, app func(io.Writer) error) error {
	l, err := layoutOf(exe, size)
	if err != nil {
		return err
	}
	if old, err := FindApp(exe, size); err != nil {
		return err
	} else if old != nil {
		return errors.New("it holds an app already")
	}
	if l.end != size && l.format != layoutMachO {
		return errors.New("it is signed: sign the result instead")
	}
	seen := appSearch{want: []byte(appMagic)}
	if _, err := io.Copy(io.MultiWriter(out, &seen), io.NewSectionReader(exe, 0, l.end)); err != nil {
		return err
	}
	if !seen.found {
		return errors.New("it is no gophper, or one from before the build command")
	}
	sum := sha256.New()
	content := &appCount{w: io.MultiWriter(out, sum)}
	if err := app(content); err != nil {
		return err
	}
	trailer := binary.BigEndian.AppendUint64([]byte(appMagic), uint64(content.n))
	trailer = sum.Sum(trailer)
	for end := l.end + content.n + int64(len(trailer)); end%appAlign != 0; end++ {
		trailer = append(trailer, 0)
	}
	if _, err := out.Write(trailer); err != nil {
		return err
	}
	if l.format != layoutMachO {
		return nil
	}
	if err := l.macho.extend(out, l.end+content.n+int64(len(trailer))); err != nil {
		return fmt.Errorf("signing: %w", err)
	}
	return nil
}

// appCount counts what is written.
type appCount struct {
	w io.Writer
	n int64
}

func (c *appCount) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// appSearch looks for bytes in what is written.
type appSearch struct {
	want  []byte
	last  []byte // the end of what came before
	found bool
}

func (s *appSearch) Write(p []byte) (int, error) {
	if !s.found {
		joint := append(s.last, p[:min(len(p), len(s.want))]...)
		s.found = bytes.Contains(joint, s.want) || bytes.Contains(p, s.want)
		all := append(s.last, p...)
		s.last = bytes.Clone(all[max(0, len(all)-len(s.want)+1):])
	}
	return len(p), nil
}
