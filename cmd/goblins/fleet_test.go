package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
)

func TestRunFleetRendersJSONAndMarkdownFromOneSnapshot(t *testing.T) {
	homeRoot := t.TempDir()
	t.Setenv("GOBLINS_HOME", homeRoot)
	deps := defaultCommandRuntime()
	calls := 0
	deps.snapshot = func(_ context.Context, h home.Home) (fleet.Snapshot, error) {
		calls++
		if h.Root != homeRoot {
			t.Errorf("home = %+v, want GOBLINS_HOME %q", h, homeRoot)
		}
		return fleet.Snapshot{Schema: "fleet-snapshot.v1", Home: h.Root, Tasks: []fleet.TaskRow{}, Backlog: fleet.BacklogRows{Queued: []fleet.BacklogRow{}, Done: []fleet.BacklogRow{}}, Secondmates: []fleet.SecondmateRow{}}, nil
	}

	var jsonOut, jsonErr bytes.Buffer
	if exit := runWithRuntime([]string{"fleet-view", "--json"}, &jsonOut, &jsonErr, deps); exit != 0 {
		t.Fatalf("json exit = %d, want 0; stderr=%s", exit, jsonErr.String())
	}
	if !strings.Contains(jsonOut.String(), `"schema":"fleet-snapshot.v1"`) || jsonErr.Len() != 0 {
		t.Errorf("JSON stdout=%q stderr=%q, want typed JSON only", jsonOut.String(), jsonErr.String())
	}

	var markdownOut, markdownErr bytes.Buffer
	if exit := runWithRuntime([]string{"fleet-view"}, &markdownOut, &markdownErr, deps); exit != 0 {
		t.Fatalf("markdown exit = %d, want 0; stderr=%s", exit, markdownErr.String())
	}
	if !strings.Contains(markdownOut.String(), "# Fleet View") || markdownErr.Len() != 0 {
		t.Errorf("Markdown stdout=%q stderr=%q, want Markdown only", markdownOut.String(), markdownErr.String())
	}
	if calls != 2 {
		t.Errorf("snapshot calls = %d, want one per rendered command", calls)
	}
}

func TestRunFleetRejectsUnknownFlagsWithoutState(t *testing.T) {
	h := testHome(t)
	deps := testCommandRuntimeForHome(h)
	called := false
	deps.snapshot = func(context.Context, home.Home) (fleet.Snapshot, error) {
		called = true
		return fleet.Snapshot{}, nil
	}

	var stdout, stderr bytes.Buffer
	exit := runWithRuntime([]string{"fleet-view", "--unknown"}, &stdout, &stderr, deps)
	if exit != 2 {
		t.Fatalf("exit = %d, want 2", exit)
	}
	if called {
		t.Fatal("unknown fleet flag invoked snapshot builder")
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "flag provided but not defined") {
		t.Errorf("stdout=%q stderr=%q, want flag diagnostic only", stdout.String(), stderr.String())
	}
}

func TestRunFleetFindsAGoblinByItsBoardName(t *testing.T) {
	snapshot := fleet.Snapshot{
		Tasks: []fleet.TaskRow{{ID: "live-task", Title: "Speed up the cache", GoblinName: "Wanda", GoblinTitle: "Cache Keeper"}},
		Backlog: fleet.BacklogRows{Queued: []fleet.BacklogRow{
			{Structured: true, ID: "queued-task", Title: "Tidy the export page", Repo: "example", GoblinName: "Sonny", GoblinTitle: "Export Elf"},
		}},
	}
	cases := []struct {
		name       string
		args       []string
		wantExit   int
		wantStdout string
		wantStderr string
	}{
		{"queued", []string{"--name", "sonny"}, 0, "| queued-task | Sonny - Export Elf | queued | example | Tidy the export page | - |\n", ""},
		{"json", []string{"--name", "WANDA", "--json"}, 0, `[{"id":"live-task","goblin_name":"Wanda","goblin_title":"Cache Keeper","state":"","project":"","title":"Speed up the cache","waits_on":""}]` + "\n", ""},
		{"unknown", []string{"--name", "Nobody"}, 1, "", "goblins fleet-view: no goblin has the name \"Nobody\"\n"},
		{"empty", []string{"--name", " "}, 2, "", "goblins fleet-view: --name needs a goblin's name\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			deps := testCommandRuntimeForHome(testHome(t))
			deps.snapshot = func(context.Context, home.Home) (fleet.Snapshot, error) { return snapshot, nil }
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(append([]string{"fleet-view"}, testCase.args...), &stdout, &stderr, deps)

			// Assert
			if exit != testCase.wantExit || !strings.HasSuffix(stdout.String(), testCase.wantStdout) || stderr.String() != testCase.wantStderr {
				t.Errorf("exit %d, stdout %q, stderr %q; want exit %d, stdout ending %q, stderr %q", exit, stdout.String(), stderr.String(), testCase.wantExit, testCase.wantStdout, testCase.wantStderr)
			}
			if testCase.wantStdout == "" && stdout.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", stdout.String())
			}
		})
	}
}

// noEndpoint answers for no task: the home under test has no live task.
type noEndpoint struct{}

func (noEndpoint) Read(context.Context, state.TaskMeta) (bool, herdr.BusyState, error) {
	return false, herdr.BusyUnknown, nil
}

// Issue 2990: one unreadable delivery record made fleet-view exit 1 with no
// card at all.
func TestRunFleetStillAnswersWhenOneDeliveryRecordCannotBeRead(t *testing.T) {
	for _, args := range [][]string{{"fleet-view", "--json"}, {"fleet-view"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			// Arrange
			h := testHome(t)
			if err := os.MkdirAll(h.Data, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(state.AcceptedDeliveryPath(h.State, "broken-task")), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte("## Queued\n- [ ] broken-task - Broken delivery\n- [ ] healthy-task - Healthy row\n- [ ] waiting-task - Waits on the broken one blocked-by: broken-task\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(state.AcceptedDeliveryPath(h.State, "broken-task"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			deps := testCommandRuntimeForHome(h)
			deps.snapshot = func(ctx context.Context, h home.Home) (fleet.Snapshot, error) {
				return fleet.BuildSnapshot(ctx, h, noEndpoint{})
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(args, &stdout, &stderr, deps)

			// Assert
			if exit != 0 || stderr.Len() != 0 {
				t.Fatalf("exit = %d, stderr = %q, want 0 and none", exit, stderr.String())
			}
			if len(args) == 2 {
				var snapshot fleet.Snapshot
				if err := json.Unmarshal(stdout.Bytes(), &snapshot); err != nil {
					t.Fatal(err)
				}
				if len(snapshot.Backlog.Queued) != 3 || snapshot.Backlog.Queued[1].ID != "healthy-task" || len(snapshot.Issues) != 1 {
					t.Fatalf("snapshot = %+v, want all three queued rows and one issue", snapshot)
				}
				if waiting := snapshot.Backlog.Queued[2]; len(waiting.Blockers) != 1 || !strings.HasPrefix(waiting.Blockers[0].Problem, "The delivery of broken-task cannot be read: ") {
					t.Errorf("waiting row = %+v, want its blocker to say the delivery of broken-task cannot be read", waiting)
				}
				return
			}
			if !strings.Contains(stdout.String(), "healthy-task") || !strings.Contains(stdout.String(), "- The delivery of broken-task cannot be read: ") {
				t.Errorf("fleet view = %s, want the healthy row and the issue", stdout.String())
			}
		})
	}
}
