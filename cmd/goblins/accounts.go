package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/harnessmap"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/quota"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

const accountsUsage = "usage: goblins accounts [add <name> | sign-in <name>]"

// runAccounts says each Claude account the home's config/fleet.json names
// and whether its folder holds a sign-in, adds one, or asks the Overlord to
// sign one in again. Adding readies the account's Claude Code folder, records
// it and raises the run card that signs it in, which is his step.
func runAccounts(args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	h, err := runtime.resolveHome()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(args) == 0 {
		settings, err := fleetconfig.Read(h.Root)
		if err != nil {
			fmt.Fprintf(stderr, "goblins accounts: %v\n", err)
			return 1
		}
		if len(settings.ClaudeAccounts) == 0 {
			fmt.Fprintln(stdout, "No Claude accounts are named, so Claude goblins run on the sign-in their environment names. goblins accounts add <name> adds one.")
		}
		for _, account := range settings.ClaudeAccounts {
			signedIn := "not signed in: goblins accounts sign-in " + account.Name
			if _, err := os.Stat(filepath.Join(account.Folder, ".credentials.json")); err == nil {
				signedIn = "signed in"
			}
			fmt.Fprintf(stdout, "%s: %s, %s\n", account.Name, account.Folder, signedIn)
		}
		return 0
	}
	isAdd := args[0] == "add"
	if len(args) != 2 || !isAdd && args[0] != "sign-in" {
		fmt.Fprintln(stderr, accountsUsage)
		return 2
	}
	// The accounts are the Overlord's, which the CEO adds on his word, never
	// a goblin or a gate agent.
	if os.Getenv(harness.RoleVariable) == harness.RoleGoblin || os.Getenv(gateAgentVariable) != "" {
		fmt.Fprintln(stderr, "goblins accounts: the Claude accounts are the Overlord's, which the CEO adds on his word, never a goblin or a gate agent")
		return 2
	}
	name := args[1]
	if isAdd {
		if !fleetconfig.AccountName.MatchString(name) {
			fmt.Fprintf(stderr, "goblins accounts: %q is not an account name of lowercase letters, digits and dashes, at most 24\n", name)
			return 2
		}
		userHome, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintf(stderr, "goblins accounts: %v\n", err)
			return 1
		}
		account := fleetconfig.ClaudeAccount{Name: name, Folder: filepath.Join(userHome, ".claude-"+name)}
		owner, _ := harnessmap.Find(os.Getenv, userHome).Harness(string(harness.Claude))
		if err := harnessmap.PrepareClaudeAccount(owner.Path, account.Folder, harnessmap.Junction(execx.OSRunner{})); err != nil {
			fmt.Fprintf(stderr, "goblins accounts: %s's folder is not ready, so it is not recorded: %v\n", name, err)
			return 1
		}
		if err := fleetconfig.AddClaudeAccount(h.Root, account); err != nil {
			fmt.Fprintf(stderr, "goblins accounts: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "%s: %s, recorded in %s\n", name, account.Folder, filepath.Join(h.Root, "config", "fleet.json"))
	}
	return raiseClaudeSignIn(h, name, stdout, stderr, runtime)
}

// raiseClaudeSignIn raises the run card on which the Overlord signs Claude
// account name in, in its own folder, so no sign-in is ever copied there.
func raiseClaudeSignIn(h home.Home, name string, stdout, stderr io.Writer, runtime commandRuntime) int {
	settings, err := fleetconfig.Read(h.Root)
	if err != nil {
		fmt.Fprintf(stderr, "goblins accounts: %v\n", err)
		return 1
	}
	account, found := settings.ClaudeAccount(name)
	if !found {
		fmt.Fprintf(stderr, "goblins accounts: the home's config/fleet.json names no Claude account %s\n", name)
		return 1
	}
	command := "$env:CLAUDE_CONFIG_DIR = '" + strings.ReplaceAll(account.Folder, "'", "''") + "'\nclaude auth login\n"
	file, err := os.CreateTemp("", "goblins-claude-sign-in-*.ps1")
	if err != nil {
		fmt.Fprintf(stderr, "goblins accounts: %v\n", err)
		return 1
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(command)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = runtime.publishRun(h, supervisor.RunRequest{
			ID:          fmt.Sprintf("claude-sign-in-%s-%d", name, time.Now().Unix()),
			Title:       "Sign in Claude account " + name + ", so goblins can run on its week",
			Shell:       "powershell",
			CommandFile: file.Name(),
		})
	}
	if err != nil {
		fmt.Fprintf(stderr, "goblins accounts: the sign-in card for %s could not be raised: %v. The sign-in is, in Windows PowerShell:\n%s", name, err, command)
		return 1
	}
	fmt.Fprintf(stdout, "The Command Center asks the Overlord to sign in %s.\n", name)
	return 0
}

// quotaAccounts is each Claude account the home's config/fleet.json names,
// as quota reads it: from its own folder, with a cache of its own under the
// home's caches, and as the sign-in the environment names when its folder is
// that one.
func quotaAccounts() ([]quota.Account, error) {
	h, err := home.Resolve()
	if err != nil {
		return nil, err
	}
	settings, err := fleetconfig.Read(h.Root)
	if err != nil {
		return nil, err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	owner, _ := harnessmap.Find(os.Getenv, userHome).Harness(string(harness.Claude))
	accounts := make([]quota.Account, 0, len(settings.ClaudeAccounts))
	for _, account := range settings.ClaudeAccounts {
		accounts = append(accounts, quota.Account{
			Name:      account.Name,
			Folder:    account.Folder,
			Cache:     filepath.Join(h.Caches(), "quota-axi", account.Name),
			IsDefault: fsx.EqualPath(filepath.Clean(account.Folder), owner.Path),
		})
	}
	return accounts, nil
}
