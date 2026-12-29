package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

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
