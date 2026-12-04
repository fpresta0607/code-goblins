package fleettree

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// writeTier writes a goblins verify tier's record into a goblin's task folder
// as the command saves it, and when it was written.
func writeTier(t *testing.T, folder, tier string, written time.Time, results ...verify.Result) {
	t.Helper()
	data, err := json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(folder, "verification-"+tier+".json"), string(data), written)
}

// The Overlord, 2026-12-03 (#3368): "if a CI is running or if a verification
// is running, shouldn't my status show?" A goblin's tree says which tier of
// goblins verify runs and since when while the command that saves it still
// runs, and how its newest tier ended once it has.
func TestReadVerifySaysWhichTierRunsAndHowTheNewestEnded(t *testing.T) {
	started := at.Add(-12 * time.Minute)
	command := Process{PID: 4100, Exe: "goblins.exe", Started: started.Add(-time.Second)}
	running := verify.Result{Scope: "full", Task: "cg-merle", Start: started, ExitCode: -1, Status: "running", PID: 4100}
	passed := func(tier string, took float64) verify.Result {
		return verify.Result{Scope: tier, Task: "cg-merle", Start: started, DurationSeconds: took, Status: "passed"}
	}
	for _, test := range []struct {
		name      string
		write     func(folder string)
		processes []Process
		want      *VerifyRun
	}{
		{
			name:      "a full tier whose command still runs",
			write:     func(folder string) { writeTier(t, folder, "full", started, running) },
			processes: []Process{command},
			want:      &VerifyRun{Tier: "full", Status: "running", Started: started},
		},
		{
			name:  "a tier whose command ended without saving how",
			write: func(folder string) { writeTier(t, folder, "full", started, running) },
		},
		{
			name:      "a tier whose process id now names a program started after it",
			write:     func(folder string) { writeTier(t, folder, "full", started, running) },
			processes: []Process{{PID: 4100, Exe: "chrome.exe", Started: started.Add(time.Minute)}},
		},
		{
			name: "a full tier that passed after a fast one",
			write: func(folder string) {
				writeTier(t, folder, "fast", started.Add(-time.Hour), passed("fast", 60))
				writeTier(t, folder, "full", at, passed("full", 600), passed("full", 540))
			},
			want: &VerifyRun{Tier: "full", Status: "passed", Started: started, Ended: at},
		},
		{
			name: "a tier with a failed command",
			write: func(folder string) {
				writeTier(t, folder, "fast", at, passed("fast", 60), verify.Result{Scope: "fast", Start: started, Status: "failed", ExitCode: 1})
			},
			want: &VerifyRun{Tier: "fast", Status: "failed", Started: started, Ended: at},
		},
		{
			name: "a tier that never got a turn",
			write: func(folder string) {
				writeTier(t, folder, "full", at, verify.Result{Scope: "full", Start: started, Status: "not_run", ExitCode: -1, Error: "this run takes no turn"})
			},
			want: &VerifyRun{Tier: "full", Status: "not_run", Started: started, Ended: at},
		},
		{
			name: "a tier that took an earlier pass again, which ran no time of its own",
			write: func(folder string) {
				writeTier(t, folder, "full", at, verify.Result{Scope: "full", Start: started.Add(-24 * time.Hour), DurationSeconds: 600, Status: "passed", Reused: "a pass kept for this source"})
			},
			want: &VerifyRun{Tier: "full", Status: "passed", Ended: at},
		},
		{name: "a goblin that never ran goblins verify", write: func(string) {}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			folder := t.TempDir()
			test.write(folder)

			// Act
			got, err := readVerify(folder, test.processes)

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if test.want == nil {
				if got != nil {
					t.Fatalf("readVerify = %+v, want none", *got)
				}
				return
			}
			if got == nil || *got != *test.want {
				t.Fatalf("readVerify = %+v, want %+v", got, *test.want)
			}
		})
	}
}

func TestATreeCarriesTheGoblinsRunningVerify(t *testing.T) {
	// Arrange: Merle's full tier runs under her Claude Code.
	home, folder := t.TempDir(), t.TempDir()
	started := at.Add(-12 * time.Minute)
	writeTier(t, folder, "full", started, verify.Result{Scope: "full", Task: "cg-merle", Start: started, ExitCode: -1, Status: "running", PID: 4300})
	claude := Process{PID: 4242, ParentPID: 1, Exe: "claude.exe", Created: 134357962423340710, Started: filetime(134357962423340710)}
	verifying := Process{PID: 4300, ParentPID: 4242, Exe: "goblins.exe", Started: started.Add(-time.Second)}
	reader := Reader{Home: home, Processes: func() ([]Process, error) { return []Process{claude, verifying}, nil }, Now: func() time.Time { return at }}

	// Act
	tree, _ := reader.Read(context.Background(), Goblin{Meta: state.TaskMeta{ID: "cg-merle", Harness: "claude", TaskTmp: folder}, HarnessPID: 4242})

	// Assert
	want := VerifyRun{Tier: "full", Status: "running", Started: started}
	if tree.Verify == nil || *tree.Verify != want {
		t.Fatalf("tree.Verify = %+v, want %+v", tree.Verify, want)
	}
}

func TestReadVerifyNamesARecordItCannotRead(t *testing.T) {
	// Arrange
	folder := t.TempDir()
	writeFile(t, filepath.Join(folder, "verification-full.json"), "{not json", at)

	// Act
	got, err := readVerify(folder, nil)

	// Assert
	if err == nil || got != nil {
		t.Fatalf("readVerify = %+v, %v, want no run and an error", got, err)
	}
}
