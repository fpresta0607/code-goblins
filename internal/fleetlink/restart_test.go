package fleetlink

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// restartDesk has the board restart Code Goblins on his desk, as goblins
// link restart desk does, over his SSH to the desk.
func restartDesk(t *testing.T, f *fleet, desk *standIn) ([]string, error) {
	t.Helper()
	var said []string
	err := f.board.Restart(context.Background(), "desk", Reaching{
		SSH: SSH{Runner: desk, Dir: "ssh-dir", KnownHosts: filepath.Join(f.board.Dir, "known_hosts")},
		Say: func(line string) { said = append(said, line) },
	})
	return said, err
}

// The owner's word on 2026-12-03 (#3314): Restart on a machine's row saves
// the running work there for at most a minute and starts Code Goblins there
// again over SSH, even when it is stuck. Over his SSH the machine runs its
// own goblins restart, and it stays paired. A Linux server with no screen
// restarts as a Windows PC does.
func TestRestartingRunsGoblinsRestartThereAndKeepsTheMachine(t *testing.T) {
	for _, test := range []struct {
		system  string
		command string
	}{
		{"windows", "cmd /c goblins restart"},
		{"linux", "sh -lc 'goblins restart'"},
	} {
		t.Run(test.system, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := addedDesk(t, f, test.system)

			// Act
			said, err := restartDesk(t, f, desk)

			// Assert
			if err != nil {
				t.Fatalf("Restart: %v", err)
			}
			if !slices.Contains(desk.commands, test.command) {
				t.Errorf("ran %q on the desk, want %q", desk.commands, test.command)
			}
			if listed := f.machines(t); len(listed) != 1 || listed[0].Name != "desk" {
				t.Errorf("the board lists %+v, want the desk still paired", listed)
			}
			if !slices.Contains(said, "desk: Code Goblins started again.") {
				t.Errorf("said %q, want the desk's own words on how it restarted", said)
			}
		})
	}
}

// A machine that cannot restart stays paired, and the board says why: his
// SSH refused or reached nothing, or goblins restart failed there.
func TestAMachineThatCannotRestartSaysWhy(t *testing.T) {
	for _, test := range []struct {
		name     string
		refusal  *execx.Result
		restart  string
		wantSaid string
	}{
		{"no answer", &execx.Result{ExitCode: 255, Stderr: []byte("ssh: connect to host desk.tail.example.ts.net port 22: Connection timed out\r\n")}, "", "Connection timed out"},
		{"its restart failed", nil, "goblins restart: Code Goblins did not start again\r\n", "did not start again"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := addedDesk(t, f, "windows")
			desk.refusal, desk.restartFails = test.refusal, test.restart

			// Act
			_, err := restartDesk(t, f, desk)

			// Assert
			if err == nil || !strings.HasPrefix(err.Error(), "desk did not restart: ") || !strings.Contains(err.Error(), test.wantSaid) {
				t.Fatalf("Restart: %v, want it to say the desk did not restart and %q", err, test.wantSaid)
			}
			if listed := f.machines(t); len(listed) != 1 || listed[0].Name != "desk" {
				t.Errorf("the board lists %+v, want the desk still paired", listed)
			}
		})
	}
}

// A machine paired by a link left the board no address to reach it by: it
// restarts by its own goblins restart there, and nothing runs over SSH. A
// machine that is not paired is not reached either.
func TestRestartingAMachineTheBoardCannotReachRunsNothing(t *testing.T) {
	for _, test := range []struct {
		name     string
		isLinked bool
		refusal  string
	}{
		{"paired by a link", true, "desk was paired by a link, so this board has no address to reach it by: run goblins restart on desk"},
		{"not paired", false, `no machine named "desk" is paired with this board`},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := newStandIn(f, t, "windows", thisVersion, thisProgram)
			if test.isLinked {
				link, err := f.board.NewLink(boardOrigin)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := Join(context.Background(), desk.dir, link, machine(deskHost), f.caller); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			_, err := restartDesk(t, f, desk)

			// Assert
			if err == nil || err.Error() != test.refusal {
				t.Fatalf("Restart: %v, want %q", err, test.refusal)
			}
			if len(desk.requests) != 0 {
				t.Errorf("made %d SSH calls, want none", len(desk.requests))
			}
		})
	}
}
