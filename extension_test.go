//declscope:namespace extension

package gophper_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mpyw/gophper"
)

//declscope:shared // other tests run code this way too
func runExtension(t *testing.T, e *gophper.Engine, args ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	// With the network, as redis connects over TCP.
	code, err := e.RunCLI(context.Background(), gophper.Options{Args: args, Stdout: &out, Stderr: &out, Network: true})
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), code
}

func TestExtensionMissing(t *testing.T) {
	out, _ := runExtension(t, newTestEngine(t), "-d", "extension=nope", "-r", `echo "still runs\n";`)
	if !strings.Contains(out, `Unable to load dynamic library 'nope'`) || !strings.Contains(out, "still runs") {
		t.Errorf("got\n%s", out)
	}
}

// TestExtensionBundled finds every extension that is built in.
func TestExtensionBundled(t *testing.T) {
	for _, name := range []string{"bz2", "gd", "intl", "redis", "sodium", "zip"} {
		t.Run(name, func(t *testing.T) {
			// A php.ini may name it, as for a PHP that loads it from a file.
			out, code := runExtension(t, newTestEngine(t), "-d", "extension="+name, "-r", `echo extension_loaded("`+name+`") ? "loaded" : "missing";`)
			if code != 0 || out != "loaded" {
				t.Errorf("exit %d\n%s", code, out)
			}
		})
	}
}

// TestExtensionZendBundled has the lines that load opcache and Xdebug in a
// php.ini from elsewhere. Both are built in, and other names still fail.
func TestExtensionZendBundled(t *testing.T) {
	for name, want := range map[string]string{
		"opcache":                "yes",
		"xdebug":                 "yes",
		"Xdebug.so":              "yes",
		"/usr/lib/php/xdebug.so": "yes",
		"nope":                   "Failed loading Zend extension 'nope'",
		"/usr/lib/nope.so":       "Failed loading /usr/lib/nope.so",
	} {
		t.Run(name, func(t *testing.T) {
			out, code := runExtension(t, newTestEngine(t), "-d", "zend_extension="+name, "-r",
				`echo extension_loaded("xdebug") && extension_loaded("Zend OPcache") ? "yes" : "no";`)
			if code != 0 || !strings.HasSuffix(out, "yes") || want == "yes" && out != want || !strings.Contains(out, want) {
				t.Errorf("exit %d\n%s", code, out)
			}
		})
	}
}

// TestExtensionIntl formats with ICU and its data, which is built in.
// The data has English and Japanese only.
func TestExtensionIntl(t *testing.T) {
	out, code := runExtension(t, newTestEngine(t), "-r", `
		echo (new NumberFormatter("ja_JP", NumberFormatter::CURRENCY))->formatCurrency(1234.5, "JPY"), "\n";
		echo MessageFormatter::formatMessage("en_US", "{0, plural, one{# file} other{# files}}", [3]), "\n";
		echo Normalizer::normalize("e\u{301}") === "\u{e9}" ? "normalized" : "not normalized", "\n";`)
	if want := "￥1,234\n3 files\nnormalized\n"; code != 0 || out != want {
		t.Errorf("exit %d\n%q", code, out)
	}
}

// TestExtensionRedis talks to a fake Redis that speaks enough RESP for the
// client and for session.save_handler=redis.
func TestExtensionRedis(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address: %T", l.Addr())
	}
	// Shared by every connection, as in a real server.
	var data sync.Map
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go fakeRedisForExtension(conn, &data)
		}
	}()
	out, code := runExtension(t, newTestEngine(t), "-r", fmt.Sprintf(`
		$r = new Redis();
		$r->connect("127.0.0.1", %d);
		var_dump($r->ping(), $r->set("k", "v"), $r->get("k"), $r->get("missing"));`, addr.Port))
	if want := "bool(true)\nbool(true)\nstring(1) \"v\"\nbool(false)\n"; code != 0 || out != want {
		t.Errorf("exit %d\n%s", code, out)
	}

	// session.save_handler=redis: one run writes the session, the next reads it.
	save := fmt.Sprintf("tcp://127.0.0.1:%d", addr.Port)
	session := []string{"-d", "session.save_handler=redis", "-d", "session.save_path=" + save,
		"-d", "session.use_cookies=0", "-d", "session.use_strict_mode=0"}
	_, code = runExtension(t, newTestEngine(t), append(session, "-r", `session_id("abc"); session_start(); $_SESSION["n"] = 42;`)...)
	out, code2 := runExtension(t, newTestEngine(t), append(session, "-r", `session_id("abc"); session_start(); var_dump($_SESSION["n"] ?? null);`)...)
	if code != 0 || code2 != 0 || out != "int(42)\n" {
		t.Errorf("session: exit %d, %d\n%s", code, code2, out)
	}
}

func fakeRedisForExtension(conn net.Conn, data *sync.Map) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		n, _ := strconv.Atoi(strings.TrimSpace(line[1:]))
		args := make([]string, n)
		for i := range args {
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
			arg, _ := r.ReadString('\n')
			args[i] = strings.TrimRight(arg, "\r\n")
		}
		switch strings.ToUpper(args[0]) {
		case "PING":
			_, _ = fmt.Fprint(conn, "+PONG\r\n")
		case "SET":
			data.Store(args[1], args[2])
			_, _ = fmt.Fprint(conn, "+OK\r\n")
		case "SETEX":
			data.Store(args[1], args[3])
			_, _ = fmt.Fprint(conn, "+OK\r\n")
		case "EXPIRE":
			if _, ok := data.Load(args[1]); ok {
				_, _ = fmt.Fprint(conn, ":1\r\n")
			} else {
				_, _ = fmt.Fprint(conn, ":0\r\n")
			}
		case "GET":
			// Only strings are stored, so a non-string is a missing key.
			v, _ := data.Load(args[1])
			if s, ok := v.(string); ok {
				_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(s), s)
			} else {
				_, _ = fmt.Fprint(conn, "$-1\r\n")
			}
		default:
			_, _ = fmt.Fprint(conn, "-ERR unknown command\r\n")
		}
	}
}
