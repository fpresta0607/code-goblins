package fleetlink

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// leaveDesk has the board make his desk leave, as goblins link leave desk
// does, over his SSH to the desk.
func leaveDesk(t *testing.T, f *fleet, desk *standIn) ([]string, error) {
	t.Helper()
	var said []string
	err := f.board.Leave(context.Background(), "desk", Reaching{
		SSH: SSH{Runner: desk, Dir: "ssh-dir", KnownHosts: filepath.Join(f.board.Dir, "known_hosts")},
		Say: func(line string) { said = append(said, line) },
	})
	return said, err
}

// addedDesk is his desk, running this home's build on system, added to the
// board by its address and heard once since.
func addedDesk(t *testing.T, f *fleet, system string) *standIn {
	t.Helper()
	desk := newStandIn(f, t, system, thisVersion, thisProgram)
	if _, _, err := addDesk(t, f, desk); err != nil {
		t.Fatal(err)
	}
	if err := f.worker(desk.dir, Reading{Goblins: 1}).Beat(context.Background()); err != nil {
		t.Fatal(err)
	}
	desk.commands = nil
	return desk
}

// A machine added by its address keeps that address on its record, which
// is how its row reaches it again.
func TestAddingAMachineKeepsTheAddressItWasAddedBy(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := newStandIn(f, t, "windows", thisVersion, thisProgram)

	// Act
	_, _, err := addDesk(t, f, desk)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	record, err := f.board.machine("desk")
	if err != nil {
		t.Fatal(err)
	}
	if record.Address != "you@"+deskHost {
		t.Errorf("the desk's record keeps the address %q, want %q", record.Address, "you@"+deskHost)
	}
	if listed := f.machines(t); len(listed) != 1 || listed[0].Address != "you@"+deskHost {
		t.Errorf("the board lists %+v, want the desk with the address it was added by", listed)
	}
}

// One machine's record that cannot be read breaks neither the list of the
// machines that work for the board nor where a task can run: that machine is
// listed by its name alone, as before the board kept each machine's address,
// with no address for its Restart or Leave to reach it by.
func TestAMachineWhoseRecordCannotBeReadIsListedByItsNameAlone(t *testing.T) {
	// Arrange
	board := &Board{Dir: t.TempDir()}
	dir := filepath.Join(board.Dir, machinesDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, record := range map[string]string{
		"desk":   `{"name":"desk","key":"AAAA","address":"you@desk.example.ts.net"}`,
		"server": `{"name":"server","key":`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	machines, err := board.Machines()

	// Assert
	want := []MachineState{{Name: "desk", State: "out_of_reach", Address: "you@desk.example.ts.net"}, {Name: "server", State: "out_of_reach"}}
	if err != nil || !slices.Equal(machines, want) {
		t.Errorf("the board lists %+v, %v, want %+v", machines, err, want)
	}
}

// The owner's word on 2026-12-03 (#3314): Leave on a machine's row stops
// Code Goblins there, keeps it from starting again and unpairs it. Over his
// SSH the machine runs its own goblins leave, then the board drops it. A
// Linux server with no screen leaves as a Windows PC does.
func TestLeavingRunsGoblinsLeaveThereThenDropsTheMachine(t *testing.T) {
	for _, test := range []struct {
		system  string
		command string
	}{
		{"windows", "cmd /c goblins leave"},
		{"linux", "sh -lc 'goblins leave'"},
	} {
		t.Run(test.system, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := addedDesk(t, f, test.system)

			// Act
			said, err := leaveDesk(t, f, desk)

			// Assert
			if err != nil {
				t.Fatalf("Leave: %v", err)
			}
			if !slices.Contains(desk.commands, test.command) {
				t.Errorf("ran %q on the desk, want %q", desk.commands, test.command)
			}
			if _, err := os.Stat(filepath.Join(desk.dir, boardFile)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the desk still keeps the board it worked for: %v", err)
			}
			if listed := f.machines(t); len(listed) != 0 {
				t.Errorf("the board lists %+v, want the desk dropped", listed)
			}
			if !slices.ContainsFunc(said, func(line string) bool { return strings.HasPrefix(line, "desk: ") }) {
				t.Errorf("said %q, want the desk's own words on how it left", said)
			}
		})
	}
}

// A machine that cannot leave stays paired and listed, and the board says
// why and how to cut it off instead: his SSH refused or reached nothing, or
// goblins leave failed there.
func TestAMachineThatCannotLeaveStaysPaired(t *testing.T) {
	for _, test := range []struct {
		name    string
		refusal *execx.Result
		leave   string
		wantSay string
	}{
		{"no answer", &execx.Result{ExitCode: 255, Stderr: []byte("ssh: connect to host desk.tail.example.ts.net port 22: Connection timed out\r\n")}, "", "Connection timed out"},
		{"its leave failed", nil, "goblins leave: the supervisor did not stop: it did not answer\r\n", "the supervisor did not stop"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newFleet(t)
			desk := addedDesk(t, f, "windows")
			desk.refusal, desk.leaveFails = test.refusal, test.leave

			// Act
			_, err := leaveDesk(t, f, desk)

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.wantSay) || !strings.Contains(err.Error(), "goblins link remove desk") {
				t.Fatalf("Leave: %v, want it to say %q and how to cut the desk off instead", err, test.wantSay)
			}
			if listed := f.machines(t); len(listed) != 1 || listed[0].Name != "desk" {
				t.Errorf("the board lists %+v, want the desk still paired", listed)
			}
		})
	}
}

// A machine paired by a link left the board no address to reach it by: it
// leaves by its own goblins leave there, and nothing runs over SSH.
func TestAMachinePairedByALinkLeavesFromItsOwnTerminal(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := newStandIn(f, t, "windows", thisVersion, thisProgram)
	link, err := f.board.NewLink(boardOrigin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Join(context.Background(), desk.dir, link, machine(deskHost), f.caller); err != nil {
		t.Fatal(err)
	}

	// Act
	_, leaveErr := leaveDesk(t, f, desk)

	// Assert
	if leaveErr == nil || !strings.Contains(leaveErr.Error(), "run goblins leave on desk") {
		t.Fatalf("Leave: %v, want it to say to run goblins leave on the desk", leaveErr)
	}
	if len(desk.requests) != 0 {
		t.Errorf("made %d SSH calls, want none", len(desk.requests))
	}
	if listed := f.machines(t); len(listed) != 1 {
		t.Errorf("the board lists %+v, want the desk still paired", listed)
	}
}

// Only a paired machine leaves.
func TestLeavingAMachineThatIsNotPairedIsRefused(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := newStandIn(f, t, "windows", thisVersion, thisProgram)

	// Act
	_, err := leaveDesk(t, f, desk)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "no machine named") {
		t.Fatalf("Leave: %v, want it refused as not paired", err)
	}
	if len(desk.requests) != 0 {
		t.Errorf("made %d SSH calls, want none", len(desk.requests))
	}
}

// A home's own leave forgets the board it works for, so it beats no more,
// and a home that works for no board leaves as it is, so a leave the board
// did not finish can run again.
func TestAHomeLeavesTheBoardItWorksFor(t *testing.T) {
	// Arrange
	f := newFleet(t)
	desk := t.TempDir()
	link, err := f.board.NewLink(boardOrigin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Join(context.Background(), desk, link, machine(deskHost), f.caller); err != nil {
		t.Fatal(err)
	}

	// Act
	left, leaveErr := LeaveBoard(desk)
	beatErr := f.worker(desk, Reading{}).Beat(context.Background())
	again, againErr := LeaveBoard(desk)

	// Assert
	if leaveErr != nil || left != "home" {
		t.Fatalf("LeaveBoard = %q, %v; want it to leave home", left, leaveErr)
	}
	if beatErr != nil {
		t.Errorf("a beat after leaving: %v, want nothing done", beatErr)
	}
	if listed := f.machines(t); len(listed) != 1 || listed[0].State != "out_of_reach" {
		t.Errorf("the board lists %+v, want the desk never heard", listed)
	}
	if againErr != nil || again != "" {
		t.Errorf("leaving again = %q, %v; want no board and no error", again, againErr)
	}
}
