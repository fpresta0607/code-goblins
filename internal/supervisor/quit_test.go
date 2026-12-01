package supervisor

import (
	"slices"
	"testing"
	"time"
)

// A pause for a quit clears once a supervisor that started after the one
// that quit runs: the quit ends the supervisor it was taken under, and
// nothing else clears it, so a relaunch brings back each goblin the quit
// paused, with a fleet or without one.
func TestAQuitPauseClearsOnlyWhenALaterSupervisorRuns(t *testing.T) {
	for _, c := range []struct {
		name        string
		quitBefore  time.Duration
		wantResumed bool
	}{
		{name: "the supervisor that quit"},
		{name: "a supervisor started after it", quitBefore: 4 * time.Minute, wantResumed: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			spawner := &spawnRecorder{}
			handler, h := startBoard(t, 8*gigabyte, spawner)
			s := handler.Service
			quitStarted := s.Started.Add(-c.quitBefore)
			meta := pausedGoblin(t, h, "quit-goblin", "quit", quitStarted.Format(time.RFC3339Nano), quitStarted.Add(time.Minute))

			// Act
			readFleet(t, s, time.Now().UTC(), 0, 1, 2)

			// Assert
			calls := spawner.recorded()
			if c.wantResumed {
				calls = awaitDispatch(t, s, spawner, 1)
			}
			isResumed := slices.ContainsFunc(calls, func(call []string) bool { return call[0] == "resume" && call[1] == meta.ID })
			if isResumed != c.wantResumed {
				t.Errorf("goblins ran %v under %s, want a resume %v", calls, c.name, c.wantResumed)
			}
		})
	}
}

func TestEndedSaysHowManyProcessesEndedOfWhichProgramsTheMostFirst(t *testing.T) {
	for _, c := range []struct {
		name  string
		ended []EndedProcess
		want  string
	}{
		{name: "none", want: "No other process of the fleet was left to end."},
		{name: "one", ended: []EndedProcess{{Name: "claude.exe", PID: 1}}, want: "Ended 1 process: 1 claude.exe."},
		{name: "two programs as many of each", ended: []EndedProcess{{Name: "node.exe", PID: 1}, {Name: "claude.exe", PID: 2}}, want: "Ended 2 processes: 1 claude.exe and 1 node.exe."},
		{name: "one program in two spellings", ended: []EndedProcess{{Name: "wsl.exe", PID: 1}, {Name: "goblins.exe", PID: 2}, {Name: "Goblins.EXE", PID: 3}, {Name: "claude.exe", PID: 4}}, want: "Ended 4 processes: 2 goblins.exe, 1 claude.exe and 1 wsl.exe."},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Act
			said := endedSays(c.ended)

			// Assert
			if said != c.want {
				t.Errorf("endedSays = %q, want %q", said, c.want)
			}
		})
	}
}
