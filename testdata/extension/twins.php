<?php
// Each function of the extension has a twin written in PHP. They must look
// the same to reflection, and fail the same way.
namespace Twin;

/**
 * Greets someone.
 */
function greet(string $name, int $times = 1): string { return str_repeat("hi $name ", $times); }
/**
 * @param list<int> $ns
 * @return array<string, float>
 */
function sum(array $ns): array { return ['sum' => (float) array_sum($ns)]; }
/**
 * @param array{id: int, title: string, tags?: list<string>} $row
 * @return array{id: int, title: string, tags?: list<string>}
 */
function row(array $row): array { return $row; }
/**
 * @param int ...$ns
 */
function total(int ...$ns): int { return array_sum($ns); }
function maybe(?string $s, ?int $n = null): ?string { return $s === null ? null : $s . $n; }
function any(int|string $id, mixed $x = [1, 'a' => PHP_INT_MAX]): int|string|false { return $x === false ? false : $id; }
function nothing(#[\SensitiveParameter] string $secret, bool $flag = \true, float $f = M_PI): void {}
#[\Deprecated("use greet")]
function old(): bool { return true; }

function type(?\ReflectionType $t): string { return $t === null ? '-' : $t::class . " $t"; }
function describe(\ReflectionFunction $f): string {
	$out = 'returns ' . type($f->getReturnType()) . ' required ' . $f->getNumberOfRequiredParameters()
		. ' deprecated ' . json_encode($f->isDeprecated()) . "\n" . $f->getDocComment() . "\n";
	foreach ($f->getAttributes() as $a) {
		$out .= $a->getName() . json_encode(array_values($a->getArguments())) . "\n";
	}
	foreach ($f->getParameters() as $p) {
		$out .= $p->getName() . ' ' . type($p->getType()) . json_encode([
			$p->isOptional(), $p->isVariadic(), $p->isPassedByReference(), $p->allowsNull(),
			$p->isDefaultValueAvailable() ? $p->getDefaultValue() : 'none',
			array_map(fn ($a) => $a->getName(), $p->getAttributes()),
		]) . "\n";
	}
	return $out;
}
function attempt(callable $f, array $args): string {
	try {
		return var_export($f(...$args), true);
	} catch (\Throwable $e) {
		return $e::class . ': ' . preg_replace('/, called in .*| in \S+ on line \d+/', '', str_replace('Twin\\', '', $e->getMessage()));
	}
}

$bad = 0;
function same(string $what, string $go, string $php): void {
	global $bad;
	if ($go !== $php) {
		$bad++;
		echo "$what\n--- Go\n$go\n--- PHP\n$php\n\n";
	}
}
$calls = [
	'greet' => [['a'], ['a', 2], ['a', '2'], ['a', 2.0], ['a', 2.5], ['a', 'x'], ['a', null], [], [[]], [1.5], [true], [new \stdClass],
		['times' => 2, 'name' => 'b'], ['name' => 'b'], ['times' => 2], ['a', 'nope' => 1]],
	'sum' => [[[1, 2]], [[]], ['x'], [null]],
	'row' => [[['id' => 1, 'title' => 't', 'tags' => ['a', 'b']]]],
	'total' => [[], [1], [1, 2, '3'], [1, 'x']],
	'maybe' => [[null], ['a'], ['a', 5], ['a', null], [], [[]]],
	'any' => [[1], ['a'], [1.0], [null], [1, false], [true]],
	'nothing' => [['s'], ['s', 0, 1], ['s', 'yes', 'x']],
];
foreach (['greet', 'sum', 'row', 'total', 'maybe', 'any', 'nothing', 'old'] as $name) {
	same("reflection of $name", describe(new \ReflectionFunction("go_$name")), describe(new \ReflectionFunction("Twin\\$name")));
	foreach ($calls[$name] ?? [] as $args) {
		$what = "$name(" . json_encode($args) . ')';
		same($what, str_replace('go_', '', attempt("go_$name", $args)), attempt("Twin\\$name", $args));
	}
}

// strict_types is the caller's.
$strict = tempnam('/tmp', 's');
file_put_contents($strict, '<?php declare(strict_types=1); return [fn ($f) => $f("a", "2"), fn ($f) => $f("a", 2)];');
foreach (require $strict as $i => $call) {
	same("strict $i", str_replace('go_', '', attempt($call, ['go_greet'])), attempt($call, ['Twin\greet']));
}
exit($bad ? 1 : 0);
