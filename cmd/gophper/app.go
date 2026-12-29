package main

import (
	"archive/zip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mpyw/gophper/cmd/gophper/internal/appfile"
)

// appBypass is the first argument that makes the executable of an app plain
// gophper. PHP_BINARY has it, and "licenses" is behind it. As a global option
// it does nothing, since php.exe on Windows gets it as one.
//
//declscope:shared // main.go
const appBypass = "gophper"

// appHeld tells whether the executable holds an app.
//
//declscope:shared // main.go
var appHeld bool

// appArgs returns the arguments to run instead of args where the executable
// holds an app, and unpacks it. Without an app they are args.
//
//declscope:shared // main.go
func appArgs(args []string) ([]string, error) {
	exe, err := phpBinaryExecutable()
	if err != nil {
		return args, nil // gophper has been deleted, say. It runs without.
	}
	f, err := os.Open(exe)
	if err != nil {
		return args, nil // An executable may be unreadable.
	}
	// Opened read-only, so closing it loses nothing.
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	app, err := appfile.FindApp(f, fi.Size())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", exe, err)
	}
	if app == nil {
		return args, nil
	}
	appHeld = true
	if len(args) > 1 && args[1] == "--"+appBypass {
		return args, nil
	}
	z, err := zip.NewReader(app, app.Size())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", exe, err)
	}
	command, err := appManifest(z)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", exe, err)
	}
	dir, err := appUnpack(z, command.Name+"-"+hex.EncodeToString(app.Sum[:8]))
	if err != nil {
		return nil, fmt.Errorf("unpacking the app: %w", err)
	}
	// A server's other commands, such as artisan migrate, start in the app.
	if command.Args[0] == "serve" && len(args) > 1 && args[1] == "php" {
		if cache := os.Getenv("GOPHPER_CACHE_DIR"); cache != "" {
			// It is relative to the directory that is about to change.
			if cache, err = filepath.Abs(cache); err != nil {
				return nil, err
			}
			if err := os.Setenv("GOPHPER_CACHE_DIR", cache); err != nil {
				return nil, err
			}
		}
		return args, os.Chdir(dir)
	}
	for _, i := range command.Paths {
		command.Args[i] = filepath.Join(dir, filepath.FromSlash(command.Args[i]))
	}
	return append(append([]string{args[0]}, command.Args...), args[1:]...), nil
}

func appManifest(z *zip.Reader) (buildCommand, error) {
	var c buildCommand
	b, err := fs.ReadFile(z, buildManifest)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if len(c.Args) == 0 || !filepath.IsLocal(c.Name) {
		return c, errors.New("a malformed " + buildManifest)
	}
	for _, i := range c.Paths {
		if i < 0 || i >= len(c.Args) {
			return c, errors.New("a malformed " + buildManifest)
		}
	}
	return c, nil
}

// appRename is a var so that a test can lose the race with another run.
var appRename = os.Rename

// appUnpack writes the files of an app to a directory of the cache, once for
// each build, and returns it. name differs for each.
func appUnpack(z *zip.Reader, name string) (string, error) {
	cache := os.Getenv("GOPHPER_CACHE_DIR")
	if cache == "" {
		cache = cacheDir()
	}
	base, err := phpBinaryBase(cache)
	if err != nil {
		return "", err
	}
	apps := filepath.Join(base, "apps")
	// Only for the user: an app may hold secrets.
	if err := os.MkdirAll(apps, 0o700); err != nil {
		return "", err
	}
	if apps, err = filepath.Abs(apps); err != nil {
		return "", err
	}
	if apps, err = filepath.EvalSymlinks(apps); err != nil {
		return "", err
	}
	dir := filepath.Join(apps, name)
	if appUnpacked(dir) {
		return dir, nil
	}
	tmp, err := os.MkdirTemp(apps, ".unpack-*")
	if err != nil {
		return "", err
	}
	if err := errors.Join(appExtract(z, tmp), os.Chmod(tmp, 0o755)); err != nil {
		return "", errors.Join(err, os.RemoveAll(tmp))
	}
	// The name appears with all files behind it.
	if err := appRename(tmp, dir); err != nil {
		if err := os.RemoveAll(tmp); err != nil {
			return "", err
		}
		// Another run was faster.
		if appUnpacked(dir) {
			return dir, nil
		}
		return "", err
	}
	return dir, nil
}

func appUnpacked(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir()
}

// appExtract writes the files below buildFiles to dir, and never outside.
func appExtract(z *zip.Reader, dir string) (err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	var links, dirs []*zip.File
	for _, f := range z.File {
		name, ok := strings.CutPrefix(f.Name, buildFiles)
		if name = strings.TrimSuffix(name, "/"); !ok || name == "" {
			continue
		}
		switch mode := f.Mode(); {
		case mode.IsDir():
			dirs = append(dirs, f)
			// Its own mode comes last, as it may forbid what goes in.
			err = root.MkdirAll(name, 0o700)
		case mode&fs.ModeSymlink != 0:
			links = append(links, f)
		default:
			err = appExtractFile(root, name, f)
		}
		if err != nil {
			return err
		}
	}
	for _, f := range links {
		if err := appExtractLink(root, strings.TrimPrefix(f.Name, buildFiles), f); err != nil {
			return err
		}
	}
	for _, f := range dirs {
		// The user keeps the right to write, or nothing could delete it.
		if err := root.Chmod(strings.TrimSuffix(strings.TrimPrefix(f.Name, buildFiles), "/"), f.Mode().Perm()|0o700); err != nil {
			return err
		}
	}
	return nil
}

func appExtractFile(root *os.Root, name string, f *zip.File) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	// The checksum is checked at the end of the content, not by Close.
	defer func() { _ = in.Close() }()
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		return errors.Join(err, out.Close())
	}
	if err := errors.Join(out.Chmod(f.Mode().Perm()|0o400), out.Close()); err != nil {
		return err
	}
	// opcache and HTTP caches tell versions of a file by its time.
	return root.Chtimes(name, f.Modified, f.Modified)
}

func appExtractLink(root *os.Root, name string, f *zip.File) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	// The checksum is checked at the end of the content, not by Close.
	defer func() { _ = in.Close() }()
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	target := string(b)
	err = root.Symlink(filepath.FromSlash(target), name)
	if err == nil || runtime.GOOS != "windows" {
		return err
	}
	// Windows lets only developers and administrators make links.
	from := filepath.Join(root.Name(), filepath.FromSlash(path.Join(path.Dir(name), target)))
	to := filepath.Join(root.Name(), filepath.FromSlash(name))
	fi, err := os.Stat(from)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil // It led nowhere before, too.
	case err != nil:
		return err
	case fi.IsDir():
		return os.CopyFS(to, os.DirFS(from))
	}
	return phpBinaryCopy(from, to)
}
