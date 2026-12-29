//declscope:namespace extension

package gophper_test

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/mpyw/gophper"
)

// extensionCase is PHP code, and what comes of it: the JSON of what it returns, or
// the class and message of what it throws. Code of more than one statement
// returns null, unless it says return.
type extensionCase struct{ code, want string }

// extensionCasesPrelude runs the cases. A case can use $s, which is common to all.
const extensionCasesPrelude = `<?php
function show(mixed $v): string {
	return json_encode($v, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PRESERVE_ZERO_FRACTION | JSON_PARTIAL_OUTPUT_ON_ERROR);
}
function type(?ReflectionType $t): string { return $t === null ? "-" : (string) $t; }
function params(ReflectionFunctionAbstract $f): string {
	return implode(", ", array_map(fn ($p) => trim(type($p->getType()) . " " . ($p->isPassedByReference() ? "&" : "") . ($p->isVariadic() ? "..." : "") . "\$" . $p->getName()), $f->getParameters()));
}
function sign(ReflectionFunctionAbstract $f): string { return "(" . params($f) . "): " . type($f->getReturnType()); }
$s = new stdClass;
function attempt(Closure $f): void {
	try {
		echo show($f());
	} catch (Throwable $e) {
		for ($sep = ""; $e; $e = $e->getPrevious()) {
			echo $sep, $e::class, ": ", $e->getMessage();
			$sep = " <- ";
		}
	}
	echo "\x1e";
}
`

// extensionCaseIsStatements tells code with a statement of its own from an
// expression, which may have closures with statements.
func extensionCaseIsStatements(code string) bool {
	depth := 0
	for i, c := range code {
		switch {
		case c == '{':
			depth++
		case c == '}':
			depth--
		case depth == 0 && c == ';' && strings.HasPrefix(code[i:], "; "):
			return true
		}
	}
	return strings.HasPrefix(code, "return ") || strings.HasPrefix(code, "foreach ") || strings.HasPrefix(code, "try ") || strings.HasPrefix(code, "for ")
}

var extensionCasesPlace = regexp.MustCompile(`, called in .* on line \d+| in Standard input code on line \d+`)

// extensionCheck runs the cases in one request, after the declarations in before.
func extensionCheck(t *testing.T, before string, cases []extensionCase, exts ...*gophper.Extension) {
	t.Helper()
	extensionCheckWith(t, gophper.Options{}, before, cases, exts...)
}

func extensionCheckWith(t *testing.T, opts gophper.Options, before string, cases []extensionCase, exts ...*gophper.Extension) {
	t.Helper()
	var code strings.Builder
	_, _ = code.WriteString(extensionCasesPrelude + before + "\n")
	for _, c := range cases {
		body := c.code
		if !extensionCaseIsStatements(body) {
			body = "return " + body
		}
		_, _ = fmt.Fprintf(&code, "attempt(function () use ($s) { %s; });\n", body)
	}
	var out bytes.Buffer
	opts.Args = append(opts.Args, "-d", "error_reporting=-1", "-d", "display_errors=1", "-d", "html_errors=0")
	opts.Stdin, opts.Stdout, opts.Stderr, opts.Extensions = strings.NewReader(code.String()), &out, &out, exts
	exit, err := newTestEngine(t).RunCLI(context.Background(), opts)
	if err != nil || exit != 0 {
		t.Errorf("exit %d, %v", exit, err)
	}
	got := strings.Split(out.String(), "\x1e")
	for i, c := range cases {
		if i >= len(got)-1 {
			t.Errorf("%s\nPHP stopped before it, after: %s", c.code, got[len(got)-1])
			return
		}
		// As for a function of PHP, these end with where the call was.
		if got := extensionCasesPlace.ReplaceAllString(got[i], ""); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.code, got, c.want)
		}
	}
	if rest := got[len(got)-1]; len(got) == len(cases)+1 && rest != "" {
		t.Errorf("PHP printed more at the end: %s", rest)
	}
}
