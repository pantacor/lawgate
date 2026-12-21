package report

import (
	"encoding/xml"
	"fmt"
	"strings"
)

type testSuites struct {
	junitCounts
	Suites []testSuite `xml:"testsuite"`
	Cases  []struct{}  `xml:"testcase"`
	Groups []struct{}  `xml:"testsuites"`
}

type testSuite struct {
	junitCounts
	Cases  []testCase `xml:"testcase"`
	Nested []struct{} `xml:"testsuite"`
	Groups []struct{} `xml:"testsuites"`
}

type testCase struct {
	Name      string     `xml:"name,attr"`
	Classname string     `xml:"classname,attr"`
	Failure   []JUnitMsg `xml:"failure"`
	Error     []JUnitMsg `xml:"error"`
	Skipped   []JUnitMsg `xml:"skipped"`
	Nested    []struct{} `xml:"testcase"`
}

// ReadTestJUnit returns distinct named test results. Each returned Name is
// classname::name when classname is present, and name otherwise.
func ReadTestJUnit(path string) ([]JUnitCase, error) {
	return readJUnitFile(path, decodeTestJUnit)
}

func decodeTestJUnit(decoder *xml.Decoder) ([]JUnitCase, error) {
	input, err := decodeJUnitDocument(decoder, decodeTestSuites)
	if err != nil {
		return nil, err
	}
	return input.results()
}

func decodeTestSuites(decoder *xml.Decoder, root xml.StartElement) (testSuites, error) {
	var input testSuites
	switch root.Name.Local {
	case "testsuite":
		var suite testSuite
		err := decoder.DecodeElement(&suite, &root)
		input.Suites = []testSuite{suite}
		return input, err
	case "testsuites":
		err := decoder.DecodeElement(&input, &root)
		return input, err
	default:
		return input, fmt.Errorf("unexpected JUnit root %q", root.Name.Local)
	}
}

func (input testSuites) results() ([]JUnitCase, error) {
	if len(input.Groups) != 0 {
		return nil, fmt.Errorf("nested JUnit suite collections are unsupported")
	}
	if len(input.Cases) != 0 {
		return nil, fmt.Errorf("JUnit testcases must be inside a testsuite")
	}
	var all []JUnitCase
	seen := make(map[string]bool)
	for _, suite := range input.Suites {
		cases, err := suite.results(seen)
		if err != nil {
			return nil, err
		}
		all = append(all, cases...)
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("JUnit test report has zero verdicts")
	}
	return all, input.junitCounts.match(all)
}

func (suite testSuite) results(seen map[string]bool) ([]JUnitCase, error) {
	if len(suite.Nested) != 0 || len(suite.Groups) != 0 {
		return nil, fmt.Errorf("nested JUnit suites are unsupported")
	}
	var cases []JUnitCase
	for _, raw := range suite.Cases {
		result, err := raw.result(seen)
		if err != nil {
			return nil, err
		}
		cases = append(cases, result)
	}
	return cases, suite.junitCounts.match(cases)
}

func (raw testCase) result(seen map[string]bool) (JUnitCase, error) {
	if len(raw.Nested) != 0 {
		return JUnitCase{}, fmt.Errorf("nested JUnit testcases are unsupported")
	}
	badClass := raw.Classname != "" && invalidTestName(raw.Classname)
	if invalidTestName(raw.Name) || badClass {
		return JUnitCase{}, fmt.Errorf("invalid JUnit testcase name or classname")
	}
	name := raw.Name
	if raw.Classname != "" {
		name = raw.Classname + "::" + name
	}
	if seen[name] {
		return JUnitCase{}, fmt.Errorf("duplicate JUnit test %q", name)
	}
	if len(raw.Failure)+len(raw.Error)+len(raw.Skipped) > 1 {
		return JUnitCase{}, fmt.Errorf("multiple JUnit outcomes for test %q", name)
	}
	seen[name] = true
	result := JUnitCase{Name: name, Classname: raw.Classname}
	switch {
	case len(raw.Failure) != 0:
		result.Failure = &raw.Failure[0]
	case len(raw.Error) != 0:
		result.Error = &raw.Error[0]
	case len(raw.Skipped) != 0:
		result.Skipped = &raw.Skipped[0]
	}
	return result, nil
}

func invalidTestName(name string) bool {
	return strings.TrimSpace(name) == "" || strings.ContainsAny(name, "\r\n")
}
