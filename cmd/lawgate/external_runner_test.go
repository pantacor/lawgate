package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pantacor/lawgate/inventory"
)

const externalClass = "tests.laws.test_wallet"
const externalTestID = externalClass + "::TestLaw"

func TestExternalRunnerChecksNamedJUnitTest(t *testing.T) {
	cases := []struct {
		name, result, exit, problem string
	}{
		{name: "pass", result: externalCase("TestLaw", ""), exit: "0"},
		{name: "missing", result: externalCase("unrelated", ""), exit: "0", problem: "which did not run to completion"},
		{name: "skipped", result: externalCase("TestLaw", "<skipped/>") + externalCase("unrelated", ""), exit: "0", problem: "which did not run to completion"},
		{name: "failure", result: externalCase("TestLaw", "<failure>overdraft accepted</failure>"), exit: "1", problem: "overdraft accepted"},
		{name: "false success", result: externalCase("TestLaw", "<failure/>"), exit: "0", problem: "exited 0 with failing JUnit results"},
		{name: "error", result: externalCase("TestLaw", `<error message="fixture broke"/>`), exit: "1", problem: "fixture broke"},
		{name: "crash", result: externalCase("TestLaw", ""), exit: "2", problem: "exit status 2"},
		{name: "unexplained failure", result: externalCase("TestLaw", ""), exit: "1", problem: "exit status 1"},
		{name: "missing report", exit: "0", problem: "no such file or directory"},
		{name: "duplicate", result: externalCase("TestLaw", "") + externalCase("TestLaw", ""), exit: "0", problem: "duplicate JUnit test"},
		{name: "repeated outcome", result: externalCase("TestLaw", "<failure/><failure/>"), exit: "1", problem: "multiple JUnit outcomes"},
		{name: "malformed", result: "<testcase", exit: "0", problem: "XML syntax error"},
		{name: "nested suite", result: "<testsuite/>" + externalCase("TestLaw", ""), exit: "0", problem: "nested JUnit suites"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			module := writeExternalFixture(t, root, "python", tc.result, tc.exit)
			writeConfig(t, root, []inventory.Module{module})
			directory, err := runCheck(t, root)
			if (err == nil) != (tc.problem == "") {
				t.Fatalf("check error = %v, expected problem %q", err, tc.problem)
			}
			if tc.problem == "" {
				assertReport(t, directory, "001.xml", externalTestID, "bite gap:")
				return
			}
			assertReport(t, directory, "001.xml", tc.problem)
		})
	}
}

func TestExternalRunnerUsesScriptAsBreakingWitness(t *testing.T) {
	root := t.TempDir()
	module := writeExternalFixture(t, root, "zig", externalCase("TestLaw", ""), "0")
	writeConfig(t, root, []inventory.Module{module})
	doc := strings.Split(testLaw, "- Bites:")[0] + "- Status: agreed 2026-11-20\n"
	enforcers := externalTestID + "` and script `witness.sh"
	writeFixture(t, root, module.Laws, strings.ReplaceAll(doc, "TestLaw", enforcers))
	script := "#!/bin/sh\n" + rejectScriptLaw("report-required")
	writeFixture(t, root, "zig/witness.sh", script)
	if err := os.Chmod(filepath.Join(root, "zig/witness.sh"), 0700); err != nil {
		t.Fatal(err)
	}
	directory, err := runCheck(t, root)
	if err != nil {
		t.Fatal(err)
	}
	assertReport(t, directory, "001.xml", "laws-bite (report-required:")
}

func TestExternalRunnerRequiresAnAgreedLawsBiteOrGap(t *testing.T) {
	root := t.TempDir()
	module := writeExternalFixture(t, root, "zig", externalCase("TestLaw", ""), "0")
	writeConfig(t, root, []inventory.Module{module})
	doc := strings.ReplaceAll(testLaw, "TestLaw", externalTestID)
	doc = strings.Split(doc, "- Bites:")[0] + "- Status: agreed 2026-11-20\n"
	writeFixture(t, root, module.Laws, doc)
	directory, err := runCheck(t, root)
	if err == nil {
		t.Fatal("agreed law passed without a bite or gap")
	}
	assertReport(t, directory, "001.xml", "external test requires a script witness")
}

func TestExternalRunnerCannotRetireAPinnedGoProof(t *testing.T) {
	for _, retirement := range []string{"no approval", "reapproval trailer", "approved at base"} {
		t.Run(retirement, func(t *testing.T) {
			checkExternalProofRetirement(t, retirement)
		})
	}
}

func checkExternalProofRetirement(t *testing.T, retirement string) {
	root := anchoredFixture(t)
	if retirement == "approved at base" {
		lock := readAnchoredLock(t, root)
		lock = strings.Replace(lock, `"law": "never-overspend",`, `"law": "never-overspend", "allow_removal": true,`, 1)
		writeFixture(t, root, "LAWS.lock", lock)
	}
	base := commitAnchoredFixture(t, root)
	module := writeExternalFixture(t, root, ".", externalCase("TestLaw", ""), "0")
	writeFixture(t, root, module.Laws, strings.ReplaceAll(anchoredDoc, "TestPayment", externalTestID))
	writeConfig(t, root, []inventory.Module{module})
	writeAnchoredLock(t, root)
	if retirement == "reapproval trailer" {
		anchoredGit(t, root, "add", ".")
		commitChange(t, root, "Rule-change-approves: "+anchoredLaw+"\nRule-change-approved-by: @owner")
	}
	if retirement == "approved at base" {
		if err := run(anchoredCheckArgs(root, base), io.Discard); err != nil {
			t.Fatal(err)
		}
		return
	}
	directory := expectAnchoredCheckFailure(t, root, base)
	assertReport(t, directory, "laws-summary.md", "lost its pinned tests")
}

func writeExternalFixture(t *testing.T, root, modulePath, result, exit string) inventory.Module {
	t.Helper()
	module := fixtureModule(modulePath, withoutMachines)
	module.Language = inventory.ExternalLanguage
	module.TestCommand = []string{"sh", "run-tests", inventory.ReportArgument}
	module.TestFiles = []string{modulePath + "/run-tests"}
	if modulePath == "." {
		module.TestFiles[0] = "run-tests"
	}
	script := "exit " + exit + "\n"
	if result != "" {
		report := "<testsuites><testsuite>" + result + "</testsuite></testsuites>"
		script = "cat > \"$1\" <<'XML'\n" + report + "\nXML\n" + script
	}
	writeFixture(t, root, module.TestFiles[0], script)
	writeFixture(t, root, module.Laws, strings.ReplaceAll(testLaw, "TestLaw", externalTestID))
	return module
}

func externalCase(name, outcome string) string {
	return `<testcase classname="` + externalClass + `" name="` + name + `">` + outcome + "</testcase>"
}
