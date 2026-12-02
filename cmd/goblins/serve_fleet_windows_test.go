package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
)

// newFleetHome is a scratch home whose goblins.exe is a stand-in build that
// serves as this build's supervisor does.
func newFleetHome(t *testing.T) (*updateHome, home.Home) {
	t.Helper()
	u := newUpdateHome(t, "candidate", "candidate")
	return u, home.Home{Root: u.root, State: u.state, Data: filepath.Join(u.root, "data")}
}

// serveWithFleet starts the home's supervisor, owning the home's fleet as
// goblins serve does, with the environment seams given, waits until it
// serves, and returns it with whether it found that the fleet before it had
// ended with every process in it.
func serveWithFleet(u *updateHome, seams ...string) (serveProcess, bool) {
	u.t.Helper()
	cmd := u.startWith(append([]string{serveFleetVariable + "=1"}, seams...), filepath.Join(u.bin, "goblins.exe"), "serve", "--listen", "127.0.0.1:0")
	board := serveProcess{pid: cmd.Process.Pid, start: u.started[cmd]}
	if record := u.awaitBoard(); record.PID != board.pid {
		u.t.Fatalf("the board record names pid %d, want the supervisor started, pid %d", record.PID, board.pid)
	}
	data, err := os.ReadFile(filepath.Join(u.state, fleetAfterEndFile+strconv.Itoa(board.pid)))
	if err != nil {
		u.t.Fatal(err)
	}
	isAfterEnd, err := strconv.ParseBool(string(data))
	if err != nil {
		u.t.Fatal(err)
	}
	return board, isAfterEnd
}

// fleetMember starts a process in the home's fleet, as a goblin's terminal
// runs in it, and ends it by its pid when the test ends.
func fleetMember(t *testing.T, stateDir string) serveProcess {
	t.Helper()
	member := hiddenLastingProgram(t)
	if err := fleetjob.Join(stateDir, member.pid, member.start); err != nil {
		t.Fatal(err)
	}
	return member
}

// hiddenLastingProgram starts a program with no window that runs for two
// minutes and does nothing else, and ends it by its pid when the test ends.
func hiddenLastingProgram(t *testing.T) serveProcess {
	t.Helper()
	program := execx.Command("ping", "-n", "120", "127.0.0.1")
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = program.Process.Kill(); _ = program.Wait() })
	started, isKnown := proc.StartTime(program.Process.Pid)
	if !isKnown {
		t.Fatalf("the start of pid %d could not be read", program.Process.Pid)
	}
	return serveProcess{pid: program.Process.Pid, start: started}
}

// endAsTaskManagerDoes ends process pid with TerminateProcess, as Task
// Manager's End task does, so it runs none of its own code as it ends, and
// waits until it has ended.
func endAsTaskManagerDoes(t *testing.T, pid int) {
	t.Helper()
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if err := windows.TerminateProcess(handle, 1); err != nil {
		t.Fatal(err)
	}
	if event, err := windows.WaitForSingleObject(handle, 60000); err != nil || event != windows.WAIT_OBJECT_0 {
		t.Fatalf("pid %d had not ended a minute after it was ended (%d, %v)", pid, event, err)
	}
}

// isFleetReleased reads the home's fleet record, which says whether the
// supervisor's fleet was let go to run on without it.
func isFleetReleased(t *testing.T, stateDir string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(stateDir, "fleet.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record fleetjob.Record
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	return record.IsReleased
}

// takeFleetName gives the name of the home's fleet's job to an event, so no
// job of that name can be made or opened, as when another program took it.
func takeFleetName(t *testing.T, stateDir string) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(fleetjob.Name(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	event, err := windows.CreateEvent(nil, 0, 0, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(event) })
}

// The Overlord, 2026-12-01: ending the board in Task Manager must end every
// process the fleet started. The supervisor owns the fleet (serveFleet), so
// ending it as Task Manager does ends what runs in the fleet, and the next
// supervisor finds that the fleet before it ended, which the comeback
// brings back. A supervisor asked to stop, as goblins stop asks it, lets the
// fleet go first, so what runs in it runs on, and the next supervisor finds
// no fleet that ended.
func TestTheFleetEndsWithItsSupervisorOnlyWhenItIsEndedRatherThanStopped(t *testing.T) {
	for _, c := range []struct {
		name      string
		isStopped bool
	}{
		{name: "ended as Task Manager ends it"},
		{name: "stopped as goblins stop stops it", isStopped: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			u, h := newFleetHome(t)
			board, isFirstAfterEnd := serveWithFleet(u)
			if isFirstAfterEnd {
				t.Fatal("the first fleet of a home found one before it that ended")
			}
			member := fleetMember(t, h.State)

			// Act
			if c.isStopped {
				if err := supervisor.RequestStop(h.State, board.pid); err != nil {
					t.Fatal(err)
				}
				if !awaitExit(board, 30*time.Second) {
					t.Fatal("the supervisor did not stop when asked")
				}
			} else {
				endAsTaskManagerDoes(t, board.pid)
			}
			isMemberEnded := awaitExit(member, 5*time.Second)
			_, isAfterEnd := serveWithFleet(u)

			// Assert
			if isMemberEnded == c.isStopped {
				t.Errorf("the fleet's member ended: %t, want %t", isMemberEnded, !c.isStopped)
			}
			if isAfterEnd == c.isStopped {
				t.Errorf("the next supervisor found the fleet before it ended: %t, want %t", isAfterEnd, !c.isStopped)
			}
		})
	}
}

// A goblin's host an earlier build started runs outside the fleet, and so
// does what its terminal ran in the background. The supervisor puts each
// running host in its fleet as it starts, by the host's record, with every
// process under it, so the end of the board ends them too. A process that
// started after the record, as one Windows gave the pid of a host that
// ended does, is no host of the fleet's and stays out.
func TestTheSupervisorPutsEachRecordedHostAndWhatItStartedInItsFleet(t *testing.T) {
	// Arrange
	u, h := newFleetHome(t)
	terminalHost := hiddenLastingProgram(t)
	background := backgroundOf(t, terminalHost.pid)
	reused := hiddenLastingProgram(t)
	writeHostRecord(t, h.State, host.Record{ID: "adopted", HostPID: terminalHost.pid, Started: terminalHost.start.Add(time.Second)})
	writeHostRecord(t, h.State, host.Record{ID: "reused", HostPID: reused.pid, Started: reused.start.Add(-time.Minute)})

	// Act
	serveWithFleet(u)

	// Assert
	for name, pid := range map[string]int{"the host": terminalHost.pid, "what its terminal ran": background.pid} {
		if isMember, err := fleetjob.Contains(h.State, pid); err != nil || !isMember {
			t.Errorf("%s (pid %d) is not in the fleet (in it: %t, %v)", name, pid, isMember, err)
		}
	}
	if isMember, err := fleetjob.Contains(h.State, reused.pid); err != nil || isMember {
		t.Errorf("a process that started after the host record naming its pid is in the fleet (in it: %t, %v)", isMember, err)
	}
}

// backgroundOf starts a program with no window that runs for two minutes
// under the stand-in host pid, as its terminal runs one in the background,
// and ends it by its pid when the test ends.
func backgroundOf(t *testing.T, pid int) serveProcess {
	t.Helper()
	parent, err := windows.OpenProcess(windows.PROCESS_CREATE_PROCESS|windows.PROCESS_DUP_HANDLE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(parent)
	program := execx.Command("ping", "-n", "120", "127.0.0.1")
	program.SysProcAttr.ParentProcess = syscall.Handle(parent)
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = program.Process.Kill(); _ = program.Wait() })
	started, isKnown := proc.StartTime(program.Process.Pid)
	if !isKnown {
		t.Fatalf("the start of pid %d could not be read", program.Process.Pid)
	}
	return serveProcess{pid: program.Process.Pid, start: started}
}

// writeHostRecord writes the record a goblin's host keeps of itself, as a
// host an earlier build started left it.
func writeHostRecord(t *testing.T, stateDir string, record host.Record) {
	t.Helper()
	record.Pipe, record.Token = `\\.\pipe\goblins-test-`+record.ID, "token"
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stateDir, "hosts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "hosts", record.ID+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// goblins stop --force ends the supervisor and leaves its fleet running, as
// a stop does: it lets the fleet go before it ends the supervisor's tree. A
// tree only part of which could be ended can still have ended the
// supervisor, whose fleet then runs on: it is never set to end again with a
// supervisor that no longer runs, which would end every goblin as the
// forced stop lets go of it. A supervisor that could not be ended keeps its
// fleet, which ends with it again.
func TestGoblinsStopForceLeavesTheFleetRunning(t *testing.T) {
	for _, c := range []struct {
		name              string
		isSupervisorEnded bool
		killErr           error
		wantExit          int
		wantSaid          string
	}{
		{name: "its whole tree ended", isSupervisorEnded: true, wantSaid: "was ended."},
		{name: "the supervisor ended but not everything it ran", isSupervisorEnded: true, killErr: errors.New("taskkill exited with code 128"), wantExit: 1, wantSaid: "was ended and its fleet runs on, but not everything it ran could be ended"},
		{name: "the supervisor could not be ended", killErr: errors.New("access is denied"), wantExit: 1, wantSaid: "could not be ended"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			u, h := newFleetHome(t)
			board, _ := serveWithFleet(u)
			member := fleetMember(t, h.State)
			var killed []int
			runtime := commandRuntime{
				resolveHome: func() (home.Home, error) { return h, nil },
				killTree: func(pid int) error {
					killed = append(killed, pid)
					if c.isSupervisorEnded {
						endAsTaskManagerDoes(t, pid)
					}
					return c.killErr
				},
			}
			var stdout, stderr bytes.Buffer

			// Act
			exit := runStop([]string{"--force"}, &stdout, &stderr, runtime)

			// Assert
			said := stdout.String() + stderr.String()
			if exit != c.wantExit || len(killed) != 1 || killed[0] != board.pid || !strings.Contains(said, c.wantSaid) {
				t.Fatalf("exit=%d killed=%v said %q, want exit %d, pid %d ended and %q said", exit, killed, said, c.wantExit, board.pid, c.wantSaid)
			}
			if got := isFleetReleased(t, h.State); got != c.isSupervisorEnded {
				t.Errorf("the fleet record says it was let go: %t, want %t", got, c.isSupervisorEnded)
			}
			if c.isSupervisorEnded {
				if awaitExit(member, 5*time.Second) {
					t.Error("the fleet's member ended with the supervisor, want it left running")
				}
				if _, err := readBoardRecord(h.State); err == nil {
					t.Error("the ended supervisor's board record was kept")
				}
				return
			}
			endAsTaskManagerDoes(t, board.pid)
			if !awaitExit(member, 20*time.Second) {
				t.Error("the fleet did not end with the supervisor that kept it")
			}
		})
	}
}

// A supervisor whose fleet cannot be held is left running by a forced stop,
// which says why, rather than ended with every goblin in its fleet.
func TestGoblinsStopForceLeavesASupervisorWhoseFleetCannotBeHeldRunning(t *testing.T) {
	// Arrange
	u, h := newFleetHome(t)
	takeFleetName(t, h.State)
	board, _ := serveWithFleet(u)
	var killed []int
	runtime := commandRuntime{
		resolveHome: func() (home.Home, error) { return h, nil },
		killTree: func(pid int) error {
			killed = append(killed, pid)
			return nil
		},
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := runStop([]string{"--force"}, &stdout, &stderr, runtime)

	// Assert
	if exit != 1 || len(killed) != 0 || !strings.Contains(stderr.String(), "was left running, since its fleet could not be held") {
		t.Fatalf("exit=%d killed=%v stderr=%q, want the supervisor left running and why", exit, killed, stderr.String())
	}
	if !processIs(board) {
		t.Error("the supervisor whose fleet could not be held was ended")
	}
}

// An update asks the supervisor to stop and holds its fleet across the
// restart, so the supervisor it starts takes the same fleet over. A
// supervisor that does not stop is ended only once its fleet is let go, so
// what runs in the fleet runs on, held in it by the update.
func TestAnUpdateEndsASupervisorThatDoesNotStopOnceItsFleetIsLetGo(t *testing.T) {
	// Arrange
	defer func(wait time.Duration) { updateStopWait = wait }(updateStopWait)
	updateStopWait = 2 * time.Second
	u, h := newFleetHome(t)
	board, _ := serveWithFleet(u, "GOBLINS_TEST_SERVE_DEAF=1")
	member := fleetMember(t, h.State)
	t.Cleanup(func() {
		if fleetHeld != nil {
			fleetHeld.Close()
			fleetHeld = nil
		}
	})

	// Act
	err := endSupervisor(h, board)

	// Assert
	if err != nil {
		t.Fatalf("endSupervisor: %v", err)
	}
	if processIs(board) {
		t.Error("the supervisor that did not stop still runs")
	}
	if awaitExit(member, 5*time.Second) {
		t.Error("the fleet's member ended with the supervisor, want it left running")
	}
	if !isFleetReleased(t, h.State) {
		t.Error("the fleet record does not say the fleet was let go")
	}
	if isMember, err := fleetjob.Contains(h.State, member.pid); err != nil || !isMember {
		t.Errorf("the fleet the update holds no longer holds its member (in it: %t, %v)", isMember, err)
	}
}

// An update leaves a supervisor that does not stop running when it cannot
// hold its fleet, and says why, since ending it would end every goblin.
func TestAnUpdateLeavesASupervisorWhoseFleetCannotBeHeldRunning(t *testing.T) {
	// Arrange
	defer func(wait time.Duration) { updateStopWait = wait }(updateStopWait)
	updateStopWait = 2 * time.Second
	u, h := newFleetHome(t)
	takeFleetName(t, h.State)
	board, _ := serveWithFleet(u, "GOBLINS_TEST_SERVE_DEAF=1")

	// Act
	err := endSupervisor(h, board)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "was left running, since ending it would end every goblin") {
		t.Fatalf("endSupervisor: %v, want the supervisor left running and why", err)
	}
	if !processIs(board) {
		t.Error("the supervisor whose fleet could not be held was ended")
	}
}

// A quit stops a WSL distribution only the fleet's wsl.exe ran in, so each
// wsl.exe is read for the distribution it runs a command or shell in. An
// option it does not read, as one that manages WSL, leaves every distribution.
func TestWSLDistributionIsTheOneAWSLCommandRunsIn(t *testing.T) {
	for _, c := range []struct {
		name             string
		arguments        []string
		named            string
		isInDistribution bool
		isUnreadable     bool
	}{
		{name: "a shell in the default", arguments: []string{"wsl.exe"}, isInDistribution: true},
		{name: "a command in the default", arguments: []string{"wsl.exe", "bash", "-c", "make"}, isInDistribution: true},
		{name: "a command after --", arguments: []string{"wsl.exe", "--", "make", "-d", "Other"}, isInDistribution: true},
		{name: "a command after --exec", arguments: []string{"wsl.exe", "--exec", "make"}, isInDistribution: true},
		{name: "a named distribution", arguments: []string{"wsl.exe", "-d", "Debian", "--", "make"}, named: "Debian", isInDistribution: true},
		{name: "a distribution named in full", arguments: []string{"C:\\Windows\\System32\\wsl.exe", "--distribution", "Debian"}, named: "Debian", isInDistribution: true},
		{name: "a user and a folder before the distribution", arguments: []string{"wsl.exe", "-u", "root", "--cd", "/work", "-d", "Debian", "make"}, named: "Debian", isInDistribution: true},
		{name: "a user in the default", arguments: []string{"wsl.exe", "--user", "root", "make"}, isInDistribution: true},
		{name: "a list", arguments: []string{"wsl.exe", "--list", "--verbose"}, isUnreadable: true},
		{name: "a distribution named by its id", arguments: []string{"wsl.exe", "--distribution-id", "{0b5c2c3e}"}, isUnreadable: true},
		{name: "a distribution option with no name", arguments: []string{"wsl.exe", "-d"}, isUnreadable: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Act
			named, isInDistribution, err := wslDistribution(c.arguments)

			// Assert
			if named != c.named || isInDistribution != c.isInDistribution || (err != nil) != c.isUnreadable {
				t.Errorf("wslDistribution(%q) = %q, %t, %v, want %q, %t, unreadable %t", c.arguments, named, isInDistribution, err, c.named, c.isInDistribution, c.isUnreadable)
			}
		})
	}
}
