//declscope:namespace protocols

package gophper_test

import (
	"bufio"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mpyw/gophper"
)

// TestHTTP2 has curl talk HTTP/2 over TLS, alone and with many streams.
func TestHTTP2(t *testing.T) {
	var mu sync.Mutex
	conns := map[string]bool{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		conns[r.RemoteAddr] = true
		mu.Unlock()
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Trailer", "X-End")
		_, _ = fmt.Fprintf(w, "%s %s %s %d", r.Proto, r.Method, r.URL.Path, len(body)) // The client tells of a failure.
		w.Header().Set("X-End", "yes")
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	out, code := runPHP(t, fmt.Sprintf(`
		$ca = <<<'PEM'
%s
PEM;
		$url = %q;
		$new = function ($path) use ($ca, $url) {
			$c = curl_init($url . $path);
			curl_setopt_array($c, [CURLOPT_RETURNTRANSFER => true, CURLOPT_CAINFO_BLOB => $ca, CURLOPT_HTTP_VERSION => CURL_HTTP_VERSION_2TLS, CURLOPT_PIPEWAIT => true]);
			return $c;
		};
		$c = $new("/one");
		$headers = "";
		curl_setopt($c, CURLOPT_HEADERFUNCTION, function ($c, $h) use (&$headers) { $headers .= strtolower($h); return strlen($h); });
		curl_setopt($c, CURLOPT_POSTFIELDS, str_repeat("x", 300000));
		echo curl_exec($c), curl_error($c), "|", curl_getinfo($c, CURLINFO_HTTP_VERSION) === CURL_HTTP_VERSION_2_0 ? "h2" : "other", "|", str_contains($headers, "x-end: yes") ? "trailer" : "none", "\n";
		$m = curl_multi_init();
		curl_multi_setopt($m, CURLMOPT_PIPELINING, CURLPIPE_MULTIPLEX);
		$all = [];
		for ($i = 0; $i < 50; $i++) curl_multi_add_handle($m, $all[] = $new("/$i"));
		do { $s = curl_multi_exec($m, $active); if ($active) curl_multi_select($m); } while ($active && $s === CURLM_OK);
		$ok = 0;
		foreach ($all as $i => $c) $ok += curl_multi_getcontent($c) === "HTTP/2.0 GET /$i 0";
		echo $ok;
	`, ca, srv.URL))
	if want := "HTTP/2.0 POST /one 300000|h2|trailer\n50"; code != 0 || out != want {
		t.Errorf("exit %d\n%s", code, out)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(conns) != 2 {
		t.Errorf("%d connections, want one for each part", len(conns))
	}
}

const protocolsWSDL = `<?xml version="1.0"?>
<definitions name="Sum" targetNamespace="urn:sum" xmlns:tns="urn:sum" xmlns="http://schemas.xmlsoap.org/wsdl/"
 xmlns:soap="http://schemas.xmlsoap.org/wsdl/soap/" xmlns:xsd="http://www.w3.org/2001/XMLSchema">
<message name="in"><part name="a" type="xsd:long"/><part name="b" type="xsd:long"/></message>
<message name="out"><part name="sum" type="xsd:long"/></message>
<portType name="port"><operation name="add"><input message="tns:in"/><output message="tns:out"/></operation></portType>
<binding name="bind" type="tns:port"><soap:binding style="rpc" transport="http://schemas.xmlsoap.org/soap/http"/>
<operation name="add"><soap:operation soapAction="urn:sum#add"/><input><soap:body use="literal" namespace="urn:sum"/></input>
<output><soap:body use="literal" namespace="urn:sum"/></output></operation></binding>
<service name="svc"><port name="p" binding="tns:bind"><soap:address location="LOCATION"/></port></service>
</definitions>`

// TestSOAP has PHP on both sides: a SoapServer behind Go's server, and a
// SoapClient that gets the WSDL and calls it.
func TestSOAP(t *testing.T) {
	e := newTestEngine(t)
	var url string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, strings.Replace(protocolsWSDL, "LOCATION", url, 1)) // The client tells of a failure.
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		var out strings.Builder
		if _, err := e.RunCLI(r.Context(), gophper.Options{
			Args: []string{"-r", `
				$s = new SoapServer(null, ["uri" => "urn:sum"]);
				$s->addFunction("add");
				function add($a, $b) { if ($a == 0) throw new SoapFault("Client", "no zero 零"); return $a + $b; }
				$s->handle(stream_get_contents(STDIN));`},
			Stdin: strings.NewReader(string(body)), Stdout: &out, Stderr: &out,
		}); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		_, _ = io.WriteString(w, out.String()) // As above.
	}))
	defer srv.Close()
	url = srv.URL
	out, code := runPHP(t, fmt.Sprintf(`
		$c = new SoapClient(%q, ["trace" => true, "cache_wsdl" => WSDL_CACHE_NONE]);
		echo $c->__getFunctions()[0], "\n";
		var_dump($c->add(2, 3), $c->add(1, 1 << 40));
		try { $c->add(0, 1); } catch (SoapFault $f) { echo $f->faultcode, " ", $f->getMessage(), "\n"; }
		echo str_contains($c->__getLastRequestHeaders(), "urn:sum#add") ? "action" : "none";
	`, url))
	if want := "long add(long $a, long $b)\nint(5)\nint(1099511627777)\nSOAP-ENV:Client no zero 零\naction"; code != 0 || out != want {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// protocolsFTP has files in memory, and one connection for each transfer.
func protocolsFTP(t *testing.T) (string, int) {
	var mu sync.Mutex
	files := map[string][]byte{}
	return servicesServe(t, func(c net.Conn) {
		r := bufio.NewReader(c)
		say := func(format string, args ...any) { _, _ = fmt.Fprintf(c, format+"\r\n", args...) } // The next read fails too.
		var data net.Listener
		transfer := func(do func(net.Conn)) {
			if data == nil {
				say("425 no connection")
				return
			}
			say("150 here it comes")
			d, err := data.Accept()
			if err != nil {
				t.Error(err)
				return
			}
			do(d)
			_ = d.Close()
			_ = data.Close()
			data = nil
			say("226 done")
		}
		say("220 hello")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd, arg, _ := strings.Cut(strings.TrimSpace(line), " ")
			name := strings.TrimPrefix(arg, "/")
			mu.Lock()
			body, ok := files[name]
			mu.Unlock()
			switch strings.ToUpper(cmd) {
			case "USER":
				say("331 password?")
			case "PASS":
				if arg != "secret" {
					say("530 no")
					continue
				}
				say("230 welcome")
			case "PWD":
				say(`257 "/" is here`)
			case "TYPE", "NOOP":
				say("200 fine")
			case "CWD":
				if name != "" && name != "." {
					say("550 no such directory")
					continue
				}
				say("250 fine")
			case "PASV", "EPSV":
				if data, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
					t.Error(err)
					return
				}
				addr, _ := data.Addr().(*net.TCPAddr) // what "tcp" gives
				port := addr.Port
				if strings.EqualFold(cmd, "EPSV") {
					say("229 go (|||%d|)", port)
				} else {
					say("227 go (127,0,0,1,%d,%d)", port>>8, port&255)
				}
			case "STOR":
				transfer(func(d net.Conn) {
					b, err := io.ReadAll(d)
					if err != nil {
						t.Error(err)
					}
					mu.Lock()
					files[name] = b
					mu.Unlock()
				})
			case "NLST":
				transfer(func(d net.Conn) {
					mu.Lock()
					defer mu.Unlock()
					var names []string
					for name := range files {
						names = append(names, name)
					}
					slices.Sort(names)
					for _, name := range names {
						_, _ = fmt.Fprintf(d, "%s\r\n", name) // PHP misses a name then.
					}
				})
			case "QUIT":
				say("221 bye")
				return
			default:
				switch cmd = strings.ToUpper(cmd); {
				case cmd != "RETR" && cmd != "SIZE" && cmd != "DELE":
					say("502 what?")
				case !ok:
					say("550 no such file")
				case cmd == "RETR":
					transfer(func(d net.Conn) { _, _ = d.Write(body) }) // PHP has a short file then.
				case cmd == "SIZE":
					say("213 %d", len(body))
				default:
					mu.Lock()
					delete(files, name)
					mu.Unlock()
					say("250 gone")
				}
			}
		}
	})
}

// TestFTP has the ftp functions, and the ftp:// wrapper.
func TestFTP(t *testing.T) {
	host, port := protocolsFTP(t)
	out, code := runPHP(t, fmt.Sprintf(`
		[$host, $port] = [%q, %d];
		$f = ftp_connect($host, $port);
		var_dump(@ftp_login($f, "me", "wrong"), ftp_login($f, "me", "secret"), ftp_pasv($f, true), ftp_pwd($f));
		$big = random_bytes(500000);
		$in = fopen("php://memory", "w+"); fwrite($in, $big); rewind($in);
		var_dump(ftp_fput($f, "a.bin", $in, FTP_BINARY), ftp_size($f, "a.bin"));
		$out = fopen("php://memory", "w+");
		var_dump(ftp_fget($f, $out, "a.bin", FTP_BINARY));
		rewind($out);
		var_dump(stream_get_contents($out) === $big);
		$part = fopen("php://memory", "w+");
		for ($r = ftp_nb_fget($f, $part, "a.bin", FTP_BINARY); $r === FTP_MOREDATA; $r = ftp_nb_continue($f));
		var_dump($r === FTP_FINISHED, ftell($part));
		$url = "ftp://me:secret@$host:$port";
		var_dump(file_put_contents("$url/b.txt", "日本"), file_get_contents("$url/b.txt"), file_exists("$url/none"));
		var_dump(implode(",", ftp_nlist($f, ".")), ftp_delete($f, "a.bin"), @ftp_delete($f, "a.bin"), implode(",", ftp_nlist($f, ".")), ftp_close($f));
	`, host, port))
	want := `bool(false)
bool(true)
bool(true)
string(1) "/"
bool(true)
int(500000)
bool(true)
bool(true)
bool(true)
int(500000)
int(6)
string(6) "日本"
bool(false)
string(11) "a.bin,b.txt"
bool(true)
bool(false)
string(5) "b.txt"
bool(true)
`
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// TestAddrinfo has a server and a client find their addresses with
// getaddrinfo, and select tell of a bad set.
func TestAddrinfo(t *testing.T) {
	out, code := runPHP(t, `
		$one = fn ($host, $port, $hints) => socket_addrinfo_lookup($host, $port, $hints + ["ai_socktype" => SOCK_STREAM])[0];
		$server = socket_addrinfo_bind($one("127.0.0.1", "0", ["ai_family" => AF_INET, "ai_flags" => AI_PASSIVE | AI_NUMERICHOST]));
		socket_listen($server);
		socket_getsockname($server, $addr, $port);
		$info = $one("127.0.0.1", (string) $port, ["ai_family" => AF_INET]);
		$e = socket_addrinfo_explain($info);
		var_dump($e["ai_family"] === AF_INET, $e["ai_addr"]["sin_addr"], $e["ai_addr"]["sin_port"] === $port);
		$client = socket_addrinfo_connect($info);
		$r = [$server]; $w = $x = null;
		var_dump(socket_select($r, $w, $x, 5));
		$peer = socket_accept($server);
		socket_write($client, "hi");
		var_dump(socket_read($peer, 9));
		var_dump(socket_addrinfo_explain($one("::1", "80", ["ai_family" => AF_INET6]))["ai_addr"]["sin6_addr"]);
		var_dump(@socket_addrinfo_lookup("name.invalid", "80", ["ai_flags" => AI_NUMERICHOST]));
		try { $r = $w = $x = []; stream_select($r, $w, $x, 0); } catch (ValueError $e) { echo "ValueError\n"; }
		var_dump(posix_sysconf(POSIX_SC_PAGESIZE) > 0, posix_sysconf(POSIX_SC_NPROCESSORS_ONLN) > 0, posix_sysconf(POSIX_SC_OPEN_MAX) > 0);
	`)
	want := `bool(true)
string(9) "127.0.0.1"
bool(true)
int(1)
string(2) "hi"
string(3) "::1"
bool(false)
ValueError
bool(true)
bool(true)
bool(true)
`
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s", code, out)
	}
}
