package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadTestJUnitAcceptsPytestAssertionAndTeardownError(t *testing.T) {
	content := `<?xml version="1.0" encoding="utf-8"?>
<testsuites tests="2" failures="1" errors="1">
  <testsuite name="pytest" tests="2" failures="1" errors="1" skipped="0">
    <properties><property name="runtime" value="python"/></properties>
    <testcase classname="test_wallet" name="test_payment">
      <failure message="payment assertion failed">assertion detail</failure>
    </testcase>
    <testcase classname="test_wallet" name="test_payment">
      <error message="teardown failed">teardown detail</error>
      <system-out>captured output</system-out>
    </testcase>
  </testsuite>
</testsuites>`
	cases, err := ReadTestJUnit(writeJUnitInput(t, content))
	if err != nil || len(cases) != 1 {
		t.Fatalf("ReadTestJUnit = %v, %v, want one merged case", cases, err)
	}
	result := cases[0]
	if result.Name != "test_wallet::test_payment" {
		t.Fatalf("merged case ID = %s", result.Name)
	}
	requireJUnitMessage(t, result.Failure, "assertion detail")
	requireJUnitMessage(t, result.Error, "teardown detail")
}

func requireJUnitMessage(t *testing.T, message *JUnitMsg, body string) {
	t.Helper()
	if message == nil || message.Body != body {
		t.Fatalf("JUnit message = %v, want body %q", message, body)
	}
}

func TestReadTestJUnitAcceptsPytestSkipAndTeardownError(t *testing.T) {
	content := `<testsuites tests="1" errors="1" skipped="1">
		<testsuite name="pytest" tests="1" errors="1" failures="0" skipped="1">
			<testcase classname="test_wallet" name="test_payment">
				<skipped type="pytest.skip" message="wallet unavailable">skip detail</skipped>
				<error message="teardown failed">teardown detail</error>
			</testcase>
		</testsuite>
	</testsuites>`
	cases, err := ReadTestJUnit(writeJUnitInput(t, content))
	if err != nil || len(cases) != 1 {
		t.Fatalf("ReadTestJUnit = %v, %v, want one case", cases, err)
	}
	requireJUnitMessage(t, cases[0].Skipped, "skip detail")
	requireJUnitMessage(t, cases[0].Error, "teardown detail")
}

func TestReadTestJUnitAcceptsSingleSuiteAndUnambiguousIDs(t *testing.T) {
	content := `<testsuite tests="2"><testcase name="one"/><testcase classname="a" name=":b::c"/></testsuite>`
	cases, err := ReadTestJUnit(writeJUnitInput(t, content))
	if err != nil || len(cases) != 2 {
		t.Fatalf("ReadTestJUnit = %v, %v, want two cases", cases, err)
	}
	if cases[0].Name != "one" || cases[1].Name != "a:::b::c" {
		t.Fatalf("unexpected testcase IDs: %v", cases)
	}
}

func TestReadTestJUnitIgnoresQualifiedIdentityAndTotals(t *testing.T) {
	content := `<testsuite xmlns="urn:junit" xmlns:meta="urn:metadata" tests="1" meta:tests="0">
		<testcase xmlns="" name="payment" classname="wallet" meta:name="other" meta:classname="other"/>
	</testsuite>`
	cases, err := ReadTestJUnit(writeJUnitInput(t, content))
	if err != nil || len(cases) != 1 {
		t.Fatalf("ReadTestJUnit = %v, %v, want one case", cases, err)
	}
	if cases[0].Name != "wallet::payment" {
		t.Fatalf("qualified metadata changed case ID to %q", cases[0].Name)
	}
}

func TestReadTestJUnitRejectsInvalidEvidence(t *testing.T) {
	cases := map[string]string{
		`<testsuite><testcase xmlns:m="" m:name="one"/></testsuite>`:                                            "empty JUnit namespace binding",
		`<testsuite xmlns:m=""><testcase m:name="one"/></testsuite>`:                                            "empty JUnit namespace binding",
		`<testsuite><testcase name="one" name="two"/></testsuite>`:                                              "duplicate JUnit attribute",
		`<testsuite xmlns:m="urn:meta"><testcase m:name="one"/></testsuite>`:                                    "invalid JUnit testcase name",
		`<testsuite xmlns:a="urn:meta" xmlns:b="urn:meta"><testcase name="one" a:id="1" b:id="2"/></testsuite>`: "duplicate JUnit attribute",
		`<testsuites/>`: "zero verdicts",
		`<testsuite tests="2"><testcase name="one"/></testsuite>`:                                                                                                   "totals",
		`<testsuites failures="1"><testsuite><testcase name="one"/></testsuite></testsuites>`:                                                                       "totals",
		`<testsuite><testcase name="one"/><failure/></testsuite>`:                                                                                                   "unexpected JUnit <failure>",
		`<testsuite><testcase name="one"><system-out><error/></system-out></testcase></testsuite>`:                                                                  "unexpected JUnit <error>",
		`<testsuite><properties><testsuite/></properties><testcase name="one"/></testsuite>`:                                                                        "unexpected JUnit <testsuite>",
		`<testsuite><testcase name="one"><testcase name="two"/></testcase></testsuite>`:                                                                             "unexpected JUnit <testcase>",
		`<testsuite><testcase name=" "/></testsuite>`:                                                                                                               "invalid JUnit testcase name",
		`<testsuite><testcase name="a&#10;b"/></testsuite>`:                                                                                                         "invalid JUnit testcase name",
		`<testsuite><testcase classname="a:" name="b"/></testsuite>`:                                                                                                "invalid JUnit testcase classname",
		`<testsuite><testcase classname="a::b" name="c"/></testsuite>`:                                                                                              "invalid JUnit testcase classname",
		`<testsuite><testcase name="a::b"/></testsuite>`:                                                                                                            "unqualified JUnit testcase name",
		`<testsuite><testcase name="one"><failure/><error/></testcase></testsuite>`:                                                                                 "multiple JUnit outcomes",
		`<testsuites><testsuite><testcase name="one"><failure/></testcase></testsuite><testsuite><testcase name="one"><error/></testcase></testsuite></testsuites>`: "duplicate JUnit test",
	}
	for content, expected := range cases {
		if _, err := ReadTestJUnit(writeJUnitInput(t, content)); err == nil || !strings.Contains(err.Error(), expected) {
			t.Errorf("ReadTestJUnit(%s) = %v, want %q", content, err, expected)
		}
	}
}

func TestReadTestJUnitRejectsLinkedAndOversizedReports(t *testing.T) {
	path := writeJUnitInput(t, `<testsuite><testcase name="one"/></testsuite>`)
	link := filepath.Join(t.TempDir(), "report.xml")
	if err := os.Symlink(path, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if _, err := ReadTestJUnit(link); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("ReadTestJUnit(link) = %v", err)
	}
	large := `<testsuite><testcase name="one"/></testsuite>` + strings.Repeat(" ", 16<<20)
	if _, err := ReadTestJUnit(writeJUnitInput(t, large)); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("ReadTestJUnit(oversized) = %v", err)
	}
}
