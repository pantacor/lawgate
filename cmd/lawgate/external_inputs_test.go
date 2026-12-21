package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pantacor/lawgate/inventory"
)

func TestExternalRunnerRejectsInvalidInputs(t *testing.T) {
	cases := map[string]string{
		"missing.py":       "external test file",
		"fixture":          "is not a regular file",
		"test_link.py":     "symbolic link",
		"linked/run-tests": "symbolic link",
	}
	for name, problem := range cases {
		root := t.TempDir()
		module := writeExternalFixture(t, root, "fixture", externalCase("TestLaw", ""), "0")
		externalSymlink(t, root, "fixture/run-tests", "test_link.py")
		externalSymlink(t, root, "fixture", "linked")
		module.TestFiles = []string{name}
		if err := requireExternalInputs(root, module); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("requireExternalInputs(%q) = %v, want %q", name, err, problem)
		}
	}
}

func TestExternalRunnerRejectsLinkedModuleOrCommand(t *testing.T) {
	root := t.TempDir()
	module := writeExternalFixture(t, root, "fixture", externalCase("TestLaw", ""), "0")
	externalSymlink(t, root, "fixture", "linked")
	externalSymlink(t, root, "run-tests", "fixture/run-linked")
	module.TestCommand[1] = "run-linked"
	writeConfig(t, root, []inventory.Module{module})
	directory, err := runCheck(t, root)
	if err == nil {
		t.Fatal("accepted linked test command")
	}
	assertReport(t, directory, "001.xml", "run-linked", "symbolic link")
	module.Path = "linked"
	if err := requireExternalInputs(root, module); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("requireExternalInputs accepted linked module: %v", err)
	}
}

func TestExternalRunnerKeepsMachineVerdicts(t *testing.T) {
	root := t.TempDir()
	module := writeExternalFixture(t, root, "fixture", externalCase("TestLaw", ""), "0")
	machines := true
	module.Machines = &machines
	module.MachineCommand = shellReport(`<testsuite name="wallet"><testcase name="valid-wallet"/></testsuite>`)
	writeConfig(t, root, []inventory.Module{module})
	doc := strings.ReplaceAll(testLaw, "TestLaw", externalTestID) + machineLaw("valid-wallet", "wallet")
	writeFixture(t, root, module.Laws, doc)
	directory, err := runCheck(t, root)
	if err != nil {
		t.Fatal(err)
	}
	assertReport(t, directory, "001.xml", "valid-wallet", externalTestID)
}

func externalSymlink(t *testing.T, root, target, link string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
}
