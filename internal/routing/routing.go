// Package routing reads the fleet's standing policy: the execution lanes a
// spawn routes through (which harness, model and effort each kind of work
// gets), and what to do when a goblin's harness starts erroring, which
// provider failures are recognized, and which of them the Supreme Overlord
// has already decided the answer to.
package routing

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/decide"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// FileName is the policy file under the CEO home's data directory.
const FileName = "routing.json"

// Fault names a kind of provider failure seen in a goblin's pane.
type Fault string

const (
	// RateLimit is the provider refusing on quota: the standing case the
	// Overlord has a rule for.
	RateLimit Fault = "rate-limit"
	// Auth is a rejected or expired credential.
	Auth Fault = "auth"
	// Provider is the model service failing on its own side (a 5xx, an
	// overload, a gateway error). Switching harnesses may help here.
	Provider Fault = "provider"
	// ThirdParty is a git-platform (GitHub and friends) rate limit or
	// outage. It is the platform's own problem, never the model provider's,
	// so it must never route to a harness switch.
	ThirdParty Fault = "third-party"
)

// faultPatterns are matched against a pane's tail, lowercased. Order matters:
// a quota message that also carries a 403 is a rate limit, not an auth
// failure, so the rate-limit patterns are tried first.
//
// Every pattern is a phrase a provider actually emits, never a bare status
// code: "429" alone matches "line 429 of parser.go" and would report a
// healthy goblin as rate-limited.
//
// ponytail: substring matching over a pane tail. Every rate-limit phrase also
// turns up in a goblin's prose, in a harness's own dialogs and in settings
// names, so Detect takes one only on a line shaped like a provider's refusal
// (see errorShaped); the auth and provider patterns keep the bounded
// substring ceiling (a wake carrying a recommendation).
var faultPatterns = []struct {
	fault    Fault
	patterns []string
}{
	{RateLimit, []string{
		"rate limit", "rate_limit", "ratelimit_error", "too many requests",
		"quota exceeded", "insufficient quota", "over quota", "out of quota",
		"usage limit", "spend limit", "limit · resets",
	}},
	{Auth, []string{
		"401 unauthorized", "invalid api key", "invalid_api_key",
		"authentication_error", "authentication failed", "api key not valid",
		"invalid x-api-key",
	}},
	{Provider, []string{
		"internal server error", "502 bad gateway", "503 service unavailable",
		"service unavailable", "overloaded_error", "upstream connect error",
	}},
}

// SteerPrefix is stamped on every line the CEO delivers into a goblin's pane
// with goblins send, and OverlordPrefix is what the Overlord types before a line
// of their own. Detect blanks lines carrying either, and the indented
// continuation lines a pane wraps a long prompt into, before it looks for a
// fault: text an operator wrote about a provider is not evidence about the
// harness. Every send (fleet.Stamp) stamps with this same constant and
// its test asserts the stamp through it, so a prefix change here changes the
// stamp and the exclusion together rather than leaving one behind.
const (
	SteerPrefix    = "CEO: "
	OverlordPrefix = "Overlord: "
)

// BoardMessagePrefix opens each message the Overlord types to a goblin on the
// board where it is delivered, behind SteerPrefix, so the goblin knows the
// words are his. The supervisor stamps with it and the goblin's record is read
// back through it, so his words show as his again.
const BoardMessagePrefix = "Message from the Overlord, typed on the board: "

// Detect reports the provider fault a pane's tail shows, if any. It reads the
// tail the watcher already captured rather than probing anything. Operator
// lines are blanked first, then third-party platform failures (GitHub and
// other git hosts) are checked before the model provider's own faults,
// because a platform rate limit or 5xx is a wait/backoff case that must never
// route to a harness switch.
func Detect(paneTail string) (Fault, string, bool) {
	lowered := redactQuotedLines(redactReplies(redactOperatorLines(strings.ToLower(paneTail))))
	if index, ok := thirdPartyFault(lowered); ok {
		return ThirdParty, evidence(paneTail, index), true
	}
	for _, group := range faultPatterns {
		for _, pattern := range group.patterns {
			// Every occurrence is weighed, so prose above a real refusal
			// cannot hide it.
			for _, index := range allMatches(lowered, pattern) {
				if group.fault == RateLimit && !errorShaped(lineAt(lowered, index)) {
					continue
				}
				return group.fault, evidence(paneTail, index), true
			}
		}
	}
	if detail, found := codexCapacityRefusal(paneTail, lowered); found {
		return Provider, detail, true
	}
	return "", "", false
}

// The complete native refusal is evidence only outside fenced quotations
// and indented command output. Other fault recognition stays unchanged.
func codexCapacityRefusal(original, lowered string) (string, bool) {
	for index, line := range strings.Split(lowered, "\n") {
		switch strings.TrimSpace(line) {
		case "■ selected model is at capacity. please try a different model.",
			"■ error running remote compact task: selected model is at capacity. please try a different model.":
			return strings.TrimSpace(strings.Split(original, "\n")[index]), true
		}
	}
	return "", false
}

// thirdPartyMarkers name a git platform or its CI on a line: GitHub Actions
// and a workflow run are the platform too, since an Actions runner refused
// on quota is GitHub's rate limit, never the harness's.
var thirdPartyMarkers = []string{"github", "api.github.com", "gitlab", "bitbucket", "actions run", "actions workflow", "actions runner", "workflow run"}

// thirdPartyFault recognizes a git-platform (GitHub and friends) rate limit or
// outage: those are the platform's own quota, not the model provider's, so the
// recommended action is wait/backoff rather than a harness switch. Every
// occurrence of a marker is examined, not only the first: a pane that names
// a pull request URL early and reports an API rate limit later must read
// the later line, or the provider rule below claims it as a harness fault.
func thirdPartyFault(lowered string) (int, bool) {
	for _, marker := range thirdPartyMarkers {
		for _, index := range allMatches(lowered, marker) {
			if thirdPartyLine(lowered, index) {
				return index, true
			}
		}
	}
	// gh CLI errors begin a line with "gh:"; a bare
	// substring would also flag words like "high:", "weigh:", or "sigh:".
	for _, index := range lineStartMatches(lowered, "gh:") {
		if thirdPartyLine(lowered, index) {
			return index, true
		}
	}
	return 0, false
}

// httpStatusForm is a status code written the way an HTTP client prints one,
// as gh does ("HTTP 502: 502 Bad Gateway"): after the word http, or directly
// before a colon and not as part of a path, reference or longer token.
var httpStatusForm = regexp.MustCompile(`\bhttp (?:429|502|503)\b|(?:^|[^a-z0-9/#-])(?:429|502|503):`)

// thirdPartyLine reports whether the line containing index is a git-platform
// outage: a framed status code, or a prose keyword with error framing.
func thirdPartyLine(lowered string, index int) bool {
	line := lineAt(lowered, index)
	// A git host line names pull request, issue and run numbers all the time,
	// so a status code counts only when it is framed as one: written in HTTP
	// status form, or beside an HTTP status phrase or an error word.
	if httpStatusForm.MatchString(line) {
		return true
	}
	framed := thirdPartyErrorWord(line, "")
	for _, phrase := range []string{"bad gateway", "service unavailable", "too many requests", "gateway timeout", "internal server error"} {
		framed = framed || strings.Contains(line, phrase)
	}
	for _, code := range []string{"429", "503", "502"} {
		if framed && hasStatusCode(line, code) {
			return true
		}
	}
	// A prose keyword must carry a status code or error word on the same
	// line, so a conversational mention of a git host is not an outage.
	for _, indicator := range []string{"rate limit", "secondary rate", "exceeded", "abuse"} {
		if strings.Contains(line, indicator) && thirdPartyFramed(line, indicator) {
			return true
		}
	}
	return false
}

// hasStatusCode reports whether code stands on the line as a whole token, not
// inside a longer number or word and not a path segment, reference or suffix:
// a run id such as 17742950312, a commit hash, /pull/502, #429 or issue-503
// is not a status.
func hasStatusCode(line, code string) bool {
	isWordByte := func(b byte) bool {
		return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	for _, index := range allMatches(line, code) {
		end := index + len(code)
		if (index == 0 || !isWordByte(line[index-1]) && !strings.ContainsRune("/#-", rune(line[index-1]))) && (end == len(line) || !isWordByte(line[end])) {
			return true
		}
	}
	return false
}

// allMatches returns every index at which needle occurs.
func allMatches(haystack, needle string) []int {
	var indexes []int
	for start := 0; start < len(haystack); {
		index := strings.Index(haystack[start:], needle)
		if index < 0 {
			return indexes
		}
		indexes = append(indexes, start+index)
		start += index + len(needle)
	}
	return indexes
}

// redactOperatorLines blanks every line an operator wrote, a goblins send steer
// or an Overlord line, together with the indented lines a pane wraps the
// rest of that prompt into. An indented line that opens with a harness result
// or turn marker (⎿ ● ✻ ◐ ⏺ ❯ › >) is the harness answering, not the prompt
// wrapping, so it ends the redaction. Lengths are kept, so an index into the
// result still names the same place in the original tail. A pane's own
// prompt markers before the prefix are ignored.
func redactOperatorLines(lowered string) string {
	lines := strings.Split(lowered, "\n")
	redacting := false
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t>›❯│↳")
		switch {
		case strings.HasPrefix(trimmed, strings.ToLower(SteerPrefix)) || strings.HasPrefix(trimmed, strings.ToLower(OverlordPrefix)):
			redacting = true
		case redacting && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && strings.IndexAny(strings.TrimLeft(line, " \t"), "⎿●✻◐⏺❯›>") != 0:
		default:
			redacting = false
		}
		if redacting {
			lines[i] = strings.Repeat(" ", len(line))
		}
	}
	return strings.Join(lines, "\n")
}

var quotedLinePrefix = regexp.MustCompile(`^(?:[+-]|[0-9]+[ \t]+[+-]|\S+\.[[:alnum:]_]+:[0-9]+:)`)

// claudeToolCall is the row Claude Code draws for a tool call, lowercased:
// "● bash(go test ./...)", or "● municode - search (mcp)(...)" for an MCP
// tool, on its mark, "⏺" on macOS and "●" everywhere else. Its result
// follows on a "⎿" row, wrapped onto deeper-indented rows.
var claudeToolCall = regexp.MustCompile(`^[⏺●] (?:[\w.:-]+|.+ \(mcp\))\(`)

// redactQuotedLines keeps source/diff excerpts, fenced quotations and the
// output of a command a goblin ran, under Codex's "• Ran" or Claude Code's
// tool call, from becoming the worker's own provider refusal. Actual git
// platform failures in command output still need third-party classification.
// Blanking preserves byte offsets into the original evidence.
func redactQuotedLines(lowered string) string {
	lines := strings.Split(lowered, "\n")
	fenceEnd, toolIndent := -1, -1
	isToolCommandContext, isClaudeToolPending := false, false
	for index, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trimmed)
		if index > fenceEnd && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			marker := trimmed[:1]
			width := len(trimmed) - len(strings.TrimLeft(trimmed, marker))
			for end := index + 1; end < len(lines); end++ {
				closing := strings.TrimSpace(lines[end])
				if len(closing) >= width && strings.Trim(closing, marker) == "" {
					fenceEnd = end
					break
				}
			}
		}
		isQuoted := index <= fenceEnd || quotedLinePrefix.MatchString(trimmed)
		isBlank := strings.TrimSpace(trimmed) == ""
		isClaudeToolCall := !isQuoted && claudeToolCall.MatchString(trimmed)
		isToolCommand := !isQuoted && (strings.HasPrefix(trimmed, "\u2022 ran ") || strings.HasPrefix(trimmed, "ran ") || isClaudeToolCall)
		isToolOutput := strings.HasPrefix(trimmed, "└")
		// Only the first result row under a Claude Code tool call is its
		// output; a later "⎿" row is the harness speaking again, as its own
		// API error does.
		isClaudeToolOutput := isClaudeToolPending && strings.HasPrefix(trimmed, "⎿")
		isClaudeToolPending = isClaudeToolCall || isClaudeToolPending && isBlank
		if isToolCommand {
			toolIndent = indent + 2
			isToolCommandContext = true
		} else if isToolOutput {
			toolIndent = indent + 2
			isToolCommandContext = false
		} else if isClaudeToolOutput {
			// Its wrapped rows sit deeper than its "⎿".
			toolIndent = indent + 1
			isToolCommandContext = false
		} else if !isBlank && (indent < toolIndent || strings.IndexAny(trimmed, "⎿●✻◐⏺❯›>•") == 0) {
			// A blank row inside a tool result does not end it; the next
			// line's indentation or harness marker does.
			toolIndent = -1
			isToolCommandContext = false
		}
		if isToolOutput || toolIndent >= 0 {
			if _, isThirdParty := thirdPartyFault(line); isToolCommandContext || !isThirdParty {
				isQuoted = true
			}
		}
		if isQuoted {
			lines[index] = strings.Repeat(" ", len(line))
			continue
		}
		// Only complete same-width inline code spans are blanked; unmatched runs stay evidence.
		for start := 0; start < len(line); {
			opening := strings.IndexByte(line[start:], '`')
			if opening < 0 {
				break
			}
			opening += start
			width := len(line[opening:]) - len(strings.TrimLeft(line[opening:], "`"))
			start = opening + width
			for closing := start; closing < len(line); {
				marker := strings.IndexByte(line[closing:], '`')
				if marker < 0 {
					break
				}
				marker += closing
				closingWidth := len(line[marker:]) - len(strings.TrimLeft(line[marker:], "`"))
				closing = marker + closingWidth
				if closingWidth == width {
					lines[index] = lines[index][:opening] + strings.Repeat(" ", closing-opening) + lines[index][closing:]
					start = closing
					break
				}
			}
		}
	}
	return strings.Join(lines, "\n")
}

// harnessNotices are how a harness's own notice begins on its reply mark
// rather than an agent's words: Claude Code can draw an API error there.
var harnessNotices = []string{"api error", "you've hit your", "claude usage limit", "usage limit reached", "error:", "stream error"}

// redactReplies blanks what the agent wrote in its replies, which is its own
// words, never its harness's: a row Claude Code opens with its mark, "⏺ " on
// macOS and "● " everywhere else, or Codex with "• ", short of a command a
// tool call ran or a notice of the harness's own error, and the indented
// rows the reply wraps or continues onto, blank rows between its paragraphs
// included. Claude Code's Monitor and background-shell notices open on the
// same mark and print any program's output, so they are blanked too. A row
// that is not indented, or opens with a harness mark, as a tool call, its
// result, a refusal under it or a status row does, ends the reply. On
// 2026-10-15 a goblin writing "a 429 that the classifier mistakes for rate
// limiting" woke the CEO as a rate limit (#971), and a Windows goblin's
// Monitor notice printing a test's local 503 woke it as a provider outage
// (#1027).
// Lengths are kept, so an index into the result still names the same place
// in the original tail.
func redactReplies(lowered string) string {
	lines := strings.Split(lowered, "\n")
	isReply := false
	for index, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		var words string
		isOpened := false
		for _, mark := range []string{"⏺ ", "● ", "• "} {
			if words, isOpened = strings.CutPrefix(trimmed, mark); isOpened {
				break
			}
		}
		if isOpened && !strings.HasPrefix(trimmed, "• ran ") && !claudeToolCall.MatchString(trimmed) {
			isReply = !slices.ContainsFunc(harnessNotices, func(notice string) bool { return strings.HasPrefix(words, notice) })
		} else if isReply && strings.TrimSpace(trimmed) != "" && (len(trimmed) == len(line) || strings.IndexAny(trimmed, "⎿●✻◐⏺❯›>•└■✽✶✳✢·⏵") == 0) {
			isReply = false
		}
		if isReply {
			lines[index] = strings.Repeat(" ", len(line))
		}
	}
	return strings.Join(lines, "\n")
}

// lineStartMatches returns the indexes where needle begins a line, after any
// leading whitespace and the harness glyphs a pane prints output under (the
// ones redactOperatorLines knows), as in Claude Code's " ⎿ gh: ...".
func lineStartMatches(haystack, needle string) []int {
	var indexes []int
	for start := 0; start < len(haystack); {
		index := strings.Index(haystack[start:], needle)
		if index < 0 {
			return indexes
		}
		index += start
		lineStart := strings.LastIndexByte(haystack[:index], '\n') + 1
		if strings.TrimLeft(haystack[lineStart:index], " \t⎿●✻◐⏺❯›>│└↳") == "" {
			indexes = append(indexes, index)
		}
		start = index + len(needle)
	}
	return indexes
}

// thirdPartyFramed reports whether a line carries error framing beyond the
// matched keyword itself: a status code or an error word. A prose keyword on
// its own (a CEO steer saying "not a github rate limit") is not an outage.
func thirdPartyFramed(line, keyword string) bool {
	for _, code := range []string{"429", "403", "503", "502"} {
		if hasStatusCode(line, code) {
			return true
		}
	}
	return thirdPartyErrorWord(line, keyword)
}

// thirdPartyErrorWord reports whether a line carries a git-platform error
// word other than the matched keyword itself.
func thirdPartyErrorWord(line, keyword string) bool {
	for _, signal := range []string{"error", "refused", "failed", "quota", "reached", "exceeded", "unable", "denied", "forbidden", "fatal", "abuse"} {
		if signal != keyword && strings.Contains(line, signal) {
			return true
		}
	}
	return false
}

// usageWarning is the notice Claude Code prints as a limit nears, "You've
// used 76% of your weekly limit · resets Oct 13, 10am": it names the limit
// and its reset as the refusal does, but the harness works on, so its reset
// is no refusal's. On 2026-10-08 it woke the CEO five times as a rate limit.
var usageWarning = regexp.MustCompile(`used \d+(?:\.\d+)?% of your [a-z -]*limit`)

// retryOrResetTime is a retry or reset time written as one, "retry after 30s"
// or "try again at Sep 26th", or the reset Claude Code's session-limit banner
// prints beside the limit, "You've hit your session limit · resets 3:30pm",
// not a goblin saying it will retry after something clears or honours the
// Retry-After header.
var retryOrResetTime = regexp.MustCompile(`(?:retry-after|retry after|retrying in|try again in|will reset in|resets in)\W{0,3}\d|(?:(?:try again|will reset|resets) at|limit · resets)\W{0,3}(?:\d|(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\.? \d)`)

// statusShape is a 429 or 403 written as a status: after an error word,
// "status", "http", "code" or "failed with", or directly before a colon or
// its status phrase, not as a path segment, reference or longer token. "a
// 429 that the classifier mistakes" names one in prose (#971).
var statusShape = regexp.MustCompile(`(?:error|status|http|code|failed with)\W{0,3}(?:429|403)\b|(?:^|[^a-z0-9/#.-])(?:429|403)(?::|\s+(?:too many requests|forbidden))`)

// errorShaped reports whether a line is shaped like a provider's own refusal
// rather than prose about one: a 429 or 403 status, a provider's error type,
// a harness's "API Error:", a retry or reset time other than a usage
// warning's, or Claude Code's own usage and spend limit banners. An error
// word is not a shape: "API errors, and rate limits" is a goblin listing doc
// topics.
func errorShaped(line string) bool {
	if statusShape.MatchString(line) {
		return true
	}
	for _, shape := range []string{"rate_limit_error", "ratelimit_error", "insufficient_quota", "resource_exhausted", "api error:", "usage limit reached · continuing automatically", "usage limit reached · wrapping up", "spend limit reached"} {
		if strings.Contains(line, shape) {
			return true
		}
	}
	return retryOrResetTime.MatchString(line) && !usageWarning.MatchString(line) || strings.TrimSpace(strings.TrimLeft(line, " \t⎿●✻◐⏺❯›>│")) == "usage limit reached"
}

// lineAt returns the single line of text containing index.
func lineAt(text string, index int) string {
	start := strings.LastIndexByte(text[:index], '\n') + 1
	end := strings.IndexByte(text[index:], '\n')
	if end < 0 {
		end = len(text)
	} else {
		end += index
	}
	return text[start:end]
}

// evidence returns the line the match landed on, so a report can quote what
// the provider actually said instead of only naming the pattern.
func evidence(tail string, index int) string {
	start := strings.LastIndexByte(tail[:index], '\n') + 1
	end := strings.IndexByte(tail[index:], '\n')
	if end < 0 {
		end = len(tail)
	} else {
		end += index
	}
	line := strings.TrimSpace(tail[start:end])
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}

// Switch is the harness, model, and effort a rule routes to.
type Switch struct {
	Harness string `json:"harness"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
}

// Rule is one standing decision: when this harness hits this fault, go here.
type Rule struct {
	// Harness the rule applies to. Empty matches any harness.
	Harness string `json:"harness,omitempty"`
	// Fault the rule answers.
	Fault Fault `json:"fault"`
	// Switch is where the task goes.
	Switch Switch `json:"switch"`
	// Auto lets the watcher act without asking. Without it the rule is a
	// recommendation the CEO is woken with, which is the safer default for a
	// policy that restarts someone's harness.
	Auto bool `json:"auto,omitempty"`
	// ForceDirty renders --force-dirty in the rule's switch command, so a
	// standing answer still works on a goblin that hit its fault mid-work
	// with uncommitted changes.
	ForceDirty bool `json:"force_dirty,omitempty"`
	// Note explains the rule to whoever reads the file next.
	Note string `json:"note,omitempty"`
}

// Lane is one execution profile: the harness, model and effort a kind of
// work runs on. Model is handed to the harness untouched, so it takes
// whatever the harness takes (claude: fable, opus, sonnet, haiku, or a full
// model id); there is deliberately no allowlist here.
type Lane struct {
	Harness string `json:"harness"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	// Note says what the lane is for, to whoever reads the file or
	// `goblins doctor` next.
	Note string `json:"note,omitempty"`
}

// Policy is the whole standing routing table.
type Policy struct {
	Rules []Rule `json:"rules"`
	// Lanes are the fleet's execution lanes by name. They are a property of
	// this machine and its subscriptions, like the shared cache roots, so
	// they live here rather than in any one project's manifest; a
	// manifest's routing block overrides them for that project.
	Lanes map[string]Lane `json:"lanes,omitempty"`
	// DefaultLane runs ordinary work; EscalateTo runs high-risk work and
	// retries. Both must name a defined lane.
	DefaultLane       string                         `json:"default_lane,omitempty"`
	EscalateTo        string                         `json:"escalate_to,omitempty"`
	Fallbacks         map[string][]string            `json:"fallbacks,omitempty"`
	StartFloorPercent float64                        `json:"start_floor_percent,omitempty"`
	Subagents         map[string]map[string][]string `json:"subagents,omitempty"`
	// Roles maps a lane to the lanes each of its roles runs on (roles.go).
	Roles map[string]map[string][]string `json:"roles,omitempty"`
	// Tiers orders each harness's lanes strongest first (tiers.go).
	Tiers map[string][]string `json:"tiers,omitempty"`
	// LastResort is the lane tried after every other one, for the lanes it
	// names, such as a Pi lane over OpenRouter that runs small work once
	// every Claude account is at its floor (#3033).
	LastResort LastResort `json:"last_resort,omitzero"`
	// CarefulLane is the Pi lane whose model reviews, read-only, the change
	// of a task the Overlord marks careful, with goblins careful, on another
	// provider than the goblin's. With none, that review is off (#3269).
	CarefulLane string `json:"careful_lane,omitempty"`
	// Decide names the small model goblins decide asks its closed-set
	// questions, and the environment variable that holds the user's own key
	// for it. With no model it is off (#3034).
	Decide decide.Settings `json:"decide,omitzero"`
	// Path is where it was loaded from; not serialized.
	Path string `json:"-"`
}

// LastResort names the lane a spawn wanting one of the For lanes takes once
// that lane, its fallbacks, the default and the escalation lane are all
// unusable.
type LastResort struct {
	Lane string   `json:"lane"`
	For  []string `json:"for"`
}

// Load reads the policy from a CEO home's data directory. A missing file is
// not an error: a fleet with no standing rules simply wakes the CEO for every
// fault, which is the behaviour without this package at all.
func Load(dataDir string) (Policy, error) {
	path := filepath.Join(dataDir, FileName)
	data, err := fsx.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Policy{Path: path}, nil
	}
	if err != nil {
		return Policy{}, err
	}
	var policy Policy
	if err := json.Unmarshal(data, &policy); err != nil {
		return Policy{}, fmt.Errorf("routing: %s: %w", path, err)
	}
	policy.Path = path
	for index, rule := range policy.Rules {
		if rule.Fault == "" {
			return Policy{}, fmt.Errorf("routing: %s: rule %d has no fault", path, index)
		}
		if rule.Switch.Harness == "" {
			return Policy{}, fmt.Errorf("routing: %s: rule %d for %s does not say what to switch to", path, index, rule.Fault)
		}
	}
	return policy, nil
}

// Table is the lane table one spawn routes through: the fleet's, or a
// project manifest's override of it.
type Table struct {
	Lanes             map[string]ExecutionLane
	DefaultLane       string
	EscalateTo        string
	Fallbacks         map[string][]string
	StartFloorPercent float64
	// Roles holds each lane's roles with their lanes resolved, so a spawn's
	// own change to its lanes leaves them as the table names them.
	Roles map[string]map[string][]ExecutionLane
	// Tiers holds each harness's lanes, strongest first, that a role moves
	// up once its work failed verification.
	Tiers map[string][]ExecutionLane
	// LastResort is the lane tried after every other one, as Policy names it.
	LastResort LastResort
	// Source says where the table came from, for the spawn report.
	Source string
}

// LaneTable returns the fleet's lane table, refusing one a spawn could not
// route through: a lane with no harness, lanes without a default, or a
// default or escalation that names no lane. Load does not check this, so a
// lane typo never costs the watcher its standing switch rules.
func (p Policy) LaneTable() (Table, error) {
	if p.StartFloorPercent < 0 || p.StartFloorPercent >= 100 {
		return Table{}, fmt.Errorf("routing: %s: start_floor_percent must be at least 0 and below 100", p.Path)
	}
	for name, fallbacks := range p.Fallbacks {
		if _, ok := p.Lanes[name]; !ok {
			return Table{}, fmt.Errorf("routing: %s: fallback source %q is not a defined lane", p.Path, name)
		}
		for _, fallback := range fallbacks {
			if _, ok := p.Lanes[fallback]; !ok || fallback == name {
				return Table{}, fmt.Errorf("routing: %s: fallback %q for %q must name another defined lane", p.Path, fallback, name)
			}
		}
	}
	for name, lane := range p.Lanes {
		if lane.Harness == "" {
			return Table{}, fmt.Errorf("routing: %s: lane %q has no harness", p.Path, name)
		}
	}
	if len(p.Lanes) > 0 && p.DefaultLane == "" {
		return Table{}, fmt.Errorf("routing: %s: lanes are defined but default_lane is not", p.Path)
	}
	if _, ok := p.Lanes[p.DefaultLane]; p.DefaultLane != "" && !ok {
		return Table{}, fmt.Errorf("routing: %s: default_lane %q is not a defined lane", p.Path, p.DefaultLane)
	}
	if _, ok := p.Lanes[p.EscalateTo]; p.EscalateTo != "" && !ok {
		return Table{}, fmt.Errorf("routing: %s: escalate_to %q is not a defined lane", p.Path, p.EscalateTo)
	}
	if _, ok := p.Lanes[p.LastResort.Lane]; p.LastResort.Lane != "" && !ok || p.LastResort.Lane == "" && len(p.LastResort.For) > 0 {
		return Table{}, fmt.Errorf("routing: %s: last_resort lane %q is not a defined lane", p.Path, p.LastResort.Lane)
	}
	for _, name := range p.LastResort.For {
		if _, ok := p.Lanes[name]; !ok || name == p.LastResort.Lane {
			return Table{}, fmt.Errorf("routing: %s: last_resort for %q must name another defined lane", p.Path, name)
		}
	}
	if lane, ok := p.Lanes[p.CarefulLane]; p.CarefulLane != "" && (!ok || lane.Harness != "pi" || lane.Model == "") {
		return Table{}, fmt.Errorf("routing: %s: careful_lane %q must name a defined Pi lane with a model", p.Path, p.CarefulLane)
	}
	roles, err := p.roleTable()
	if err != nil {
		return Table{}, err
	}
	tiers, err := p.tierTable()
	if err != nil {
		return Table{}, err
	}
	t := Table{Lanes: map[string]ExecutionLane{}, DefaultLane: p.DefaultLane, EscalateTo: p.EscalateTo, Fallbacks: p.Fallbacks, StartFloorPercent: p.StartFloorPercent, Roles: roles, Tiers: tiers, LastResort: p.LastResort, Source: "fleet table " + p.Path}
	for name, lane := range p.Lanes {
		t.Lanes[name] = ExecutionLane{Name: name, Harness: lane.Harness, Model: lane.Model, Effort: lane.Effort, Note: lane.Note}
	}
	return t, nil
}

// Match returns the rule that answers this harness hitting this fault. The
// first matching rule wins, and a harness-specific rule is preferred over a
// catch-all regardless of file order.
func (p Policy) Match(harness string, fault Fault) (Rule, bool) {
	// A third-party (git platform) outage is a wait/backoff case, never a
	// harness-switch case, so no standing rule can answer it.
	if fault == ThirdParty {
		return Rule{}, false
	}
	var fallback Rule
	found := false
	for _, rule := range p.Rules {
		if rule.Fault != fault {
			continue
		}
		if strings.EqualFold(rule.Harness, harness) {
			return rule, true
		}
		if rule.Harness == "" && !found {
			fallback, found = rule, true
		}
	}
	return fallback, found
}

// Command renders the goblins switch command a rule calls for, which is what the
// CEO is shown when the rule is a recommendation rather than an automatic.
func (r Rule) Command(id string) string {
	command := "goblins switch " + id + " --harness " + r.Switch.Harness
	if r.Switch.Model != "" {
		command += " --model " + r.Switch.Model
	}
	if r.Switch.Effort != "" {
		command += " --effort " + r.Switch.Effort
	}
	if r.ForceDirty {
		command += " --force-dirty"
	}
	return command
}
