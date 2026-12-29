//declscope:namespace main

package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestBuildParse(t *testing.T) {
	dir := t.TempDir()
	for _, err := range []error{
		os.Mkdir(filepath.Join(dir, "public"), 0o755),
		os.WriteFile(filepath.Join(dir, "a.php"), nil, 0o644),
		os.WriteFile(filepath.Join(dir, "php.ini"), nil, 0o644),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		args, want []string
		paths      []int
	}{
		{[]string{"php", "a.php"}, []string{"php", "a.php"}, []int{1}},
		{[]string{"--", "php", "-n", "-dx=1", "-d", "a.php", "./a.php", "-c"}, []string{"php", "-n", "-dx=1", "-d", "a.php", "./a.php", "-c"}, []int{5}},
		{[]string{"serve"}, []string{"serve", "--root", ".", "--mount", "."}, []int{2, 4}},
		{[]string{"serve", "-r", "public", "--mount=.:ro"}, []string{"serve", "-r", "public", "--mount", ".:ro"}, []int{2, 4}},
		{[]string{"serve", "-c", "php.ini", "--no-static", "-e", "A=b=c"}, []string{"serve", "-c", "php.ini", "--no-static", "-e", "A=b=c", "--root", ".", "--mount", "."}, []int{2, 7, 9}},
		{[]string{"serve", "--define=a=b"}, []string{"serve", "--define=a=b", "--root", ".", "--mount", "."}, []int{3, 5}},
		{[]string{"serve", "--listen", "-r", "--mount", "public"}, []string{"serve", "--listen", "-r", "--mount", "public", "--root", "."}, []int{4, 6}},
		{[]string{"serve", "--no-static=false"}, []string{"serve", "--no-static=false", "--root", ".", "--mount", "."}, []int{3, 5}},
	} {
		c, err := buildParse(dir, tt.args)
		if err != nil || !slices.Equal(c.Args, tt.want) || !reflect.DeepEqual(c.Paths, tt.paths) {
			t.Errorf("%q: %q %v, %v, want %q %v", tt.args, c.Args, c.Paths, err, tt.want, tt.paths)
		}
	}
}

// TestAppManifest reads archives that gophper build does not write.
func TestAppManifest(t *testing.T) {
	for _, manifest := range []string{"", "{", "{}", `{"name":"../x","args":["php"]}`, `{"name":"x","args":["php"],"paths":[1]}`, `{"name":"x","args":["php"],"paths":[-1]}`} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		if manifest != "" {
			f, err := z.Create(buildManifest)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte(manifest)); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := appManifest(r); err == nil {
			t.Errorf("%q: no error", manifest)
		}
	}
}

// TestAppExtractOutside refuses names that lead out of the directory.
func TestAppExtractOutside(t *testing.T) {
	for _, name := range []string{"../x", "a/../../x"} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		f, err := z.Create(buildFiles + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
			t.Fatal(err)
		}
		parent := t.TempDir()
		dir := filepath.Join(parent, "in")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := appExtract(r, dir); err == nil {
			t.Errorf("%s: no error", name)
		}
		if appUnpacked(filepath.Join(parent, "x")) {
			t.Errorf("%s was written", name)
		}
	}
}
