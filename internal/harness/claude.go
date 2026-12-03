package harness

import (
	"context"
	"fmt"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

type claudeAdapter struct{}

func (claudeAdapter) Kind() Kind {
	return Claude
}

func (claudeAdapter) Validate(ctx context.Context, runner execx.Runner) error {
	_, err := validateExecutable(ctx, runner, "claude", "--version")
	return err
}

func (claudeAdapter) Build(spec LaunchSpec) (Launch, error) {
	launch, err := buildBase(spec)
	if err != nil {
		return Launch{}, err
	}
	launch.Env["CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION"] = "false"
	// Claude Code ends every background shell of a session idle for half an
	// hour when Windows signals critical memory, whatever each one holds: a
	// goblin's queued goblins gate turn lost its place in the line that way. The
	// line ends the one run it lets use the machine's spare memory at the
	// desktop reserve instead, and the fleet's memory floor pauses whole
	// goblins (decision 1001550). The setting is read only as Claude starts.
	launch.Env["CLAUDE_CODE_DISABLE_BG_SHELL_PRESSURE_REAP"] = "1"
	// Goblin panes must not inherit the operator's connected claude.ai MCP
	// servers: those are interactive-auth (OAuth) servers that print "N MCP
	// servers need authentication - run /mcp" on every launch and do the goblin
	// no good. --strict-mcp-config restricts Claude to the configs named with
	// --mcp-config, and spawn hands it exactly one: the token-authenticated
	// subset of the project's own .mcp.json, materialized under the task's
	// temporary directory rather than inside the checkout. OAuth connectors
	// are filtered out by construction, because a goblin can never complete
	// their browser flow. The one exception is a plugin's connector the
	// goblin is given that is signed in on this PC: it rides a second
	// --mcp-config under the name Claude Code keeps its sign-in by, so the
	// goblin uses that sign-in with no browser step. Claude is the only
	// adapter that reads LaunchSpec.MCPConfig and ConnectorConfig, so this
	// filter covers claude goblins alone.
	// Project credentials ride in through the injected environment instead.
	launch.Args = []string{"--dangerously-skip-permissions", "--strict-mcp-config"}
	if hasValue(spec.Settings) {
		launch.Args = append(launch.Args, "--settings", spec.Settings)
	}
	if hasValue(spec.MCPConfig) {
		launch.Args = append(launch.Args, "--mcp-config", spec.MCPConfig)
	}
	if hasValue(spec.ConnectorConfig) {
		launch.Args = append(launch.Args, "--mcp-config", spec.ConnectorConfig)
	}
	if hasValue(spec.Model) {
		launch.Args = append(launch.Args, "--model", spec.Model)
	}
	if hasValue(spec.Effort) {
		if !validSharedEffort(spec.Effort) {
			return Launch{}, fmt.Errorf("harness: Claude does not support effort %q", spec.Effort)
		}
		launch.Args = append(launch.Args, "--effort", spec.Effort)
	}
	return configureSubagents(launch, Claude, spec)
}

// Control stops Claude with its own /exit command. --continue resumes the
// most recent conversation in the working directory, which is exactly the
// scope of an in-place switch, so no session id has to be tracked.
func (claudeAdapter) Control() Control {
	return Control{
		StopKeys:    []string{"escape"},
		StopCommand: "/exit",
		ResumeArgs:  []string{"--continue"},
		// /exit with background work running opens Claude's "Background
		// work is running" menu. Its first and highlighted option is Exit
		// and stop tasks, which also ends the background work, so Enter
		// picks it.
		ExitMarkers: []string{"Background work is running"},
		ExitKeys:    []string{"Enter"},
	}
}
