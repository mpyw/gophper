package gophper_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/asn1"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mpyw/gophper"
)

// servicesServe answers connections on a free port until the test ends.
//
//declscope:shared // protocols_test.go has servers too
func servicesServe(t *testing.T, conn func(net.Conn)) (host string, port int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				conn(c)
			}()
		}
	}()
	addr, _ := l.Addr().(*net.TCPAddr) // what "tcp" gives
	return addr.IP.String(), addr.Port
}

// servicesMemcached speaks as much of memcached's text protocol as the test
// needs.
func servicesMemcached(t *testing.T) (string, int) {
	type item struct{ flags, value string }
	var mu sync.Mutex
	items := map[string]item{}
	return servicesServe(t, func(c net.Conn) {
		r := bufio.NewReader(c)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			f := strings.Fields(line)
			if len(f) == 0 {
				continue
			}
			reply := "ERROR\r\n"
			mu.Lock()
			switch f[0] {
			case "version":
				reply = "VERSION 1.6.0\r\n"
			case "set", "add":
				n, _ := strconv.Atoi(f[4])
				b := make([]byte, n+2)
				if _, err := io.ReadFull(r, b); err != nil {
					mu.Unlock()
					return
				}
				reply = "STORED\r\n"
				if _, ok := items[f[1]]; ok && f[0] == "add" {
					reply = "NOT_STORED\r\n"
				} else {
					items[f[1]] = item{f[2], string(b[:n])}
				}
			case "get", "gets":
				reply = ""
				for _, k := range f[1:] {
					if i, ok := items[k]; ok {
						reply += fmt.Sprintf("VALUE %s %s %d 18446744073709551615\r\n%s\r\n", k, i.flags, len(i.value), i.value)
					}
				}
				reply += "END\r\n"
			case "incr":
				i := items[f[1]]
				a, _ := strconv.ParseUint(i.value, 10, 64)
				b, _ := strconv.ParseUint(f[2], 10, 64)
				i.value = strconv.FormatUint(a+b, 10)
				items[f[1]] = i
				reply = i.value + "\r\n"
			case "delete":
				reply = "NOT_FOUND\r\n"
				if _, ok := items[f[1]]; ok {
					delete(items, f[1])
					reply = "DELETED\r\n"
				}
			case "quit":
				mu.Unlock()
				return
			}
			mu.Unlock()
			if f[len(f)-1] == "noreply" {
				continue
			}
			if _, err := io.WriteString(c, reply); err != nil {
				return
			}
		}
	})
}

func TestMemcached(t *testing.T) {
	host, port := servicesMemcached(t)
	out, code := runPHP(t, fmt.Sprintf(`
		ob_start(); // A session cannot start after output.
		$m = new Memcached;
		$m->addServer(%q, %d);
		foreach ([Memcached::SERIALIZER_PHP, Memcached::SERIALIZER_IGBINARY, Memcached::SERIALIZER_JSON_ARRAY, Memcached::SERIALIZER_MSGPACK] as $s) {
			$m->setOption(Memcached::OPT_SERIALIZER, $s);
			$v = ["n" => PHP_INT_MAX, "s" => str_repeat("long enough to compress ", 200), "f" => 1.5];
			echo $s, " ", json_encode($m->set("k$s", $v) && $m->get("k$s") === $v), "\n";
		}
		// Numbers past 32 bits, and a key that is one.
		$m->set("big", 5_000_000_000);
		var_dump($m->get("big"), $m->increment("big", 4_000_000_000));
		var_dump($m->setMulti([6_000_000_000 => "int key"]), $m->get("6000000000"));
		// A CAS token past PHP_INT_MAX is a string.
		var_dump($m->get("big", null, Memcached::GET_EXTENDED)["cas"]);
		var_dump($m->delete("big"), $m->get("big"), $m->getResultCode() === Memcached::RES_NOTFOUND);

		ini_set("session.save_handler", "memcached");
		ini_set("session.save_path", %q);
		ini_set("session.use_cookies", "0");
		ini_set("memcached.sess_binary_protocol", "0"); // The server here has text only.
		session_cache_limiter("");
		session_id("abc123");
		session_start();
		$_SESSION["user"] = 42;
		session_write_close();
		$_SESSION = [];
		session_start();
		var_dump($_SESSION["user"]);
		session_destroy();
	`, host, port, net.JoinHostPort(host, strconv.Itoa(port))))
	want := `1 true
2 true
4 true
5 true
int(5000000000)
int(9000000000)
bool(true)
string(7) "int key"
string(20) "18446744073709551615"
bool(true)
bool(false)
bool(true)
int(42)
`
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// servicesLDAP answers a bind as cn=admin with "secret", and any search with
// one entry.
func servicesLDAP(t *testing.T) (string, int) {
	application := func(tag int, content ...[]byte) asn1.RawValue {
		var b []byte
		for _, c := range content {
			b = append(b, c...)
		}
		return asn1.RawValue{Class: asn1.ClassApplication, Tag: tag, IsCompound: true, Bytes: b}
	}
	encode := func(v any, params string) []byte {
		b, err := asn1.MarshalWithParams(v, params)
		if err != nil {
			t.Error(err)
		}
		return b
	}
	type message struct {
		ID int
		Op asn1.RawValue
	}
	result := func(tag, code int) asn1.RawValue {
		return application(tag, encode(asn1.Enumerated(code), ""), encode([]byte(nil), ""), encode([]byte(nil), ""))
	}
	type attribute struct {
		Type   []byte
		Values [][]byte `asn1:"set"`
	}
	return servicesServe(t, func(c net.Conn) {
		buf := []byte{}
		read := make([]byte, 4096)
		for {
			var m message
			rest, err := asn1.Unmarshal(buf, &m)
			if err != nil {
				n, err := c.Read(read)
				if err != nil {
					return
				}
				buf = append(buf, read[:n]...)
				continue
			}
			buf = rest
			var replies []asn1.RawValue
			switch m.Op.Tag {
			case 0: // bind
				code := 49
				if strings.Contains(string(m.Op.Bytes), "cn=admin") && strings.HasSuffix(string(m.Op.Bytes), "secret") {
					code = 0
				}
				replies = []asn1.RawValue{result(1, code)}
			case 2: // unbind
				return
			case 3: // search
				replies = []asn1.RawValue{
					application(4, encode([]byte("cn=Hanako,dc=example"), ""), encode([]attribute{
						{[]byte("cn"), [][]byte{[]byte("Hanako"), []byte("花子")}},
					}, "")),
					result(5, 0),
				}
			}
			for _, r := range replies {
				if _, err := c.Write(encode(message{m.ID, r}, "")); err != nil {
					return
				}
			}
		}
	})
}

func TestLDAP(t *testing.T) {
	host, port := servicesLDAP(t)
	out, code := runPHP(t, fmt.Sprintf(`
		$l = ldap_connect("ldap://%s:%d");
		ldap_set_option($l, LDAP_OPT_PROTOCOL_VERSION, 3);
		var_dump(@ldap_bind($l, "cn=admin", "wrong"), ldap_error($l));
		var_dump(ldap_bind($l, "cn=admin", "secret"));
		$r = ldap_search($l, "dc=example", "(cn=H*)", ["cn"]);
		var_dump(ldap_count_entries($l, $r));
		$e = ldap_get_entries($l, $r);
		var_dump($e[0]["dn"], $e[0]["cn"]["count"], $e[0]["cn"][1]);
		var_dump(ldap_escape("a*(b)", "", LDAP_ESCAPE_FILTER));
		var_dump(ldap_unbind($l));
		$l = ldap_connect("ldap://127.0.0.1:1");
		var_dump(@ldap_bind($l), ldap_error($l));
	`, host, port))
	want := `bool(false)
string(19) "Invalid credentials"
bool(true)
int(1)
string(20) "cn=Hanako,dc=example"
int(2)
string(6) "花子"
string(11) "a\2a\28b\29"
bool(true)
bool(false)
string(25) "Can't contact LDAP server"
`
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestXdebug(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "x.php")
	if err := os.WriteFile(script, []byte(`<?php
function f($n) {
    if ($n > 1) {
        return "big";
    }
    return "small";
}
if (ini_get("xdebug.mode") === "coverage") {
    xdebug_start_code_coverage(XDEBUG_CC_UNUSED);
    f(2);
    $lines = xdebug_get_code_coverage()[__FILE__];
    ksort($lines);
    echo json_encode($lines);
    exit;
}
echo extension_loaded("xdebug") ? "loaded " : "missing ", ini_get("xdebug.mode"), " ", f(1);
`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := newTestEngine(t)
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if _, err := e.RunCLI(context.Background(), gophper.Options{
			Args: append(args, gophper.HostToGuest(script)), Stdout: &out, Stderr: &out,
			FS: gophper.HostFS(), HostPath: gophper.HostPaths, Network: true,
		}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	t.Run("off", func(t *testing.T) {
		if out := run(); out != "loaded off small" {
			t.Error(out)
		}
	})
	t.Run("coverage", func(t *testing.T) {
		if out := run("-d", "xdebug.mode=coverage"); !strings.Contains(out, `"3":1,"4":1,"6":-1`) {
			t.Error(out)
		}
	})
	t.Run("profile", func(t *testing.T) {
		run("-d", "xdebug.mode=profile", "-d", "xdebug.start_with_request=yes", "-d", "xdebug.output_dir="+gophper.HostToGuest(dir),
			"-d", "xdebug.profiler_output_name=out", "-d", "xdebug.use_compression=0")
		b, err := os.ReadFile(filepath.Join(dir, "out"))
		if err != nil || !strings.Contains(string(b), "fn=(1) f\n") && !strings.Contains(string(b), " f\n") {
			t.Errorf("%v\n%s", err, b)
		}
	})
	// A debugger: a breakpoint on line 6, a variable there, and on.
	t.Run("debug", func(t *testing.T) {
		got := make(chan string, 1)
		host, port := servicesServe(t, func(c net.Conn) {
			r := bufio.NewReader(c)
			packet := func() string {
				if _, err := r.ReadString(0); err != nil { // Its length.
					return ""
				}
				s, _ := r.ReadString(0)
				return s
			}
			all := packet()
			_, uri, _ := strings.Cut(all, `fileuri="`)
			uri, _, _ = strings.Cut(uri, `"`)
			for i, cmd := range []string{"breakpoint_set -t line -n 6 -f " + uri, "run", "property_get -n $n", "stop"} {
				if _, err := fmt.Fprintf(c, "%s -i %d\x00", cmd, i+1); err != nil {
					break
				}
				all += packet()
			}
			got <- all
		})
		run("-d", "xdebug.mode=debug", "-d", "xdebug.start_with_request=yes", "-d", "xdebug.client_host="+host, "-d", "xdebug.client_port="+strconv.Itoa(port))
		select {
		case all := <-got:
			for _, want := range []string{"<init ", `status="break"`, `lineno="6"`, `type="int"><![CDATA[1]]>`} {
				if !strings.Contains(all, want) {
					t.Errorf("no %s in\n%s", want, all)
				}
			}
		default:
			t.Error("Xdebug did not finish with the debugger")
		}
	})
}
