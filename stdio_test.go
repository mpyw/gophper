package gophper_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mpyw/gophper"
)

// PHP tells a file, a pipe and a device apart by fstat, and seeks only in
// the first.
func TestStandardStreams(t *testing.T) {
	const script = `
		foreach ([STDIN, fopen("php://stdin", "r"), fopen("php://fd/0", "r")] as $f) {
			$s = fstat($f);
			printf("%o %s %s\n", $s["mode"] & 0170000, json_encode(stream_get_meta_data($f)["seekable"]), json_encode(@fseek($f, 2)));
		}
		echo fgets(STDIN);
		if (@rewind(STDIN)) echo fgets(STDIN), ftell(STDIN), "\n";
	`
	dir := t.TempDir()
	name := filepath.Join(dir, "in")
	if err := os.WriteFile(name, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := newTestEngine(t)
	pipe := strings.Repeat("10000 false -1\n", 3) + "one\n"
	for _, tt := range []struct {
		name string
		open func() (io.Reader, error)
		want string
	}{
		{"file", func() (io.Reader, error) { return os.Open(name) }, strings.Repeat("100000 true 0\n", 3) + "e\none\n4\n"},
		{"pipe", func() (io.Reader, error) {
			r, w, err := os.Pipe()
			if err == nil {
				_, err = io.WriteString(w, "one\ntwo\n")
				_ = w.Close()
			}
			return r, err
		}, pipe},
		{"reader", func() (io.Reader, error) { return strings.NewReader("one\ntwo\n"), nil }, pipe},
		{"device", func() (io.Reader, error) { return os.Open(os.DevNull) }, strings.Repeat("20000 false -1\n", 3)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in, err := tt.open()
			if err != nil {
				t.Fatal(err)
			}
			if c, ok := in.(io.Closer); ok {
				defer func() { _ = c.Close() }()
			}
			var out bytes.Buffer
			code, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", script}, Stdin: in, Stdout: &out, Stderr: &out})
			if err != nil || code != 0 || out.String() != tt.want {
				t.Errorf("exit %d, %v\n%s\nwant\n%s", code, err, &out, tt.want)
			}
		})
	}
	// PHPUnit reads what its own standard output has. A pipe for output has
	// nothing, and does not wait for it.
	t.Run("read of an output", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err = e.RunCLI(ctx, gophper.Options{Args: []string{"-r", `foreach ([STDOUT, STDERR, fopen('php://stdout', 'r')] as $f) echo json_encode(@fread($f, 1)), json_encode(@stream_get_contents($f)), ' ';`}, Stdout: w, Stderr: io.Discard})
		_ = w.Close()
		out, readErr := io.ReadAll(r)
		if want := `false"" false"" false"" `; err != nil || readErr != nil || string(out) != want {
			t.Errorf("%s, %v, %v, want %s", out, err, readErr, want)
		}
	})
	t.Run("output", func(t *testing.T) {
		f, err := os.Create(filepath.Join(dir, "out"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		var stderr bytes.Buffer
		code, err := e.RunCLI(context.Background(), gophper.Options{Args: []string{"-r", `
			echo "hello";
			$f = fopen("php://stdout", "w");
			fprintf(STDERR, "%o %d %s", fstat($f)["mode"], ftell($f), json_encode(fseek($f, 1)));
			fwrite($f, "a");
		`}, Stdout: f, Stderr: &stderr})
		if err != nil || code != 0 {
			t.Fatalf("exit %d, %v", code, err)
		}
		want := "100666 5 0"
		if runtime.GOOS != "windows" {
			st, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			want = fmt.Sprintf("100%o 5 0", st.Mode().Perm())
		}
		if stderr.String() != want {
			t.Errorf("%s, want %s", &stderr, want)
		}
		if b, err := os.ReadFile(f.Name()); err != nil || string(b) != "hallo" {
			t.Errorf("%s, %v", b, err)
		}
	})
}
