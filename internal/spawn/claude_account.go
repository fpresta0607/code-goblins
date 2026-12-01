package spawn

import (
	"fmt"
	"os"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/harnessmap"
)

// claudeAccountEnvironment readies the Claude Code folder of account, one of
// the Claude accounts the home's config/fleet.json names, and names it as
// env's CLAUDE_CONFIG_DIR, so a goblin on kind starts signed in to that
// account with the owner's conversations, skills and settings. A goblin on no
// account, or on another harness, starts on the sign-in its environment
// names, and env is left as it is.
func (s Service) claudeAccountEnvironment(env map[string]string, kind harness.Kind, account string) error {
	if kind != harness.Claude || account == "" {
		return nil
	}
	settings, err := fleetconfig.Read(s.HomeRoot)
	if err != nil {
		return fmt.Errorf("spawn: read the Claude accounts: %w", err)
	}
	named, found := settings.ClaudeAccount(account)
	if !found {
		return fmt.Errorf("spawn: the home's config/fleet.json names no Claude account %s", account)
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("spawn: resolve the owner's Claude Code folder: %w", err)
	}
	owner, _ := harnessmap.Find(os.Getenv, userHome).Harness(string(harness.Claude))
	if err := harnessmap.PrepareClaudeAccount(owner.Path, named.Folder, harnessmap.Junction(s.commands())); err != nil {
		return fmt.Errorf("spawn: ready Claude account %s: %w", account, err)
	}
	env["CLAUDE_CONFIG_DIR"] = named.Folder
	return nil
}
