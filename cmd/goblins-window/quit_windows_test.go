package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The window follows a quit that ended after it started, and only that one:
// a quit still under way, one that ended before the window started, as the
// last quit before a relaunch did, and no quit at all leave it open.
func TestTheWindowFollowsOnlyAQuitThatEndedAfterItStarted(t *testing.T) {
	started := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		record     string
		wantReport string
		wantEnded  bool
	}{
		"a quit that ended after the window started": {record: `{"state":"ended","at":"2026-12-01T16:05:00Z","report":"Ended 3 processes."}`, wantReport: "Ended 3 processes.", wantEnded: true},
		"a quit still under way":                     {record: `{"state":"quitting","at":"2026-12-01T16:05:00Z"}`},
		"a quit that ended before the window":        {record: `{"state":"ended","at":"2026-12-01T15:55:00Z","report":"Ended 3 processes."}`},
		"a record that cannot be read":               {record: `{"state":`},
		"no quit":                                    {},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			stateDir := t.TempDir()
			if test.record != "" {
				if err := os.WriteFile(filepath.Join(stateDir, "quit.json"), []byte(test.record), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			report, isEnded := quitReport(stateDir, started)

			// Assert
			if report != test.wantReport || isEnded != test.wantEnded {
				t.Errorf("quitReport = %q, %t, want %q, %t", report, isEnded, test.wantReport, test.wantEnded)
			}
		})
	}
}
