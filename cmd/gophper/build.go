package main

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/mpyw/gophper/cmd/gophper/internal/appfile"
)

// buildManifest is the entry of an app's archive that says how to run it.
// The app's files are the entries below buildFiles.
const (
	//declscope:shared // app.go
	buildManifest = "gophper.json"
	//declscope:shared // app.go
	buildFiles = "app/"
)

// buildCommand is how an app runs, which buildManifest has as JSON.
//
//declscope:shared // app.go
type buildCommand struct {
	// Name is that of the executable, for the directory of the files.
	Name string `json:"name"`
	// Args are the arguments of gophper.
	Args []string `json:"args"`
	// Paths are the indexes of those that are paths in the app.
	Paths []int `json:"paths"`
}

// buildSubcommand is "gophper build".
//
//declscope:shared // main.go
func buildSubcommand() *cli.Command {
	one := 1
	return &cli.Command{
		Name:      "build",
		Usage:     "make one executable of a PHP app and gophper",
		ArgsUsage: "DIR php [-d KEY=VALUE] SCRIPT [args...] | DIR serve [options]",
		Description: "The executable needs neither PHP nor gophper. Its arguments go to the script,\n" +
			"or are more options of serve. A path after DIR is relative to DIR.\n\n" +
			"   gophper build -o tool ./tool php bin/console\n" +
			"   gophper build -o site ./site serve --root public",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:     "output",
				Aliases:  []string{"o"},
				Usage:    "the executable to write",
				Required: true,
			},
			&cli.StringSliceFlag{
				Name:  "exclude",
				Usage: "leave out files: a name such as node_modules, or a path such as storage/logs/*; with wildcards (repeatable; .git is always left out)",
			},
			&cli.StringFlag{
				Name:  "gophper",
				Usage: "the gophper to build on, such as one for another system (default: this one)",
			},
		},
		// The options after DIR belong to the app.
		StopOnNthArg: &one,
		Action:       buildAction,
	}
}

func buildAction(_ context.Context, cmd *cli.Command) error {
	args := cmd.Args().Slice()
	if len(args) == 0 {
		return errors.New("build: which directory? See gophper build --help")
	}
	dir, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	// A link to the directory is no reason to pack a link.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	output, err := filepath.Abs(cmd.String("output"))
	if err != nil {
		return err
	}
	command, err := buildParse(dir, args[1:])
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}
	command.Name = strings.TrimSuffix(filepath.Base(output), ".exe")
	exclude := append([]string{".git"}, cmd.StringSlice("exclude")...)
	for _, pattern := range exclude {
		if _, err := path.Match(pattern, ""); err != nil {
			return fmt.Errorf("--exclude %s: %w", pattern, err)
		}
	}
	base := cmd.String("gophper")
	if base == "" {
		if base, err = phpBinaryExecutable(); err != nil {
			return err
		}
	}
	p := &buildPack{dir: dir, exclude: exclude}
	size, err := buildWrite(output, base, func(w io.Writer, own ...os.FileInfo) error {
		p.own = own
		return p.write(w, command)
	})
	if err != nil {
		return err
	}
	logf(cmd.Root().ErrWriter, "gophper: %s has %d files of %s (%d MiB)\n", cmd.String("output"), p.files, args[0], size>>20)
	return nil
}

// buildParse reads the command of an app: what comes after DIR.
func buildParse(dir string, args []string) (buildCommand, error) {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return buildCommand{}, errors.New("how does it run? Add php SCRIPT or serve after the directory")
	}
	c := buildCommand{Args: slices.Clone(args)}
	var err error
	switch args[0] {
	case "php":
		err = c.parsePHP(dir)
	case "serve":
		err = c.parseServe(dir)
	case "fcgi":
		err = errors.New("a web server needs the app's files too, so fcgi has no use for one executable: use serve")
	default:
		err = fmt.Errorf("%q: want php or serve", args[0])
	}
	return c, err
}

// parsePHP finds the script after PHP's own options.
func (c *buildCommand) parsePHP(dir string) error {
	for i := 1; i < len(c.Args); i++ {
		a := c.Args[i]
		switch {
		case a == "-n":
		case a == "-d":
			i++
		case a == "-c":
			i++
			if err := c.path(dir, i); err != nil {
				return err
			}
		case strings.HasPrefix(a, "-d"):
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("php %s: before the script, only -c FILE, -d KEY=VALUE and -n work", a)
		default:
			return c.path(dir, i)
		}
	}
	return errors.New("php needs a script")
}

// parseServe checks the options, and finds those with a path in the app.
func (c *buildCommand) parseServe(dir string) error {
	check := &cli.Command{
		Name:           "serve",
		Flags:          append(serveFlags(), serverFlags()...),
		Writer:         io.Discard,
		ErrWriter:      io.Discard,
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		HideHelp:       true,
		Action: func(_ context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() > 0 {
				return fmt.Errorf("serve takes no %q", cmd.Args().First())
			}
			return nil
		},
	}
	if err := check.Run(context.Background(), c.Args); err != nil {
		return err
	}
	var root, mount bool
	given := c.Args[1:]
	c.Args = []string{"serve"}
	for i := 0; i < len(given); i++ {
		name, value, inline := strings.Cut(given[i], "=")
		var known bool
		switch name {
		case "--root", "-root", "-r", "--r":
			known, root = true, true
		case "--mount", "-mount":
			known, mount = true, true
		case "--php-ini", "-php-ini", "-c", "--c":
			known = true
		}
		if !known {
			c.Args = append(c.Args, given[i])
			// Its value may look like one of the options above.
			if !inline && i+1 < len(given) && buildTakesValue(check, name) {
				i++
				c.Args = append(c.Args, given[i])
			}
			continue
		}
		// The parser has made sure that a value follows.
		if !inline {
			i++
			value = given[i]
		}
		c.Args = append(c.Args, name, value)
		if err := c.path(dir, len(c.Args)-1); err != nil {
			return err
		}
	}
	for _, option := range []struct {
		name string
		set  bool
	}{{"--root", root}, {"--mount", mount}} {
		if !option.set {
			c.Args = append(c.Args, option.name, ".")
			c.Paths = append(c.Paths, len(c.Args)-1)
		}
	}
	return nil
}

// buildTakesValue tells whether the option of cmd has a value after it.
func buildTakesValue(cmd *cli.Command, option string) bool {
	for _, f := range cmd.Flags {
		if slices.Contains(f.Names(), strings.TrimLeft(option, "-")) {
			_, isBool := f.(*cli.BoolFlag)
			return !isBool
		}
	}
	return false
}

// path takes argument i for a path in the app, which has to be there.
func (c *buildCommand) path(dir string, i int) error {
	if i >= len(c.Args) {
		return fmt.Errorf("%s needs a value", c.Args[len(c.Args)-1])
	}
	name, _ := strings.CutSuffix(filepath.ToSlash(c.Args[i]), ":ro")
	if !filepath.IsLocal(filepath.FromSlash(name)) {
		return fmt.Errorf("%s: want a path in the directory", c.Args[i])
	}
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		return err
	}
	c.Args[i] = filepath.ToSlash(c.Args[i])
	c.Paths = append(c.Paths, i)
	return nil
}

// buildWrite writes the executable under a temporary name first. The system
// may run the one that is there, and macOS remembers its signature. app gets
// both files, as they may be in the directory of the app.
func buildWrite(output, base string, app func(w io.Writer, own ...os.FileInfo) error) (size int64, err error) {
	var own []os.FileInfo
	if fi, err := os.Stat(output); err == nil {
		if fi.IsDir() {
			return 0, fmt.Errorf("%s: is a directory", output)
		}
		own = append(own, fi)
	}
	exe, err := os.Open(base)
	if err != nil {
		return 0, err
	}
	// Opened read-only, so closing it loses nothing.
	defer func() { _ = exe.Close() }()
	fi, err := exe.Stat()
	if err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(output), ".gophper-build-*")
	if err != nil {
		return 0, err
	}
	// After the rename the name is gone, and a failed removal leaves only
	// a stray temporary file.
	defer func() { _ = os.Remove(tmp.Name()) }()
	made, err := tmp.Stat()
	if err != nil {
		return 0, errors.Join(err, tmp.Close())
	}
	own = append(own, made)
	if err := appfile.WriteApp(tmp, exe, fi.Size(), func(w io.Writer) error { return app(w, own...) }); err != nil {
		return 0, errors.Join(fmt.Errorf("%s: %w", base, err), tmp.Close())
	}
	if fi, err = tmp.Stat(); err != nil {
		return 0, errors.Join(err, tmp.Close())
	}
	if err := errors.Join(tmp.Chmod(0o755), tmp.Close()); err != nil {
		return 0, err
	}
	return fi.Size(), os.Rename(tmp.Name(), output)
}

// buildPack writes the archive of an app.
type buildPack struct {
	dir     string
	exclude []string
	// own are the executable from the last time and the one in the making.
	// Their paths would not do: one may lead through a symbolic link.
	own   []os.FileInfo
	files int
}

func (p *buildPack) write(w io.Writer, command buildCommand) error {
	z := zip.NewWriter(w)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.BestCompression)
	})
	manifest, err := json.Marshal(command)
	if err != nil {
		return err
	}
	f, err := z.Create(buildManifest)
	if err != nil {
		return err
	}
	if _, err := f.Write(manifest); err != nil {
		return err
	}
	if err := filepath.WalkDir(p.dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return p.add(z, name, d)
	}); err != nil {
		return err
	}
	return z.Close()
}

// add writes one file, directory or symbolic link.
func (p *buildPack) add(z *zip.Writer, name string, d fs.DirEntry) error {
	rel, err := filepath.Rel(p.dir, name)
	if err != nil || rel == "." {
		return err
	}
	rel = filepath.ToSlash(rel)
	if p.excluded(rel) {
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	fi, err := d.Info()
	if err != nil {
		return err
	}
	if slices.ContainsFunc(p.own, func(own os.FileInfo) bool { return os.SameFile(own, fi) }) {
		return nil
	}
	h, err := zip.FileInfoHeader(fi)
	if err != nil {
		return err
	}
	h.Name = buildFiles + rel
	switch mode := fi.Mode(); {
	case mode.IsDir():
		h.Name += "/"
		_, err := z.CreateHeader(h)
		return err
	case mode&fs.ModeSymlink != 0:
		target, err := p.link(name, rel)
		if err != nil {
			return err
		}
		f, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		p.files++
		_, err = io.WriteString(f, target)
		return err
	case !mode.IsRegular():
		return fmt.Errorf("%s: neither a file, a directory nor a link: leave it out with --exclude %s", name, rel)
	}
	h.Method = zip.Deflate
	in, err := os.Open(name)
	if err != nil {
		return err
	}
	// Opened read-only, so closing it loses nothing.
	defer func() { _ = in.Close() }()
	f, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	p.files++
	_, err = io.Copy(f, in)
	return err
}

// excluded matches a pattern without a slash against the last name of rel,
// and any other against all of it.
func (p *buildPack) excluded(rel string) bool {
	return slices.ContainsFunc(p.exclude, func(pattern string) bool {
		pattern = strings.Trim(filepath.ToSlash(pattern), "/")
		name := rel
		if !strings.Contains(pattern, "/") {
			name = path.Base(rel)
		}
		// buildAction has checked the patterns.
		ok, _ := path.Match(pattern, name)
		return ok
	})
}

// link returns where a symbolic link points, relative to it, as an absolute
// one such as Laravel's public/storage would name this machine.
func (p *buildPack) link(name, rel string) (string, error) {
	target, err := os.Readlink(name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(name), target)
	} else if parent, err := filepath.EvalSymlinks(filepath.Dir(target)); err == nil {
		// p.dir has no links before it either.
		target = filepath.Join(parent, filepath.Base(target))
	}
	if in, err := filepath.Rel(p.dir, target); err != nil || !filepath.IsLocal(in) {
		return "", fmt.Errorf("%s: a link out of the directory, to %s: leave it out with --exclude %s", name, target, rel)
	}
	target, err = filepath.Rel(filepath.Dir(name), target)
	return filepath.ToSlash(target), err
}
