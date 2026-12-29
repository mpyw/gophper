package appfile

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// appWritten returns a copy of exe with content as its app.
func appWritten(t *testing.T, exe []byte, content string) (string, error) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "out.exe"))
	if err != nil {
		t.Fatal(err)
	}
	err = WriteApp(f, bytes.NewReader(exe), int64(len(exe)), func(w io.Writer) error {
		// In parts, as an archive comes.
		for part := range strings.SplitAfterSeq(content, "\n") {
			if _, err := io.WriteString(w, part); err != nil {
				return err
			}
		}
		return nil
	})
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	return f.Name(), err
}

// appFound returns the app of the executable b, or "none".
func appFound(t *testing.T, b []byte) string {
	t.Helper()
	app, err := FindApp(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	if app == nil {
		return "none"
	}
	content, err := io.ReadAll(app)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func appRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestAppOfThisExecutable puts apps into the test binary, which then still
// runs. It has the magic in its code, as gophper does.
func TestAppOfThisExecutable(t *testing.T) {
	name, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe := appRead(t, name)
	if got := appFound(t, exe); got != "none" {
		t.Fatalf("an app before there was one: %q", got)
	}
	// Each length has another padding.
	for n := range 20 {
		content := "line\n" + strings.Repeat("x", n)
		out, err := appWritten(t, exe, content)
		if err != nil {
			t.Fatal(err)
		}
		if got := appFound(t, appRead(t, out)); got != content {
			t.Fatalf("%d bytes: got %q", n, got)
		}
		if n > 0 {
			continue
		}
		if err := os.Chmod(out, 0o755); err != nil {
			t.Fatal(err)
		}
		if b, err := exec.Command(out, "-test.run=^$").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
		if runtime.GOOS == "darwin" {
			appSigned(t, out, content)
		}
		again := appRead(t, out)
		if _, err := appWritten(t, again, "second"); err == nil || !strings.Contains(err.Error(), "an app already") {
			t.Errorf("a second app: %v", err)
		}
	}
}

// appSigned checks the signature, and that the app survives another one.
func appSigned(t *testing.T, name, content string) {
	t.Helper()
	for _, args := range [][]string{{"--verify", "--strict"}, {"--force", "--sign", "-"}, {"--verify", "--strict"}} {
		if b, err := exec.Command("codesign", append(args, name)...).CombinedOutput(); err != nil {
			t.Fatalf("codesign %v: %v\n%s", args, err, b)
		}
	}
	if got := appFound(t, appRead(t, name)); got != content {
		t.Errorf("signed again: %q", got)
	}
	if b, err := exec.Command(name, "-test.run=^$").CombinedOutput(); err != nil {
		t.Errorf("signed again: %v\n%s", err, b)
	}
}

func appELF() []byte { return append([]byte("\x7fELF"+strings.Repeat("\x00", 80)), appMagic...) }

// appPE is as much of an executable for Windows as there is to read.
func appPE(magic uint16) []byte {
	b := make([]byte, 512)
	copy(b, "MZ")
	le := binary.LittleEndian
	le.PutUint32(b[60:], 128)
	copy(b[128:], "PE\x00\x00")
	le.PutUint16(b[128+24:], magic)
	le.PutUint32(b[appPEDirectories(magic)-4:], 16)
	return append(b, appMagic...)
}

func appPEDirectories(magic uint16) int {
	if magic == 0x20b {
		return 128 + 24 + 112
	}
	return 128 + 24 + 96
}

func TestAppFormats(t *testing.T) {
	for name, exe := range map[string][]byte{"ELF": appELF(), "PE32": appPE(0x10b), "PE32+": appPE(0x20b)} {
		out, err := appWritten(t, exe, "content")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := appFound(t, appRead(t, out)); got != "content" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// TestAppSignedForWindows adds a table of certificates, as signtool does.
func TestAppSignedForWindows(t *testing.T) {
	for _, magic := range []uint16{0x10b, 0x20b} {
		out, err := appWritten(t, appPE(magic), "content")
		if err != nil {
			t.Fatal(err)
		}
		b := appRead(t, out)
		at := appPEDirectories(magic) + 4*8
		binary.LittleEndian.PutUint32(b[at:], uint32(len(b)))
		binary.LittleEndian.PutUint32(b[at+4:], 100)
		b = append(b, bytes.Repeat([]byte{7}, 100)...)
		if got := appFound(t, b); got != "content" {
			t.Errorf("%#x: %q", magic, got)
		}
		signed := appPE(magic)
		binary.LittleEndian.PutUint32(signed[at:], uint32(len(signed)))
		binary.LittleEndian.PutUint32(signed[at+4:], 4)
		if _, err := appWritten(t, append(signed, 1, 2, 3, 4), "content"); err == nil || !strings.Contains(err.Error(), "signed") {
			t.Errorf("%#x: a signed gophper: %v", magic, err)
		}
	}
}

func TestAppErrors(t *testing.T) {
	short := appPE(0x20b)
	binary.LittleEndian.PutUint32(short[appPEDirectories(0x20b)+4*8:], 1<<30)
	binary.LittleEndian.PutUint32(short[appPEDirectories(0x20b)+4*8+4:], 1)
	far := appPE(0x20b)
	binary.LittleEndian.PutUint32(far[60:], 1<<20)
	macho := make([]byte, 64)
	binary.LittleEndian.PutUint32(macho, machOMagic)
	commands := bytes.Clone(macho)
	binary.LittleEndian.PutUint32(commands[16:], 1)
	binary.LittleEndian.PutUint32(commands[20:], 32)
	binary.LittleEndian.PutUint32(commands[36:], 1<<30)
	damaged := binary.BigEndian.AppendUint64(append(appELF(), appMagic...), 1<<40)
	damaged = append(damaged, make([]byte, 32)...)
	for name, tt := range map[string]struct {
		exe  []byte
		want string
	}{
		"empty":                     {nil, "no executable"},
		"a script":                  {[]byte("#!/bin/sh\n" + strings.Repeat("#", 100)), "no executable"},
		"another program":           {[]byte("\x7fELF" + strings.Repeat("x", 100)), "no gophper"},
		"certificates past the end": {short, "malformed"},
		"no header for Windows":     {far, "malformed"},
		"no segments":               {macho, "malformed"},
		"a load command too long":   {commands, "malformed"},
		"a length past the start":   {damaged, "damaged"},
	} {
		if _, err := appWritten(t, tt.exe, "content"); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", name, err, tt.want)
		}
	}
	out, err := appWritten(t, appELF(), "content")
	if err != nil {
		t.Fatal(err)
	}
	if got := appFound(t, append(appRead(t, out), "more"...)); got != "none" {
		t.Errorf("with bytes after it: %q", got)
	}
}

// TestAppSearch finds bytes across the borders of writes.
func TestAppSearch(t *testing.T) {
	text := "....needle...."
	for size := 1; size <= len(text); size++ {
		s := appSearch{want: []byte("needle")}
		for at := 0; at < len(text); at += size {
			if n, err := s.Write([]byte(text[at:min(at+size, len(text))])); err != nil || n == 0 {
				t.Fatal(n, err)
			}
		}
		if !s.found {
			t.Errorf("not found in writes of %d bytes", size)
		}
	}
	s := appSearch{want: []byte("needle")}
	for _, part := range []string{"need", "xle", "nee", "", "d", "l"} {
		_, _ = s.Write([]byte(part)) // It never fails.
	}
	if s.found {
		t.Error("found what is not there")
	}
}
