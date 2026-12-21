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
		attributes, err := junitAttributes(element.Attr)
		if err != nil {
			return nil, fmt.Errorf("JUnit <%s>: %w", name, err)
		}
		element.Attr = attributes
		structure.parents = append(structure.parents, name)
		return element, nil
	case xml.EndElement:
		structure.parents = structure.parents[:len(structure.parents)-1]
	}
	return token, nil
}

// encoding/xml matches struct attributes by local name. Remove qualified
// metadata before decoding it so it cannot replace JUnit attributes.
func junitAttributes(attributes []xml.Attr) ([]xml.Attr, error) {
	seen := make(map[xml.Name]bool)
	unqualified := attributes[:0]
	for _, attribute := range attributes {
		name := attribute.Name
		if name.Space == "xmlns" && attribute.Value == "" {
			return nil, fmt.Errorf("empty JUnit namespace binding for prefix %q", name.Local)
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate JUnit attribute %q", name.Local)
		}
		seen[name] = true
		if name.Space == "" && name.Local != "xmlns" {
			unqualified = append(unqualified, attribute)
		}
	}
	return unqualified, nil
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
