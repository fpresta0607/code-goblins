package spawn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// installConnector installs, in the stand-in Claude Code folder the fixture
// names, a plugin whose one server is a browser sign-in connector, as Claude
// Code lays a user-scope plugin out, and returns the connector's name.
func installConnector(t *testing.T, plugin string) string {
	t.Helper()
	folder := os.Getenv("CLAUDE_CONFIG_DIR")
	installPath := makeDir(t, filepath.Join(folder, "plugins", "cache", plugin, plugin, "1.0.0"))
	makeDir(t, filepath.Join(installPath, ".claude-plugin"))
	writeFile(t, filepath.Join(installPath, ".claude-plugin", "plugin.json"), `{"name":"`+plugin+`","mcpServers":"./mcp.json"}`)
	writeFile(t, filepath.Join(installPath, "mcp.json"), `{"mcpServers":{"`+plugin+`":{"type":"streamable-http","url":"https://stand-in.example/`+plugin+`/mcp"}}}`)
	installed := filepath.Join(folder, "plugins", "installed_plugins.json")
	writeFile(t, installed, `{"version":2,"plugins":{"`+plugin+`@stand-in":[{"scope":"user","installPath":`+quoted(installPath)+`}]}}`)
	return "plugin:" + plugin + ":" + plugin
}

// quoted is path as a JSON string.
func quoted(path string) string {
	return `"` + strings.ReplaceAll(path, `\`, `\\`) + `"`
}

// noGoblinDefaults gives the fixture's home a config/fleet.json that gives
// every Claude goblin no connector, so a test sees only what a task names.
func noGoblinDefaults(t *testing.T, f *fixture) {
	t.Helper()
	makeDir(t, filepath.Join(f.service.HomeRoot, "config"))
	writeFile(t, filepath.Join(f.service.HomeRoot, "config", "fleet.json"), `{"claude_goblin_connectors":[]}`)
}

// A connector a Claude goblin's brief names that is signed in on this PC
// reaches the goblin in a configuration of its own beside the project's
// servers, under the name Claude Code keeps its sign-in by, so the goblin
// uses that sign-in with no browser step.
func TestASpawnGivesAClaudeGoblinANamedConnectorSignedInOnThisPC(t *testing.T) {
	// Arrange
	f := newNativeFixture(t, harness.Claude, "claude-ready")
	noGoblinDefaults(t, f.fixture)
	specs := []harness.LaunchSpec{}
	f.service.Harness.Adapters[harness.Claude] = nativeAdapter{kind: harness.Claude, specs: &specs}
	connector := installConnector(t, "figma")
	f.runner.connectorStatus = map[string]string{connector: "✔ Connected"}
	briefAsking(t, f.fixture, "credentials: none\nmcp: "+connector)

	// Act
	result, err := f.service.Spawn(context.Background(), f.request)

	// Assert
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	config := filepath.Join(result.Meta.TaskTmp, connectorsConfigName)
	if servers, _ := mcpServersOf(t, config); !slices.Equal(servers, []string{connector}) {
		t.Errorf("the goblin's connectors = %v, want %s", servers, connector)
	}
	if len(specs) != 1 || specs[0].ConnectorConfig != config {
		t.Errorf("the harness was built with %+v, want it handed %s", specs, config)
	}
	if want := "mcp: gave the goblin the connectors signed in on this PC: " + connector; !strings.Contains(result.Output, want) {
		t.Errorf("output = %q, want %q", result.Output, want)
	}
	recorded, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil || !slices.Equal(recorded.MCPServers, []string{connector}) {
		t.Errorf("the record names the MCP servers %v, %v, want %s", recorded.MCPServers, err, connector)
	}
}

// A connector that is not signed in on this PC is withheld, since a goblin
// can never take its browser step and would print that it needs
// authentication. The spawn says it waits on his sign-in.
func TestASpawnWithholdsAConnectorNotSignedInOnThisPCAndSaysItWaitsOnHisSignIn(t *testing.T) {
	// Arrange
	f := newNativeFixture(t, harness.Claude, "claude-ready")
	noGoblinDefaults(t, f.fixture)
	specs := []harness.LaunchSpec{}
	f.service.Harness.Adapters[harness.Claude] = nativeAdapter{kind: harness.Claude, specs: &specs}
	connector := installConnector(t, "figma")
	f.runner.connectorStatus = map[string]string{connector: "⚠ Needs authentication"}
	briefAsking(t, f.fixture, "credentials: none\nmcp: "+connector)

	// Act
	result, err := f.service.Spawn(context.Background(), f.request)

	// Assert
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, err := os.Stat(filepath.Join(result.Meta.TaskTmp, connectorsConfigName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the goblin was given a connectors configuration: %v", err)
	}
	if len(specs) != 1 || specs[0].ConnectorConfig != "" {
		t.Errorf("the harness was built with %+v, want no connectors handed to it", specs)
	}
	if want := "mcp: withheld " + connector + ", not signed in on this PC, so it waits on his sign-in"; !strings.Contains(result.Output, want) {
		t.Errorf("output = %q, want %q", result.Output, want)
	}
}

// The Overlord, 2026-12-03: "Make sure all goblins inherit mobbin plugin".
// Every Claude goblin is given the connectors config/fleet.json names, Mobbin
// unless it says otherwise, with no brief naming it. A goblin on any other
// harness is given none, and Claude Code is not even asked about them.
func TestEveryNewClaudeGoblinIsGivenMobbinWithNoBriefNamingIt(t *testing.T) {
	for _, kind := range []harness.Kind{harness.Claude, harness.Codex} {
		t.Run(string(kind), func(t *testing.T) {
			// Arrange
			mode := "ready"
			if kind == harness.Claude {
				mode = "claude-ready"
			}
			f := newNativeFixture(t, kind, mode)
			specs := []harness.LaunchSpec{}
			f.service.Harness.Adapters[kind] = nativeAdapter{kind: kind, specs: &specs}
			connector := installConnector(t, "mobbin")
			f.runner.connectorStatus = map[string]string{connector: "✔ Connected"}

			// Act
			result, err := f.service.Spawn(context.Background(), f.request)

			// Assert
			if err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			config := filepath.Join(result.Meta.TaskTmp, connectorsConfigName)
			if kind != harness.Claude {
				if len(f.runner.connectorChecks) != 0 || len(specs) != 1 || specs[0].ConnectorConfig != "" {
					t.Fatalf("a %s goblin was checked for %v and built with %+v, want no connector", kind, f.runner.connectorChecks, specs)
				}
				return
			}
			if servers, _ := mcpServersOf(t, config); !slices.Equal(servers, []string{"plugin:mobbin:mobbin"}) {
				t.Errorf("the goblin's connectors = %v, want plugin:mobbin:mobbin", servers)
			}
			if len(specs) != 1 || specs[0].ConnectorConfig != config {
				t.Errorf("the harness was built with %+v, want it handed %s", specs, config)
			}
		})
	}
}

// newConnectorSwitchFixture readies a relaunch of a Claude goblin whose
// home gives no connector by default, with one connector installed and
// signed in on this PC, and returns the fixture and the connector.
func newConnectorSwitchFixture(t *testing.T) (*switchFixture, string) {
	t.Helper()
	f := newSwitchFixtureOf(t, harness.Claude, harness.Control{StopCommand: "/exit"})
	f.userEnv = append(f.userEnv, fakeCodexMode+"=claude-ready")
	noGoblinDefaults(t, f.fixture)
	connector := installConnector(t, "figma")
	f.runner.connectorStatus = map[string]string{connector: "✔ Connected"}
	return f, connector
}

// A grant names a connector in the task's record, and the task's next start
// gives it while it is signed in. A connector no installed plugin defines is
// refused at the grant.
func TestARelaunchGivesATaskAConnectorGrantedSinceItsSpawn(t *testing.T) {
	// Arrange
	f, connector := newConnectorSwitchFixture(t)
	refresher := AuthRefresher{StateDir: f.stateDir, DataDir: f.dataDir}
	config := filepath.Join(f.meta.TaskTmp, connectorsConfigName)

	// Act
	_, uninstalledErr := refresher.GrantMCP(f.meta.ID, []string{"plugin:ghost:ghost"})
	named, grantErr := refresher.GrantMCP(f.meta.ID, []string{connector})
	result, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "sonnet"})

	// Assert
	if uninstalledErr == nil || !strings.Contains(uninstalledErr.Error(), "no plugin installed on this PC defines a browser sign-in connector named plugin:ghost:ghost") {
		t.Errorf("a grant of a connector no plugin defines = %v, want it refused by name", uninstalledErr)
	}
	if grantErr != nil || !slices.Equal(named, []string{connector}) {
		t.Fatalf("GrantMCP = %v, %v, want the record to name %s", named, grantErr, connector)
	}
	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if servers, _ := mcpServersOf(t, config); !slices.Equal(servers, []string{connector}) {
		t.Errorf("after the grant the goblin's connectors = %v, want %s", servers, connector)
	}
	if specs := f.fixture.specs; len(specs) != 1 || specs[0].ConnectorConfig != config {
		t.Errorf("the harness was built with %+v, want it handed %s", specs, config)
	}
	if want := "mcp: gave the goblin the connectors signed in on this PC: " + connector; !strings.Contains(result.Output, want) {
		t.Errorf("output = %q, want %q", result.Output, want)
	}
}

// A revoke takes a connector out of the task's record, and its next start
// hands the goblin no configuration of connectors: the one its last
// terminal was given is gone.
func TestARelaunchHandsNoConnectorRevokedSinceItsLastStart(t *testing.T) {
	// Arrange
	f, connector := newConnectorSwitchFixture(t)
	if err := state.WriteTaskMCPServers(f.stateDir, f.meta.ID, []string{connector}); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(f.meta.TaskTmp, connectorsConfigName)
	writeFile(t, config, `{"mcpServers":{"`+connector+`":{"type":"streamable-http","url":"https://stand-in.example/figma/mcp"}}}`)
	refresher := AuthRefresher{StateDir: f.stateDir, DataDir: f.dataDir}

	// Act
	named, revokeErr := refresher.RevokeMCP(f.meta.ID, []string{connector})
	_, err := f.service.Switch(context.Background(), SwitchRequest{ID: f.meta.ID, Model: "sonnet"})

	// Assert
	if revokeErr != nil || len(named) != 0 {
		t.Fatalf("RevokeMCP = %v, %v, want the record to name none", named, revokeErr)
	}
	if err != nil {
		t.Fatalf("Switch: %v", err)
	}
	if _, err := os.Stat(config); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("after the revoke the goblin's connectors configuration is still there: %v", err)
	}
	if specs := f.fixture.specs; len(specs) != 1 || specs[0].ConnectorConfig != "" {
		t.Errorf("the harness was built with %+v, want no connectors handed to it", specs)
	}
}
