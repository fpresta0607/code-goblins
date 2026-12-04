// Package harness builds validated Windows launch specifications for the
// interactive harnesses supported by Plan 3.
package harness

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/routing"
)

// Kind identifies one supported interactive harness.
type Kind string

const (
	Claude Kind = "claude"
	Codex  Kind = "codex"
	Pi     Kind = "pi"
)

// StartsTurnWhenBackgroundEnds reports whether the harness starts a turn of
// its own when a shell it left running in the background ends, handing the
// model what the shell printed. Claude Code does. Codex 0.160 and pi 0.85 do
// not, so a goblin of theirs that ends its turn while such a run goes on sits
// at its prompt once the run has ended, until something types to it.
func (k Kind) StartsTurnWhenBackgroundEnds() bool { return k == Claude }

// LaunchSpec contains the task-specific values used to build one harness
// launch. TurnEndedPath is retained for the orchestration contract but is not
// used by a Plan 3 Windows adapter.
type LaunchSpec struct {
	BriefPath string
	TaskTmp   string
	// Scratch is the task's scratch folder, created by the caller, which the
	// pane's TEMP, TMPDIR and GOTMPDIR name: build output, test homes, logs
	// and proof files land there, outside every checkout, and go with the
	// task. The pane's TMP names the shared folder beside it, which the
	// caller creates too.
	Scratch       string
	TurnEndedPath string
	Model         string
	Effort        string
	// PiExtensionPath is the path of the pi extension a goblin starts with,
	// which holds its goblin seal (install.GoblinPiExtension), and empty for
	// a launch that loads none. Only the pi adapter reads it.
	PiExtensionPath string
	// MCPConfig is the path of the goblin-safe MCP configuration (the
	// token-authenticated subset of the project's .mcp.json), materialized
	// under the task's temporary directory and empty when nothing qualified.
	// Only the claude adapter reads it, through --mcp-config; codex ignores
	// it and uses the operator's own codex configuration.
	MCPConfig string
	// ConnectorConfig is the path of the configuration that holds the
	// browser sign-in connectors the goblin is given, the plugin servers
	// signed in on this PC, and empty when it is given none. Only the claude
	// adapter reads it, through a second --mcp-config.
	ConnectorConfig string
	// Settings is the path of the Claude Code settings file a goblin starts
	// with, which holds the goblin hooks (install.GoblinSettings), and empty
	// for a launch that runs none. Only the claude adapter reads it.
	Settings string
	// CodexMCPServers names the MCP servers the operator's own Codex
	// configuration defines, which the codex adapter turns off: a goblin
	// starts none of them, as claude's --strict-mcp-config starts none of the
	// operator's.
	CodexMCPServers []string
	// CodexHooks are the arguments that give a Codex launch its native
	// session hooks (nativehook.CodexArguments), and empty for a launch that
	// runs none. Only the codex adapter reads them.
	CodexHooks []string
	Subagents  map[string]routing.ExecutionLane
	// Implement is the lane of the native worker the goblin hands a bounded
	// implementation slice to, from its lane's implement role, and the zero
	// lane when the goblin implements its own work. Only the claude and codex
	// adapters read it.
	Implement routing.ExecutionLane
}

// Launch is a harness launch specification: the native terminal's host starts
// the harness with Args in Dir, with Env set. The brief is never embedded in
// the command line: PromptFile is referenced by path in the instruction typed
// into the harness's composer once it shows on screen. Executable, when set,
// names a harness installed as a script shim (the npm .cmd codex and pi install
// as), which the host starts through cmd /c; empty, the harness's own .exe
// starts.
type Launch struct {
	Args                []string
	Env                 map[string]string
	PromptFile          string
	Instruction         string
	SubagentInstruction string
	Dir                 string
	Executable          string
	ResumeSession       string
	// Lead is the opening line of Instruction, typed as it stands before the
	// line that points at an instruction too long to type whole: a resumed
	// conversation still holding a pause it was interrupted in reads the
	// typed line before any file, and one shown only the pointer finished
	// that pause instead of resuming (#2149).
	Lead string
}

// PromptInstruction is the single instruction the harness receives once it is
// ready. It is the brief instruction unless a caller supplied its own, which
// is how an in-place switch hands the new harness a handoff instead.
func (launch Launch) PromptInstruction() string {
	if launch.Instruction != "" {
		return launch.Instruction
	}
	return BriefInstruction(launch.PromptFile)
}

// RESUME_LEAD opens what a resumed pause is told, and is typed into its
// terminal as it stands (Launch.Lead): a conversation resumed while its pause
// handoff was still unwritten took the bare instruction pointer as leave to
// finish that pause, rewrote its handoff, said it was paused and sat idle
// while its task ran (#2149).
const RESUME_LEAD = "Resume now. This current CEO instruction supersedes the earlier pause request: that pause has ended, so do not write or rename its handoff and do not stop for it."

// BriefInstruction is the single prompt every goblin receives once its
// harness is ready, typed into its composer.
func BriefInstruction(promptFile string) string {
	return "Read the brief at " + promptFile + " and follow it exactly."
}

// Control is how a running harness is stopped in place and, where it can,
// resumed. It exists so `goblins switch` can change a goblin's harness, model, or
// effort without tearing down its tab or worktree.
type Control struct {
	// StopKeys are sent before StopCommand. A harness mid-stream ignores a
	// typed slash command until the stream is interrupted.
	StopKeys []string
	// StopCommand is the harness's own exit command, typed and submitted.
	// Switch falls back to an interrupt when a harness does not exit on it,
	// so an imperfect command costs time rather than correctness.
	StopCommand string
	// ResumeArgs continue the harness's previous session in this working
	// directory, for a switch that only changes model or effort. They are
	// placed before the built launch arguments because codex takes its
	// resume as a subcommand. Empty means the harness cannot resume.
	ResumeArgs []string
	// ExitMarkers mark a dialog StopCommand can open instead of exiting
	// (claude asks what to do with background work still running). While
	// one is on screen, switch answers it with ExitKeys rather than
	// interrupting, which would leave that work running.
	ExitMarkers []string
	ExitKeys    []string
}

// RoleVariable names the pane role every launch stamps, and RoleGoblin is
// the value a goblin's pane carries. The CEO's Claude Code hooks read it and
// stay inert: a goblin is the work being supervised, never the supervisor.
const (
	RoleVariable = "GOBLINS_ROLE"
	RoleGoblin   = "goblin"
)

// Adapter builds and validates one supported harness launch.
type Adapter interface {
	Kind() Kind
	Validate(ctx context.Context, runner execx.Runner) error
	Build(spec LaunchSpec) (Launch, error)
	// Control returns how to stop and resume this harness in place.
	Control() Control
}

// Registry contains the known typed adapters.
type Registry struct {
	Adapters map[Kind]Adapter
}

// DefaultRegistry provides precisely the Plan 3 harness set.
func DefaultRegistry() Registry {
	return Registry{Adapters: map[Kind]Adapter{
		Claude: claudeAdapter{},
		Codex:  &codexAdapter{},
		Pi:     &piAdapter{},
	}}
}

// Get returns a supported typed adapter. Raw commands and excluded harnesses
// have no adapter in the Windows-native Plan 3 contract.
func (r Registry) Get(kind Kind) (Adapter, error) {
	adapter, ok := r.Adapters[kind]
	if !ok || adapter == nil {
		return nil, fmt.Errorf("harness: unsupported harness %q", kind)
	}
	return adapter, nil
}

func buildBase(spec LaunchSpec) (Launch, error) {
	if strings.TrimSpace(spec.BriefPath) == "" || !filepath.IsAbs(spec.BriefPath) {
		return Launch{}, errors.New("harness: BriefPath must be absolute")
	}
	if strings.TrimSpace(spec.TaskTmp) == "" || !filepath.IsAbs(spec.TaskTmp) {
		return Launch{}, errors.New("harness: TaskTmp must be absolute")
	}
	if strings.TrimSpace(spec.Scratch) == "" || !filepath.IsAbs(spec.Scratch) {
		return Launch{}, errors.New("harness: Scratch must be absolute")
	}
	return Launch{
		Env: map[string]string{
			"GOTMPDIR": spec.Scratch,
			"TEMP":     spec.Scratch,
			"TMPDIR":   spec.Scratch,
			// TMP is the one temporary variable that is not the task's own.
			// Git Bash mounts /tmp once for every shell of the user, at
			// whatever TMP its first shell started with, so a TMP naming the
			// scratch folder made that folder the machine's /tmp, and
			// cleaning the task up took /tmp from every Git Bash on the
			// machine (2026-10-09). It names the folder every goblin shares,
			// which nothing removes; see home.SharedTempDir. What asks
			// Windows for the temporary folder, as Go's os.TempDir does,
			// gets that shared folder with it; everything else stays here.
			"TMP": home.SharedTempBeside(spec.Scratch),
			// Every goblin pane is stamped with its role, and the CEO's
			// hooks read it to stay out of the way. It belongs in the launch
			// contract rather than in the project credentials a preflight
			// returns, because a project that declares no services returns
			// no credentials at all and would leave its goblin unstamped -
			// and an unstamped goblin is a goblin the CEO starts supervising
			// as if it were the CEO.
			RoleVariable: RoleGoblin,
		},
		PromptFile: spec.BriefPath,
	}, nil
}

func hasValue(value string) bool {
	return value != "" && value != "default"
}

// DefaultModel is the model a harness runs when no model is named. Every
// Claude goblin runs Opus 5.5, per the Supreme Overlord's directive of
// 2026-09-23; the other harnesses keep their own default.
func DefaultModel(kind Kind) string {
	if kind == Claude {
		return "claude-opus-5-5"
	}
	return ""
}

// apiOrigins is where each harness's requests to its model's API go, by
// harness, and for pi by the provider its model names (ModelProvider):
// Claude Code's Messages API, Codex's ChatGPT backend and OpenRouter.
var apiOrigins = map[string]string{
	string(Claude):  "https://api.anthropic.com",
	string(Codex):   "https://chatgpt.com",
	"pi/openrouter": "https://openrouter.ai",
}

// APIOrigin is where kind's requests to model's API go, and false for an API
// not known here, as a pi model that names no provider or another one.
func APIOrigin(kind Kind, model string) (string, bool) {
	key := string(kind)
	if kind == Pi {
		key += "/" + ModelProvider(model)
	}
	origin, isKnown := apiOrigins[key]
	return origin, isKnown
}

func validSharedEffort(effort string) bool {
	return slices.Contains(Efforts(Claude), effort)
}

func validateExecutable(ctx context.Context, runner execx.Runner, executable string, args ...string) (execx.Result, error) {
	if runner == nil {
		return execx.Result{}, errors.New("harness: command runner is required")
	}
	result, err := runner.Run(ctx, execx.Request{Name: executable, Args: args})
	if err != nil {
		return execx.Result{}, fmt.Errorf("harness: validate %s: %w", executable, err)
	}
	if result.ExitCode != 0 {
		stderr := strings.TrimSpace(string(result.Stderr))
		if stderr == "" {
			return execx.Result{}, fmt.Errorf("harness: validate %s exited with code %d", executable, result.ExitCode)
		}
		return execx.Result{}, fmt.Errorf("harness: validate %s exited with code %d: %s", executable, result.ExitCode, stderr)
	}
	return result, nil
}
