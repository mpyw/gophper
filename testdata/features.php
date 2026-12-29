<?php

// The checks of TestFeatures: one or more for each part of PHP that needs a
// library, a system call or data of its own. Each prints a line, "ok NAME" or
// "not ok NAME: what it got". The first argument is a directory for files.

error_reporting(E_ALL);
set_error_handler(function (int $level, string $message, string $file, int $line) {
    if (!(error_reporting() & $level)) {
        return false;
    }
    throw new ErrorException($message, 0, $level, $file, $line);
});
$dir = $argv[1];

function t(string $name, callable $f, mixed $want = true): void
{
    try {
        $got = $f();
    } catch (Throwable $e) {
        $got = get_class($e) . ': ' . $e->getMessage();
    }
    if ($got === $want) {
        echo "ok $name\n";
        return;
    }
    $show = fn (mixed $v) => json_encode($v, JSON_UNESCAPED_UNICODE | JSON_INVALID_UTF8_SUBSTITUTE | JSON_UNESCAPED_SLASHES);
    echo "not ok $name: ", $show($got), ', want ', $show($want), "\n";
}

// gmp
t('gmp pow', fn() => gmp_strval(gmp_pow(2, 200)), '1606938044258990275541962092341162602522202993782792835301376');
t('gmp ops', fn() => (string) (gmp_init('0xff') * 3 - gmp_fact(5)), '645');
t('gmp prime', fn() => gmp_prob_prime('170141183460469231731687303715884105727') > 0);
t('gmp powm', fn() => gmp_strval(gmp_powm(3, 1000, '1000000007')), bcpowmod('3', '1000', '1000000007'));
t('gmp invert', fn() => gmp_strval(gmp_invert(3, 11)), '4');
t('gmp root', fn() => gmp_strval(gmp_root('1000000000000000000000', 3)), '10000000');
t('gmp export', fn() => bin2hex(gmp_export(gmp_init('123456789012345678901234567890'))), '018ee90ff6c373e0ee4e3f0ad2');
t('gmp serialize', fn() => (string) unserialize(serialize(gmp_init('-99999999999999999999'))), '-99999999999999999999');
t('gmp gcdext', fn() => array_map('gmp_strval', gmp_gcdext(12, 21)), ['g' => '3', 's' => '2', 't' => '-1']);

// argon2
foreach ([PASSWORD_ARGON2I, PASSWORD_ARGON2ID] as $a) {
    t("argon {$a}", fn() => password_verify('x', password_hash('x', $a, ['memory_cost' => 1024, 'time_cost' => 2])));
}
t('argon wrong', fn() => password_verify('y', password_hash('x', PASSWORD_ARGON2ID, ['memory_cost' => 1024, 'time_cost' => 2])), false);
t('argon needs', fn() => password_needs_rehash(password_hash('x', PASSWORD_ARGON2ID, ['memory_cost' => 1024, 'time_cost' => 2]), PASSWORD_ARGON2ID, ['memory_cost' => 1024, 'time_cost' => 2]), false);
t('blake2b', fn() => bin2hex(sodium_crypto_generichash('abc', '', 64)), 'ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d17d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923');
t('sodium pw', fn() => sodium_crypto_pwhash_str_verify(sodium_crypto_pwhash_str('x', 1, 8192), 'x'));

// gd formats
foreach (['webp', 'avif', 'png', 'jpeg', 'gif', 'bmp', 'wbmp', 'xbm', 'gd', 'gd2'] as $f) {
    t("gd {$f}", function () use ($f) {
        $i = imagecreatetruecolor(20, 10);
        imagefill($i, 0, 0, imagecolorallocate($i, 200, 30, 30));
        ob_start();
        ("image{$f}")($i, ...$f === 'xbm' ? [null] : []);
        $d = ob_get_clean();
        if (strlen($d) < 10) {
            return 'empty';
        }
        if (in_array($f, ['xbm', 'wbmp'])) {
            return true;
        }
        if (in_array($f, ['gd', 'gd2'])) {
            file_put_contents($GLOBALS['dir'] . '/x.gd', $d);
            $j = ("imagecreatefrom{$f}")($GLOBALS['dir'] . '/x.gd');
        } else {
            $j = imagecreatefromstring($d);
        }
        $c = imagecolorsforindex($j, imagecolorat($j, 5, 5));
        return imagesx($j) === 20 && abs($c['red'] - 200) < 12 && abs($c['green'] - 30) < 12;
    });
}
t('gd avif size', function () {
    $i = imagecreatetruecolor(20, 10);
    imageavif($i, $GLOBALS['dir'] . '/a.avif');
    $s = getimagesize($GLOBALS['dir'] . '/a.avif');
    return [$s[0], $s[1], $s['mime']];
}, [20, 10, 'image/avif']);
t('gd ttf', function () {
    foreach (['/System/Library/Fonts/Supplemental/Arial.ttf', '/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf'] as $p) {
        if (is_file($p)) {
            $b = imagettfbbox(20, 0, $p, 'Hello');
            $i = imagecreatetruecolor(100, 40);
            $r = imagettftext($i, 20, 0, 5, 30, 0xffffff, $p, 'Hello');
            return $b[2] > 40 && $b[2] < 90 && count($r) === 8;
        }
    }
    return 'no font';
});

// soap
t('soap server', function () {
    $s = new SoapServer(null, ['uri' => 'urn:x']);
    $s->addFunction('add');
    ob_start();
    @$s->handle('<?xml version="1.0"?><SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" xmlns:xsd="http://www.w3.org/2001/XMLSchema" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><SOAP-ENV:Body><add><a xsi:type="xsd:int">2</a><b xsi:type="xsd:int">3</b></add></SOAP-ENV:Body></SOAP-ENV:Envelope>');
    return str_contains(ob_get_clean(), '<return xsi:type="xsd:int">5</return>');
});
function add($a, $b)
{
    return $a + $b;
}

// curl features
t('curl http2', fn() => (bool) (curl_version()['features'] & CURL_VERSION_HTTP2));
t('curl br', fn() => (bool) (curl_version()['features'] & CURL_VERSION_BROTLI));
t('curl protocols', fn() => array_values(array_diff(['http', 'https', 'ftp', 'ftps', 'file', 'ws', 'wss'], curl_version()['protocols'])), []);

// ftp class
t('ftp', fn() => function_exists('ftp_connect') && function_exists('ftp_ssl_connect'));

// ICU
t('icu ja', fn() => (new NumberFormatter('ja_JP', NumberFormatter::CURRENCY))->formatCurrency(1234, 'JPY'), '￥1,234');
t('icu fr', fn() => (new IntlDateFormatter('fr_FR', IntlDateFormatter::FULL, IntlDateFormatter::NONE, 'UTC'))->format(0), 'jeudi 1 janvier 1970');
t('icu sw', fn() => (new IntlDateFormatter('sw', IntlDateFormatter::FULL, IntlDateFormatter::NONE, 'UTC'))->format(0), 'Alhamisi, 1 Januari 1970');
t('icu zu', fn() => Locale::getDisplayLanguage('ja', 'zu'), 'isi-Japanese');
t('icu locales', fn() => count(ResourceBundle::getLocales('')) > 700);
t('icu collate', function () {
    $a = ['z', 'ä', 'a'];
    (new Collator('sv'))->sort($a);
    return $a;
}, ['a', 'z', 'ä']);
t('icu translit', fn() => transliterator_transliterate('Katakana-Latin', 'カタカナ'), 'katakana');
t('icu spoof', fn() => (new Spoofchecker())->isSuspicious('раypal'));
t('icu break th', function () {
    $i = IntlBreakIterator::createWordInstance('th');
    $i->setText('สวัสดีชาวโลก');
    return iterator_count($i) > 2;
});

// locale
t('setlocale C', fn() => setlocale(LC_ALL, 'C'), 'C');
t('setlocale de', fn() => setlocale(LC_ALL, 'de_DE.UTF-8'), 'de_DE.UTF-8');
t('localeconv de', fn() => [localeconv()['decimal_point'], localeconv()['thousands_sep'], localeconv()['int_curr_symbol']], [',', '.', 'EUR ']);
t('printf %g de', fn() => sprintf('%.2f %.2F', 1.5, 1.5), '1,50 1.50');
t('strcoll', fn() => @strcoll('ä', 'z') < 0);
t('langinfo', fn() => nl_langinfo(MON_3), 'März');
t('setlocale bad', fn() => setlocale(LC_ALL, 'xx_NOPE'), false);
t('setlocale back', fn() => setlocale(LC_ALL, 'C'), 'C');
t('sprintf C', fn() => sprintf('%.2f', 1.5), '1.50');

// gettext
t('gettext', function () {
    @mkdir($GLOBALS['dir'] . '/loc/de/LC_MESSAGES', 0777, true);
    $o = ['', 'Hello', '%d file' . "\x00" . '%d files'];
    $tr = ["Content-Type: text/plain; charset=UTF-8\nPlural-Forms: nplurals=2; plural=(n != 1);\n", 'Hallo', '%d Datei' . "\x00" . '%d Dateien'];
    array_multisort($o, $tr);
    $c = count($o);
    $h = 28;
    $data = '';
    $ot = '';
    $tt = '';
    $at = $h + 16 * $c;
    foreach ($o as $s) {
        $ot .= pack('VV', strlen($s), $at + strlen($data));
        $data .= $s . "\x00";
    }
    foreach ($tr as $s) {
        $tt .= pack('VV', strlen($s), $at + strlen($data));
        $data .= $s . "\x00";
    }
    file_put_contents($GLOBALS['dir'] . '/loc/de/LC_MESSAGES/app.mo', pack('V7', 0x950412de, 0, $c, $h, $h + 8 * $c, 0, 0) . $ot . $tt . $data);
    putenv('LANGUAGE=de');
    setlocale(LC_ALL, 'de_DE.UTF-8');
    bindtextdomain('app', $GLOBALS['dir'] . '/loc');
    textdomain('app');
    $r = [_('Hello'), sprintf(ngettext('%d file', '%d files', 3), 3), _('None')];
    setlocale(LC_ALL, 'C');
    putenv('LANGUAGE');
    return $r;
}, ['Hallo', '3 Dateien', 'None']);

// readline
t('readline', fn() => function_exists('readline') && is_array(readline_info()));
t('readline hist', function () {
    readline_add_history('abc');
    readline_write_history($GLOBALS['dir'] . '/h');
    readline_clear_history();
    readline_read_history($GLOBALS['dir'] . '/h');
    return readline_list_history();
}, ['abc']);

// sockets
t('sockets tcp', function () {
    $s = socket_create(AF_INET, SOCK_STREAM, SOL_TCP);
    socket_set_option($s, SOL_SOCKET, SO_REUSEADDR, 1);
    socket_bind($s, '127.0.0.1', 0);
    socket_listen($s);
    socket_getsockname($s, $a, $p);
    $c = socket_create(AF_INET, SOCK_STREAM, 0);
    socket_connect($c, '127.0.0.1', $p);
    $x = socket_accept($s);
    socket_write($c, "hi\n");
    $r = socket_read($x, 10, PHP_NORMAL_READ);
    return [$a, trim($r), socket_get_option($s, SOL_SOCKET, SO_REUSEADDR) !== 0];
}, ['127.0.0.1', 'hi', true]);
t('sockets udp6', function () {
    $s = socket_create(AF_INET6, SOCK_DGRAM, SOL_UDP);
    socket_bind($s, '::1', 0);
    socket_getsockname($s, $a, $p);
    $c = socket_create(AF_INET6, SOCK_DGRAM, SOL_UDP);
    socket_sendto($c, 'data', 4, 0, '::1', $p);
    $n = socket_recvfrom($s, $b, 100, 0, $f, $fp);
    return [$n, $b, $f, $fp > 0];
}, [4, 'data', '::1', true]);
t('sockets pair', function () {
    socket_create_pair(AF_UNIX, SOCK_STREAM, 0, $p);
    socket_write($p[0], 'x');
    $r = [$p[1]];
    $w = null;
    $e = null;
    $n = socket_select($r, $w, $e, 1);
    return [$n, socket_read($p[1], 5)];
}, [1, 'x']);
t('sockets import', function () {
    $s = stream_socket_server('tcp://127.0.0.1:0');
    $x = socket_import_stream($s);
    socket_getsockname($x, $a, $p);
    return stream_socket_get_name($s, false) === "{$a}:{$p}";
});
t('sockets refused', function () {
    $c = socket_create(AF_INET, SOCK_STREAM, 0);
    @socket_connect($c, '127.0.0.1', 1);
    return socket_last_error($c) === SOCKET_ECONNREFUSED;
});
t('sockets msg', function () {
    socket_create_pair(AF_UNIX, SOCK_DGRAM, 0, $p);
    $n = socket_sendmsg($p[0], ['iov' => ['ab', 'cd']], 0);
    $m = ['name' => [], 'buffer_size' => 100, 'controllen' => 100];
    socket_recvmsg($p[1], $m, 0);
    return [$n, $m['iov']];
}, [4, ['abcd']]);

// IPC
t('shmop', function () {
    $k = random_int(1, 1 << 30);
    $s = shmop_open($k, 'c', 0644, 100);
    shmop_write($s, 'hey', 0);
    $r = shmop_read(shmop_open($k, 'a', 0, 0), 0, 3);
    shmop_delete($s);
    return $r;
}, 'hey');
t('sem', function () {
    $s = sem_get(random_int(1, 1 << 30));
    return [sem_acquire($s), sem_release($s), sem_remove($s)];
}, [true, true, true]);
t('msg', function () {
    $q = msg_get_queue(random_int(1, 1 << 30));
    msg_send($q, 2, ['a' => 1]);
    msg_receive($q, 0, $ty, 1000, $m);
    msg_remove_queue($q);
    return [$ty, $m];
}, [2, ['a' => 1]]);

// fork
t('fork', function () {
    $pid = pcntl_fork();
    if ($pid === 0) {
        exit(7);
    }
    pcntl_waitpid($pid, $st);
    return [pcntl_wifexited($st), pcntl_wexitstatus($st)];
}, [true, 7]);
t('fork mem', function () {
    $x = 1;
    $s = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
    if (($pid = pcntl_fork()) === 0) {
        $x++;
        fwrite($s[1], "{$x} " . posix_getppid());
        exit(0);
    }
    fclose($s[1]);
    $r = stream_get_contents($s[0]);
    pcntl_waitpid($pid, $st);
    return [$r, $x];
}, ['2 ' . getmypid(), 1]);
t('fork kill', function () {
    if (($pid = pcntl_fork()) === 0) {
        sleep(30);
        exit;
    }
    posix_kill($pid, SIGTERM);
    pcntl_waitpid($pid, $st);
    return [pcntl_wifsignaled($st), pcntl_wtermsig($st)];
}, [true, SIGTERM]);

// fibers
t('fiber', function () {
    $f = new Fiber(function ($a) {
        $b = Fiber::suspend($a + 1);
        return $b * 2;
    });
    $x = $f->start(1);
    $f->resume(10);
    return [$x, $f->getReturn()];
}, [2, 20]);
t('fiber many', function () {
    $s = 0;
    $fs = [];
    for ($i = 0; $i < 500; $i++) {
        $f = new Fiber(function () use ($i) {
            return Fiber::suspend($i);
        });
        $s += $f->start();
        $fs[] = $f;
    }
    foreach ($fs as $f) {
        $f->resume(1);
    }
    return $s;
}, 124750);
t('fiber throw', function () {
    $f = new Fiber(function () {
        try {
            Fiber::suspend();
        } catch (Exception $e) {
            return $e->getMessage();
        }
    });
    $f->start();
    $f->throw(new Exception('up'));
    return $f->getReturn();
}, 'up');

// pty
t('pty', function () {
    $p = proc_open(['sh', '-c', 'test -t 1 && echo tty; read x; echo "got $x"'], [['pty'], ['pty'], ['pty']], $pipes);
    fwrite($pipes[0], "in\n");
    $o = '';
    while (!str_contains($o, 'got in')) {
        $c = fread($pipes[1], 100);
        if ($c === '' || $c === false) {
            break;
        }
        $o .= $c;
    }
    proc_close($p);
    return str_contains($o, 'tty') && str_contains($o, 'got in');
});
t('sqlite wal', function () {
    $f = $GLOBALS['dir'] . '/wal' . getmypid() . '.db';
    @unlink($f);
    $a = new PDO("sqlite:{$f}");
    $m = $a->query('PRAGMA journal_mode=WAL')->fetchColumn();
    $a->exec('CREATE TABLE t(x)');
    $b = new SQLite3($f);
    $a->beginTransaction();
    $a->exec('INSERT INTO t VALUES(1)');
    $r = $b->querySingle('SELECT count(*) FROM t');
    $a->commit();
    return [$m, $r, $b->querySingle('SELECT count(*) FROM t'), is_file("{$f}-shm")];
}, ['wal', 0, 1, true]);
t('sqlite fork', function () {
    $f = $GLOBALS['dir'] . '/wf' . getmypid() . '.db';
    @unlink($f);
    (new PDO("sqlite:{$f}"))->exec('PRAGMA journal_mode=WAL; CREATE TABLE t(x)');
    $ps = [];
    for ($i = 0; $i < 4; $i++) {
        if (!$ps[] = pcntl_fork()) {
            $d = new PDO("sqlite:{$f}");
            $d->exec('PRAGMA busy_timeout=20000');
            for ($j = 0; $j < 50; $j++) {
                $d->exec("INSERT INTO t VALUES({$j})");
            }
            exit(0);
        }
    }
    foreach ($ps as $p) {
        pcntl_waitpid($p, $st);
        if ($st) {
            return "status {$st}";
        }
    }
    return (int) (new PDO("sqlite:{$f}"))->query('SELECT count(*) FROM t')->fetchColumn();
}, 200);
t('sqlite native', function () {
    $f = $GLOBALS['dir'] . '/n' . getmypid() . '.db';
    @unlink($f);
    $d = new PDO("sqlite:{$f}");
    $d->exec('PRAGMA journal_mode=WAL; CREATE TABLE t(x)');
    $d->exec('BEGIN IMMEDIATE');
    exec('sqlite3 ' . escapeshellarg($f) . ' "INSERT INTO t VALUES(2)" 2>&1', $o);
    $d->exec('COMMIT');
    exec('sqlite3 ' . escapeshellarg($f) . ' "INSERT INTO t VALUES(3)" 2>&1', $o2);
    return [str_contains(implode($o), 'locked'), $o2, (int) $d->query('SELECT x FROM t')->fetchColumn()];
}, [true, [], 3]);
t('sqlite busy', function () {
    $f = $GLOBALS['dir'] . '/busy.db';
    $a = new SQLite3($f);
    $a->exec('CREATE TABLE t(x)');
    $a->exec('BEGIN IMMEDIATE');
    $b = new SQLite3($f);
    $b->enableExceptions(true);
    try {
        $b->exec('INSERT INTO t VALUES(1)');
        return 'written';
    } catch (Exception $e) {
        return $e->getMessage();
    }
}, 'database is locked');

// what a parent learns of its children
t('child usage', function () {
    $p = proc_open(['sh', '-c', 'i=0; while [ $i -lt 100000 ]; do i=$((i+1)); done'], [], $pipes);
    pcntl_waitpid(proc_get_status($p)['pid'], $st, 0, $u);
    return $u['ru_utime.tv_sec'] * 1000000 + $u['ru_utime.tv_usec'] > 0;
});
t('fork waitid', function () {
    if (($pid = pcntl_fork()) === 0) {
        exit(5);
    }
    pcntl_waitid(P_PID, $pid, $i, WEXITED | WNOWAIT);
    $again = pcntl_waitpid($pid, $st);
    return [$i['pid'] === $pid, $i['status'], $again === $pid, pcntl_wexitstatus($st)];
}, [true, 5, true, 5]);
t('fork sigwaitinfo', function () {
    pcntl_sigprocmask(SIG_BLOCK, [SIGCHLD], $old);
    if (($pid = pcntl_fork()) === 0) {
        exit(3);
    }
    $n = pcntl_sigwaitinfo([SIGCHLD], $i);
    pcntl_waitpid($pid, $st);
    pcntl_sigprocmask(SIG_SETMASK, $old);
    return [$n === SIGCHLD, $i['pid'] === $pid, $i['status']];
}, [true, true, 3]);

// curl on a socket of its own
t('curl address', function () {
    $s = stream_socket_server('tcp://127.0.0.1:0');
    $c = curl_init('http://' . stream_socket_get_name($s, false) . '/');
    curl_setopt($c, CURLOPT_PREREQFUNCTION, function ($c, $to, $from) {
        $GLOBALS['curl'] = [$to, $from];
        return CURL_PREREQFUNC_ABORT;
    });
    curl_exec($c);
    return [$GLOBALS['curl'], curl_getinfo($c, CURLINFO_LOCAL_IP), curl_getinfo($c, CURLINFO_LOCAL_PORT) > 0];
}, [['127.0.0.1', '127.0.0.1'], '127.0.0.1', true]);
t('curl ipv6', function () {
    $s = stream_socket_server('tcp://[::1]:0');
    $c = curl_init('http://' . stream_socket_get_name($s, false) . '/');
    curl_setopt($c, CURLOPT_CONNECT_ONLY, true);
    return [curl_exec($c), curl_getinfo($c, CURLINFO_PRIMARY_IP)];
}, [true, '::1']);

// serializers and data structures
$data = ['a' => [1, -1, PHP_INT_MAX, PHP_INT_MIN, 1.5, null, true, "\xff\x00"], 'b' => new ArrayObject([1, 2])];
t('igbinary', fn() => igbinary_unserialize(igbinary_serialize($data)) == $data);
t('msgpack', fn() => msgpack_unpack(msgpack_pack($data)) == $data);
t('msgpack reset', function () {
    $m = new MessagePack(false);
    $m->setOption(MessagePack::OPT_PHPONLY, false);
    $keep = [1, 2];
    unset($m);
    $m = new MessagePack(false);
    return [$m->unpack($m->pack([1, [2]])), $keep];
}, [[1, [2]], [1, 2]]);
t('ds', function () {
    $v = new Ds\Seq([3, 1, 2]);
    $v->sort();
    $m = new Ds\Map(['k' => 1]);
    $h = new Ds\Heap([1, 3, 2]);
    return [$v->toArray(), $m->get('k'), count($h), $h->peek() === $h->pop()];
}, [[1, 2, 3], 1, 3, true]);
t('ds range', function () {
    try {
        (new Ds\Seq([1]))->get(PHP_INT_MAX);
    } catch (OutOfRangeException $e) {
        return $e->getMessage();
    }
}, 'Index out of range: 9223372036854775807, expected 0 <= x <= 0');
t('yaml', fn() => yaml_parse(yaml_emit(['a' => [1, 'x' => 2.5, 'b' => null]])), ['a' => [1, 'x' => 2.5, 'b' => null]]);
t('ast', fn() => ast\parse_code('<?php 1+2;', max(ast\get_supported_versions()))->children[0]->kind === ast\AST_BINARY_OP);
t('sockets relative name', function () {
    $was = getcwd();
    $dir = sys_get_temp_dir() . '/g' . getmypid();
    mkdir($dir);
    chdir($dir);
    $s = socket_create(AF_UNIX, SOCK_STREAM, 0);
    socket_bind($s, 'a.sock');
    socket_getsockname($s, $name);
    $made = is_writable("$dir/a.sock");
    unlink('a.sock');
    chdir($was);
    rmdir($dir);
    return [$name, $made];
}, ['a.sock', true]);
