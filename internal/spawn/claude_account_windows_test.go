package spawn

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/harness"
)

// claudeAccountService is a home naming Claude account two, whose owner's
// Claude Code folder, never this machine's, holds his own sign-in.
func claudeAccountService(t *testing.T) (Service, string) {
	t.Helper()
	owner := t.TempDir()
	if err := os.WriteFile(filepath.Join(owner, ".credentials.json"), []byte("the owner's sign-in"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", owner)
	service := Service{HomeRoot: t.TempDir(), Commands: execx.OSRunner{}}
	folder := filepath.Join(t.TempDir(), ".claude-two")
	if err := fleetconfig.AddClaudeAccount(service.HomeRoot, fleetconfig.ClaudeAccount{Name: "two", Folder: folder}); err != nil {
		t.Fatal(err)
	}
	return service, folder
}

func TestAClaudeGoblinOnAnAccountStartsInThatAccountsFolderWithoutTheOwnersSignIn(t *testing.T) {
	// Arrange
	service, folder := claudeAccountService(t)
	env := map[string]string{}

	// Act
	err := service.claudeAccountEnvironment(env, harness.Claude, "two")

	// Assert
	if err != nil || env["CLAUDE_CONFIG_DIR"] != folder {
		t.Fatalf("err %v, CLAUDE_CONFIG_DIR %q; want account two's folder %s", err, env["CLAUDE_CONFIG_DIR"], folder)
	}
	if _, err := os.Lstat(filepath.Join(folder, ".credentials.json")); !os.IsNotExist(err) {
		t.Errorf("the owner's sign-in reached account two's folder (%v)", err)
	}
	if _, err := os.Readlink(filepath.Join(folder, "projects")); err != nil {
		t.Errorf("account two's folder does not share the owner's conversations: %v", err)
	}
}

func TestAGoblinOnNoClaudeAccountKeepsItsEnvironment(t *testing.T) {
	for _, test := range []struct {
		name    string
		kind    harness.Kind
		account string
		refusal string
	}{
		{"a Claude goblin on no account", harness.Claude, "", ""},
		{"a Codex goblin", harness.Codex, "two", ""},
		{"an account the home does not name", harness.Claude, "three", "names no Claude account three"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			service, _ := claudeAccountService(t)
			env := map[string]string{}

			// Act
			err := service.claudeAccountEnvironment(env, test.kind, test.account)

			// Assert
			if test.refusal == "" && err != nil || test.refusal != "" && (err == nil || !strings.Contains(err.Error(), test.refusal)) || len(env) != 0 {
				t.Fatalf("err %v, env %v; want the environment kept and refusal %q", err, env, test.refusal)
			}
		})
	}
}
