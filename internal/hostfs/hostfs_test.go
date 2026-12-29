package hostfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mpyw/gophper-wasm/php/base"
)

func openMounts(t *testing.T, m ...Mount) base.FS {
	t.Helper()
	f, err := Open(m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}

func mountRead(t *testing.T, f base.FS, name string) string {
	t.Helper()
	file, err := f.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return "error: " + err.Error()
	}
	defer func() { _ = file.Close() }()
	b, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A deeper mount is seen inside the one above it, a later one hides an
// earlier one, and a name that only starts like a mount is not in it.
func TestMountOrder(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "app2"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("host "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	one := fstest.MapFS{"a": {Data: []byte("one")}}
	two := fstest.MapFS{"a": {Data: []byte("two")}, "sub/b": {Data: []byte("b")}}
	f := openMounts(t, FS(one, "/app"), Dir(dir, "/", false), FS(two, "/app"))
	for name, want := range map[string]string{"a": "host a", "app/a": "two", "app/sub/b": "b", "app2": "host app2"} {
		if got := mountRead(t, f, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// A mount with nothing above it can still be reached: the way to it is
// made of directories.
func TestMountAbove(t *testing.T) {
	f := openMounts(t, FS(fstest.MapFS{"x": {}}, "/deep/er/app"))
	for _, name := range []string{".", "deep", "deep/", "deep/er", "deep/er/app"} {
		for op, stat := range map[string]func(string) (os.FileInfo, error){"stat": f.Stat, "lstat": f.Lstat} {
			if st, err := stat(name); err != nil || !st.IsDir() {
				t.Errorf("%s %s: %v, %v", op, name, st, err)
			}
		}
		if d, err := f.OpenFile(name, os.O_RDONLY, 0); err != nil {
			t.Errorf("open %s: %v", name, err)
		} else if err := d.Close(); err != nil {
			t.Error(err)
		}
	}
	for _, name := range []string{"de", "deep/x", "other"} {
		if _, err := f.Stat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := f.Mkdir("deep", 0o700); !errors.Is(err, fs.ErrExist) {
		t.Errorf("mkdir above a mount: %v", err)
	}
}

// Two mounts are two devices.
func TestMountRename(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(a, "f"), []byte("f"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := openMounts(t, Dir(a, "/a", false), Dir(b, "/b", false), FS(fstest.MapFS{"m": {}}, "/m"))
	if err := f.Rename("a/f", "b/f"); !errors.Is(err, syscall.EXDEV) {
		t.Errorf("across mounts: %v", err)
	}
	if err := f.Rename("a/f", "a/g"); err != nil {
		t.Error(err)
	}
	if got := mountRead(t, f, "a/g"); got != "f" {
		t.Errorf("renamed: %q", got)
	}
	if err := f.Rename("m/m", "m/n"); !errors.Is(err, syscall.EROFS) {
		t.Errorf("in an io/fs mount: %v", err)
	}
}

// Nothing in a read-only mount changes, through a name or an open file.
func TestMountReadOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := openMounts(t, Dir(dir, "/ro", true))
	now := time.Now()
	for op, err := range map[string]error{
		"mkdir":    f.Mkdir("ro/d", 0o700),
		"chmod":    f.Chmod("ro/f", 0o777),
		"chown":    f.Chown("ro/f", 0, 0),
		"lchown":   f.Lchown("ro/f", 0, 0),
		"chtimes":  f.Chtimes("ro/f", now, now),
		"lchtimes": f.Lchtimes("ro/f", now, now),
		"unlink":   f.Unlink("ro/f"),
		"rmdir":    f.Rmdir("ro/f"),
		"rename":   f.Rename("ro/f", "ro/g"),
		"symlink":  f.Symlink("f", "ro/s"),
		"link":     f.Link("ro/f", "ro/l"),
	} {
		if !errors.Is(err, syscall.EROFS) {
			t.Errorf("%s: %v", op, err)
		}
	}
	for _, flag := range []int{os.O_WRONLY, os.O_RDWR, os.O_CREATE, os.O_TRUNC, os.O_APPEND} {
		if _, err := f.OpenFile("ro/f", flag, 0o600); !errors.Is(err, syscall.EROFS) {
			t.Errorf("open with %#x: %v", flag, err)
		}
	}
	file, err := f.OpenFile("ro/f", os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := errors.Join(file.Chmod(0o777), file.Chown(0, 0)); !errors.Is(err, syscall.EROFS) {
		t.Errorf("through the file: %v", err)
	}
	if _, err := file.Write([]byte("x")); err == nil {
		t.Error("wrote to it")
	}
	if got := mountRead(t, f, "ro/f"); got != "kept" {
		t.Errorf("it is %q now", got)
	}
}

// A symbolic link does not lead out of a mount.
func TestMountEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege")
	}
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	f := openMounts(t, Dir(dir, "/app", false))
	if got := mountRead(t, f, "app/out"); got == "secret" {
		t.Error("read a file outside the mount")
	}
}

// TestDirSymlinks follows links that stay in the mount, wherever they are in
// a path, and none that leave it.
func TestDirSymlinks(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "mount")
	for _, d := range []string{"mount/real/deep", "outside"} {
		if err := os.MkdirAll(filepath.Join(top, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{"mount/real/deep/f": "inside", "outside/f": "secret"} {
		if err := os.WriteFile(filepath.Join(top, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"dir": "real", "real/file": "deep/f", "up": filepath.Join("..", "outside"),
		"abs": filepath.Join(top, "outside"), "secret": filepath.Join("..", "outside", "f"), "gone": "nothing",
	} {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(link))); err != nil {
			t.Skip(err) // Windows without the privilege
		}
	}
	f := openMounts(t, Dir(dir, "/m", false))
	for _, name := range []string{"m/real/deep/f", "m/dir/deep/f", "m/real/file", "m/dir/file"} {
		if got := mountRead(t, f, name); got != "inside" {
			t.Errorf("%s: %q", name, got)
		}
		if st, err := f.Stat(name); err != nil || !st.Mode().IsRegular() || st.Size() != 6 || st.Name() != filepath.Base(name) {
			t.Errorf("stat %s: %v, %v", name, st, err)
		}
	}
	for _, name := range []string{"m/up/f", "m/abs/f", "m/secret"} {
		if got := mountRead(t, f, name); got == "secret" {
			t.Errorf("%s leads out of the mount", name)
		}
		if _, err := f.Stat(name); err == nil {
			t.Errorf("stat %s leads out of the mount", name)
		}
	}
	if _, err := f.Lstat("m/up/f"); err == nil {
		t.Error("lstat leads out of the mount")
	}
	for _, name := range []string{"m/dir", "m/secret", "m/gone", "m/dir/file"} {
		if st, err := f.Lstat(name); err != nil || st.Mode()&fs.ModeSymlink == 0 {
			t.Errorf("lstat %s: %v, %v", name, st, err)
		}
	}
	for _, name := range []string{"m/gone", "m/real/nothing"} {
		if _, err := f.Stat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat %s: %v", name, err)
		}
	}
	if directNoFollow != 0 {
		if o, err := f.OpenFile("m/real/file", os.O_RDONLY|directNoFollow, 0); err == nil {
			t.Error("O_NOFOLLOW opened a link")
			_ = o.Close()
		}
	}
}

// TestDirStat gives what the os package does.
func TestDirStat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	if err := os.WriteFile(path, []byte("data"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640|fs.ModeSetuid|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o750); err != nil {
		t.Fatal(err)
	}
	f := openMounts(t, Dir(dir, "/m", false))
	for _, name := range []string{"f", "d"} {
		want, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		for op, stat := range map[string]func(string) (os.FileInfo, error){"stat": f.Stat, "lstat": f.Lstat} {
			got, err := stat("m/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if got.Name() != want.Name() || got.Mode() != want.Mode() || got.IsDir() != want.IsDir() || !got.ModTime().Equal(want.ModTime()) ||
				!want.IsDir() && got.Size() != want.Size() {
				t.Errorf("%s %s: %v, want %v", op, name, got, want)
			}
			// PHP reads the inode, the owner and the times from it.
			if runtime.GOOS != "windows" && !reflect.DeepEqual(got.Sys(), want.Sys()) {
				t.Errorf("%s %s: %+v, want %+v", op, name, got.Sys(), want.Sys())
			}
		}
	}
	if st, err := f.Stat("m"); err != nil || !st.IsDir() {
		t.Errorf("the mount itself: %v, %v", st, err)
	}
	// Windows reads "f:s" as a stream of f, and has other names for a file.
	for _, name := range []string{"m/nothing", "m/f:s", "m/f\\..\\..\\x", "m/d/nothing"} {
		if _, err := f.Stat(name); err == nil {
			t.Errorf("%s exists", name)
		}
	}
	if _, err := f.Stat("m/f/x"); err == nil {
		t.Error("a file has a child")
	}
}

// BenchmarkDirOpen opens a file as deep as Composer's vendor/ has them.
func BenchmarkDirOpen(b *testing.B) {
	dir, name := b.TempDir(), "vendor/laravel/framework/src/Illuminate/Foundation/Http/Kernel.php"
	host := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(host), 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(host, []byte("<?php"), 0o600); err != nil {
		b.Fatal(err)
	}
	f, err := Open([]Mount{Dir(dir, "/app", false)})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for name, open := range map[string]func() (io.Closer, error){
		"mount": func() (io.Closer, error) { return f.OpenFile("app/"+name, os.O_RDONLY, 0) },
		"os":    func() (io.Closer, error) { return os.Open(host) },
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				o, err := open()
				if err != nil {
					b.Fatal(err)
				}
				if err := o.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestReadlinkOfNoLink checks what realpath() takes for "not a link". Windows
// has another error for it.
func TestReadlinkOfNoLink(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := openMounts(t, Dir(dir, "/w/deep", false))
	for name, want := range map[string]error{
		"w": syscall.EINVAL, "w/deep": syscall.EINVAL, "w/deep/file": syscall.EINVAL,
		"w/deep/none": fs.ErrNotExist, "none": fs.ErrNotExist,
	} {
		if _, err := f.Readlink(name); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
}
