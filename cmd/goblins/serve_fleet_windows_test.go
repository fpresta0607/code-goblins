package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/gatehome"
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
// wsl.exe is read for the distribution it runs a command or shell in, ""
// for the default one. A ~ first, which wsl.exe reads as start in the home
// folder, is read past. An option it does not read, as one that manages WSL,
// leaves every distribution.
func TestWSLDistributionIsTheOneAWSLCommandRunsIn(t *testing.T) {
	for _, c := range []struct {
		name         string
		arguments    []string
		named        string
		isUnreadable bool
	}{
		{name: "a shell in the default", arguments: []string{"wsl.exe"}},
		{name: "a command in the default", arguments: []string{"wsl.exe", "bash", "-c", "make"}},
		{name: "a command after --", arguments: []string{"wsl.exe", "--", "make", "-d", "Other"}},
		{name: "a command after --exec", arguments: []string{"wsl.exe", "--exec", "make"}},
		{name: "a named distribution", arguments: []string{"wsl.exe", "-d", "Debian", "--", "make"}, named: "Debian"},
		{name: "a distribution named in full", arguments: []string{"C:\\Windows\\System32\\wsl.exe", "--distribution", "Debian"}, named: "Debian"},
		{name: "a user and a folder before the distribution", arguments: []string{"wsl.exe", "-u", "root", "--cd", "/work", "-d", "Debian", "make"}, named: "Debian"},
		{name: "a user in the default", arguments: []string{"wsl.exe", "--user", "root", "make"}},
		{name: "the home folder in a named distribution", arguments: []string{"wsl.exe", "~", "-d", "Debian"}, named: "Debian"},
		{name: "the home folder in the default", arguments: []string{"wsl.exe", "~"}},
		{name: "a list", arguments: []string{"wsl.exe", "--list", "--verbose"}, isUnreadable: true},
		{name: "a distribution named by its id", arguments: []string{"wsl.exe", "--distribution-id", "{0b5c2c3e}"}, isUnreadable: true},
		{name: "a distribution option with no name", arguments: []string{"wsl.exe", "-d"}, isUnreadable: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Act
			named, err := wslDistribution(c.arguments)

			// Assert
			if named != c.named || (err != nil) != c.isUnreadable {
				t.Errorf("wslDistribution(%q) = %q, %v, want %q, unreadable %t", c.arguments, named, err, c.named, c.isUnreadable)
			}
		})
	}
}

// ubuntuPackage is the package family the Microsoft Store's Ubuntu installs
// from, which its launcher, ubuntu.exe, runs from.
const ubuntuPackage = "CanonicalGroupLimited.Ubuntu_79rhkp1fndgsc"

// standInWSL is WSL on a machine the test plays: running is every process
// that runs, each wsl.exe started with what wslArguments names for its pid,
// each program running from the package wslPackages names for its pid, and
// three distributions, Ubuntu the default, installed from ubuntuPackage,
// Debian and docker-desktop from none. Its runner records each wsl
// --terminate and runs none, and a distributions read that fails stands in
// for WSL's record that cannot be read.
func standInWSL(running []proc.Entry, isUnrecorded bool, runner *gateDaemonRunner) wslMachine {
	wslArguments := map[int][]string{
		201: {"wsl.exe", "-d", "Debian", "--", "make"},
		202: {"wsl.exe", "bash", "-c", "make"},
		203: {"wsl.exe", "-d", "docker-desktop"},
		301: {"wsl.exe", "~", "-d", "Debian"},
		401: {"wsl.exe", "-d", "Debian"},
	}
	wslPackages := map[int]string{402: ubuntuPackage}
	return wslMachine{
		processes: func() ([]proc.Entry, error) { return running, nil },
		arguments: func(pid int) ([]string, error) {
			if arguments, isRead := wslArguments[pid]; isRead {
				return arguments, nil
			}
			return nil, errors.New("access is denied")
		},
		packageOf: func(pid int) (string, error) { return wslPackages[pid], nil },
		distributions: func() (wslDistributions, error) {
			if isUnrecorded {
				return wslDistributions{}, errors.New("the system cannot find the file specified")
			}
			return wslDistributions{defaultName: "Ubuntu", packages: map[string]string{"ubuntu": ubuntuPackage, "debian": "", "docker-desktop": ""}}, nil
		},
		commands: runner,
	}
}

// A quit stops each WSL distribution only the fleet's programs run in, since
// ending a wsl.exe leaves its build inside running: one a wsl.exe in the
// fleet's job runs in, or one a goblin a stopped supervisor left running
// runs in, which the quit ends by its host's record. It leaves one a program
// of the Overlord's own uses, a wsl.exe of his or the distribution's own
// launcher opened from the Start menu, which starts no wsl.exe, and Docker
// Desktop's, and it stops none when what a wsl.exe runs in or WSL's record of
// its distributions cannot be read.
func TestAQuitStopsOnlyTheWSLDistributionsTheFleetAloneUses(t *testing.T) {
	supervisorProcess := proc.Entry{PID: 100, ExeBase: "goblins.exe"}
	fleetDebian := proc.Entry{PID: 201, ParentPID: 100, ExeBase: "wsl.exe"}
	fleetUbuntu := proc.Entry{PID: 202, ParentPID: 100, ExeBase: "wsl.exe"}
	fleetDocker := proc.Entry{PID: 203, ParentPID: 100, ExeBase: "wsl.exe"}
	leftHost := proc.Entry{PID: 300, ExeBase: "goblins.exe"}
	leftDebian := proc.Entry{PID: 301, ParentPID: 300, ExeBase: "wsl.exe"}
	hisDebian := proc.Entry{PID: 401, ExeBase: "wsl.exe"}
	hisUbuntu := proc.Entry{PID: 402, ExeBase: "ubuntu.exe"}
	unreadWSL := proc.Entry{PID: 403, ExeBase: "wsl.exe"}
	leftTree := [][]proc.ServiceProcess{{{PID: leftHost.PID, ExeBase: leftHost.ExeBase}, {PID: leftDebian.PID, ParentPID: leftHost.PID, ExeBase: leftDebian.ExeBase}}}
	for _, c := range []struct {
		name         string
		members      []proc.Entry
		outside      [][]proc.ServiceProcess
		others       []proc.Entry
		isUnrecorded bool
		wantStopped  []string
		wantSaid     []string
	}{
		{name: "a distribution only the fleet runs in", members: []proc.Entry{supervisorProcess, fleetDebian}, wantStopped: []string{"Debian"}, wantSaid: []string{"Stopped the WSL distribution Debian, which only the fleet's programs used."}},
		{name: "a distribution a wsl.exe of his runs in too", members: []proc.Entry{supervisorProcess, fleetDebian}, others: []proc.Entry{hisDebian}, wantSaid: []string{"The WSL distribution Debian was left running, since a program outside Code Goblins runs in it too."}},
		{name: "a distribution only a goblin a stopped supervisor left runs in", members: []proc.Entry{supervisorProcess}, outside: leftTree, wantStopped: []string{"Debian"}, wantSaid: []string{"Stopped the WSL distribution Debian, which only the fleet's programs used."}},
		{name: "a distribution the fleet and a goblin a stopped supervisor left run in", members: []proc.Entry{supervisorProcess, fleetDebian}, outside: leftTree, wantStopped: []string{"Debian"}, wantSaid: []string{"Stopped the WSL distribution Debian, which only the fleet's programs used."}},
		{name: "the default distribution with his launcher of it open", members: []proc.Entry{supervisorProcess, fleetUbuntu}, others: []proc.Entry{hisUbuntu}, wantSaid: []string{"The WSL distribution Ubuntu was left running, since a program outside Code Goblins runs from the package it was installed from, as its own launcher does."}},
		{name: "the default distribution with no launcher of it open", members: []proc.Entry{supervisorProcess, fleetUbuntu}, wantStopped: []string{"Ubuntu"}, wantSaid: []string{"Stopped the WSL distribution Ubuntu, which only the fleet's programs used."}},
		{name: "Docker Desktop's", members: []proc.Entry{supervisorProcess, fleetDocker}},
		{name: "a wsl.exe whose command line cannot be read", members: []proc.Entry{supervisorProcess, fleetDebian}, others: []proc.Entry{unreadWSL}, wantSaid: []string{"Every WSL distribution was left running, since what wsl.exe (pid 403) runs in could not be read: access is denied."}},
		{name: "WSL's record that cannot be read", members: []proc.Entry{supervisorProcess, fleetDebian}, isUnrecorded: true, wantSaid: []string{"Every WSL distribution was left running, since WSL's record of its distributions could not be read: the system cannot find the file specified."}},
		{name: "no wsl.exe in the fleet", members: []proc.Entry{supervisorProcess}, others: []proc.Entry{hisDebian, unreadWSL}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			running := slices.Concat(c.members, c.others)
			for _, tree := range c.outside {
				for _, process := range tree {
					running = append(running, proc.Entry{PID: process.PID, ParentPID: process.ParentPID, ExeBase: process.ExeBase})
				}
			}
			runner := &gateDaemonRunner{}

			// Act
			said := endFleetWSL(context.Background(), c.members, c.outside, standInWSL(running, c.isUnrecorded, runner))

			// Assert
			var stopped []string
			for _, request := range runner.requests {
				if request.Name != "wsl.exe" || len(request.Args) != 2 || request.Args[0] != "--terminate" {
					t.Fatalf("the quit ran %s %q, want only wsl --terminate", request.Name, request.Args)
				}
				stopped = append(stopped, request.Args[1])
			}
			if !slices.Equal(stopped, c.wantStopped) {
				t.Errorf("the quit stopped %q, want %q", stopped, c.wantStopped)
			}
			if !slices.Equal(said, c.wantSaid) {
				t.Errorf("the quit said %q, want %q", said, c.wantSaid)
			}
		})
	}
}

// A quit ends the gate daemon by the pid its home records, with every agent
// under it, only while the process with that pid started before the pid was
// recorded: one that started later took the pid of a daemon that ended, and
// is another program, which the quit leaves running. A pid file that names
// no process leaves the daemon running, and says so. A move of the gate's
// home stops and starts the daemon itself, so the quit leaves it to the
// move, and a daemon in the fleet's job ends with the rest of the job. The
// gate's home here is the test's own, so no gate daemon of this machine is
// read or ended.
func TestAQuitEndsTheGateDaemonOnlyWhileItsRecordedPidIsTheDaemons(t *testing.T) {
	for _, c := range []struct {
		name        string
		isLater     bool
		isUnnamed   bool
		isMoving    bool
		isInFleet   bool
		wantEnded   bool
		wantSaidFor func(pid int) string
	}{
		{name: "a daemon that started before its pid was recorded", wantEnded: true, wantSaidFor: func(int) string { return "" }},
		{name: "a program that started after the pid was recorded", isLater: true, wantSaidFor: func(pid int) string {
			return fmt.Sprintf("The gate daemon was left alone, since the process with its recorded pid %d started after the pid was recorded, so it is another program.", pid)
		}},
		{name: "a pid file that names no process", isUnnamed: true, wantSaidFor: func(int) string {
			return "The gate daemon was left running, since its pid file could not be read: pipeline: the gate daemon's pid file names no process."
		}},
		{name: "a daemon a move of the gate's home holds", isMoving: true, wantSaidFor: func(int) string {
			return "The gate's home is moving, so the quit left the gate daemon running for the move."
		}},
		{name: "a daemon in the fleet's job", isInFleet: true, wantSaidFor: func(int) string { return "" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			gateRoot := t.TempDir()
			t.Setenv(gatehome.Variable, gateRoot)
			h := testHome(t)
			if c.isMoving {
				holdGateMove(t, h.State)
			}
			if c.isInFleet {
				ownFleet(t, h.State)
			}
			daemon := hiddenLastingProgram(t)
			agent := backgroundOf(t, daemon.pid)
			pidFile := filepath.Join(gateRoot, "daemon.pid")
			record := fmt.Sprintf(`{"pid":%d}`, daemon.pid)
			if c.isUnnamed {
				record = `{"pid":0}`
			}
			if err := os.WriteFile(pidFile, []byte(record), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.isLater {
				recorded := daemon.start.Add(-time.Minute)
				if err := os.Chtimes(pidFile, recorded, recorded); err != nil {
					t.Fatal(err)
				}
			}

			// Act
			ended, said := endGateDaemon(context.Background(), h)

			// Assert
			if want := c.wantSaidFor(daemon.pid); said != want {
				t.Errorf("the quit said %q, want %q", said, want)
			}
			for name, process := range map[string]serveProcess{"the daemon": daemon, "its agent": agent} {
				isAmongEnded := slices.ContainsFunc(ended, func(entry proc.Entry) bool { return entry.PID == process.pid })
				isEnded := !processIs(process)
				if c.wantEnded {
					isEnded = awaitExit(process, 30*time.Second)
				}
				if isEnded != c.wantEnded || isAmongEnded != c.wantEnded {
					t.Errorf("%s (pid %d) ended: %t, among those ended: %t, want %t", name, process.pid, isEnded, isAmongEnded, c.wantEnded)
				}
			}
		})
	}
}

// holdGateMove holds the lock a move of the gate's home holds for its whole
// run, as a move under way does, until the test ends.
func holdGateMove(t *testing.T, stateDir string) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(filepath.Join(stateDir, gateHomeMoveLock), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	if err := windows.LockFileEx(windows.Handle(held.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped)); err != nil {
		t.Fatal(err)
	}
}

// ownFleet makes this test's process the owner of the fleet of the home at
// stateDir, as goblins serve makes its supervisor, so each process the test
// starts after it runs in the fleet's job. The fleet is let go when the test
// ends, so what the test started never ends with it.
func ownFleet(t *testing.T, stateDir string) *fleetjob.Owner {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	owner, err := fleetjob.Own(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Release(); err != nil {
			t.Errorf("the test's fleet could not be let go: %v", err)
		}
	})
	return owner
}

// The Overlord, 2026-12-01: a quit ends every process the fleet started. A
// quit ends what runs in the fleet's job, and a goblin a stopped supervisor
// left running, which no later fleet can take in, by its host's record with
// every process under it: the WSL distribution that goblin's wsl.exe runs a
// build in stops too, and the quit names a host whose record it could not
// read as one that may still run. The goblin's wsl.exe is a stand-in the
// machine's process list names wsl.exe, since a stand-in may not be a file
// named for a Windows program (standin.IsWindowsProgram). The runner records
// each wsl --terminate and runs none, and the gate's home is the test's own.
func TestAQuitEndsTheFleetAndTheGoblinsAStoppedSupervisorLeftRunning(t *testing.T) {
	// Arrange
	t.Setenv(gatehome.Variable, t.TempDir())
	h := testHome(t)
	leftJob, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(leftJob) })
	leftHost := hiddenLastingProgram(t)
	inJob(t, leftJob, leftHost.pid)
	leftWSL := backgroundOf(t, leftHost.pid)
	writeHostRecord(t, h.State, host.Record{ID: "left", HostPID: leftHost.pid, Started: leftHost.start.Add(time.Second)})
	if err := os.WriteFile(filepath.Join(h.State, "hosts", "broken.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	owner := ownFleet(t, h.State)
	member := hiddenLastingProgram(t)
	if isMember, err := fleetjob.Contains(h.State, member.pid); err != nil || !isMember {
		t.Fatalf("the stand-in member is not in the fleet's job (in it: %t, %v)", isMember, err)
	}
	if err := fleetjob.Join(h.State, leftHost.pid, leftHost.start); err == nil {
		t.Fatal("the goblin a stopped supervisor left joined the fleet, want it held in that supervisor's job")
	}
	isStandIn := map[int]bool{os.Getpid(): true, member.pid: true, leftHost.pid: true, leftWSL.pid: true}
	runner := &gateDaemonRunner{}
	machine := wslMachine{
		processes: func() ([]proc.Entry, error) {
			running, err := proc.Processes()
			running = slices.DeleteFunc(running, func(process proc.Entry) bool { return !isStandIn[process.PID] })
			for index := range running {
				if running[index].PID == leftWSL.pid {
					running[index].ExeBase = "wsl.exe"
				}
			}
			return running, err
		},
		arguments: func(pid int) ([]string, error) {
			if pid != leftWSL.pid {
				return nil, errors.New("access is denied")
			}
			return []string{"wsl.exe", "-d", "Debian", "--", "make"}, nil
		},
		packageOf: func(int) (string, error) { return "", nil },
		distributions: func() (wslDistributions, error) {
			return wslDistributions{packages: map[string]string{"debian": ""}}, nil
		},
		commands: runner,
	}

	// Act
	end, err := endFleet(context.Background(), h, owner, machine)

	// Assert
	if err != nil {
		t.Fatalf("endFleet: %v", err)
	}
	if len(runner.requests) != 1 || runner.requests[0].Name != "wsl.exe" || !slices.Equal(runner.requests[0].Args, []string{"--terminate", "Debian"}) {
		t.Errorf("the quit ran %+v, want wsl --terminate Debian alone", runner.requests)
	}
	if !slices.Contains(end.Left, "Stopped the WSL distribution Debian, which only the fleet's programs used.") {
		t.Errorf("the quit says it left %q, want it to say it stopped Debian", end.Left)
	}
	if !slices.ContainsFunc(end.Left, func(line string) bool {
		return strings.HasPrefix(line, "The goblin host broken may still run, since its record could not be read: ")
	}) {
		t.Errorf("the quit says it left %q, want the host whose record could not be read", end.Left)
	}
	for name, process := range map[string]serveProcess{"the fleet's member": member, "the left goblin's host": leftHost, "its wsl.exe": leftWSL} {
		if !slices.ContainsFunc(end.Ended, func(entry proc.Entry) bool { return entry.PID == process.pid }) {
			t.Errorf("%s (pid %d) is not among those ended: %+v", name, process.pid, end.Ended)
		}
		if !awaitExit(process, 30*time.Second) {
			t.Errorf("%s (pid %d) still runs after the quit", name, process.pid)
		}
	}
}

// inJob puts process pid in job, as a supervisor that stopped held its
// goblins in a job of its own.
func inJob(t *testing.T, job windows.Handle, pid int) {
	t.Helper()
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		t.Fatal(err)
	}
}

// A serve leaves its fleet running as it ends only while its supervisor never
// ran. Once the supervisor runs, it alone lets the fleet go as it stops
// (supervisor.Options.LeaveFleet), and one a quit ended keeps it, so the
// fleet ends with the serve and the next supervisor finds it ended. The
// supervisor here is given no LeaveFleet, as one a quit ended leaves nothing.
func TestServeLeavesItsFleetToItsSupervisorOnceItRuns(t *testing.T) {
	for _, c := range []struct {
		name         string
		isStarted    bool
		wantReleased bool
	}{
		{name: "a supervisor that did not start", wantReleased: true},
		{name: "a supervisor that kept the fleet as it ended", isStarted: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			h := testHome(t)
			runtime := testCommandRuntimeForHome(h)
			runtime.startSupervisor = func(ctx context.Context, h home.Home, _ supervisor.Options) (*supervisor.Service, error) {
				if !c.isStarted {
					return nil, errors.New("stop before serving")
				}
				s, err := supervisor.Start(ctx, h, supervisor.Options{HoldsWatchLock: true, Example: true})
				if err != nil {
					return nil, err
				}
				if err := supervisor.RequestStop(h.State, os.Getpid()); err != nil {
					s.Close()
					return nil, err
				}
				return s, nil
			}
			t.Cleanup(func() {
				if held, err := fleetjob.Hold(h.State); err == nil {
					_ = held.Release()
					held.Close()
				}
			})
			var stdout, stderr bytes.Buffer

			// Act
			runServe([]string{"--listen", "127.0.0.1:0"}, &stdout, &stderr, runtime)

			// Assert
			if got := isFleetReleased(t, h.State); got != c.wantReleased {
				t.Errorf("the fleet record says serve let the fleet go: %t, want %t (%s)", got, c.wantReleased, stderr.String())
			}
		})
	}
}
