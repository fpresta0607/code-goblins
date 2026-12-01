package spawn

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// claudeAccountIn names Claude account two in the home at root, whose
// owner's Claude Code folder, never this machine's, holds his own sign-in,
// and returns two's folder.
func claudeAccountIn(t *testing.T, root string) string {
	t.Helper()
	owner := t.TempDir()
	if err := os.WriteFile(filepath.Join(owner, ".credentials.json"), []byte("the owner's sign-in"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", owner)
	folder := filepath.Join(t.TempDir(), ".claude-two")
	if err := fleetconfig.AddClaudeAccount(root, fleetconfig.ClaudeAccount{Name: "two", Folder: folder}); err != nil {
		t.Fatal(err)
	}
	return folder
}

// claudeAccountService is a home naming Claude account two.
func claudeAccountService(t *testing.T) (Service, string) {
	t.Helper()
	service := Service{HomeRoot: t.TempDir(), Commands: execx.OSRunner{}}
	return service, claudeAccountIn(t, service.HomeRoot)
}

// A goblin spawned on Claude account two, or switched to it from account
// one, starts with two's folder as its CLAUDE_CONFIG_DIR, and the task
// records two. The switch goes on from a handoff, never from one's
// conversation, which Claude keeps in one's folder.
func TestAClaudeGoblinStartsInItsAccountsFolderOnASpawnAndASwitch(t *testing.T) {
	// readyAccount names account two in f's home and readies its folder
	// with real junctions, which the fixture's runner does not make.
	readyAccount := func(t *testing.T, f *nativeFixture) string {
		folder := claudeAccountIn(t, f.service.HomeRoot)
		if err := (Service{HomeRoot: f.service.HomeRoot, Commands: execx.OSRunner{}}).claudeAccountEnvironment(map[string]string{}, harness.Claude, "two"); err != nil {
			t.Fatal(err)
		}
		return folder
	}
	isOnTwo := func(t *testing.T, f *nativeFixture, err error, folder string) {
		if err != nil {
			t.Fatal(err)
		}
		if got := named(f.events(t), "env")[0].Env["CLAUDE_CONFIG_DIR"]; got == nil || *got != folder {
			t.Errorf("the harness started with CLAUDE_CONFIG_DIR %v, want account two's folder %s", got, folder)
		}
		if meta, err := state.ReadTaskMeta(f.stateDir, "task-7"); err != nil || meta.Account != "two" {
			t.Errorf("the task records account %q (%v), want two", meta.Account, err)
		}
	}
	t.Run("spawn", func(t *testing.T) {
		// Arrange
		f := newNativeFixture(t, harness.Claude, "claude-ready")
		folder := readyAccount(t, f)
		f.request.Account = "two"

		// Act
		_, err := f.service.Spawn(t.Context(), f.request)

		// Assert
		isOnTwo(t, f, err, folder)
	})
	t.Run("switch", func(t *testing.T) {
		// Arrange
		f := newSwitchFixtureOf(t, harness.Claude, harness.Control{StopCommand: "/exit", ResumeArgs: []string{"--continue"}})
		f.userEnv = append(f.userEnv, fakeCodexMode+"=claude-ready")
		keepTranscripts(t, harness.Claude, "owned-session")
		folder := readyAccount(t, f.nativeFixture)
		f.meta.Account = "one"
		if err := state.WriteTaskMeta(f.stateDir, f.meta); err != nil {
			t.Fatal(err)
		}

		// Act
		result, err := f.service.Switch(t.Context(), SwitchRequest{ID: f.meta.ID, Account: "two", ResumeSession: "owned-session"})

		// Assert
		isOnTwo(t, f.nativeFixture, err, folder)
		if result.Handoff == "" || result.Resumed {
			t.Errorf("switch = %+v, want it gone on from a handoff", result)
		}
	})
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
