package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The window follows a quit that ended after it started, and only that one:
// a quit still under way, one that ended before the window started, as the
// last quit before a relaunch did, and no quit at all leave it open. The
// window here is this test's own process, which started less than a day ago.
func TestTheWindowFollowsOnlyAQuitThatEndedAfterItStarted(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	dayAgo := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	for name, test := range map[string]struct {
		record     string
		wantReport string
		wantEnded  bool
	}{
		"a quit that ended after the window started": {record: `{"state":"ended","at":"` + now + `","report":"Ended 3 processes."}`, wantReport: "Ended 3 processes.", wantEnded: true},
		"a quit still under way":                     {record: `{"state":"quitting","at":"` + now + `"}`},
		"a quit that ended before the window":        {record: `{"state":"ended","at":"` + dayAgo + `","report":"Ended 3 processes."}`},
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
			report, isEnded := quitReport(stateDir)

			// Assert
			if report != test.wantReport || isEnded != test.wantEnded {
				t.Errorf("quitReport = %q, %t, want %q, %t", report, isEnded, test.wantReport, test.wantEnded)
			}
		})
	}
}
