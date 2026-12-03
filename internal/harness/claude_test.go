package harness

import (
	"context"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

func TestClaudeBuildsStructuredLaunch(t *testing.T) {
	registry := DefaultRegistry()
	adapter, err := registry.Get(Claude)
	if err != nil {
		t.Fatalf("Get(Claude): %v", err)
	}

	defaults, err := adapter.Build(LaunchSpec{BriefPath: testBriefPath, TaskTmp: testTaskTmp, Scratch: testScratch})
	if err != nil {
		t.Fatalf("Build defaults: %v", err)
	}
	assertLaunch(t, defaults, Launch{
		Args: []string{"--dangerously-skip-permissions", "--strict-mcp-config"},
		Env: map[string]string{
			"GOBLINS_ROLE": RoleGoblin,
			"CLAUDE_CODE_DISABLE_BG_SHELL_PRESSURE_REAP": "1",
			"CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION":       "false",
			"GOTMPDIR":                                   testScratch,
			"TEMP":                                       testScratch,
			"TMP":                                        absolutePath("gotmp", ".tmp"),
			"TMPDIR":                                     testScratch,
		},
		PromptFile: testBriefPath,
	})

	// A goblin draws as the CEO does, in the interface the operator's tui
	// setting names: the Overlord, 2026-10-07, on goblins' terminals lacking
	// the CEO's jump to bottom and fixed input line, "it works in cfo but not
	// other goblins so make sure that you fix that".
	if value, isSet := defaults.Env["CLAUDE_CODE_DISABLE_ALTERNATE_SCREEN"]; isSet {
		t.Errorf("Env sets CLAUDE_CODE_DISABLE_ALTERNATE_SCREEN=%q, which keeps a goblin out of the fullscreen interface the CEO runs in", value)
	}

	explicit, err := adapter.Build(LaunchSpec{
		BriefPath: testBriefPath,
		TaskTmp:   testTaskTmp,
		Scratch:   testScratch,
		Model:     "sonnet",
		Effort:    "xhigh",
	})
	if err != nil {
		t.Fatalf("Build explicit: %v", err)
	}
	if got, want := explicit.Args, []string{"--dangerously-skip-permissions", "--strict-mcp-config", "--model", "sonnet", "--effort", "xhigh"}; !equalStrings(got, want) {
		t.Errorf("Args = %#v, want %#v", got, want)
	}

	if _, err := adapter.Build(LaunchSpec{BriefPath: testBriefPath, TaskTmp: testTaskTmp, Scratch: testScratch, Effort: "turbo"}); err == nil {
		t.Fatal("Build returned nil error for unsupported effort")
	}
}

func TestClaudeValidateChecksExecutable(t *testing.T) {
	registry := DefaultRegistry()
	adapter, err := registry.Get(Claude)
	if err != nil {
		t.Fatalf("Get(Claude): %v", err)
	}
	runner := &fakeRunner{}
	if err := adapter.Validate(context.Background(), runner); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	assertRequests(t, runner.requests, []execx.Request{{Name: "claude", Args: []string{"--version"}}})
}

func TestOnlyAClaudeGoblinStartsWithTheGoblinHookSettings(t *testing.T) {
	registry := DefaultRegistry()
	spec := LaunchSpec{BriefPath: testBriefPath, TaskTmp: testTaskTmp, Scratch: testScratch, Settings: `C:\ceo\state\goblin-claude-settings.json`}
	for _, kind := range []Kind{Claude, Codex} {
		t.Run(string(kind), func(t *testing.T) {
			// Arrange
			adapter, err := registry.Get(kind)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			launch, err := adapter.Build(spec)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			at := -1
			for index, arg := range launch.Args {
				if arg == "--settings" {
					at = index
				}
			}
			if isGiven := at >= 0 && at+1 < len(launch.Args) && launch.Args[at+1] == spec.Settings; isGiven != (kind == Claude) {
				t.Fatalf("Args = %q, want the settings file given to Claude alone", launch.Args)
			}
		})
	}
}

func TestOnlyAClaudeGoblinIsHandedItsConnectorsBesideTheProjectServers(t *testing.T) {
	registry := DefaultRegistry()
	spec := LaunchSpec{BriefPath: testBriefPath, TaskTmp: testTaskTmp, Scratch: testScratch, MCPConfig: `C:\tmp\task\mcp.json`, ConnectorConfig: `C:\tmp\task\connectors.json`}
	for _, kind := range []Kind{Claude, Codex} {
		t.Run(string(kind), func(t *testing.T) {
			// Arrange
			adapter, err := registry.Get(kind)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			launch, err := adapter.Build(spec)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			var configs []string
			for index, arg := range launch.Args {
				if arg == "--mcp-config" && index+1 < len(launch.Args) {
					configs = append(configs, launch.Args[index+1])
				}
			}
			want := []string(nil)
			if kind == Claude {
				want = []string{spec.MCPConfig, spec.ConnectorConfig}
			}
			if !equalStrings(configs, want) {
				t.Fatalf("--mcp-config files = %q, want %q", configs, want)
			}
		})
	}
}
