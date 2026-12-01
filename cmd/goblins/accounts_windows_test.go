package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// accountsRuntime is a home whose user's folder and Claude Code folder are
// the test's own, never this machine's, and whose run cards are kept rather
// than raised, with the command each card would run.
func accountsRuntime(t *testing.T) (home.Home, commandRuntime, string, *[]string) {
	t.Helper()
	asTheCEO(t)
	userHome := t.TempDir()
	t.Setenv("USERPROFILE", userHome)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := testHome(t)
	deps := testCommandRuntimeForHome(h)
	var commands []string
	deps.publishRun = func(_ home.Home, request supervisor.RunRequest) error {
		command, err := supervisor.ReadRunCommand(request.CommandFile)
		if err != nil {
			return err
		}
		commands = append(commands, request.Shell+": "+command)
		return nil
	}
	return h, deps, userHome, &commands
}

func TestAccountsAddRecordsTheAccountInItsOwnFolderAndRaisesItsSignIn(t *testing.T) {
	// Arrange
	h, deps, userHome, commands := accountsRuntime(t)
	folder := filepath.Join(userHome, ".claude-two")
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"accounts", "add", "two"}, &stdout, &stderr, deps)

	// Assert
	settings, err := fleetconfig.Read(h.Root)
	if exit != 0 || err != nil || len(settings.ClaudeAccounts) != 1 || settings.ClaudeAccounts[0] != (fleetconfig.ClaudeAccount{Name: "two", Folder: folder}) {
		t.Fatalf("exit %d, stderr %q, accounts %+v, %v; want account two in %s", exit, stderr.String(), settings.ClaudeAccounts, err, folder)
	}
	if _, err := os.Readlink(filepath.Join(folder, "projects")); err != nil {
		t.Errorf("account two's folder was not readied: %v", err)
	}
	if want := "powershell: $env:CLAUDE_CONFIG_DIR = '" + folder + "'\nclaude auth login\n"; len(*commands) != 1 || (*commands)[0] != want {
		t.Errorf("run cards %q, want one signing account two in in its own folder", *commands)
	}
}

func TestAccountsSaysEachAccountAndWhetherItIsSignedIn(t *testing.T) {
	// Arrange
	h, deps, _, _ := accountsRuntime(t)
	one, two := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(one, ".credentials.json"), "a sign-in the test never reads")
	for _, account := range []fleetconfig.ClaudeAccount{{Name: "one", Folder: one}, {Name: "two", Folder: two}} {
		if err := fleetconfig.AddClaudeAccount(h.Root, account); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runWithRuntime([]string{"accounts"}, &stdout, &stderr, deps)

	// Assert
	want := "one: " + one + ", signed in\ntwo: " + two + ", not signed in: goblins accounts sign-in two\n"
	if exit != 0 || stdout.String() != want {
		t.Fatalf("exit %d, stdout %q, stderr %q; want %q", exit, stdout.String(), stderr.String(), want)
	}
}

func TestAccountsRefusesWhatItMayNotDoAndRaisesNoCard(t *testing.T) {
	for _, test := range []struct {
		name, refusal string
		args          []string
		isGoblin      bool
		isFolderTaken bool
		publishError  error
		isRecorded    bool
	}{
		{name: "a goblin adding an account", args: []string{"accounts", "add", "two"}, isGoblin: true, refusal: "never a goblin or a gate agent"},
		{name: "a name that is no account name", args: []string{"accounts", "add", "Two"}, refusal: "Two"},
		{name: "signing in an account the home does not name", args: []string{"accounts", "sign-in", "three"}, refusal: "names no Claude account three"},
		{name: "a folder holding conversations of its own", args: []string{"accounts", "add", "two"}, isFolderTaken: true, refusal: "not recorded"},
		{name: "a card the supervisor refuses", args: []string{"accounts", "add", "two"}, publishError: errors.New("no supervisor"), refusal: "claude auth login", isRecorded: true},
		{name: "a folder named on the command line", args: []string{"accounts", "add", "two", "--folder", `C:\elsewhere`}, refusal: accountsUsage},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h, deps, userHome, commands := accountsRuntime(t)
			folder := filepath.Join(userHome, ".claude-"+test.args[2])
			if test.isGoblin {
				t.Setenv(harness.RoleVariable, harness.RoleGoblin)
			}
			if test.isFolderTaken {
				writeTestFile(t, filepath.Join(folder, "projects", "own.jsonl"), "{}")
			}
			if test.publishError != nil {
				deps.publishRun = func(home.Home, supervisor.RunRequest) error { return test.publishError }
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(test.args, &stdout, &stderr, deps)

			// Assert
			if exit == 0 || !strings.Contains(stderr.String(), test.refusal) || len(*commands) != 0 {
				t.Fatalf("exit %d, stderr %q, cards %q; want refused saying %q", exit, stderr.String(), *commands, test.refusal)
			}
			settings, err := fleetconfig.Read(h.Root)
			_, folderErr := os.Stat(folder)
			if err != nil || (len(settings.ClaudeAccounts) == 1) != test.isRecorded || (folderErr == nil) != (test.isRecorded || test.isFolderTaken) {
				t.Fatalf("accounts %+v (%v), folder %s (%v); want recorded %v and a folder only where one was readied or taken", settings.ClaudeAccounts, err, folder, folderErr, test.isRecorded)
			}
		})
	}
}
