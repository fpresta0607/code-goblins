package fleet

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fpresta0607/code-goblins/internal/crewstate"
	"github.com/fpresta0607/code-goblins/internal/goblinname"
)

// RenderJSON writes the complete typed snapshot. It does not inspect files,
// endpoints, terminal output, monitor data, or clocks.
func RenderJSON(w io.Writer, snapshot Snapshot) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(snapshot)
}

// RenderMarkdown writes the human fleet view from an already-built snapshot.
// It intentionally has no dependency other than the provided typed value.
func RenderMarkdown(w io.Writer, snapshot Snapshot) error {
	if err := writeLine(w, "# Fleet View"); err != nil {
		return err
	}
	if err := writeLine(w, ""); err != nil {
		return err
	}
	if err := writeLine(w, "Schema: "+dash(snapshot.Schema)); err != nil {
		return err
	}
	if err := writeLine(w, "Home: "+dash(snapshot.Home)); err != nil {
		return err
	}
	if err := writeLine(w, ""); err != nil {
		return err
	}
	if err := writeLine(w, "## Under Way"); err != nil {
		return err
	}
	var active, paused []TaskRow
	for _, task := range snapshot.Tasks {
		if task.Current.State == crewstate.Paused || task.Current.State == crewstate.Pausing || task.Current.State == crewstate.Resuming {
			paused = append(paused, task)
		} else {
			active = append(active, task)
		}
	}
	if err := renderTasks(w, active); err != nil {
		return err
	}
	if len(paused) > 0 {
		if err := writeLine(w, "\n## Paused"); err != nil {
			return err
		}
		if err := renderTasks(w, paused); err != nil {
			return err
		}
	}
	if err := writeLine(w, ""); err != nil {
		return err
	}
	if err := writeLine(w, "## Queued"); err != nil {
		return err
	}
	if err := renderBacklogRows(w, snapshot.Backlog.Queued, "No queued backlog records found."); err != nil {
		return err
	}
	if err := writeLine(w, ""); err != nil {
		return err
	}
	if err := writeLine(w, "## Done"); err != nil {
		return err
	}
	if err := renderBacklogRows(w, snapshot.Backlog.Done, "No done backlog records found."); err != nil {
		return err
	}
	if len(snapshot.Completed) > 0 {
		if err := writeLine(w, "\n## Completed\n\n| Task | Title | Repository | State | Reason |\n| --- | --- | --- | --- | --- |"); err != nil {
			return err
		}
		for _, outcome := range snapshot.Completed {
			phase := "Stopped"
			if outcome.Phase == "done" {
				phase = "Finished"
			}
			if err := writeLine(w, "| "+strings.Join(markdownFields([]string{called(outcome.GoblinName, outcome.GoblinTitle, outcome.ID), outcome.Title, outcome.Project, phase, outcome.Reason}), " | ")+" |"); err != nil {
				return err
			}
		}
	}
	if len(snapshot.Issues) > 0 {
		if err := writeLine(w, "\n## Issues\n"); err != nil {
			return err
		}
		for _, issue := range snapshot.Issues {
			if err := writeLine(w, "- "+issue); err != nil {
				return err
			}
		}
	}
	if err := writeLine(w, ""); err != nil {
		return err
	}
	if err := writeLine(w, "## Secondmates"); err != nil {
		return err
	}
	return writeLine(w, "Secondmates are not supported in Plan 3.")
}

func renderTasks(w io.Writer, tasks []TaskRow) error {
	if len(tasks) == 0 {
		return writeLine(w, "No live task metadata found.")
	}
	if err := writeLine(w, "| ID | Title | Current | Health | Stale | Last Seen | Escalation | Deep Inspection | Kind | Project | Credentials | Backend | Endpoint | Artifact | Path | Peek |"); err != nil {
		return err
	}
	if err := writeLine(w, "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |"); err != nil {
		return err
	}
	for _, task := range tasks {
		endpoint := endpointText(task.Endpoint)
		if task.Current.State == crewstate.Paused {
			endpoint = "released"
		}
		id := called(task.GoblinName, task.GoblinTitle, task.ID)
		if task.Parent != "" {
			id += " (helper of " + task.Parent + ")"
		}
		fields := []string{
			id,
			task.Title,
			currentText(task),
			dash(string(task.Monitor.Health)),
			staleText(task.Monitor.StaleSeconds),
			lastSeenText(task.Monitor.LastSeen),
			strconv.Itoa(task.Monitor.Escalation),
			boolText(task.Monitor.DemandDeepInspection),
			task.Kind,
			task.Project,
			task.Credentials,
			task.Backend,
			endpoint,
			task.Artifact,
			task.Path,
			task.Actions.Peek,
		}
		if err := writeLine(w, "| "+strings.Join(markdownFields(fields), " | ")+" |"); err != nil {
			return err
		}
	}
	return nil
}

func renderBacklogRows(w io.Writer, rows []BacklogRow, empty string) error {
	if len(rows) == 0 {
		return writeLine(w, empty)
	}
	inTable := false
	needsTableGap := false
	for _, row := range rows {
		if !row.Structured {
			if inTable {
				if err := writeLine(w, ""); err != nil {
					return err
				}
				inTable = false
			}
			if err := writeLine(w, markdownText(row.Raw)); err != nil {
				return err
			}
			needsTableGap = true
			continue
		}
		if !inTable {
			if needsTableGap {
				if err := writeLine(w, ""); err != nil {
					return err
				}
				needsTableGap = false
			}
			if err := writeLine(w, "| ID | Title | Repo | Kind | Blocked By | Artifact |"); err != nil {
				return err
			}
			if err := writeLine(w, "| --- | --- | --- | --- | --- | --- |"); err != nil {
				return err
			}
			inTable = true
		}
		fields := markdownFields([]string{called(row.GoblinName, row.GoblinTitle, row.ID), row.Title, row.Repo, row.Kind, blockerText(row), row.Artifact})
		if err := writeLine(w, "| "+strings.Join(fields, " | ")+" |"); err != nil {
			return err
		}
	}
	return nil
}

// called is how fleet-view names a goblin, as the board does: "Jerry - Code
// Designer (cg-x)", or the id alone when it has no name.
func called(name, title, id string) string {
	return goblinname.Called(goblinText(name, title), id)
}

// goblinText is a goblin's name and title, "Jerry - Code Designer", or its
// name alone when it has no title.
func goblinText(name, title string) string {
	if name == "" || title == "" {
		return name
	}
	return goblinname.Pair{Name: name, Title: title}.String()
}

func markdownFields(values []string) []string {
	fields := make([]string, len(values))
	for index, value := range values {
		fields[index] = markdownText(dash(value))
		fields[index] = strings.ReplaceAll(fields[index], "|", "\\|")
	}
	return fields
}

// markdownText keeps persisted values visible without allowing terminal
// control sequences into the human-readable Markdown projection.
func markdownText(value string) string {
	var out strings.Builder
	for _, char := range value {
		if unicode.IsControl(char) {
			fmt.Fprintf(&out, "\\u%04X", char)
			continue
		}
		out.WriteRune(char)
	}
	return out.String()
}

func currentText(task TaskRow) string {
	text := dash(string(task.Current.State)) + " / " + dash(string(task.Current.Source))
	if task.Pause != nil {
		text += "; " + task.Pause.Description()
	}
	if len(task.Teardown) > 0 {
		text += "; finishing Windows teardown: " + strings.Join(task.Teardown, ", ")
	}
	return text
}

func staleText(seconds int64) string {
	if seconds <= 0 {
		return "-"
	}
	return (time.Duration(seconds) * time.Second).String()
}

func lastSeenText(lastSeen *time.Time) string {
	if lastSeen == nil || lastSeen.IsZero() {
		return "-"
	}
	return lastSeen.UTC().Format(time.RFC3339)
}

func boolText(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func endpointText(endpoint EndpointSummary) string {
	verdict := "unknown"
	if endpoint.Exists != nil {
		if *endpoint.Exists {
			verdict = "present"
		} else {
			verdict = "absent"
		}
	}
	if endpoint.Target == "" {
		return verdict
	}
	return endpoint.Target + " (" + verdict + ")"
}

func blockerText(row BacklogRow) string {
	blockedByIDs := row.BlockedByIDs
	if len(blockedByIDs) == 0 && row.BlockedBy != "" {
		blockedByIDs = []string{row.BlockedBy}
	}
	if len(blockedByIDs) == 0 {
		return "-"
	}
	blockedBy := strings.Join(blockedByIDs, ", ")
	if row.BlockedReason == "" {
		return blockedBy
	}
	return blockedBy + " - " + row.BlockedReason
}

func dash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func writeLine(w io.Writer, line string) error {
	_, err := fmt.Fprintln(w, line)
	return err
}
