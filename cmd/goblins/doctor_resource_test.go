package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/devdrive"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// goblins doctor shows the last hour of the supervisor's watch of the
// machine: each measure now, at its worst over the hour and against its line,
// each crossing of the hour, and says when the board's watch is not sampling.
func TestDoctorShowsTheLastHourOfTheWatch(t *testing.T) {
	now := time.Date(2026, 12, 2, 22, 40, 0, 0, time.UTC)
	record := supervisor.ResourceRecord{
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
		name string
		at   time.Time
		want []string
	}{
		{name: "a watch that samples", at: now, want: []string{
			"machine watch: the supervisor's last hour, a sample every 15s, 2 samples, the latest 15s ago",
			"  Free memory and commit   now 9.1 GB     worst 7.2 GB     line 6.0 GB",
			"  File access on C:        now 2m10s      worst 2m10s      line 1.0 s, PAST IT since 22:37:00Z",
			"  Gate daemon reply        now unread (the gate daemon's endpoint cannot be reached) worst none read  line 1.0 s",
			"  crossed: File access on D: 22:00:00Z to 22:02:00Z, at worst 4.5 s against its 1.0 s line",
			"  crossed: File access on C: since 22:37:00Z, still past it, at worst 2m10s against its 1.0 s line",
		}},
		{name: "a watch that stopped", at: now.Add(10 * time.Minute), want: []string{
			"machine watch: the supervisor's last hour, a sample every 15s, 2 samples, the latest 10m15s ago, so the board's watch is not sampling now",
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Act
			lines := resourceWatchReport(record, testCase.at)

			// Assert
			for _, want := range testCase.want {
				if !strings.Contains(strings.Join(lines, "\n"), want) {
					t.Errorf("doctor lacks %q in\n%s", want, strings.Join(lines, "\n"))
				}
			}
		})
	}
}

// goblins doctor says the watch keeps no record yet on a home whose board
// never sampled.
func TestDoctorSaysTheWatchHasNoRecordYet(t *testing.T) {
	// Arrange
	t.Setenv("GOBLINS_HOME", t.TempDir())
	t.Setenv("GOBLINS_STATE_OVERRIDE", "")
	runtime := runtimeOn(t, devdrive.Machine{})

	// Act
	var stdout bytes.Buffer
	reportResourceWatch(&stdout, runtime, time.Now())

	// Assert
	if want := "machine watch: no record yet; the board keeps one while it runs\n"; stdout.String() != want {
		t.Fatalf("doctor said %q, want %q", stdout.String(), want)
	}
}
