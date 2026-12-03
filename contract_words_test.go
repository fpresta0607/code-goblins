package codegoblins

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// Every session reads the core, so it stays short and routes procedure
// detail to the contract files, which each stay readable in one sitting.
// A word is any run of non-space characters, markup such as table pipes
// included.
const (
	coreWordCap     = 1500
	contractWordCap = 3000
)

func contractCapViolations(contract fs.FS) ([]string, error) {
	core, err := fs.ReadFile(contract, "AGENTS.md")
	if err != nil {
		return nil, err
	}
	var violations []string
	if words := len(strings.Fields(string(core))); words > coreWordCap {
		violations = append(violations, fmt.Sprintf("AGENTS.md has %d words; the cap is %d", words, coreWordCap))
	}
	for _, reference := range localReferences("AGENTS.md", core) {
		if !strings.HasPrefix(reference.file, "docs/contract/") {
			continue
		}
		if _, err := fs.Stat(contract, reference.file); err != nil {
			violations = append(violations, fmt.Sprintf("AGENTS.md routes to %s, which does not exist", reference.file))
		}
	}
	files, err := fs.Glob(contract, "docs/contract/*.md")
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		body, err := fs.ReadFile(contract, file)
		if err != nil {
			return nil, err
		}
		if words := len(strings.Fields(string(body))); words > contractWordCap {
			violations = append(violations, fmt.Sprintf("%s has %d words; the cap is %d", file, words, contractWordCap))
		}
	}
	return violations, nil
}

func TestContractStaysWithinItsWordCapsAndRoutesToRealFiles(t *testing.T) {
	// Act
	violations, err := contractCapViolations(Contract)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	for _, violation := range violations {
		t.Error(violation)
	}
}

func TestContractCapCheckReportsEachBreach(t *testing.T) {
	words := func(count int) []byte { return []byte(strings.Repeat("word ", count)) }
	route := []byte("Read [dispatch](docs/contract/dispatch.md#dispatching).\n")
	for _, test := range []struct {
		name     string
		contract fstest.MapFS
		want     []string
	}{
		{"core and contract at their caps", fstest.MapFS{
			"AGENTS.md":                 {Data: append(route, words(coreWordCap-2)...)},
			"docs/contract/dispatch.md": {Data: words(contractWordCap)},
		}, nil},
		{"core over its cap", fstest.MapFS{
			"AGENTS.md":                 {Data: append(route, words(coreWordCap-1)...)},
			"docs/contract/dispatch.md": {Data: words(1)},
		}, []string{"AGENTS.md has 1501 words; the cap is 1500"}},
		{"contract file over its cap", fstest.MapFS{
			"AGENTS.md":                 {Data: route},
			"docs/contract/dispatch.md": {Data: words(contractWordCap + 1)},
		}, []string{"docs/contract/dispatch.md has 3001 words; the cap is 3000"}},
		{"core routes to a missing contract file", fstest.MapFS{
			"AGENTS.md": {Data: route},
		}, []string{"AGENTS.md routes to docs/contract/dispatch.md, which does not exist"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			violations, err := contractCapViolations(test.contract)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(violations, test.want) {
				t.Errorf("violations = %q, want %q", violations, test.want)
			}
		})
	}
}
