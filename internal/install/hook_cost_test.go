package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/home"
)

// registeredHook is one hook entry as Claude Code reads it from settings.
type registeredHook struct {
	Event   string
	Matcher string
	Command string
	Args    []string
	Shell   bool
	Timeout int
	// URL is where an HTTP hook posts, with the headers it carries from
	// the variables Claude Code lets it read, and OnFailure what it does
	// when nothing answers there.
	URL            string
	Headers        map[string]string
	AllowedEnvVars []string
	OnFailure      string
}

// terminalHooks is every hook in the settings a Claude Code CEO's terminal
// starts with, for the home at root.
func terminalHooks(t *testing.T, root string) []registeredHook {
	t.Helper()
	settings, err := CEOSettings(root, filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "ceo-claude-settings.json")
	if err := os.WriteFile(path, settings, 0o600); err != nil {
		t.Fatal(err)
	}
	return registeredHooks(t, path)
}

func registeredHooks(t *testing.T, path string) []registeredHook {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type           string            `json:"type"`
				Command        string            `json:"command"`
				Args           *[]string         `json:"args"`
				Timeout        int               `json:"timeout"`
				URL            string            `json:"url"`
				Headers        map[string]string `json:"headers"`
				AllowedEnvVars []string          `json:"allowedEnvVars"`
				OnFailure      string            `json:"onFailure"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("%s is not valid JSON: %v\n%s", path, err, raw)
	}
	hooks := []registeredHook{}
	for event, groups := range document.Hooks {
		for _, group := range groups {
			for _, entry := range group.Hooks {
				hook := registeredHook{Event: event, Matcher: group.Matcher, Command: entry.Command, Shell: entry.Type != "http" && entry.Args == nil, Timeout: entry.Timeout, URL: entry.URL, Headers: entry.Headers, AllowedEnvVars: entry.AllowedEnvVars, OnFailure: entry.OnFailure}
				if entry.Args != nil {
					hook.Args = *entry.Args
				}
				hooks = append(hooks, hook)
			}
		}
	}
	return hooks
}

// exactNames is the matcher Claude Code reads as a list of exact tool names:
// letters, digits, _, -, spaces, commas and |. Anything else is an unanchored
// JavaScript regular expression, which Go's regexp reads the same way for the
// character classes and alternatives the installer writes.
var exactNames = regexp.MustCompile(`^[A-Za-z0-9_\-, |]*$`)

// selects applies Claude Code's matcher rules to one tool name.
func selects(t *testing.T, matcher, tool string) bool {
	t.Helper()
	switch {
	case matcher == "" || matcher == "*":
		return true
	case exactNames.MatchString(matcher):
		for _, name := range strings.FieldsFunc(matcher, func(r rune) bool { return r == '|' || r == ',' }) {
			if strings.TrimSpace(name) == tool {
				return true
			}
		}
		return false
	default:
		pattern, err := regexp.Compile(matcher)
		if err != nil {
			t.Fatalf("matcher %q is not a regular expression: %v", matcher, err)
		}
		return pattern.MatchString(tool)
	}
}

// Every pre-tool hook starts a process before its tool runs, and a shell
// command starts two more (Git Bash's launcher and bash) before goblins.exe does.
// What a tool call costs is the processes its matching hooks start: the
// reading and editing tools a session lives in start none, a call of either
// shell tool one goblins.exe, and the delegation tools the guard can refuse one
// each. Claude Code on Windows has a PowerShell tool beside its Bash tool,
// and a shell tool no hook selects is a shell no guard reads.
func TestTheCEOsPreToolHooksStartOneProcessPerShellCallAndNoneForSessionTools(t *testing.T) {
	// Arrange
	root := t.TempDir()

	// Act
	hooks := terminalHooks(t, root)

	// Assert
	processes := func(tool string) int {
		total := 0
		for _, hook := range hooks {
			if hook.Event != "PreToolUse" || !selects(t, hook.Matcher, tool) {
				continue
			}
			total++
			if hook.Shell {
				total += 2
			}
		}
		return total
	}
	for _, tool := range []string{"Read", "Edit", "Write", "Grep", "Glob", "NotebookEdit", "WebFetch", "WebSearch", "Skill", "ToolSearch", "TodoWrite", "LSP"} {
		if got := processes(tool); got != 0 {
			t.Errorf("a %s call starts %d process(es) for CEO hooks, want none", tool, got)
		}
	}
	for _, tool := range []string{"Bash", "PowerShell", "Agent", "Task", "SendMessage", "AskUserQuestion", "CronCreate", "EnterWorktree"} {
		if got := processes(tool); got != 1 {
			t.Errorf("a %s call starts %d process(es) for CEO hooks, want 1", tool, got)
		}
	}
}

// Claude Code runs a hook with args directly, with no shell, so every CEO hook
// names the home's own binary, by its full path, and the hook it runs. The
// full path is what lets a CEO started in any folder be supervised.
func TestTheCEOsHooksRunTheHomesBinaryWithoutAShell(t *testing.T) {
	// Arrange
	f := newFixture(t, adopterSettings, nil)

	// Act
	hooks := terminalHooks(t, f.root)

	// Assert
	binary := filepath.Join(f.bin, home.Program)
	names := map[string]bool{}
	for _, hook := range hooks {
		if hook.Command != binary {
			t.Errorf("%s hook runs %q, want the home's %s", hook.Event, hook.Command, binary)
			continue
		}
		if isNativeHook(hook) {
			continue
		}
		if hook.Shell || len(hook.Args) != 2 || hook.Args[0] != "hook" {
			t.Errorf("%s hook runs %q with args %q, want exec form [hook <name>]", hook.Event, hook.Command, hook.Args)
			continue
		}
		names[hook.Args[1]] = true
	}
	for _, hook := range Hooks(f.root) {
		if !names[hook.Name] {
			t.Errorf("hook %s is not registered in exec form", hook.Name)
		}
	}
}

func TestTheCEOsTerminalHoldsPreCompactForManualAndAutomaticCompactionOnce(t *testing.T) {
	f := newFixture(t, adopterSettings, nil)

	count := 0
	for _, hook := range terminalHooks(t, f.root) {
		// The native hook beside it only reports the compaction to the board.
		if hook.Event != "PreCompact" || hook.Command != filepath.Join(f.bin, home.Program) || hook.Args[0] == "native-hook" {
			continue
		}
		count++
		if hook.Shell || len(hook.Args) != 2 || hook.Args[0] != "hook" || hook.Args[1] != "pre-compact" {
			t.Errorf("pre-compact hook = %#v", hook)
		}
		for _, trigger := range []string{"manual", "auto"} {
			if !selects(t, hook.Matcher, trigger) {
				t.Errorf("pre-compact matcher %q does not select %s", hook.Matcher, trigger)
			}
		}
	}
	if count != 1 {
		t.Fatalf("the CEO's terminal starts with %d pre-compact hooks, want one", count)
	}
}

// A machine installed before hooks ran without a shell holds the shell-form
// entries; installing again replaces them rather than running both.
func TestInstallReplacesShellFormHooks(t *testing.T) {
	// Arrange
	shellForm := `GOBLINS_ROOT="${GOBLINS_HOME:-$CLAUDE_PROJECT_DIR}"; [ -x "$GOBLINS_ROOT"/goblins.exe ] || exit 0; "$GOBLINS_ROOT"/goblins.exe hook `
	settings := `{"hooks": {
  "PreToolUse": [
    {"matcher": "Bash", "hooks": [{"type": "command", "command": "` + jsonEscape(shellForm+"pretool-arm") + `"}, {"type": "command", "command": "` + jsonEscape(shellForm+"pretool-cd") + `"}]},
    {"matcher": ".*", "hooks": [{"type": "command", "command": "` + jsonEscape(shellForm+"pretool-subagent") + `"}]},
    {"matcher": "Write", "hooks": [{"type": "command", "command": "bash -c 'markdown write guard'"}]}
  ],
  "Stop": [{"hooks": [{"type": "command", "command": "` + jsonEscape(shellForm+"turnend-guard") + `"}]}]
}}`
	f := newFixture(t, settings, nil)

	// Act
	f.install()

	// Assert
	for _, hook := range registeredHooks(t, f.user) {
		if strings.Contains(hook.Command, "goblins.exe hook") {
			t.Errorf("shell-form hook survived the install: %s", hook.Command)
		}
	}
	if !strings.Contains(strings.Join(hookCommands(t, f.user), "\n"), "bash -c 'markdown write guard'") {
		t.Error("the adopter's own hook was removed")
	}
}

func jsonEscape(s string) string {
	encoded, _ := json.Marshal(s)
	return string(encoded[1 : len(encoded)-1])
}
