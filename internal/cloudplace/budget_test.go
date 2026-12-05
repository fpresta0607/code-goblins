package cloudplace

import (
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
)

// Running counts the records at a place that are still starting or working,
// on one account or, for an account of "", on every account there: a task
// whose pull request is open, or that failed, stopped or finished, has given
// its place back.
func TestRunningCountsTheTasksAtAPlaceStillStartingOrWorking(t *testing.T) {
	at := func(task, place, account, state string) Record {
		record := recordOf(task)
		record.Place, record.Account, record.State = place, account, state
		return record
	}
	records := []Record{
		at("a1", fleetlink.ClaudeCloud, "one", StateStarting),
		at("a2", fleetlink.ClaudeCloud, "one", StateWorking),
		at("a3", fleetlink.ClaudeCloud, "two", StateWorking),
		at("a4", fleetlink.ClaudeCloud, "one", StatePullRequest),
		at("a5", fleetlink.ClaudeCloud, "one", StateFailed),
		at("a6", fleetlink.ClaudeCloud, "one", StateStopped),
		at("a7", fleetlink.ClaudeCloud, "one", StateFinished),
		at("a8", fleetlink.ClaudeCloud, "", StateWorking),
		at("b1", fleetlink.GitHubRunner, "", StateWorking),
		at("b2", fleetlink.GitHubRunner, "", StateStarting),
		at("b3", fleetlink.GitHubRunner, "", StateFinished),
		at("c1", fleetlink.CodexCloud, "env", StateWorking),
	}
	for name, c := range map[string]struct {
		place, account string
		want           int
	}{
		"one Claude account's starting and working": {fleetlink.ClaudeCloud, "one", 2},
		"another Claude account":                    {fleetlink.ClaudeCloud, "two", 1},
		"every Claude account":                      {fleetlink.ClaudeCloud, "", 4},
		"an account with no task":                   {fleetlink.ClaudeCloud, "three", 0},
		"the runner across the home":                {fleetlink.GitHubRunner, "", 2},
		"Codex":                                     {fleetlink.CodexCloud, "", 1},
		"a place that is no cloud place":            {fleetlink.ThisPC, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			got := Running(records, c.place, c.account)

			// Assert
			if got != c.want {
				t.Errorf("Running(%s, %q) = %d, want %d", c.place, c.account, got, c.want)
			}
		})
	}
}

func TestRunningCountsNothingWhenThereAreNoRecords(t *testing.T) {
	// Act
	got := Running(nil, fleetlink.ClaudeCloud, "")

	// Assert
	if got != 0 {
		t.Errorf("Running(nil) = %d, want 0", got)
	}
}
