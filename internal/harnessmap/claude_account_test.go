package harnessmap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ownerClaudeFolder is an owner's Claude Code folder signed in to his own
// account, with a conversation, his settings and his instructions.
func ownerClaudeFolder(t *testing.T) string {
	t.Helper()
	owner := t.TempDir()
	for name, content := range map[string]string{
		".credentials.json": `{"claudeAiOauth":"owner sign-in"}`,
		".claude.json":      `{"oauthAccount":"owner account"}`,
		"settings.json":     `{"enabledPlugins":{}}`,
		"CLAUDE.md":         "his instructions",
		filepath.Join("projects", "p", "s.jsonl"): "{}",
	} {
		path := filepath.Join(owner, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return owner
}

func TestPrepareClaudeAccountSharesTheOwnersFoldersAndNeverHisSignIn(t *testing.T) {
	// Arrange
	owner := ownerClaudeFolder(t)
	folder := filepath.Join(t.TempDir(), ".claude-two")

	// Act, twice, as every launch on the account does
	for range 2 {
		if err := PrepareClaudeAccount(owner, folder, mklink); err != nil {
			t.Fatal(err)
		}
	}

	// Assert
	for _, name := range claudeShared {
		if target, err := os.Readlink(filepath.Join(folder, name)); err != nil || !sameDir(target, filepath.Join(owner, name)) {
			t.Errorf("%s = %q (%v), want a junction to the owner's", name, target, err)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "projects", "p", "s.jsonl")); err != nil {
		t.Errorf("the owner's conversation is not read through the account's folder: %v", err)
	}
	for _, name := range claudeCopied {
		if data, err := os.ReadFile(filepath.Join(folder, name)); err != nil || strings.Contains(string(data), "sign-in") {
			t.Errorf("%s = %q (%v), want the owner's copy", name, data, err)
		}
	}
	for _, signIn := range []string{".credentials.json", ".claude.json"} {
		if _, err := os.Lstat(filepath.Join(folder, signIn)); !os.IsNotExist(err) {
			t.Errorf("the owner's %s reached the account's folder (%v)", signIn, err)
		}
	}
}

func TestPrepareClaudeAccountKeepsTheAccountsOwnSignInAndFollowsTheOwnersChanges(t *testing.T) {
	// Arrange
	owner := ownerClaudeFolder(t)
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, ".credentials.json"), []byte("account two's sign-in"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareClaudeAccount(owner, folder, mklink); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(owner, "CLAUDE.md"), []byte("his new instructions"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(owner, "settings.json")); err != nil {
		t.Fatal(err)
	}

	// Act
	err := PrepareClaudeAccount(owner, folder, mklink)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(folder, ".credentials.json")); err != nil || string(data) != "account two's sign-in" {
		t.Errorf("the account's own sign-in = %q (%v), want it untouched", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(folder, "CLAUDE.md")); err != nil || string(data) != "his new instructions" {
		t.Errorf("CLAUDE.md = %q (%v), want the owner's new instructions", data, err)
	}
	if _, err := os.Stat(filepath.Join(folder, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("settings.json the owner removed is still in the account's folder (%v)", err)
	}
}

func TestPrepareClaudeAccountRefusesAFolderOfItsOwnWhereTheOwnersBelongs(t *testing.T) {
	// Arrange
	owner := ownerClaudeFolder(t)
	folder := t.TempDir()
	if err := os.MkdirAll(filepath.Join(folder, "projects", "q"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Act
	err := PrepareClaudeAccount(owner, folder, mklink)

	// Assert
	if err == nil || !strings.Contains(err.Error(), filepath.Join(folder, "projects")) {
		t.Fatalf("err = %v, want a refusal naming the account's own projects folder", err)
	}
}

func TestPrepareClaudeAccountLeavesTheOwnersOwnFolderAlone(t *testing.T) {
	// Arrange
	owner := ownerClaudeFolder(t)

	// Act
	err := PrepareClaudeAccount(owner, owner+string(filepath.Separator), func(string, string) error {
		t.Fatal("a link was made in the owner's own folder")
		return nil
	})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
}
