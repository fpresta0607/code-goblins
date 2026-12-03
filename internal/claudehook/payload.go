// Package claudehook is the transport layer every `goblins hook <name>`
// subcommand builds on: it decodes Claude Code's hook JSON from stdin, and
// the Claude-shaped JSON Codex writes, and owns the hook output contracts
// (PreToolUse deny, on stderr for Claude Code and on stdout for Codex, Stop
// block, informational allow).
package claudehook

import (
	"bytes"
	"encoding/json"
	"io"
)

// Payload is the decoded form of the hook JSON Claude Code writes to a hook
// subcommand's stdin. It ports upstream's jq-based field extraction across
// the PreToolUse, SessionStart, and Stop hook events into one shared shape.
type Payload struct {
	SessionID string
	// Cwd is the session's working folder: the one a Codex session started
	// in, as the goblin seal's pi extension names its session's too, and the
	// one Claude Code's shell is in now.
	Cwd            string
	Source         string
	ToolName       string
	Command        string
	SubagentType   string
	StopHookActive bool
	// ToolUseID names the tool call a PostToolUse hook runs after, and
	// ToolResponse is the JSON text of what that call gave back, as Claude
	// Code wrote it.
	ToolUseID    string
	ToolResponse string
	// ToolInput is the JSON of the call's arguments, as the harness wrote
	// them, which the path boundary reads for the paths a call names.
	ToolInput string
	// RunInBackground is a shell call's run_in_background: the command runs
	// on while the session goes on, and its output and its end reach the
	// session later.
	RunInBackground bool
}

// rawPayload mirrors Claude's hook JSON field names before the stop-hook
// two-spelling merge. ToolInput stays raw for a second, targeted unmarshal
// since it is the only nested field callers need.
type rawPayload struct {
	SessionID           string          `json:"session_id"`
	Cwd                 string          `json:"cwd"`
	Source              string          `json:"source"`
	ToolName            string          `json:"tool_name"`
	ToolInput           json.RawMessage `json:"tool_input"`
	ToolUseID           string          `json:"tool_use_id"`
	ToolResponse        json.RawMessage `json:"tool_response"`
	StopHookActive      *bool           `json:"stopHookActive"`
	StopHookActiveSnake *bool           `json:"stop_hook_active"`
}

// toolInput extracts the tool_input fields hooks consume.
type toolInput struct {
	Command         string `json:"command"`
	SubagentType    string `json:"subagent_type"`
	RunInBackground bool   `json:"run_in_background"`
}

// ReadPayload decodes Claude Code's hook JSON from r. Upstream's stop hooks
// carry the "did Claude already stop" flag under two spellings across Claude
// Code versions, camelCase stopHookActive and snake_case stop_hook_active;
// pointer fields distinguish "absent" from "present and false" so camelCase
// can be consulted first and the snake_case value used only as a fallback
// when camelCase is entirely absent.
//
// It reports ok=false on empty input, an unreadable stream, or JSON that is
// not an object. These are transport failures, not payload errors: they fail
// open so a hook subcommand exits 0 silently rather than erroring on
// malformed or missing stdin.
func ReadPayload(r io.Reader) (Payload, bool) {
	data, err := io.ReadAll(r)
	if err != nil || len(data) == 0 {
		return Payload{}, false
	}
	// json.Unmarshal into a struct treats the JSON literal null as a no-op
	// (err == nil, target left zeroed), so it would otherwise slip past the
	// error guard below as a false "ok". Reject it explicitly as non-object
	// input; TrimSpace tolerates surrounding CRLF/whitespace.
	if string(bytes.TrimSpace(data)) == "null" {
		return Payload{}, false
	}

	var raw rawPayload
	if err := json.Unmarshal(data, &raw); err != nil {
		return Payload{}, false
	}

	p := Payload{
		SessionID:    raw.SessionID,
		Cwd:          raw.Cwd,
		Source:       raw.Source,
		ToolName:     raw.ToolName,
		ToolUseID:    raw.ToolUseID,
		ToolResponse: string(raw.ToolResponse),
		ToolInput:    string(raw.ToolInput),
	}

	if len(raw.ToolInput) > 0 {
		var ti toolInput
		if err := json.Unmarshal(raw.ToolInput, &ti); err == nil {
			p.Command = ti.Command
			p.SubagentType = ti.SubagentType
			p.RunInBackground = ti.RunInBackground
		}
	}

	switch {
	case raw.StopHookActive != nil:
		p.StopHookActive = *raw.StopHookActive
	case raw.StopHookActiveSnake != nil:
		p.StopHookActive = *raw.StopHookActiveSnake
	}

	return p, true
}
