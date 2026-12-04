package cloudplace

import (
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

const issue = "https://github.com/owner/demo/issues/12"

// leaves is a task that may leave this PC: a protected repository, an issue
// to send as its ask, a published delivery mode and only GitHub to reach.
func leaves(runsOn string, isPublic bool) Task {
	return Task{
		RunsOn:     runsOn,
		Repository: Repository{Name: "owner/demo", IsPublic: isPublic, DefaultBranch: "main", IsProtected: true},
		Issue:      issue,
		Mode:       "direct-PR",
		Need:       auth.Need{Services: []string{"github"}},
	}
}

func open(why string) Room   { return Room{IsOpen: true, Why: why} }
func closed(why string) Room { return Room{Why: why} }

func allOpen() map[string]Room {
	return map[string]Room{
		fleetlink.ClaudeCloud:  open("account a has 60% of its week"),
		fleetlink.CodexCloud:   open("Codex has 80% of its week"),
		fleetlink.GitHubRunner: open("1 of 4 runs"),
	}
}

// The design's rule (#3400): a public repository tries the runner, then
// Claude, then Codex; a private one tries Claude, then Codex; a place named
// alone is tried alone; a full place passes to the next.
func TestTheChooserPicksTheFirstPlaceWithRoomInTheRulesOrder(t *testing.T) {
	for name, c := range map[string]struct {
		task  Task
		rooms map[string]Room
		want  string
	}{
		"a public repository goes to the runner": {
			task: leaves(fleetlink.Cloud, true), rooms: allOpen(), want: fleetlink.GitHubRunner,
		},
		"a public repository with no runner workflow goes to Claude": {
			task: leaves(fleetlink.Cloud, true),
			rooms: map[string]Room{
				fleetlink.GitHubRunner: closed("its workflow is not installed"),
				fleetlink.ClaudeCloud:  open("account a has 60% of its week"),
			},
			want: fleetlink.ClaudeCloud,
		},
		"a private repository goes to Claude": {
			task: leaves(fleetlink.Cloud, false), rooms: allOpen(), want: fleetlink.ClaudeCloud,
		},
		"a private repository goes to Codex once every Claude account is short": {
			task: leaves(fleetlink.Cloud, false),
			rooms: map[string]Room{
				fleetlink.ClaudeCloud:  closed("every account is at its floor"),
				fleetlink.CodexCloud:   open("Codex has 80% of its week"),
				fleetlink.GitHubRunner: open("1 of 4 runs"),
			},
			want: fleetlink.CodexCloud,
		},
		"a project set to Codex goes to Codex": {
			task: leaves(fleetlink.CodexCloud, false), rooms: allOpen(), want: fleetlink.CodexCloud,
		},
		"a place named by hand wins over the project's": {
			task: func() Task {
				task := leaves(fleetlink.ClaudeCloud, true)
				task.ByHand = fleetlink.GitHubRunner
				return task
			}(),
			rooms: allOpen(), want: fleetlink.GitHubRunner,
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			choice := Choose(c.task, c.rooms)

			// Assert
			if choice.Place != c.want || choice.IsWaiting {
				t.Errorf("Choose = %+v, want %s", choice, c.want)
			}
			if !strings.Contains(choice.Why, "#12") {
				t.Errorf("why %q names no issue, want the issue it claims", choice.Why)
			}
		})
	}
}

// A task that cannot leave stays on this PC, saying why, whatever its
// project's Runs on or the room at each place.
func TestATaskThatCannotLeaveStaysOnThisPC(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Task)
		want   string
	}{
		"its project runs local services":   {func(task *Task) { task.HasServices = true }, "local services"},
		"its work is not published":         {func(task *Task) { task.Mode = "local-only" }, "local-only"},
		"its brief names an MCP server":     {func(task *Task) { task.Need.MCPServers = []string{"linear"} }, "MCP server linear"},
		"its brief names another service":   {func(task *Task) { task.Need.Services = []string{"github", "openrouter"} }, "openrouter"},
		"its brief leaves credentials open": {func(task *Task) { task.Need = auth.Need{IsUnstated: true} }, "does not say"},
		"it claims no issue":                {func(task *Task) { task.Issue = "" }, "claims no GitHub issue"},
		"its default branch takes a push":   {func(task *Task) { task.Repository.IsProtected = false }, "default branch main takes a direct push"},
		"its repository is not known":       {func(task *Task) { task.Repository = Repository{} }, "repository on GitHub is not known"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			task := leaves(fleetlink.Cloud, true)
			c.change(&task)

			// Act
			choice := Choose(task, allOpen())

			// Assert
			if choice.Place != fleetlink.ThisPC || choice.IsWaiting || !strings.Contains(choice.Why, c.want) {
				t.Errorf("Choose = %+v, want this PC because %q", choice, c.want)
			}
		})
	}
}

// A task whose places are all short, or refused, waits and says why for
// each: it is never moved elsewhere silently.
func TestATaskWithNoPlaceToGoWaitsAndSaysWhy(t *testing.T) {
	for name, c := range map[string]struct {
		task  Task
		rooms map[string]Room
		want  []string
	}{
		"every place is short": {
			task: leaves(fleetlink.Cloud, false),
			rooms: map[string]Room{
				fleetlink.ClaudeCloud: closed("every account is at its floor"),
				fleetlink.CodexCloud:  closed("Codex is not confirmed"),
			},
			want: []string{"claude-cloud: every account is at its floor", "codex-cloud: Codex is not confirmed"},
		},
		"a room that was never read": {
			task:  leaves(fleetlink.ClaudeCloud, false),
			rooms: map[string]Room{},
			want:  []string{"claude-cloud: its room was not read"},
		},
		"a private repository named to the runner": {
			task:  func() Task { task := leaves(fleetlink.Cloud, false); task.ByHand = fleetlink.GitHubRunner; return task }(),
			rooms: allOpen(),
			want:  []string{"github-runner: a private repository never runs on a GitHub-hosted runner"},
		},
		"a full place named by hand passes to no other": {
			task: func() Task { task := leaves(fleetlink.Cloud, false); task.ByHand = fleetlink.CodexCloud; return task }(),
			rooms: map[string]Room{
				fleetlink.ClaudeCloud: open("account a has 60% of its week"),
				fleetlink.CodexCloud:  closed("Codex is not confirmed"),
			},
			want: []string{"codex-cloud: Codex is not confirmed"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			choice := Choose(c.task, c.rooms)

			// Assert
			if choice.Place != "" || !choice.IsWaiting {
				t.Errorf("Choose = %+v, want a wait at no place", choice)
			}
			for _, want := range c.want {
				if !strings.Contains(choice.Why, want) {
					t.Errorf("why %q, want it to say %q", choice.Why, want)
				}
			}
		})
	}
}

// A task whose project runs on this PC, automatic or a machine, with no
// cloud place named by hand, is not the chooser's: Runs on's own Where
// decides it, as before #3400.
func TestATaskNotSetToACloudPlaceIsLeftToWhere(t *testing.T) {
	for _, runsOn := range []string{fleetlink.ThisPC, fleetlink.Automatic, "desk"} {
		t.Run(runsOn, func(t *testing.T) {
			// Act
			choice := Choose(leaves(runsOn, true), allOpen())

			// Assert
			if choice != (Choice{}) {
				t.Errorf("Choose = %+v, want no choice", choice)
			}
		})
	}
}
