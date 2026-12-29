package gophper_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mpyw/gophper"
)

// TestCompatLongs passes integers above 4 GB, which C's size_t cannot hold
// here, where native PHP takes any.
func TestCompatLongs(t *testing.T) {
	const big = `4294967297` // 2**32 + 1, a 1 once cut short.
	for _, tt := range []struct{ code, want string }{
		{`PHP_INT_MAX`, `9223372036854775807`},
		{`substr("abcdef", 0, ` + big + `)`, `'abcdef'`},
		{`substr("abcdef", ` + big + `)`, `''`},
		{`substr("abcdef", -` + big + `, 2)`, `'ab'`},
		{`substr("abcdef", 0, -` + big + `)`, `''`},
		{`substr("abc", PHP_INT_MIN, PHP_INT_MAX)`, `'abc'`},
		{`substr_replace("abc", "x", ` + big + `)`, `'abcx'`},
		{`substr_replace(["abc"], "x", 1, ` + big + `)`, "array (\n  0 => 'ax',\n)"},
		{`str_split("abc", ` + big + `)`, "array (\n  0 => 'abc',\n)"},
		{`chunk_split("abc", ` + big + `, "|")`, `'abc|'`},
		{`strspn("aaa", "a", ` + big + `)`, `0`},
		{`strspn("aaa", "a", 0, ` + big + `)`, `3`},
		{`number_format(15151, -2)`, `'15,200'`},
		{`number_format(-15151, -1)`, `'-15,150'`},
		{`number_format(PHP_INT_MAX, -18)`, `'9,000,000,000,000,000,000'`},
		{`number_format(5, -30)`, `'0'`},
		{`bin2hex(mb_strcut("a\xc3\xa5b\xc3\xbc", 2, 100, "UTF-8"))`, `'c3a562c3bc'`},
		{`bin2hex(mb_strcut("\x96", 0, 1, "SJIS"))`, `'96'`},
		{`imageresolution(imagecreatetruecolor(1, 1), ` + big + `)`, `ValueError`},
		{`strpos("abc", "b", 4294967296)`, `ValueError`},
		{`stripos("abc", "b", 4294967296)`, `ValueError`},
		{`strrpos("abc", "b", PHP_INT_MIN)`, `ValueError`},
		{`strripos("abc", "b", 4294967296)`, `ValueError`},
		{`substr_count("aaa", "a", 4294967296)`, `ValueError`},
		{`substr_compare("abc", "abd", 4294967296, 2)`, `ValueError`},
		{`substr_compare("abc", "abd", 0, 4294967298)`, `-1`},
		{`mb_substr("abc", ` + big + `)`, `''`},
		{`mb_substr("abc", 0, ` + big + `)`, `'abc'`},
		{`mb_strcut("abc", 0, ` + big + `)`, `'abc'`},
		{`mb_strcut("abc", 1, ` + big + `, "SJIS")`, `'bc'`},
		{`cli_set_process_title("x") . cli_get_process_title()`, `'1x'`},
		{`iconv_substr("abc", 0, ` + big + `)`, `'abc'`},
		{`"abc"[` + big + `] ?? "none"`, `''`},
		{`isset("abc"[` + big + `])`, `false`},
		{`file_get_contents("data:,abcdef", length: ` + big + `)`, `'abcdef'`},
		{`stream_get_contents(fopen("data:,abcdef", "r"), ` + big + `)`, `'abcdef'`},
		{`fwrite(fopen("php://memory", "w"), "abc", ` + big + `)`, `3`},
		{`fgets(fopen("data:,abcdef", "r"), 5)`, `'abcd'`},
		{`filter_var("9000000000", FILTER_VALIDATE_INT)`, `9000000000`},
		{`date("Y-m-d", 4102444800)`, `'2100-01-01'`},
		{`mktime(0, 0, 0, 1, 1, 2100)`, `4102444800`},
		{`unpack("q", pack("q", PHP_INT_MIN))[1] === PHP_INT_MIN`, `true`},
		{`dechex(-1)`, `'ffffffffffffffff'`},
		{`0xFFFFFFFF + 1`, `4294967296`},
		{`crc32("a")`, `3904355907`},
		{`ip2long("255.255.255.255")`, `4294967295`},
		{`strncmp("a", "b", 4294967296)`, `-1`},
		{`strncasecmp("a", "B", 4294967296)`, `-1`},
		{`strrpos("abc", "b", -4294967296)`, `ValueError`},
		{`strripos("abc", "B", -4294967296)`, `ValueError`},
		{`strripos("abc", "bc", -4294967296)`, `ValueError`},
		{`mb_strpos("abc", "b", 4294967296)`, `ValueError`},
		{`mb_strrpos("abc", "b", -4294967296)`, `ValueError`},
		{`mb_stripos("abc", "B", PHP_INT_MIN)`, `ValueError`},
		{`mb_strripos("abc", "B", PHP_INT_MAX)`, `ValueError`},
		{`mb_strpos("aéb", "b", 2)`, `2`},
		{`mb_strpos("abcb", "b", -2)`, `3`},
		{`iconv_strpos("abc", "b", 4294967296, "UTF-8")`, `ValueError`},
		{`preg_replace("/b/", "x", "abb", 4294967296)`, `'axx'`},
		{`preg_replace("/b/", "x", "abb", 4294967297)`, `'axx'`},
		{`preg_replace("/b/", "x", "abb", 1)`, `'axb'`},
		{`preg_replace("/b/", "x", "abb", PHP_INT_MIN)`, `'axx'`},
		{`preg_replace_callback("/b/", fn() => "y", "abb", 4294967297)`, `'ayy'`},
		{`preg_match_all("/b/", "abb", $m, 0, 4294967296)`, `false`},
		{`preg_match_all("/b/", "abb", $m, 0, -4294967296)`, `2`},
		{`preg_match_all("/b/", "abb", $m, 0, -1)`, `1`},
		{`version_compare("1.20240101120000", "1.20250101120000")`, `-1`},
		{`version_compare("4000000000", "3000000000")`, `1`},
		{`(new IntlDateFormatter("en_US", 0, 0, "UTC", null, "yyyy-MM-dd"))->parse("2050-01-01")`, `2524608000`},
		{`date("B", 5000000000)`, `'412'`},
		{`idate("B", 5000000000)`, `412`},
		{`date("B", -1)`, `'041'`},
		{`jdtojulian(2147483648)`, `'10/18/5874777'`},
		{`jdmonthname(4294967297, 1)`, `'December'`},
		{`bcround("1.5", PHP_INT_MIN, RoundingMode::TowardsZero)`, `'0'`},
		{`bcround("155", -2)`, `'200'`},
		{`gmp_export(1, 1 << 61)`, `ValueError`},
		{`bcround("1.5", 4294967296)`, `ValueError`},
		{`fseek($f = fopen("php://memory", "w+"), 1 << 32) . (ftell($f) > 0 ? "far" : "start")`, `'0far'`},
		{`[ftruncate($f = tmpfile(), 5 << 30), fstat($f)["size"] === 5 << 30, ftruncate($f, 3), fstat($f)["size"]] === [true, true, true, 3]`, `true`},
	} {
		got, code := runPHP(t, `ini_set("date.timezone", "UTC"); try { var_export(@`+tt.code+`); } catch (Error $e) { echo get_class($e); }`)
		if got != tt.want || code != 0 {
			t.Errorf("%s: %s (exit %d), want %s", tt.code, got, code, tt.want)
		}
	}
}

// TestCompatHugeAllocations asks for more than 4 GB. A block of the size
// that is left after a cut would be written past its end.
func TestCompatHugeAllocations(t *testing.T) {
	for _, code := range []string{
		`str_repeat("ab", 4294967297)`,
		`str_pad("a", 4294967298)`,
		`mb_str_pad("a", 4294967298)`,
		`random_bytes(4294967297)`,
		`fread(fopen("data:,abcdef", "r"), 4294967297)`,
		`(new Random\Randomizer)->getBytes(4294967297)`,
		`$a = new SplFixedArray(4294967297); $a[5] = 1`,
		`$a = new SplFixedArray(1); $a->setSize(4294967297); $a[5] = 1`,
		`$s = "abc"; $s[4294967297] = "x"`,
		`hash_pbkdf2("sha256", "a", "b", 1, 137438953473)`,
		`bcround("1.5", PHP_INT_MIN, RoundingMode::AwayFromZero)`,
		`@metaphone("Thompson", 4294967296)`,
		`$f = fopen("php://memory", "w+"); fwrite($f, "abc"); ftruncate($f, 4294967297)`,
	} {
		out, exit := runPHP(t, `ini_set("memory_limit", "64M"); `+code+`; echo "went on";`)
		// The others are for what no memory_limit would allow. PHP ends there.
		if exit == 0 || !strings.Contains(out, "Allowed memory size") && !strings.Contains(out, "Hard memory limit") &&
			!strings.Contains(out, "Possible integer overflow in memory allocation") {
			t.Errorf("%s: exit %d, %.200s", code, exit, out)
		}
	}
}

// TestCompatCertificateDays signs certificates that end after 2038. C's long
// cannot count the seconds until then.
func TestCompatCertificateDays(t *testing.T) {
	got, code := runPHP(t, `
		$k = openssl_pkey_new(["private_key_type" => OPENSSL_KEYTYPE_EC, "curve_name" => "prime256v1"]);
		$c = openssl_csr_new(["commonName" => "x"], $k);
		foreach ([365, 30000, 365000, 3000000, PHP_INT_MAX] as $days) {
			$x = @openssl_csr_sign($c, null, $k, $days);
			$x = $x ? openssl_x509_parse($x) : null;
			echo $x ? ($x["validTo_time_t"] - $x["validFrom_time_t"]) / 86400 : "none", " ";
		}`)
	if want := "365 30000 365000 none none "; got != want || code != 0 {
		t.Errorf("%s (exit %d), want %s", got, code, want)
	}
}

// TestCompatIconv has what glibc's iconv does and musl's does not.
func TestCompatIconv(t *testing.T) {
	for _, tt := range []struct{ code, want string }{
		{`@iconv("UTF-8", "ASCII", "é")`, `false`},
		{`iconv("UTF-8", "ISO-8859-1//IGNORE", "a日b")`, `'ab'`},
		{`iconv("UTF-8", "ASCII//TRANSLIT", "Žluťoučký “x” €")`, `'Zlutoucky "x" EUR'`},
		{`iconv("MACINTOSH", "UTF-8", "\x8e")`, `'é'`},
		{`iconv("UTF-8", "CP852", "ž") === "\xa7"`, `true`},
		{`bin2hex(iconv("UTF-8", "GBK", "中文"))`, `'d6d0cec4'`},
		{`bin2hex(iconv("UTF-8", "GB18030", "中😀"))`, `'d6d09439fc36'`},
		{`bin2hex(iconv("UTF-8", "EUC-JP", "丂"))`, `'8fb0a1'`},
		{`iconv("EUC-JP", "UTF-8", "\x8f\xb0\xa1")`, `'丂'`},
		{`iconv("ISO-2022-JP", "UTF-8", iconv("UTF-8", "ISO-2022-JP", "漢字kana"))`, `'漢字kana'`},
		{`inet_ntop(inet_pton("::1.2.3.4"))`, `'::1.2.3.4'`},
		{`inet_ntop(inet_pton("::1"))`, `'::1'`},
		{`inet_ntop(inet_pton("::ffff:1.2.3.4"))`, `'::ffff:1.2.3.4'`},
	} {
		if got, code := runPHP(t, `var_export(`+tt.code+`);`); got != tt.want || code != 0 {
			t.Errorf("%s: %s (exit %d), want %s", tt.code, got, code, tt.want)
		}
	}
}

// TestCompatModes checks that new files are as private as the script asks.
func TestCompatModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no permission bits")
	}
	dir := t.TempDir()
	var out bytes.Buffer
	code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args: []string{"-r", fmt.Sprintf(`chdir(%q); $first = umask();
			umask(0022); mkdir('a', 0700); mkdir('b', 0555); mkdir('c'); mkdir('d/e', 0750, true); touch('f'); $g = tempnam('.', 'g'); rename($g, 'g');
			umask(0077); mkdir('h'); file_put_contents('i', ''); copy('i', 'j');
			umask(0); mkdir('k'); mkdir('l', 01777); file_put_contents('m', ''); fopen('n', 'x'); chmod('i', 0600); file_put_contents('i', 'again');
			clearstatcache(); foreach (['a', 'b', 'c', 'd', 'd/e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm', 'n'] as $f) printf('%%s %%o ', $f, fileperms($f) & 07777);
			printf('%%o %%d', $first, is_writable('b'));`, gophper.HostToGuest(dir))},
		FS: gophper.HostFS(), HostPath: gophper.HostPaths, Stdout: &out, Stderr: &out,
	})
	want := fmt.Sprintf("a 700 b 555 c 755 d 750 d/e 750 f 644 g 600 h 700 i 600 j 600 k 777 l 1777 m 666 n 666 %o %d", compatUmask(), compatRootWrites())
	if out.String() != want || code != 0 || err != nil {
		t.Errorf("got  %s (exit %d, %v)\nwant %s", out.String(), code, err, want)
	}
}

// compatRootWrites is 1 for root, who may write anywhere.
func compatRootWrites() int {
	if os.Getuid() == 0 {
		return 1
	}
	return 0
}

// TestCompatChildFiles gives a child a file that PHP has open. The two share
// its position, and so do two streams of the child in one file.
func TestCompatChildFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	file := gophper.HostToGuest(filepath.Join(t.TempDir(), "f"))
	for _, tt := range []struct{ name, code, want string }{
		{"stdout and stderr in one file", `$t = tmpfile(); fwrite($t, "0"); proc_close(proc_open(['sh', '-c', 'printf 1; printf 2 >&2; printf 3; printf 4 >&2'], [1 => $t, 2 => $t], $p)); fwrite($t, "5"); rewind($t); echo stream_get_contents($t);`, "012345"},
		{"redirect", fmt.Sprintf(`proc_close(proc_open(['sh', '-c', 'printf 1; printf 2 >&2; printf 3'], [1 => ['file', %[1]q, 'w'], 2 => ['redirect', 1]], $p)); echo file_get_contents(%[1]q);`, file), "123"},
		{"PHP goes on after the child", fmt.Sprintf(`$h = fopen(%[1]q, 'w'); fwrite($h, 'a'); proc_close(proc_open(['printf', 'b'], [1 => $h], $p)); fwrite($h, 'c'); echo file_get_contents(%[1]q);`, file), "abc"},
		{"a child reads the rest", fmt.Sprintf(`file_put_contents(%[1]q, "1\n2\n"); $h = fopen(%[1]q, 'r'); stream_set_read_buffer($h, 0); fseek($h, 2); proc_close(proc_open(['cat'], [$h, 1 => ['pipe', 'w']], $p)); var_export(fgets($h));`, file), "false"},
		{"append", fmt.Sprintf(`file_put_contents(%[1]q, 'x'); $h = fopen(%[1]q, 'a'); proc_close(proc_open(['printf', 'y'], [1 => $h], $p)); fwrite($h, 'z'); echo file_get_contents(%[1]q);`, file), "xyz"},
		{"its own process ID", `$p = proc_open(['sh', '-c', 'echo $PPID'], [1 => ['pipe', 'w']], $x); var_export((int) fgets($x[1]) === getmypid());`, "true"},
	} {
		var out bytes.Buffer
		code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
			Args: []string{"-r", tt.code}, FS: gophper.HostFS(), HostPath: gophper.HostPaths, Processes: true, Stdout: &out, Stderr: &out,
		})
		if out.String() != tt.want || code != 0 || err != nil {
			t.Errorf("%s: %q (exit %d, %v), want %q", tt.name, out.String(), code, err, tt.want)
		}
	}
}

// TestCompatEmptyPath has functions that would take an empty path for the
// working directory, and change it.
func TestCompatEmptyPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
		Args: []string{"-r", `
			touch("a");
			foreach (["chmod" => [0], "chown" => [posix_getuid()], "lchown" => [posix_getuid()], "chgrp" => [posix_getgid()], "chdir" => [], "touch" => [], "rmdir" => [], "stat" => [], "file_exists" => []] as $f => $args) {
				if (@$f("", ...$args)) echo $f, " ";
			}
			if (@chmod("./" . str_repeat("x/../", 2000) . "a", 0)) echo "long ";
			try { copy("a", ""); } catch (ValueError $e) { echo $e->getMessage(); }`},
		Stdout: &out, Stderr: &out, Dir: gophper.HostToGuest(dir), FS: gophper.HostFS(), HostPath: gophper.HostPaths,
	})
	if err != nil || code != 0 || out.String() != "Path must not be empty" {
		t.Errorf("%q (exit %d, %v)", out.String(), code, err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o755 {
		t.Errorf("the working directory has mode %v", info.Mode())
	}
}

// What stat(), touch() and the like know of files, against the host's.
func TestCompatFiles(t *testing.T) {
	dir := t.TempDir()
	for _, tt := range []struct{ name, code, want string }{
		{"up a directory", `mkdir("a/b", 0777, true); $d = getcwd(); chdir("a/b"); chdir(".."); echo getcwd() === "$d/a" ? "yes" : getcwd(); chdir("b/../../"); echo getcwd() === $d ? "yes" : getcwd();`, "yesyes"},
		{"a missing directory", `var_dump(@chdir("missing"));`, "bool(false)\n"},
		{"blocks", `file_put_contents("f", str_repeat("x", 5000)); $s = stat("f"); echo $s["blksize"] >= 512, $s["blocks"] >= 8; fseek($h = fopen("f", "r"), 1); echo fstat($h)["blocks"] >= 8;`, "111"},
		{"times", `foreach ([1600000000, 100, 0, -1, -100000] as $t) { touch("t", $t, $t); clearstatcache(); echo filemtime("t") - $t, fileatime("t") - $t, " "; }`, "00 00 00 00 00 "},
		{"touch now", `touch("n"); echo abs(filemtime("n") - time()) < 60;`, "1"},
		{"disk space", `echo disk_total_space(".") >= disk_free_space(".") && disk_free_space(".") > 0 ? "yes" : "no"; var_dump(@disk_free_space("missing"));`, "yesbool(false)\n"},
		{"a wrong whence", `$h = fopen("f", "r"); fread($h, 3); echo fseek($h, 0, 512), ftell($h);`, "-13"},
		{"pathconf", `var_dump(posix_pathconf("missing", POSIX_PC_NAME_MAX)); echo posix_pathconf(".", POSIX_PC_NAME_MAX);`, "bool(false)\n255"},
		{"strptime", `$t = @strptime("2020-12-31", "%Y-%m-%d"); echo $t["tm_wday"], " ", $t["tm_yday"]; $t = @strptime("10:20", "%H:%M"); echo " ", $t["tm_mday"], $t["tm_wday"]; $t = @strptime("1 JST 2", "%H %Z %M"); echo " ", $t["tm_hour"], $t["tm_min"], json_encode(@strptime("x", "%Z %M"));`, "4 365 00 12false"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			code, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
				Args: []string{"-r", tt.code}, Stdout: &out, Stderr: &out,
				Dir: gophper.HostToGuest(dir), FS: gophper.HostFS(), HostPath: gophper.HostPaths,
			})
			if err != nil || code != 0 || out.String() != tt.want {
				t.Errorf("%q (exit %d, %v), want %q", out.String(), code, err, tt.want)
			}
		})
	}
}

// Names that only ICU knows are no locales, as PHP code tests for Windows'.
func TestCompatLocaleNames(t *testing.T) {
	for name, want := range map[string]bool{
		"de_DE": true, "de_DE.UTF-8": true, "en_US.utf8": true, "ca_ES": true, "sr_RS@latin": true, "fil_PH": true, "es_419": true,
		"deu_deu": false, "de_de": false, "DE_DE": false, "deu_DE": false, "de_DE.ISO8859-1": false, "xx_XX": false,
	} {
		var out bytes.Buffer
		_, err := newTestEngine(t).RunCLI(context.Background(), gophper.Options{
			Args: []string{"-r", `echo json_encode(setlocale(LC_ALL, $argv[1]));`, "--", name}, Stdout: &out, Stderr: &out,
		})
		if got := out.String() == `"`+name+`"`; err != nil || got != want {
			t.Errorf("%s: %s (%v), want known: %t", name, &out, err, want)
		}
	}
}
