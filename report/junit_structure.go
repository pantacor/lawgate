package report

import (
	"encoding/xml"
	"fmt"
)

// junitStructure validates reserved elements even inside ignored metadata.
type junitStructure struct {
	source  *xml.Decoder
	parents []string
}

func (structure *junitStructure) Token() (xml.Token, error) {
	token, err := structure.source.Token()
	if err != nil {
		return nil, err
	}
	switch element := token.(type) {
	case xml.StartElement:
		name := element.Name.Local
		parent := ""
		if len(structure.parents) != 0 {
			parent = structure.parents[len(structure.parents)-1]
		}
		if !validJUnitParent(name, parent) {
			return nil, fmt.Errorf("unexpected JUnit <%s> under <%s>", name, parent)
		}
		structure.parents = append(structure.parents, name)
	case xml.EndElement:
		structure.parents = structure.parents[:len(structure.parents)-1]
	}
	return token, nil
}

func validJUnitParent(name, parent string) bool {
	switch name {
	case "testsuites":
		return parent == ""
	case "testsuite":
		return parent == "" || parent == "testsuites"
	case "testcase":
		return parent == "testsuite"
	case "failure", "error", "skipped":
		return parent == "testcase"
	default:
		return true
	}
}
