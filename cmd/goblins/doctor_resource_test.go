package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/devdrive"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// goblins doctor shows the last hour of the supervisor's watch of the
// machine from the record the board keeps in the home's state folder: each
// measure now, at its worst over the hour and against its line, and each
// crossing of the hour, or that the board kept no record yet.
func TestDoctorShowsTheLastHourOfTheWatch(t *testing.T) {
	now := time.Date(2026, 12, 2, 22, 40, 0, 0, time.UTC)
	record := supervisor.ResourceRecord{
		Schema:       "ceo-resource-watch.v1",
		EverySeconds: 15,
		Measures: []supervisor.ResourceMeasure{
			{Key: "memory", Name: "Free memory and commit", Unit: "GB", Value: 9.1, Line: 6, IsFloor: true},
			{Key: "file-access:C:", Name: "File access on C:", Unit: "ms", Value: 130_400, Line: 1000, IsOver: true, Since: now.Add(-3 * time.Minute)},
			{Key: "gate-reply", Name: "Gate daemon reply", Unit: "ms", Line: 1000, Unread: "the gate daemon's endpoint cannot be reached"},
		},
		Samples: []supervisor.ResourceSample{
			{At: now.Add(-30 * time.Second), Values: map[string]float64{"memory": 7.2, "file-access:C:": 0.1}},
			{At: now.Add(-15 * time.Second), Values: map[string]float64{"memory": 9.1, "file-access:C:": 130_400}},
		},
		Crossings: []supervisor.ResourceCrossing{
			{Name: "File access on D:", Unit: "ms", Line: 1000, At: now.Add(-40 * time.Minute), Worst: 4500, Cleared: now.Add(-38 * time.Minute)},
			{Name: "File access on C:", Unit: "ms", Line: 1000, At: now.Add(-3 * time.Minute), Worst: 130_400},
		},
	}
	for _, testCase := range []struct {
		name   string
		record *supervisor.ResourceRecord
		want   []string
	}{
		{name: "a board that keeps a record", record: &record, want: []string{
			"machine watch: the supervisor's last hour, a sample every 15s, 2 samples, the latest 15s ago",
			"  Free memory and commit   now 9.1 GB     worst 7.2 GB     line 6.0 GB",
			"  File access on C:        now 2m10s      worst 2m10s      line 1.0 s, PAST IT since 22:37:00Z",
			"  Gate daemon reply        now unread (the gate daemon's endpoint cannot be reached) worst none read  line 1.0 s",
			"  crossed: File access on D: 22:00:00Z to 22:02:00Z, at worst 4.5 s against its 1.0 s line",
			"  crossed: File access on C: since 22:37:00Z, still past it, at worst 2m10s against its 1.0 s line",
		}},
		{name: "a board that never sampled", want: []string{"machine watch: no record yet; the board keeps one while it runs"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			t.Setenv("GOBLINS_HOME", t.TempDir())
			t.Setenv("GOBLINS_STATE_OVERRIDE", "")
			runtime := runtimeOn(t, devdrive.Machine{})
			if testCase.record != nil {
				h, err := runtime.resolveHome()
				if err != nil {
					t.Fatal(err)
				}
				data, err := json.Marshal(testCase.record)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(h.State, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(supervisor.ResourceRecordPath(h.State), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			var stdout bytes.Buffer
			reportResourceWatch(&stdout, runtime, now)

			// Assert
			if want := strings.Join(testCase.want, "\n") + "\n"; stdout.String() != want {
				t.Fatalf("doctor said\n%s\nwant\n%s", stdout.String(), want)
			}
		})
	}
}
