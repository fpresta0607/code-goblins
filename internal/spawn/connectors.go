package spawn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/harnessmap"
)

// connectorsConfigName is the configuration, under a task's temporary
// directory, that holds the browser sign-in connectors its Claude goblin is
// given.
const connectorsConfigName = "connectors.json"

// connectorPlan is what a Claude goblin's next terminal is given of the
// browser sign-in connectors of the plugins installed on this PC (#3204): the
// ones its task's record names and the ones config/fleet.json gives every
// Claude goblin. A connector is given only while it is signed in on this PC,
// so the goblin uses that sign-in with no browser step and never prints that
// a server needs authentication.
type connectorPlan struct {
	// config is the configuration of the connectors given, nil when none is.
	config []byte
	// given names the connectors the goblin is given.
	given []string
	// waiting names the connectors withheld because they are not signed in
	// on this PC.
	waiting []string
	// unavailable names, as "connector (why)", the connectors withheld for
	// any other reason. A default connector that is not installed is left
	// out of it, since no task asked for it.
	unavailable []string
}

// planConnectors plans the connectors a goblin on kind is given: none on any
// harness but Claude. named are the MCP servers the task's record or brief
// names, of which only plugin servers are connectors. Each connector's entry
// is read from the plugin that defines it, and whether it is signed in is
// read from Claude Code itself with claude mcp get, which prints a name and a
// connection state and never a credential. account is the Claude account the
// goblin runs on, whose folder holds its sign-ins, and env the environment
// its terminal starts from.
func (s Service) planConnectors(ctx context.Context, kind harness.Kind, account string, env []string, named []string) (connectorPlan, error) {
	if kind != harness.Claude {
		return connectorPlan{}, nil
	}
	settings, err := fleetconfig.Read(s.HomeRoot)
	if err != nil {
		return connectorPlan{}, fmt.Errorf("read the connectors every Claude goblin is given: %w", err)
	}
	folder, err := claudeFolder(settings, account, env)
	if err != nil {
		return connectorPlan{}, err
	}
	env = append(slices.Clone(env), "CLAUDE_CONFIG_DIR="+folder)
	var connectors []string
	for _, name := range append(slices.Clone(named), settings.ClaudeGoblinConnectors...) {
		if harness.IsClaudePluginServer(name) && !slices.Contains(connectors, name) {
			connectors = append(connectors, name)
		}
	}
	slices.Sort(connectors)
	var plan connectorPlan
	entries := map[string]json.RawMessage{}
	for _, name := range connectors {
		entry, err := harness.ClaudePluginConnector(folder, name)
		switch {
		case errors.Is(err, harness.ErrConnectorNotInstalled) && !slices.Contains(named, name):
			continue
		case errors.Is(err, harness.ErrConnectorNotInstalled):
			plan.unavailable = append(plan.unavailable, name+" (no plugin installed on this PC defines it)")
			continue
		case err != nil:
			plan.unavailable = append(plan.unavailable, name+" ("+err.Error()+")")
			continue
		}
		state, err := harness.ClaudeConnectorState(ctx, s.commands(), s.StateDir, env, name)
		switch {
		case err != nil:
			plan.unavailable = append(plan.unavailable, name+" (Claude Code could not say whether it is signed in)")
		case state == harness.ConnectorConnected:
			entries[name] = entry
			plan.given = append(plan.given, name)
		case state == harness.ConnectorNeedsSignIn:
			plan.waiting = append(plan.waiting, name)
		default:
			plan.unavailable = append(plan.unavailable, name+" ("+state+")")
		}
	}
	if len(entries) == 0 {
		return plan, nil
	}
	if plan.config, err = json.Marshal(map[string]any{"mcpServers": entries}); err != nil {
		return connectorPlan{}, fmt.Errorf("write the goblin's connectors: %w", err)
	}
	return plan, nil
}

// claudeFolder is the Claude Code folder a goblin on account starts with:
// the account's own, or the one its terminal's environment names.
func claudeFolder(settings fleetconfig.Settings, account string, env []string) (string, error) {
	if account != "" {
		named, found := settings.ClaudeAccount(account)
		if !found {
			return "", fmt.Errorf("the home's config/fleet.json names no Claude account %s", account)
		}
		return named.Folder, nil
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve the owner's Claude Code folder: %w", err)
	}
	owner, _ := harnessmap.Find(func(name string) string { return nativeVariable(env, name) }, userHome).Harness(string(harness.Claude))
	return owner.Path, nil
}

// writeConnectors writes the plan's configuration under taskTmp and returns
// its path, or removes the one an earlier terminal was given and returns ""
// when the plan gives none, so a connector revoked or signed out since is
// gone from the goblin's next terminal.
func writeConnectors(taskTmp string, plan connectorPlan) (string, error) {
	path := filepath.Join(taskTmp, connectorsConfigName)
	if plan.config == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("remove the goblin's last connectors: %w", err)
		}
		return "", nil
	}
	if err := fsx.AtomicWriteFile(path, plan.config); err != nil {
		return "", fmt.Errorf("write the goblin's connectors: %w", err)
	}
	return path, nil
}

// lines say what the plan gave the goblin and what it withheld, one mcp:
// line each, by connector names alone. id is the task, for the command that
// starts its next terminal once a connector is signed in.
func (p connectorPlan) lines(id string) []string {
	var lines []string
	if len(p.given) > 0 {
		lines = append(lines, "mcp: gave the goblin the connectors signed in on this PC: "+strings.Join(p.given, ", "))
	}
	if len(p.waiting) > 0 {
		lines = append(lines, "mcp: withheld "+strings.Join(p.waiting, ", ")+", not signed in on this PC, so it waits on his sign-in: he signs in from /mcp in his own Claude Code, and `goblins switch "+id+" --restart` then gives it to the goblin")
	}
	if len(p.unavailable) > 0 {
		lines = append(lines, "mcp: withheld connectors the goblin could not be given: "+strings.Join(p.unavailable, ", "))
	}
	return lines
}
