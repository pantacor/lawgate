package report

import (
	"encoding/xml"
	"fmt"
	"strings"
)

type testSuites struct {
	junitCounts
	Suites []testSuite `xml:"testsuite"`
}

type testSuite struct {
	junitCounts
	Cases []testCase `xml:"testcase"`
}

type testCase struct {
	Name      string     `xml:"name,attr"`
	Classname string     `xml:"classname,attr"`
	Failure   []JUnitMsg `xml:"failure"`
	Error     []JUnitMsg `xml:"error"`
	Skipped   []JUnitMsg `xml:"skipped"`
}

// ReadTestJUnit returns distinct named test results. Each returned Name is
// classname::name when classname is present, and name otherwise.
func ReadTestJUnit(path string) ([]JUnitCase, error) {
	return readJUnitFile(path, decodeTestJUnit)
}

func decodeTestJUnit(decoder *xml.Decoder) ([]JUnitCase, error) {
	validated := xml.NewTokenDecoder(&junitStructure{source: decoder})
	input, err := decodeJUnitDocument(validated, decodeTestSuites)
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
	var all, raw []JUnitCase
	seen := make(map[string]bool)
	for _, suite := range input.Suites {
		cases, err := suite.results()
		if err != nil {
			return nil, err
		}
		raw = append(raw, cases...)
		merged, err := mergeSuiteCases(cases)
		if err != nil {
			return nil, err
		}
		for _, result := range merged {
			if seen[result.Name] {
				return nil, fmt.Errorf("duplicate JUnit test %q across suites", result.Name)
			}
			seen[result.Name] = true
		}
		all = append(all, merged...)
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("JUnit test report has zero verdicts")
	}
	return all, input.junitCounts.match(raw)
}

func (suite testSuite) results() ([]JUnitCase, error) {
	var cases []JUnitCase
	for _, raw := range suite.Cases {
		result, err := raw.result()
		if err != nil {
			return nil, err
		}
		cases = append(cases, result)
	}
	return cases, suite.junitCounts.match(cases)
}

func mergeSuiteCases(cases []JUnitCase) ([]JUnitCase, error) {
	merged := make([]JUnitCase, 0, len(cases))
	index := make(map[string]int, len(cases))
	for _, result := range cases {
		i, found := index[result.Name]
		if !found {
			index[result.Name] = len(merged)
			merged = append(merged, result)
			continue
		}
		if !mergeTeardownError(&merged[i], result) {
			return nil, fmt.Errorf("duplicate JUnit test %q", result.Name)
		}
	}
	return merged, nil
}

// Pytest reports a failed assertion and its teardown error as two cases.
// Their order in the report does not affect the combined error verdict.
func mergeTeardownError(prior *JUnitCase, next JUnitCase) bool {
	if prior.Skipped != nil || next.Skipped != nil {
		return false
	}
	assertionOnly := prior.Failure != nil && prior.Error == nil
	if assertionOnly && next.Error != nil {
		prior.Error = next.Error
		return true
	}
	errorOnly := prior.Error != nil && prior.Failure == nil
	if errorOnly && next.Failure != nil {
		prior.Failure = next.Failure
		return true
	}
	return false
}

func (raw testCase) result() (JUnitCase, error) {
	name, err := raw.identifier()
	if err != nil {
		return JUnitCase{}, err
	}
	outcomes := len(raw.Failure) + len(raw.Error) + len(raw.Skipped)
	skipWithTeardownError := len(raw.Error) == 1 && len(raw.Skipped) == 1
	supportedPair := outcomes == 2 && skipWithTeardownError
	if outcomes > 1 && !supportedPair {
		return JUnitCase{}, fmt.Errorf("multiple JUnit outcomes for test %q", name)
	}
	result := JUnitCase{Name: name, Classname: raw.Classname}
	result.Failure = firstJUnitMessage(raw.Failure)
	result.Error = firstJUnitMessage(raw.Error)
	result.Skipped = firstJUnitMessage(raw.Skipped)
	return result, nil
}

func firstJUnitMessage(messages []JUnitMsg) *JUnitMsg {
	if len(messages) == 0 {
		return nil
	}
	return &messages[0]
}

func (raw testCase) identifier() (string, error) {
	const separator = "::"
	if invalidTestName(raw.Name) {
		return "", fmt.Errorf("invalid JUnit testcase name %q", raw.Name)
	}
	if raw.Classname == "" {
		if strings.Contains(raw.Name, separator) {
			return "", fmt.Errorf("unqualified JUnit testcase name %q contains %q", raw.Name, separator)
		}
		return raw.Name, nil
	}
	ambiguousClass := strings.Contains(raw.Classname, separator) || strings.HasSuffix(raw.Classname, ":")
	if invalidTestName(raw.Classname) || ambiguousClass {
		return "", fmt.Errorf("invalid JUnit testcase classname %q", raw.Classname)
	}
	return raw.Classname + separator + raw.Name, nil
}

func invalidTestName(name string) bool {
	return strings.TrimSpace(name) == "" || strings.ContainsAny(name, "\r\n")
}
