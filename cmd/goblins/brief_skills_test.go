package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleet"
)

// goblins brief scaffolds a Delivery skills: line that names none, with the
// line that says where its author finds the skills a task loads (#3067).
func TestBriefScaffoldHasASkillsLineForItsAuthorToFill(t *testing.T) {
	// Arrange
	h := testHome(t)
	t.Setenv("GOBLINS_HOME", h.Root)
	t.Setenv("GOBLINS_STATE_OVERRIDE", h.State)
	var output, failure bytes.Buffer

	// Act
	code := runWithRuntime([]string{"brief", "draft-task", "--project", t.TempDir()}, &output, &failure, defaultCommandRuntime())

	// Assert
	if code != 0 {
		t.Fatalf("goblins brief exit = %d; stderr=%s", code, &failure)
	}
	content, err := os.ReadFile(filepath.Join(h.Data, "draft-task", "brief.md"))
	if err != nil {
		t.Fatal(err)
	}
	skills, err := fleet.BriefSkills(string(content))
	if err != nil || skills != nil || !strings.Contains(string(content), "\nskills: none\n") || !strings.Contains(string(content), "from the smart-routing skill's table by task type") {
		t.Errorf("the scaffold names skills %q (%v); want a skills: none line and where to find the skills to name:\n%s", skills, err, content)
	}
}
