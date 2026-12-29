// Command packagist runs the test suites of popular packages with gophper and
// with native PHP, and reports the tests that end differently.
//
//	go run ./internal/packagist -gophper ./gophper -composer composer.phar [NAME...]
//
// It exits with 1 for a difference that known.txt does not explain.
package main

import (
	"context"
	_ "embed"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

//go:embed known.txt
var knownText string

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "packagist:", err) // Nowhere else to tell.
		os.Exit(1)
	}
}

type runner struct {
	php, gophper, composer, dir string
	timeout                     time.Duration
}

func run(ctx context.Context, args []string, out io.Writer) error {
	var r runner
	fs := flag.NewFlagSet("packagist", flag.ContinueOnError)
	fs.StringVar(&r.php, "php", "php", "native PHP")
	fs.StringVar(&r.gophper, "gophper", "gophper", "gophper")
	fs.StringVar(&r.composer, "composer", "composer.phar", "Composer's phar")
	fs.StringVar(&r.dir, "dir", ".packagist", "where the packages and the reports go")
	fs.DurationVar(&r.timeout, "timeout", 10*time.Minute, "the limit of one suite")
	if err := fs.Parse(args); err != nil {
		return err
	}
	for _, p := range []*string{&r.gophper, &r.composer, &r.dir} {
		if *p == "gophper" {
			continue // From PATH.
		}
		abs, err := filepath.Abs(*p)
		if err != nil {
			return err
		}
		*p = abs
	}
	known, err := parseKnown(knownText)
	if err != nil {
		return err
	}
	picked := slices.DeleteFunc(slices.Clone(suites), func(s suite) bool {
		return fs.NArg() > 0 && !slices.Contains(fs.Args(), s.name)
	})
	if len(picked) == 0 {
		return fmt.Errorf("no suite is named %s", strings.Join(fs.Args(), " "))
	}
	if _, err := fmt.Fprint(out, "| Package | Version | Tests | Same result | Skipped by native PHP only | Known differences | New differences |\n| --- | --- | --- | --- | --- | --- | --- |\n"); err != nil {
		return err
	}
	var failed, details []string
	for _, s := range picked {
		res, err := r.compare(ctx, s, known)
		if err != nil {
			failed = append(failed, s.name)
			details = append(details, fmt.Sprintf("\n%s: %v\n", s.name, err))
			continue
		}
		if _, err := fmt.Fprintf(out, "| %s | %s | %d | %d | %d | %d | %d |\n", s.repo+suffix(s), s.tag, res.tests, res.same, res.more, res.known, len(res.fresh)); err != nil {
			return err
		}
		if len(res.fresh) > 0 {
			failed = append(failed, s.name)
			details = append(details, "\n"+s.name+":\n"+strings.Join(res.fresh, "\n")+"\n")
		}
	}
	if _, err := io.WriteString(out, strings.Join(details, "")); err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("differences in %s", strings.Join(failed, ", "))
	}
	return nil
}

// suffix names the part of a repository that has several suites.
func suffix(s suite) string {
	if s.repo == "symfony/symfony" {
		return " " + path.Base(s.args[0])
	}
	return ""
}

type result struct {
	tests, same, known int
	// more is how many tests native PHP skips, as it lacks an extension,
	// and gophper passes.
	more  int
	fresh []string
}

func (r runner) compare(ctx context.Context, s suite, known []knownRule) (result, error) {
	src, err := r.install(ctx, s)
	if err != nil {
		return result{}, err
	}
	native, err := r.test(ctx, s, src, "native", r.php)
	if err != nil {
		return result{}, err
	}
	ours, err := r.test(ctx, s, src, "gophper", r.gophper, "php")
	if err != nil {
		return result{}, err
	}
	return diff(s.name, native, ours, known), nil
}

// install clones the release, and has gophper run Composer. What is there
// already stays.
func (r runner) install(ctx context.Context, s suite) (string, error) {
	src := filepath.Join(r.dir, "src", strings.ReplaceAll(s.repo, "/", "-")+"-"+s.tag)
	done := filepath.Join(src, ".installed")
	if _, err := os.Stat(done); err == nil {
		return src, nil
	}
	if err := os.RemoveAll(src); err != nil { // Of a run that was cut short.
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		return "", err
	}
	clone := exec.CommandContext(ctx, "git", "clone", "--quiet", "--depth", "1", "--branch", s.tag, "https://github.com/"+s.repo, src)
	if out, err := clone.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git clone: %w\n%s", err, out)
	}
	composer := exec.CommandContext(ctx, r.gophper, "php", r.composer, "update", "--no-interaction", "--no-progress", "--no-security-blocking", "--ignore-platform-reqs")
	composer.Dir = src
	if out, err := composer.CombinedOutput(); err != nil {
		return "", fmt.Errorf("composer: %w\n%s", err, tail(out))
	}
	for _, script := range s.prepare {
		cmd := exec.CommandContext(ctx, r.gophper, "php", script)
		cmd.Dir = src
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("%s: %w\n%s", script, err, tail(out))
		}
	}
	return src, os.WriteFile(done, nil, 0o644)
}

// test runs the suite, and returns the outcome of each test by its name.
func (r runner) test(ctx context.Context, s suite, src, label string, php ...string) (map[string]outcome, error) {
	report := filepath.Join(r.dir, s.name+"."+label+".xml")
	if err := os.Remove(report); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	phpunit := s.phpunit
	if phpunit == "" {
		phpunit = "vendor/bin/phpunit"
	}
	args := slices.Concat(php[1:], []string{"-d", "short_open_tag=0", "-d", "memory_limit=1G", phpunit}, s.args, []string{"--log-junit", report})
	if s.repo != "symfony/symfony" { // Its script knows no such option.
		args = append(args, "--no-coverage")
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, php[0], args...)
	cmd.Dir = src
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = append(os.Environ(), "CALCULATOR=BCMath", "SYMFONY_DEPRECATIONS_HELPER=disabled", "XDEBUG_MODE=off")
	out, runErr := cmd.CombinedOutput()
	if err := os.WriteFile(filepath.Join(r.dir, s.name+"."+label+".log"), out, 0o644); err != nil {
		return nil, err
	}
	// A failed test makes the exit code useless. The report tells.
	data, err := os.ReadFile(report)
	if err != nil {
		return nil, fmt.Errorf("%s wrote no report: %w\n%s", label, errors.Join(ctx.Err(), runErr), tail(out))
	}
	tests, err := parseReport(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", report, err)
	}
	if len(tests) == 0 {
		return nil, fmt.Errorf("%s ran no test\n%s", label, tail(out))
	}
	return tests, nil
}

func tail(out []byte) []byte { return out[max(0, len(out)-2000):] }

// outcome is how a test ended: "passed", "failed", "skipped" or "absent".
type outcome struct{ state, message string }

// parseReport reads a report in JUnit's format, whose suites nest.
func parseReport(data []byte) (map[string]outcome, error) {
	type message struct {
		Text string `xml:",chardata"`
	}
	type testcase struct {
		Class   string   `xml:"class,attr"`
		Name    string   `xml:"name,attr"`
		Error   *message `xml:"error"`
		Failure *message `xml:"failure"`
		Skipped *message `xml:"skipped"`
	}
	tests := map[string]outcome{}
	d := xml.NewDecoder(strings.NewReader(strings.ToValidUTF8(string(data), "?")))
	for {
		tok, err := d.Token()
		switch {
		case errors.Is(err, io.EOF):
			return tests, nil
		case err != nil:
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "testcase" {
			continue
		}
		var c testcase
		if err := d.DecodeElement(&c, &start); err != nil {
			return nil, err
		}
		o := outcome{state: "passed"}
		switch {
		case c.Error != nil:
			o = outcome{"failed", c.Error.Text}
		case c.Failure != nil:
			o = outcome{"failed", c.Failure.Text}
		case c.Skipped != nil:
			o = outcome{"skipped", c.Skipped.Text}
		}
		tests[c.Class+"::"+c.Name] = o
	}
}

func diff(suite string, native, ours map[string]outcome, known []knownRule) result {
	var res result
	names := map[string]struct{}{}
	// PHPUnit names a test that it skips early without its data sets.
	sets := map[string]bool{}
	for name := range ours {
		if test, _, ok := strings.Cut(name, " with data set "); ok {
			sets[test] = true
		}
	}
	for _, tests := range []map[string]outcome{native, ours} {
		for name := range tests {
			names[name] = struct{}{}
		}
	}
	for name := range names {
		a, b := state(native, name), state(ours, name)
		res.tests++
		switch {
		case a == b:
			res.same++
		case a == "skipped" && b == "passed", a == "skipped" && b == "absent" && sets[name]:
			res.more++
		case a == "absent" && b != "failed":
			// It leaves out a class that needs a missing extension.
			res.more++
		case slices.ContainsFunc(known, func(k knownRule) bool { return k.matches(suite, name) }):
			res.known++
		default:
			msg := strings.Join(strings.Fields(ours[name].message), " ")
			res.fresh = append(res.fresh, fmt.Sprintf("  %s: %s, native %s: %.300s", name, b, a, msg))
		}
	}
	slices.Sort(res.fresh)
	return res
}

func state(tests map[string]outcome, name string) string {
	if o, ok := tests[name]; ok {
		return o.state
	}
	return "absent"
}

// knownRule is a line of known.txt: a suite, a pattern for its tests where *
// is any text, and the reason after #.
type knownRule struct {
	suite string
	parts []string
}

func parseKnown(text string) ([]knownRule, error) {
	var rules []knownRule
	for line := range strings.Lines(text) {
		rule, reason, _ := strings.Cut(line, " # ")
		rule = strings.TrimSpace(rule)
		if rule == "" || rule[0] == '#' {
			continue
		}
		suite, pattern, ok := strings.Cut(rule, " ")
		if !ok || strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("known.txt: want SUITE PATTERN # REASON, got %q", strings.TrimSpace(line))
		}
		rules = append(rules, knownRule{suite, strings.Split(strings.TrimSpace(pattern), "*")})
	}
	return rules, nil
}

func (k knownRule) matches(suite, name string) bool {
	if suite != k.suite || !strings.HasPrefix(name, k.parts[0]) {
		return false
	}
	name = name[len(k.parts[0]):]
	for i, part := range k.parts[1:] {
		if i == len(k.parts)-2 {
			return strings.HasSuffix(name, part)
		}
		at := strings.Index(name, part)
		if at < 0 {
			return false
		}
		name = name[at+len(part):]
	}
	return name == ""
}
