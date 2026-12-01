package fleet

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
)

var (
	checkboxBacklogRow = regexp.MustCompile(`^[-*]\s+\[[ xX]\]\s+(\S+)\s+-\s+(.*)$`)
	checkedBacklogRow  = regexp.MustCompile(`^[-*]\s+\[[xX]\]`)
	boldBacklogRow     = regexp.MustCompile(`^[-*]\s+(?:parked\s+)?\*\*([^*]+)\*\*\s+-\s+(.*)$`)
	urlPattern         = regexp.MustCompile(`https?://[^\s\)\]"<>]+`)
	wrappedURLPattern  = regexp.MustCompile(`<?https?://[^\s\)\]"<>]+>?`)
	reportPattern      = regexp.MustCompile(`data/[^\s\)]+/report\.md`)
	// annotation is one (key: value) a row carries, wherever it stands. A
	// blocked-by inside one, such as a hold's reason, is its words, as
	// tasks-axi reads it, never the row's own.
	annotation       = regexp.MustCompile(`(?i)\(\s*(?:repo|kind|priority|hold|hold-kind|hold-until|harness|model|effort|mode)\s*:[^()]*\)`)
	trailingMetadata = regexp.MustCompile(`(?i)\s*\(\s*(?:since|merged|reported|done)\s+[^)]*\)\s*$`)
	// holdTag and holdUntilTag are the hold tasks-axi hold writes on a row:
	// (hold: reason), and (hold-until: date) when it ends by itself.
	holdTag      = regexp.MustCompile(`(?i)\(\s*hold\s*:\s*([^()]*)\)`)
	holdUntilTag = regexp.MustCompile(`(?i)\(\s*hold-until\s*:\s*([^()]*)\)`)
	// blockerToken is a blocked-by and what it waits for: an amount of free
	// memory, a time or memory as one word after its keyword, or one word.
	blockerToken     = regexp.MustCompile(`(?i)\bblocked-by:\s*(memory\s+\d+(?:\.\d+)?\s*gb\b|(?:until|memory)\s+[^\s\)]+|[^\s\)]+)`)
	memoryAmount     = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)gb$`)
	levelTwoHeading  = regexp.MustCompile(`^##[ \t]+(.+)$`)
	metadataPatterns = func() map[string]*regexp.Regexp {
		patterns := map[string]*regexp.Regexp{}
		for _, key := range []string{"repo", "kind", "priority", "hold-kind", "harness", "model", "effort", "mode"} {
			patterns[key] = regexp.MustCompile(`(?i)(?:\(|,)\s*` + key + `\s*:\s*([^,)]*)`)
		}
		return patterns
	}()
)

// BacklogRows retains each rendered Plan 3 backlog section in source order.
// Parked is work set aside rather than queued: the rows under ## Parked and
// any row parked in place with hold-kind parked, in file order.
type BacklogRows struct {
	Path        string       `json:"path"`
	Present     bool         `json:"present"`
	Queued      []BacklogRow `json:"queued"`
	Parked      []BacklogRow `json:"parked"`
	Done        []BacklogRow `json:"done"`
	queuedTasks map[string]QueuedTask
	duplicates  map[string]bool
	listed      map[string]bool
	openText    []string
	history     []BacklogSection
}

// OpenRowsText is the text of every open row with its detail lines: a row
// under any heading but Done that is not checked off. Notes, history and
// closed rows are left out.
func (backlog BacklogRows) OpenRowsText() string {
	return strings.Join(backlog.openText, "\n")
}

// workSections are the backlog's sections of work, which are never its
// history whatever they hold.
var workSections = []string{"Queued", "Parked", "In flight", "Done"}

// BacklogSection is a level-two section of the backlog: its heading, the
// line it starts on, counting from one, and its lines and bytes from its
// heading to its last line that is not blank.
type BacklogSection struct {
	Heading string
	Line    int
	Lines   int
	Bytes   int
}

// History is every section of the backlog but Queued, Parked, In flight and
// Done that holds no open row, in file order: notes and history, which no
// one reads as work.
func (backlog BacklogRows) History() []BacklogSection {
	return backlog.history
}

// BacklogRow is either a typed tasks-axi-compatible record or a raw source
// line that a renderer must keep outside Markdown tables.
type BacklogRow struct {
	Structured    bool     `json:"structured"`
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Repo          string   `json:"repo"`
	Kind          string   `json:"kind"`
	Priority      string   `json:"priority,omitempty"`
	BlockedBy     string   `json:"blocked_by"`
	BlockedByIDs  []string `json:"blocked_by_ids"`
	BlockedReason string   `json:"blocked_reason"`
	// Blockers is what each blocked-by on the row waits for, in its order,
	// then its hold.
	Blockers []Blocker `json:"blockers"`
	Artifact string    `json:"artifact"`
	// Harness, Model, Effort and Mode are what a row names for its spawn,
	// such as (harness: codex, model: gpt-6-astra).
	Harness string `json:"harness,omitempty"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Raw     string `json:"raw"`
	// GoblinName and GoblinTitle are the goblin the board named a queued
	// row's task for, before it starts.
	GoblinName  string `json:"goblin_name,omitempty"`
	GoblinTitle string `json:"goblin_title,omitempty"`
	// Detail is the trimmed continuation lines under a structured row of
	// Queued or Parked, its notes, and is empty for any other row.
	Detail string `json:"detail,omitempty"`
	// Problem says, in plain words, why the row's own delivery cannot be read.
	// It is empty for a row whose delivery can be read.
	Problem string `json:"problem,omitempty"`
}

// IsCheckedOff says the row is a checkbox row marked done, as - [x] id - ...
func (row BacklogRow) IsCheckedOff() bool {
	return checkedBacklogRow.MatchString(strings.TrimSpace(row.Raw))
}

// HasSetting distinguishes an explicit empty override from omitted metadata.
func (row BacklogRow) HasSetting(key string) bool {
	return metadataPatterns[key].MatchString(row.Raw)
}

// Blocker is one thing a queued row waits for, as a blocked-by on its title
// line names it: a time (until 2026-10-10T00:00Z), free memory (memory 12
// GB), a pull request merging (its GitHub URL) or a task delivering (its id);
// or its hold, as tasks-axi hold writes it (hold: reason), which waits until
// tasks-axi unhold clears it or its (hold-until: date) begins. Target is the
// words as written, a hold's reason for a hold. Problem says, in plain words,
// why the scheduler cannot read it, and a blocker with a problem never clears.
type Blocker struct {
	Kind    string    `json:"kind"`
	Target  string    `json:"target"`
	Until   time.Time `json:"until,omitzero"`
	Bytes   uint64    `json:"bytes,omitempty"`
	Problem string    `json:"problem,omitempty"`
}

// ReadBacklog parses the supported Queued, Parked and Done records without
// changing their file order. Missing backlog files are a typed empty result.
func ReadBacklog(h home.Home) (BacklogRows, error) {
	path := filepath.Join(h.Data, "backlog.md")
	result := BacklogRows{Path: path, Queued: []BacklogRow{}, Parked: []BacklogRow{}, Done: []BacklogRow{}, queuedTasks: map[string]QueuedTask{}, duplicates: map[string]bool{}, listed: map[string]bool{}}
	data, err := fsx.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return BacklogRows{}, fmt.Errorf("fleet: read backlog: %w", err)
	}
	result.Present = true
	section := ""
	isOpenRow := false
	lines := strings.Split(string(data), "\n")
	var current *BacklogSection
	holdsOpenRow := false
	closeSection := func(end int) {
		if current == nil || holdsOpenRow || slices.Contains(workSections, current.Heading) {
			return
		}
		text := strings.TrimRight(strings.Join(lines[current.Line-1:end], "\n"), "\r\n\t ")
		current.Lines, current.Bytes = strings.Count(text, "\n")+1, len(text)
		result.history = append(result.history, *current)
	}
	for index, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		trimmed := strings.TrimSpace(line)
		// Indented headings belong to task bodies, not backlog sections.
		if heading := levelTwoHeading.FindStringSubmatch(line); heading != nil {
			closeSection(index)
			current, holdsOpenRow = &BacklogSection{Heading: strings.TrimSpace(heading[1]), Line: index + 1}, false
			isOpenRow = false
			switch strings.TrimSpace(heading[1]) {
			case "Queued":
				section = "queued"
			case "Parked":
				section = "parked"
			case "Done":
				section = "done"
			default:
				section = ""
			}
			continue
		}
		if trimmed == "" {
			continue
		}
		row := parseBacklogRow(trimmed)
		if row.Structured {
			result.listed[row.ID] = true
			isOpenRow = section != "done" && !checkedBacklogRow.MatchString(trimmed)
		} else if !continuesRow(line) {
			isOpenRow = false
		}
		if isOpenRow {
			result.openText = append(result.openText, trimmed)
			holdsOpenRow = true
		}
		if section == "" {
			continue
		}
		row.Raw = line
		end := index + 1
		if row.Structured && (section == "queued" || section == "parked") {
			for next := end; next < len(lines); next++ {
				if strings.TrimSpace(lines[next]) == "" {
					continue
				}
				if !continuesRow(lines[next]) {
					break
				}
				end = next + 1
			}
			detail := make([]string, 0, end-index-1)
			for _, line := range lines[index+1 : end] {
				detail = append(detail, strings.TrimSpace(line))
			}
			row.Detail = strings.TrimSpace(strings.Join(detail, "\n"))
		}
		switch {
		case section == "parked" || section == "queued" && strings.EqualFold(metadataValue(trimmed, "hold-kind"), "parked"):
			result.Parked = append(result.Parked, row)
		case section == "queued":
			result.Queued = append(result.Queued, row)
			if row.Structured {
				if _, exists := result.queuedTasks[row.ID]; exists {
					result.duplicates[row.ID] = true
				}
				result.queuedTasks[row.ID] = QueuedTask{Row: row, Detail: row.Detail, Revision: fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(lines[index:end], "\n"))))}
			}
		default:
			result.Done = append(result.Done, row)
		}
	}
	closeSection(len(lines))
	return result, nil
}

// ReadCurrentBacklog is the backlog with each queued row that the home already
// dispatched or delivered left out. A row whose delivery evidence cannot be
// read stays, with its Problem saying so, and every task blocker that waits on
// it carries the same problem: one unreadable record never hides the rest of
// the board. An unreadable backlog file or state directory is an error.
func ReadCurrentBacklog(h home.Home) (BacklogRows, error) {
	backlog, err := ReadBacklog(h)
	if err != nil {
		return BacklogRows{}, err
	}
	entries, err := os.ReadDir(h.State)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(h.State); errors.Is(statErr, os.ErrNotExist) {
			return backlog, nil
		}
	}
	if err != nil {
		return BacklogRows{}, fmt.Errorf("fleet: read state directory: %w", err)
	}
	dispatched := make(map[string]bool)
	for _, entry := range entries {
		extension := filepath.Ext(entry.Name())
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !strings.EqualFold(extension, ".meta") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), extension)
		if state.ValidTaskID(id) == nil {
			dispatched[id] = true
		}
	}
	queued := make([]BacklogRow, 0, len(backlog.Queued))
	unreadable := make(map[string]string)
	for _, row := range backlog.Queued {
		if row.Structured && dispatched[row.ID] {
			continue
		}
		if row.Structured && state.ValidTaskID(row.ID) == nil {
			if _, isDelivered, err := state.DeliveredAt(h.State, row.ID); err != nil {
				row.Problem = "The delivery of " + row.ID + " cannot be read: " + err.Error()
				unreadable[row.ID] = row.Problem
			} else if isDelivered {
				continue
			}
		}
		queued = append(queued, row)
	}
	backlog.Queued = queued
	if len(unreadable) > 0 {
		for _, rows := range [][]BacklogRow{backlog.Queued, backlog.Parked} {
			for _, row := range rows {
				for index, blocker := range row.Blockers {
					if problem, isUnreadable := unreadable[blocker.Target]; isUnreadable && blocker.Kind == "task" && blocker.Problem == "" {
						row.Blockers[index].Problem = problem
					}
				}
			}
		}
	}
	return backlog, nil
}

func parseBacklogRow(line string) BacklogRow {
	match := checkboxBacklogRow.FindStringSubmatch(line)
	if match == nil {
		match = boldBacklogRow.FindStringSubmatch(line)
	}
	if match == nil {
		return BacklogRow{Raw: line}
	}
	rest := match[2]
	words := annotation.ReplaceAllString(rest, " ")
	blockers, blockedReason := parseBlockers(words)
	blockedByIDs := make([]string, len(blockers))
	for index, blocker := range blockers {
		blockedByIDs[index] = blocker.Target
	}
	blockedBy := ""
	if len(blockedByIDs) > 0 {
		blockedBy = blockedByIDs[0]
	}
	if hold, isHeld := parseHold(rest); isHeld {
		blockers = append(blockers, hold)
	}
	return BacklogRow{
		Structured:    true,
		ID:            strings.TrimSpace(match[1]),
		Title:         backlogTitle(words),
		Repo:          metadataValue(rest, "repo"),
		Kind:          metadataValue(rest, "kind"),
		Priority:      metadataValue(rest, "priority"),
		BlockedBy:     blockedBy,
		BlockedByIDs:  blockedByIDs,
		BlockedReason: blockedReason,
		Blockers:      blockers,
		Artifact:      backlogArtifact(rest, blockers),
		Harness:       metadataValue(rest, "harness"),
		Model:         metadataValue(rest, "model"),
		Effort:        metadataValue(rest, "effort"),
		Mode:          metadataValue(rest, "mode"),
		Raw:           line,
	}
}

func metadataValue(text, key string) string {
	match := metadataPatterns[key].FindStringSubmatch(text)
	if match == nil {
		return ""
	}
	return strings.TrimSpace(match[1])
}

func parseBlockers(text string) ([]Blocker, string) {
	matches := blockerToken.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return []Blocker{}, ""
	}
	blockers := make([]Blocker, 0, len(matches))
	seen := make(map[string]struct{}, len(matches))
	for _, match := range matches {
		target := strings.Join(strings.Fields(text[match[2]:match[3]]), " ")
		if _, exists := seen[target]; exists {
			continue
		}
		seen[target] = struct{}{}
		blockers = append(blockers, parseBlocker(target))
	}
	last := matches[len(matches)-1]
	remaining := strings.TrimSpace(text[last[1]:])
	if !strings.HasPrefix(remaining, "-") {
		return blockers, ""
	}
	return blockers, cleanBacklogTitle(strings.TrimSpace(strings.TrimPrefix(remaining, "-")))
}

// parseBlocker reads what one blocked-by waits for, target being its words
// as written.
func parseBlocker(target string) Blocker {
	keyword, value, _ := strings.Cut(target, " ")
	switch strings.ToLower(keyword) {
	case "until":
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00"} {
			if at, err := time.Parse(layout, value); err == nil {
				return Blocker{Kind: "time", Target: target, Until: at.UTC()}
			}
		}
		return Blocker{Kind: "time", Target: target, Problem: `Cannot read "` + target + `" as a time`}
	case "memory":
		if amount := memoryAmount.FindStringSubmatch(strings.ReplaceAll(value, " ", "")); amount != nil {
			if gigabytes, err := strconv.ParseFloat(amount[1], 64); err == nil {
				return Blocker{Kind: "memory", Target: target, Bytes: uint64(gigabytes * (1 << 30))}
			}
		}
		return Blocker{Kind: "memory", Target: target, Problem: `Cannot read "` + target + `" as memory`}
	}
	if strings.Contains(target, "://") {
		if _, err := state.NewPauseCondition("dependency", "pr:"+target, time.Time{}); err != nil {
			return Blocker{Kind: "pr", Target: target, Problem: `Cannot read "` + target + `" as a pull request`}
		}
		return Blocker{Kind: "pr", Target: target}
	}
	if state.ValidTaskID(target) != nil {
		return Blocker{Kind: "task", Target: target, Problem: `Cannot read "` + target + `" as a task`}
	}
	return Blocker{Kind: "task", Target: target}
}

// parseHold is the hold tasks-axi hold put on a row, if any. A hold-until
// date ends it once that date begins on this machine, as tasks-axi reads it.
func parseHold(text string) (Blocker, bool) {
	reason := holdTag.FindStringSubmatch(text)
	if reason == nil {
		return Blocker{}, false
	}
	hold := Blocker{Kind: "hold", Target: strings.TrimSpace(reason[1])}
	if until := holdUntilTag.FindStringSubmatch(text); until != nil {
		date := strings.TrimSpace(until[1])
		at, err := time.ParseInLocation(time.DateOnly, date, time.Local)
		if err != nil {
			hold.Problem = `Cannot read "` + date + `" as a hold date`
			return hold, true
		}
		hold.Until = at.UTC()
	}
	return hold, true
}

func backlogTitle(rest string) string {
	withoutBlocker := rest
	if match := blockerToken.FindStringIndex(rest); match != nil {
		withoutBlocker = rest[:match[0]]
	}
	withoutURLs := wrappedURLPattern.ReplaceAllString(withoutBlocker, "")
	return cleanBacklogTitle(withoutURLs)
}

func cleanBacklogTitle(value string) string {
	value = strings.TrimSpace(value)
	for trailingMetadata.MatchString(value) {
		value = trailingMetadata.ReplaceAllString(value, "")
	}
	value = reportPattern.ReplaceAllString(value, "")
	value = strings.TrimSpace(strings.TrimSuffix(value, "local main"))
	value = strings.TrimSpace(strings.TrimSuffix(value, "-"))
	return strings.Join(strings.Fields(value), " ")
}

// backlogArtifact is the row's own pull request, report or local main; a pull
// request it only waits on is not its own.
func backlogArtifact(rest string, blockers []Blocker) string {
	for _, url := range urlPattern.FindAllString(rest, -1) {
		isAwaited := slices.ContainsFunc(blockers, func(blocker Blocker) bool { return blocker.Target == url })
		if strings.Contains(url, "/pull/") && !isAwaited {
			return url
		}
	}
	if report := reportPattern.FindString(rest); report != "" {
		return report
	}
	if strings.Contains(strings.ToLower(rest), "local main") {
		return "local main"
	}
	return ""
}
