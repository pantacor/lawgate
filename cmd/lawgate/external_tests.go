package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pantacor/lawgate/inventory"
	"github.com/pantacor/lawgate/report"
)

func requireExternalInputs(root string, module inventory.Module) error {
	for _, name := range append([]string{module.Path}, module.TestFiles...) {
		if err := refuseLinkedPath(root, name); err != nil {
			return fmt.Errorf("external input %q: %w", name, err)
		}
	}
	for _, name := range module.TestFiles {
		if err := requireFile(root, name); err != nil {
			return fmt.Errorf("external test file %q: %w", name, err)
		}
	}
	return nil
}

func checkExternalTests(root string, module inventory.Module, result *moduleResult) {
	directory, err := os.MkdirTemp("", "lawgate-test-")
	if err != nil {
		result.recordError("test evidence", err)
		return
	}
	defer os.RemoveAll(directory)
	path, err := filepath.Abs(filepath.Join(directory, "report.xml"))
	if err != nil {
		result.recordError("test evidence", err)
		return
	}
	args := slices.Clone(module.TestArgs())
	slot := slices.Index(args, inventory.ReportArgument)
	if err := refuseLinkedArguments(root, module.Path, slices.Concat(args[:slot], args[slot+1:])); err != nil {
		result.recordError("test command", err)
		return
	}
	args[slot] = path
	stdout, stderr, runErr := inventory.RunGateCommand(filepath.Join(root, module.Path), args, module.Timeout())
	cases, err := report.ReadTestJUnit(path)
	if err != nil {
		result.recordError("test evidence", errors.Join(err, commandError(runErr, stdout, stderr)))
		return
	}
	items := recordExternalEvidence(result, cases)
	checkExternalExit(result, items, commandError(runErr, stdout, stderr))
}

func recordExternalEvidence(result *moduleResult, cases []report.JUnitCase) []verdict {
	result.TestRuns = testCompletions{ran: make(map[string]bool)}
	start := len(result.Verdicts)
	for _, test := range cases {
		item := externalTestVerdict(test)
		result.Verdicts = append(result.Verdicts, item)
		if item.Status == passed || test.Failure != nil {
			result.TestRuns.ran[item.Name] = true
		}
	}
	return result.Verdicts[start:]
}

func checkExternalExit(result *moduleResult, items []verdict, err error) {
	refuses := slices.ContainsFunc(items, func(item verdict) bool {
		return item.Status == failed || item.Status == infrastructure
	})
	if err == nil {
		if refuses {
			result.recordError("test command", errors.New("external runner exited 0 with failing JUnit results"))
		}
		if !refuses && len(result.TestRuns.ran) == 0 {
			result.recordError("test evidence", errors.New("external runner produced zero executed test verdicts"))
		}
		return
	}
	var exit *exec.ExitError
	ordinaryFailure := errors.As(err, &exit) && exit.ExitCode() == 1
	if ordinaryFailure && refuses {
		return
	}
	result.recordError("test command", err)
}

const externalDetailLimit = 4096

func externalTestVerdict(test report.JUnitCase) verdict {
	item := verdict{Name: test.Name, Status: passed}
	switch {
	case test.Error != nil:
		item.Status, item.Detail = infrastructure, externalErrorDetail(test)
	case test.Failure != nil:
		detail := externalTestDetail(test.Failure, "runner reported a JUnit failure without details")
		item.Status, item.Detail = failed, externalDetailTail(detail, externalDetailLimit)
	case test.Skipped != nil:
		detail := externalTestDetail(test.Skipped, "")
		item.Status, item.Detail = skipped, externalDetailTail(detail, externalDetailLimit)
	}
	return item
}

func externalErrorDetail(test report.JUnitCase) string {
	detail := externalTestDetail(test.Error, "runner reported a JUnit error without details")
	var prior string
	switch {
	case test.Failure != nil:
		prior = externalTestDetail(test.Failure, "runner reported a JUnit failure without details")
	case test.Skipped != nil:
		prior = externalTestDetail(test.Skipped, "runner reported a skipped JUnit testcase")
	}
	if prior == "" {
		return externalDetailTail(detail, externalDetailLimit)
	}
	const half = (externalDetailLimit - 1) / 2
	return externalDetailTail(prior, half) + "\n" + externalDetailTail(detail, half)
}

func externalDetailTail(detail string, limit int) string {
	start := max(0, len(detail)-limit)
	for start < len(detail) && !utf8.RuneStart(detail[start]) {
		start++
	}
	return detail[start:]
}

func externalTestDetail(message *report.JUnitMsg, fallback string) string {
	detail := strings.TrimSpace(message.Message + "\n" + message.Body)
	if detail == "" {
		return fallback
	}
	return detail
}
