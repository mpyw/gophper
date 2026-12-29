package main

import (
	"strings"
	"testing"
)

func TestReportsDiffer(t *testing.T) {
	native, err := parseReport([]byte(`<testsuites><testsuite><testsuite>
		<testcase class="A" name="same"/><testcase class="A" name="broken"/><testcase class="A" name="odd with data set #1"/>
		<testcase class="A" name="both"><failure>x</failure></testcase><testcase class="A" name="more"><skipped/></testcase>
		<testcase class="A" name="sets"><skipped/></testcase><testcase class="A" name="gone"><skipped/></testcase></testsuite></testsuite></testsuites>`))
	if err != nil {
		t.Fatal(err)
	}
	ours, err := parseReport([]byte(`<testsuites><testsuite>
		<testcase class="A" name="same"/><testcase class="A" name="broken"><error>why
		so</error></testcase><testcase class="A" name="odd with data set #1"><skipped/></testcase>
		<testcase class="A" name="both"><error>y</error></testcase><testcase class="A" name="more"/>
		<testcase class="A" name="sets with data set #0"/><testcase class="B" name="new"><skipped/></testcase><testcase class="B" name="bad"><error/></testcase></testsuite></testsuites>`))
	if err != nil {
		t.Fatal(err)
	}
	known, err := parseKnown("# a comment\n\ns A::odd* # it is odd\n")
	if err != nil {
		t.Fatal(err)
	}
	got := diff("s", native, ours, known)
	fresh := strings.Join(got.fresh, "\n")
	const want = "  A::broken: failed, native passed: why so\n  A::gone: absent, native skipped: \n  B::bad: failed, native absent: "
	if got.tests != 10 || got.same != 2 || got.more != 4 || got.known != 1 || fresh != want {
		t.Errorf("%+v", got)
	}
}

func TestKnownRules(t *testing.T) {
	for _, tt := range []struct {
		pattern, name string
		want          bool
	}{
		{"A::b", "A::b", true},
		{"A::b", "A::bc", false},
		{"A::*", "A::bc", true},
		{"*::b*d", "A::bcd", true},
		{"*::b*d", "A::bdx", false},
		{"A*b*c", "Axbyc", true},
		{"A*b*c", "Axyc", false},
	} {
		rules, err := parseKnown("s " + tt.pattern + " # reason")
		if err != nil {
			t.Fatal(err)
		}
		if got := rules[0].matches("s", tt.name); got != tt.want {
			t.Errorf("%s on %s: %v", tt.pattern, tt.name, got)
		}
		if rules[0].matches("other", tt.name) {
			t.Errorf("%s matches another suite", tt.pattern)
		}
	}
	if _, err := parseKnown("s A::b"); err == nil {
		t.Error("a rule without a reason passed")
	}
	if _, err := parseKnown(knownText); err != nil {
		t.Error(err)
	}
}
