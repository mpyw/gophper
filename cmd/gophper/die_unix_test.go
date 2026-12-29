//go:build unix

//declscope:namespace cli

package main_test

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestCLIDiesOfSignal checks that a parent sees gophper php end as native
// php does: by the signal, and not with an exit code.
func TestCLIDiesOfSignal(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		send       syscall.Signal // From outside, once PHP printed a line.
		want       syscall.Signal // 0 for an exit code.
		exit       int
	}{
		{"SIGKILL to itself", `posix_kill(getmypid(), SIGKILL);`, 0, syscall.SIGKILL, 0},
		{"SIGTERM to itself", `posix_kill(getmypid(), SIGTERM); sleep(10);`, 0, syscall.SIGTERM, 0},
		{"SIGUSR1 to itself", `posix_kill(getmypid(), SIGUSR1); sleep(10);`, 0, syscall.SIGUSR1, 0},
		{"SIGTERM from outside", `echo "ready\n"; sleep(10);`, syscall.SIGTERM, syscall.SIGTERM, 0},
		{"SIGINT from outside", `echo "ready\n"; sleep(10);`, syscall.SIGINT, syscall.SIGINT, 0},
		{"SIGHUP from outside", `echo "ready\n"; sleep(10);`, syscall.SIGHUP, syscall.SIGHUP, 0},
		{"SIGALRM from outside", `echo "ready\n"; sleep(10);`, syscall.SIGALRM, syscall.SIGALRM, 0},
		{"SIGWINCH handled", `pcntl_async_signals(true); pcntl_signal(SIGWINCH, function () { exit(4); }); echo "ready\n"; sleep(10);`, syscall.SIGWINCH, 0, 4},
		{"SIGCHLD of a child, blocked", `pcntl_sigprocmask(SIG_BLOCK, [SIGCHLD]); if (!($p = pcntl_fork())) exit(3); pcntl_sigwaitinfo([SIGCHLD], $i); exit($i['status']);`, 0, 0, 3},
		{"handled", `pcntl_async_signals(true); pcntl_signal(SIGTERM, function () { exit(3); }); echo "ready\n"; sleep(10);`, syscall.SIGTERM, 0, 3},
		{"exit code of a signal", `exit(143);`, 0, 0, 143},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(cliBinary, "--cache-dir", cliCacheDir, "php", "-r", tc.code)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			line, _ := bufio.NewReader(stdout).ReadString('\n') // Empty at the end of the output.
			if tc.send != 0 {
				if line != "ready\n" {
					t.Errorf("got %q", line)
				}
				if err := cmd.Process.Signal(tc.send); err != nil {
					t.Error(err)
				}
			}
			_ = cmd.Wait() // The state below tells more.
			status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
			switch {
			case !ok:
				t.Fatal("no wait status")
			case tc.want != 0 && (!status.Signaled() || status.Signal() != tc.want):
				t.Errorf("ended with %v, want signal %v", cmd.ProcessState, tc.want)
			case tc.want == 0 && status.ExitStatus() != tc.exit:
				t.Errorf("ended with %v, want exit status %d", cmd.ProcessState, tc.exit)
			}
			if stderr.Len() > 0 {
				t.Errorf("stderr: %s", stderr.String())
			}
		})
	}
}

// TestCLISignalFromChild has a child, itself PHP, signal its parent while that
// waits for output. The handler runs at once.
func TestCLISignalFromChild(t *testing.T) {
	stdout, stderr, code := cliRun(t, t.TempDir(), "", "php", "-r", `
		pcntl_async_signals(true);
		pcntl_signal(SIGUSR1, function () { throw new Exception("in time"); });
		$p = proc_open([PHP_BINARY, "-r", "usleep(50000); posix_kill(" . getmypid() . ", SIGUSR1); sleep(20);"], [1 => ["pipe", "w"]], $pipes);
		$start = microtime(true);
		try {
			$r = [$pipes[1]]; // fgets() would try again after the signal, as in native PHP.
			$w = $x = null;
			@stream_select($r, $w, $x, 20);
		} catch (Exception $e) {
			echo microtime(true) - $start < 15 ? $e->getMessage() : "late";
		}
		proc_terminate($p, SIGKILL);`)
	if stdout != "in time" || stderr != "" || code != 0 {
		t.Errorf("got %q, stderr %q, exit %d", stdout, stderr, code)
	}
}

// TestCLISocketStreams runs a PHP whose standard streams are sockets.
func TestCLISocketStreams(t *testing.T) {
	stdout, stderr, code := cliRun(t, t.TempDir(), "", "php", "-r", `
		$p = proc_open([PHP_BINARY, "-r", 'echo strtoupper(fgets(STDIN)); fwrite(STDERR, "error"); echo stream_get_contents(STDIN);'], [["socket"], ["socket"], ["socket"]], $s);
		fwrite($s[0], "one\ntwo");
		stream_socket_shutdown($s[0], STREAM_SHUT_WR);
		echo stream_get_contents($s[1]), "|", stream_get_contents($s[2]), "|", proc_close($p);`)
	if stdout != "ONE\ntwo|error|0" || stderr != "" || code != 0 {
		t.Errorf("got %q, stderr %q, exit %d", stdout, stderr, code)
	}
}

// TestCLIPhysicalDirectory has getcwd() leave out symbolic links, which the
// shell keeps in $PWD.
func TestCLIPhysicalDirectory(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	cmd := cliCommand(t, link, "php", "-r", "echo getcwd();")
	cmd.Env = append(cmd.Env, "PWD="+link)
	out, err := cmd.Output()
	if err != nil || string(out) != dir {
		t.Errorf("%s (%v), want %s", out, err, dir)
	}
}
