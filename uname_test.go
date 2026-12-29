package gophper_test

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// PHP says that it runs on the host's system, as packages look for one.
func TestOperatingSystem(t *testing.T) {
	want := []string{"WASI", "Unknown", "WASI", "wasm32"}
	if runtime.GOOS != "windows" {
		for i, flag := range []string{"-s", "", "-s", "-m"} {
			if flag == "" {
				continue
			}
			out, err := exec.Command("uname", flag).Output()
			if err != nil {
				t.Skip(err)
			}
			want[i] = strings.TrimSpace(string(out))
		}
		want[1] = map[string]string{"linux": "Linux", "darwin": "Darwin", "freebsd": "BSD"}[runtime.GOOS]
	}
	out, _ := runPHP(t, `echo PHP_OS, '|', PHP_OS_FAMILY, '|', php_uname('s'), '|', posix_uname()['machine'];
		if (php_uname() !== implode(' ', array_map('php_uname', ['s', 'n', 'r', 'v', 'm']))) echo php_uname();
		if (DIRECTORY_SEPARATOR !== '/' || PATH_SEPARATOR !== ':') echo 'separators';`)
	if got := strings.Join(want, "|"); out != got {
		t.Errorf("%s, want %s", out, got)
	}
}
