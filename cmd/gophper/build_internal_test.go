//declscope:namespace build

package main

import (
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
