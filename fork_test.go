package gophper_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mpyw/gophper"
)

// runFork runs code with processes allowed, in a directory of its own.
func runFork(ctx context.Context, t *testing.T, code string, edit ...func(*gophper.Options)) (string, int, error) {
	t.Helper()
	dir := t.TempDir()
	var out bytes.Buffer
	o := gophper.Options{
		Args: []string{"-d", "date.timezone=UTC", "-r", code}, Stdout: &out, Stderr: &out, Processes: true, Network: true,
		FS: gophper.FSConfig{}.WithDirMount(dir, "/"), Env: []string{"TMPDIR=/"},
		HostPath: func(p string) (string, bool, bool) { return filepath.Join(dir, filepath.FromSlash(p)), true, true },
	}
	for _, f := range edit {
		f(&o)
	}
	exit, err := newTestEngine(t).RunCLI(ctx, o)
	return out.String(), exit, err
}

// TestFork has the child go on from each place that C code allows.
func TestFork(t *testing.T) {
	const wait = ` if ($pid) { pcntl_waitpid($pid, $s); echo ' parent ', pcntl_wexitstatus($s); } `
	for _, tt := range []struct{ name, code, want string }{
		{"exit code", `$pid = pcntl_fork(); if (!$pid) { echo 'child'; exit(7); }` + wait, "child parent 7"},
		{"end of the script", `$pid = pcntl_fork(); if (!$pid) echo 'child';` + wait, "child parent 0"},
		{"memory is a copy", `$a = [1, 2]; $pid = pcntl_fork(); if (!$pid) { $a[] = 3; echo count($a); exit; } pcntl_wait($s); echo count($a);`, "32"},
		{"in functions", `function f($x) { $y = "l$x"; $pid = pcntl_fork(); return $pid ? "$pid" : "$y"; } function g() { return 'g' . f(1); }
			$r = g(); if ($r === 'gl1') { echo $r; exit(3); } $pid = (int) substr($r, 1);` + wait, "gl1 parent 3"},
		{"in a method", `class A { public $p = 5; function f() { $pid = pcntl_fork(); if (!$pid) { echo $this->p; } return $pid; } } $pid = (new A)->f(); if (!$pid) exit(1);` + wait, "5 parent 1"},
		{"in a closure and a loop", `$f = function () { foreach ([1, 2, 3] as $i) { if ($i == 2 && !pcntl_fork()) { echo "c$i"; continue; } if ($i == 3) return $i; } }; $r = $f(); if (pcntl_wait($s) > 0) echo "p$r";`, "c2p3"},
		{"through call_user_func", `$pid = call_user_func(fn () => call_user_func_array('pcntl_fork', [])); if (!$pid) { echo 'child'; exit(4); }` + wait, "child parent 4"},
		{"by a name in a variable", `$f = 'pcntl_fork'; $pid = $f(); if (!$pid) { echo 'child'; exit(4); }` + wait, "child parent 4"},
		{"the result unused", `pcntl_fork(); echo 'x';  while (pcntl_wait($s) > 0);`, "xx"},
		{"in try and finally", `$pid = 0; try { try { $pid = pcntl_fork(); if (!$pid) throw new Exception('e'); } finally { echo $pid ? '' : 'f'; } } catch (Exception $e) { echo $e->getMessage(); exit(2); }` + wait, "fe parent 2"},
		{"an exception that nobody catches", `$pid = pcntl_fork(); if (!$pid) { set_exception_handler(function ($e) { echo 'H', $e->getMessage(); }); throw new Exception('x'); }` + wait, "Hx parent 0"},
		{"shutdown functions and destructors", `class D { function __destruct() { echo 'd'; } } $d = new D; register_shutdown_function(function () { echo 's'; }); $pid = pcntl_fork(); if (!$pid) exit(6);` + wait, "sd parent 6sd"},
		{"a fork of a fork", `$pid = pcntl_fork(); if (!$pid) { $q = pcntl_fork(); if (!$q) { echo 'g'; exit(1); } pcntl_waitpid($q, $s); echo 'c', pcntl_wexitstatus($s); exit(2); }` + wait, "gc1 parent 2"},
		{"in an included file", `file_put_contents('/i.php', '<?php $pid = pcntl_fork(); if (!$pid) { echo __LINE__; } return $pid;'); $pid = include '/i.php'; if (!$pid) exit(9);` + wait, "1 parent 9"},
		{"in eval", `$pid = eval('return pcntl_fork();'); if (!$pid) { echo 'e'; exit(8); }` + wait, "e parent 8"},
		{"what is buffered", `ob_start(); echo 'b'; $pid = pcntl_fork(); if (!$pid) exit(0); pcntl_wait($s);`, "bb"},
		{"after fibers have ended", `$f = new Fiber(fn () => Fiber::suspend()); $f->start(); $f->resume(); $pid = pcntl_fork(); if (!$pid) { $g = new Fiber(function () { Fiber::suspend(); echo 'fiber'; }); $g->start(); $g->resume(); exit(0); }` + wait, "fiber parent 0"},
		{"deep recursion in the child", `$pid = pcntl_fork(); if (!$pid) { $f = function ($n) use (&$f) { return $n ? array_map($f, [$n - 1])[0] + 1 : 0; }; echo $f(200); exit; }` + wait, "200 parent 0"},
	} {
		if got, code, err := runFork(context.Background(), t, tt.code); got != tt.want || code != 0 || err != nil {
			t.Errorf("%s: %q (exit %d, %v), want %q", tt.name, got, code, err, tt.want)
		}
	}
}

// TestForkCannot has C code wait for the script, which the child would lack.
func TestForkCannot(t *testing.T) {
	for _, tt := range []struct{ code, want string }{
		{`array_map(fn ($x) => print(json_encode(pcntl_fork())), [1]);`, "Cannot fork inside a callback of array_map()"},
		{`(new Fiber(fn () => print(json_encode(pcntl_fork()))))->start();`, "Cannot fork inside a fiber"},
		{`$f = new Fiber(fn () => Fiber::suspend()); $f->start(); echo json_encode(pcntl_fork());`, "Cannot fork while a fiber is suspended"},
		{`foreach ((function () { yield pcntl_fork(); })() as $v) echo json_encode($v);`, "Cannot fork inside a generator"},
		{`class A { function __toString() { return json_encode(pcntl_fork()); } } echo strlen(new A) . '-1';`, "Cannot fork inside a"},
		{`register_shutdown_function(function () { echo json_encode(pcntl_fork()); });`, "Cannot fork inside a function that PHP calls at the end"},
	} {
		got, code, err := runFork(context.Background(), t, tt.code)
		if !strings.Contains(got, tt.want) || !strings.Contains(got, "-1") || code != 0 || err != nil {
			t.Errorf("%s: %q (exit %d, %v), want %q", tt.code, got, code, err, tt.want)
		}
	}
	got, _, err := runFork(context.Background(), t, `echo json_encode(@pcntl_fork()), pcntl_strerror(pcntl_get_last_error());`, func(o *gophper.Options) { o.Processes = false })
	if !strings.HasPrefix(got, "-1") || !strings.Contains(got, "not permitted") || err != nil {
		t.Errorf("without Processes: %q, %v", got, err)
	}
}

func TestForkIDs(t *testing.T) {
	for _, tt := range []struct{ name, code, want string }{
		{"pids", `$me = getmypid(); $pid = pcntl_fork(); if (!$pid) { echo getmypid() !== $me ? 'own' : 'same', posix_getppid() === $me ? ' parent ' : ' other '; echo getmypid(); exit; } pcntl_wait($s); echo ' ', $pid;`, `^own parent (\d+) (\d+)$`},
		{"an orphan", `$p = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0); $pid = pcntl_fork(); if (!$pid) { if (!pcntl_fork()) { fread($p[0], 1); while (posix_getppid() !== 1) usleep(1000); echo 'orphan'; } exit; } pcntl_wait($s); fwrite($p[1], 'x');`, `^orphan$`},
		{"groups", `$pid = pcntl_fork(); if (!$pid) { echo posix_getpgrp() === posix_getppid() ? 'g' : '-', posix_setsid() === getmypid() ? 's' : '-', posix_getpgrp() === getmypid() ? 'n' : '-', posix_getsid(0) === getmypid() ? 'i' : '-', posix_setsid() === -1 ? 'e' : '-'; exit; } pcntl_wait($s);`, `^gsnie$`},
		{"setpgid of a child", `$pid = pcntl_fork(); if (!$pid) { sleep(5); exit; } echo json_encode([posix_setpgid($pid, $pid), posix_getpgid($pid) === $pid, posix_kill(-$pid, SIGTERM), pcntl_wait($s) === $pid, pcntl_wtermsig($s)]);`, `^\[true,true,true,true,15\]$`},
	} {
		got, code, err := runFork(context.Background(), t, tt.code)
		if m := regexp.MustCompile(tt.want).FindStringSubmatch(got); m == nil || len(m) == 3 && m[1] != m[2] || code != 0 || err != nil {
			t.Errorf("%s: %q (exit %d, %v), want %s", tt.name, got, code, err, tt.want)
		}
	}
}

func TestForkWait(t *testing.T) {
	for _, tt := range []struct{ name, code, want string }{
		{"no child", `echo pcntl_wait($s), pcntl_strerror(pcntl_get_last_error());`, "-1No child process"},
		{"no hang", `$pid = pcntl_fork(); if (!$pid) { usleep(200000); exit(3); } echo pcntl_waitpid($pid, $s, WNOHANG); while (!($r = pcntl_waitpid($pid, $s, WNOHANG))) usleep(1000); echo $r === $pid ? 'ok' : 'no', pcntl_wexitstatus($s), pcntl_waitpid($pid, $s);`, "0ok3-1"},
		{"one of two", `$a = pcntl_fork(); if (!$a) { usleep(100000); exit(1); } $b = pcntl_fork(); if (!$b) exit(2); pcntl_waitpid($a, $s); echo pcntl_wexitstatus($s); pcntl_wait($s); echo pcntl_wexitstatus($s);`, "12"},
		{"a fork and a program", `$pid = pcntl_fork(); if (!$pid) exit(1); $n = 0; while (($r = pcntl_wait($s)) > 0) $n++; echo $n;`, "1"},
		{"SIGCHLD", `pcntl_async_signals(true); pcntl_signal(SIGCHLD, function () { while (($p = pcntl_waitpid(-1, $s, WNOHANG)) > 0) $GLOBALS['got'][] = pcntl_wexitstatus($s); }); $got = []; foreach ([1, 2, 3] as $i) if (!pcntl_fork()) exit($i); while (count($got) < 3) usleep(1000); sort($got); echo implode($got);`, "123"},
		{"SIGCHLD ignored", `pcntl_signal(SIGCHLD, SIG_IGN); $pid = pcntl_fork(); if (!$pid) { usleep(50000); exit; } echo pcntl_waitpid($pid, $s);`, "-1"},
	} {
		if got, code, err := runFork(context.Background(), t, tt.code); got != tt.want || code != 0 || err != nil {
			t.Errorf("%s: %q (exit %d, %v), want %q", tt.name, got, code, err, tt.want)
		}
	}
}

func TestForkSignals(t *testing.T) {
	const ready = `$p = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0); $pid = pcntl_fork(); `
	for _, tt := range []struct{ name, code, want string }{
		{"the default action", ready + `if (!$pid) { fwrite($p[1], 'x'); while (true) usleep(1000); } fread($p[0], 1); posix_kill($pid, SIGTERM); pcntl_wait($s); echo pcntl_wifsignaled($s) ? pcntl_wtermsig($s) : 'no';`, "15"},
		{"SIGKILL", ready + `if (!$pid) { pcntl_signal(SIGTERM, SIG_IGN); fwrite($p[1], 'x'); while (true) usleep(1000); } fread($p[0], 1); posix_kill($pid, SIGTERM); posix_kill($pid, SIGKILL); pcntl_wait($s); echo pcntl_wtermsig($s);`, "9"},
		{"a handler", ready + `if (!$pid) { pcntl_async_signals(true); pcntl_signal(SIGUSR1, function () { echo 'usr1'; exit(5); }); fwrite($p[1], 'x'); while (true) usleep(1000); } fread($p[0], 1); posix_kill($pid, SIGUSR1); pcntl_wait($s); echo pcntl_wexitstatus($s);`, "usr15"},
		{"a handler from before the fork", `pcntl_async_signals(true); pcntl_signal(SIGUSR1, function () { echo 'h'; exit(5); }); ` + ready + `if (!$pid) { fwrite($p[1], 'x'); while (true) usleep(1000); } fread($p[0], 1); posix_kill($pid, SIGUSR1); pcntl_wait($s); echo pcntl_wexitstatus($s);`, "h5"},
		{"to the parent", `pcntl_async_signals(true); $got = false; pcntl_signal(SIGUSR2, function () { $GLOBALS['got'] = true; }); if (!pcntl_fork()) { posix_kill(posix_getppid(), SIGUSR2); exit; } while (!$got) usleep(1000); echo 'got';`, "got"},
		{"to the group", `pcntl_async_signals(true); $n = 0; pcntl_signal(SIGUSR1, function () { $GLOBALS['n']++; }); $p = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0); for ($i = 0; $i < 3; $i++) if (!pcntl_fork()) { fwrite($p[1], 'x'); while (!$n) usleep(1000); exit($n); } for ($got = ''; strlen($got) < 3;) $got .= fread($p[0], 3); posix_kill(0, SIGUSR1); while (pcntl_wait($s) > 0) $n += pcntl_wexitstatus($s); echo $n;`, "4"},
		{"the alarm stays with the parent", `pcntl_async_signals(true); pcntl_signal(SIGALRM, function () { echo getmypid() === $GLOBALS['me'] ? 'parent' : 'child'; }); $me = getmypid(); pcntl_alarm(1); $pid = pcntl_fork(); if (!$pid) { usleep(1300000); exit; } sleep(2); pcntl_wait($s);`, "parent"},
		{"a dead one", `$pid = pcntl_fork(); if (!$pid) exit; usleep(100000); echo json_encode(posix_kill($pid, 0)); pcntl_wait($s); echo json_encode(posix_kill($pid, 0));`, "truefalse"},
	} {
		if got, code, err := runFork(context.Background(), t, tt.code); got != tt.want || code != 0 || err != nil {
			t.Errorf("%s: %q (exit %d, %v), want %q", tt.name, got, code, err, tt.want)
		}
	}
}

// TestForkFiles shares open files, sockets, locks and memory.
func TestForkFiles(t *testing.T) {
	for _, tt := range []struct{ name, code, want string }{
		{"the position in a file", `$f = fopen('/f', 'w+'); $pid = pcntl_fork(); if (!$pid) { fwrite($f, 'child'); fflush($f); exit; } pcntl_wait($s); fwrite($f, 'parent'); echo file_get_contents('/f');`, "childparent"},
		{"a socket pair both ways", `[$a, $b] = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0); $pid = pcntl_fork(); if (!$pid) { fclose($a); fwrite($b, strrev(fgets($b))); exit; } fclose($b); fwrite($a, "abc\n"); echo trim(stream_get_contents($a));`, "cba"},
		{"a server with workers", `$srv = stream_socket_server('tcp://127.0.0.1:0'); $at = stream_socket_get_name($srv, false); for ($i = 0; $i < 3; $i++) if (!pcntl_fork()) { while ($c = stream_socket_accept($srv, 5)) { if (fgets($c) === "stop\n") exit; fwrite($c, getmypid()); fclose($c); } }
			for ($i = 0, $ok = 0; $i < 20; $i++) { $c = stream_socket_client("tcp://$at"); fwrite($c, "hi\n"); $ok += (int) (stream_get_contents($c) > 0); } for ($i = 0; $i < 3; $i++) { $c = stream_socket_client("tcp://$at"); fwrite($c, "stop\n"); stream_get_contents($c); } while (pcntl_wait($s) > 0); echo $ok;`, "20"},
		{"a lock from before is shared", `$f = fopen('/l', 'w'); flock($f, LOCK_EX); if (!pcntl_fork()) { echo json_encode(flock($f, LOCK_EX | LOCK_NB)); $g = fopen('/l', 'r'); echo json_encode(flock($g, LOCK_EX | LOCK_NB)); exit; } pcntl_wait($s);`, "truefalse"},
		{"a lock of the child's own excludes", `$n = 200; file_put_contents('/n', '0'); for ($i = 0; $i < 4; $i++) if (!pcntl_fork()) { for ($k = 0; $k < $n; $k++) { $f = fopen('/n', 'r+'); flock($f, LOCK_EX); $v = (int) fread($f, 20); fseek($f, 0); fwrite($f, $v + 1); fclose($f); } exit; } while (pcntl_wait($s) > 0); echo file_get_contents('/n');`, "800"},
		{"shared memory and semaphores", `$m = shm_attach(ftok('/', 'g'), 10000); shm_put_var($m, 1, 0); $sem = sem_get(ftok('/', 'g')); for ($i = 0; $i < 4; $i++) if (!pcntl_fork()) { for ($k = 0; $k < 200; $k++) { sem_acquire($sem); shm_put_var($m, 1, shm_get_var($m, 1) + 1); sem_release($sem); } exit; } while (pcntl_wait($s) > 0); echo shm_get_var($m, 1); shm_remove($m); sem_remove($sem);`, "800"},
		{"a message queue", `$q = msg_get_queue(ftok('/', 'q')); if (!pcntl_fork()) { msg_send($q, 1, ['a' => 1]); exit; } msg_receive($q, 0, $type, 1000, $v); echo $type, json_encode($v); msg_remove_queue($q); pcntl_wait($s);`, `1{"a":1}`},
		{"files with permissions at once", `umask(0); for ($i = 0; $i < 4; $i++) if (!pcntl_fork()) { for ($k = 0; $k < 50; $k++) mkdir("/d$i-$k", 0700 + $i); exit; } while (pcntl_wait($s) > 0); $bad = 0; for ($i = 0; $i < 4; $i++) for ($k = 0; $k < 50; $k++) $bad += (fileperms("/d$i-$k") & 0777) !== 0700 + $i; echo $bad;`, "0"},
		{"the working directory", `mkdir('/w'); chdir('/w'); if (!pcntl_fork()) { echo getcwd(); chdir('/'); exit; } pcntl_wait($s); echo getcwd();`, "/w/w"},
	} {
		if runtime.GOOS == "windows" && strings.Contains(tt.name, "permissions") {
			continue // Windows keeps only whether a file can be written.
		}
		if got, code, err := runFork(context.Background(), t, tt.code); got != tt.want || code != 0 || err != nil {
			t.Errorf("%s: %q (exit %d, %v), want %q", tt.name, got, code, err, tt.want)
		}
	}
}

// TestForkEnd has the run last until the last instance ends, and a canceled
// one end them all.
func TestForkEnd(t *testing.T) {
	got, code, err := runFork(context.Background(), t, `if (!pcntl_fork()) { usleep(300000); echo 'late'; exit(3); } echo 'first '; exit(2);`)
	if got != "first late" || code != 2 || err != nil {
		t.Errorf("%q (exit %d, %v)", got, code, err)
	}
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	if _, _, err = runFork(ctx, t, `for ($i = 0; $i < 3; $i++) if (!pcntl_fork()) break; while (true) usleep(1000);`); err == nil || time.Since(start) > 10*time.Second {
		t.Errorf("canceled: %v after %s", err, time.Since(start))
	}
	for i := 0; runtime.NumGoroutine() > before+2; i++ {
		if i > 100 {
			t.Fatalf("%d goroutines, %d before", runtime.NumGoroutine(), before)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// A fatal error ends the child alone.
	got, code, err = runFork(context.Background(), t, `if (!pcntl_fork()) { undefined_fn(); } pcntl_wait($s); echo pcntl_wexitstatus($s);`)
	if !strings.Contains(got, "undefined function") || !strings.HasSuffix(got, "255") || code != 0 || err != nil {
		t.Errorf("fatal: %q (exit %d, %v)", got, code, err)
	}
}

type forkCounter struct{ n atomic.Int64 }

// TestForkExtension shares the Go values, and lets go of each once.
func TestForkExtension(t *testing.T) {
	var released atomic.Int32
	ext := gophper.NewExtension("forks")
	counter := ext.Class[forkCounter]("Counter")
	counter.Constructor(func() *forkCounter { return &forkCounter{} })
	counter.Method("add", func(c *forkCounter) int64 { return c.n.Add(1) })
	counter.OnRelease(func(*forkCounter) { released.Add(1) })
	got, code, err := runFork(context.Background(), t, `$c = new Counter; $c->add(); if (!pcntl_fork()) { echo $c->add(); $d = new Counter; echo $d->add(); unset($c); exit; } pcntl_wait($s); echo $c->add();`,
		func(o *gophper.Options) { o.Extensions = []*gophper.Extension{ext} })
	if got != "213" || code != 0 || err != nil {
		t.Errorf("%q (exit %d, %v)", got, code, err)
	}
	if n := released.Load(); n != 2 {
		t.Errorf("%d values released, want 2", n)
	}
}

// TestForkSignalsOption sends SIGTERM to the first instance, and to what is
// left once that has ended.
func TestForkSignalsOption(t *testing.T) {
	ch := make(chan os.Signal)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		time.Sleep(500 * time.Millisecond)
		for {
			select {
			case ch <- syscall.SIGTERM:
			case <-stop:
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	got, code, err := runFork(context.Background(), t, `pcntl_async_signals(true); if (!pcntl_fork()) { pcntl_signal(SIGTERM, function () { echo 'child'; exit; }); } else { pcntl_signal(SIGTERM, function () { echo 'parent '; exit; }); } while (true) usleep(1000);`,
		func(o *gophper.Options) { o.Signals = ch })
	if got != "parent child" || code != 0 || err != nil {
		t.Errorf("%q (exit %d, %v)", got, code, err)
	}
}
