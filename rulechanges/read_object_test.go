package rulechanges

import (
	"errors"
	"io/fs"
	"testing"
)

// TestReadObjectTellsAMissingNameFromALink checks that a name the commit
// does not hold is fs.ErrNotExist, which callers treat as absent, while a
// link is refused and a regular blob is read.
func TestReadObjectTellsAMissingNameFromALink(t *testing.T) {
	repo := history{blobs: func(id string) ([]byte, error) { return []byte("blob " + id), nil }}
	objects := map[string]string{"lawgate.json": "1"}
	links := map[string]bool{"lawgate.json": false, "LAWS.md": true}
	if data, err := readObject(repo, objects, links, "lawgate.json"); err != nil || string(data) != "blob 1" {
		t.Fatalf("regular blob: %q, %v", data, err)
	}
	if _, err := readObject(repo, objects, links, "missing.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing name: %v, want fs.ErrNotExist", err)
	}
	_, err := readObject(repo, objects, links, "LAWS.md")
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("link: %v, want a refusal that is not fs.ErrNotExist", err)
	}
}
