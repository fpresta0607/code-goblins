package host

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleetjob"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// fleetLifetime is the longest any process of a stand-in fleet lives, so a
// test that fails leaves nothing running for long.
const fleetLifetime = 2 * time.Minute

// fleetRoles are the stand-ins a stand-in fleet starts, each named for the
// file its pid is written to: a goblin's host and the harness in its
// terminal, a test the harness starts out of its terminal's job as Git Bash
// starts what it runs, the gate daemon the owner starts detached as
// no-mistakes starts its own, and an agent that daemon starts.
var fleetRoles = []string{"host", "harness", "test", "gate-daemon", "gate-agent"}

// fleetIdentity is a process of a stand-in fleet, by its pid and start, so
// a pid Windows gives another process is never taken for it.
type fleetIdentity struct {
	PID     int
	Started time.Time
}

// isRunning says whether the process still runs: one that ended is not,
// though a handle the test holds keeps it known by its pid.
func (identity fleetIdentity) isRunning() bool {
	started, isKnown := proc.StartTime(identity.PID)
	return isKnown && started.Equal(identity.Started) && running(identity.PID)
}

// fleetOwner is the supervisor of a stand-in fleet: it owns the fleet of the
// home at stateDir, says whether the fleet before ended with every process
// in it, launches a goblin's host, named for folder, whose harness starts a
// test, and starts a gate daemon that starts an agent. Told to release the
// fleet, it lets it go, as a supervisor that stops does.
func fleetOwner(stateDir, folder string) {
	fail := func(err error) {
		_ = os.WriteFile(filepath.Join(folder, "failure"), []byte(err.Error()), 0o600)
		os.Exit(9)
	}
	owner, err := fleetjob.Own(stateDir)
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "after-end"), []byte(strconv.FormatBool(owner.IsAfterEnd())), 0o600); err != nil {
		fail(err)
	}
	record, err := Launch(stateDir, []string{os.Args[0]}, hostEnvironment(), Spec{ID: "g" + filepath.Base(folder), Args: []string{os.Args[0], "fleet-harness", folder}, Cols: 80, Rows: 25})
	if err != nil {
		fail(err)
	}
	sayPID(folder, "host", record.HostPID)
	daemon := execx.Command(os.Args[0], "fleet-gate-daemon", folder)
	daemon.SysProcAttr.CreationFlags |= windows.CREATE_BREAKAWAY_FROM_JOB
	if err := daemon.Start(); err != nil {
		fail(err)
	}
	for deadline := time.Now().Add(fleetLifetime); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(folder, "release")); err == nil {
			if err := owner.Release(); err != nil {
				fail(err)
			}
			sayPID(folder, "released", os.Getpid())
			time.Sleep(fleetLifetime)
			return
		}
	}
}

// fleetHarness is the harness in the stand-in goblin's terminal: it starts a
// test that asks to break away from its terminal's job, as the MSYS runtime
// starts what Git Bash runs.
func fleetHarness(folder string) {
	sayPID(folder, "harness", os.Getpid())
	test := execx.Command(os.Args[0], "fleet-child", folder, "test")
	test.SysProcAttr.CreationFlags |= windows.CREATE_BREAKAWAY_FROM_JOB
	if err := test.Start(); err != nil {
		_ = os.WriteFile(filepath.Join(folder, "failure"), []byte(err.Error()), 0o600)
	}
	time.Sleep(fleetLifetime)
}

// fleetGateDaemon is the stand-in gate daemon: it starts an agent.
func fleetGateDaemon(folder string) {
	sayPID(folder, "gate-daemon", os.Getpid())
	if err := execx.Command(os.Args[0], "fleet-child", folder, "gate-agent").Start(); err != nil {
		_ = os.WriteFile(filepath.Join(folder, "failure"), []byte(err.Error()), 0o600)
	}
	time.Sleep(fleetLifetime)
}

// fleetChild says its pid under name and waits.
func fleetChild(folder, name string) {
	sayPID(folder, name, os.Getpid())
	time.Sleep(fleetLifetime)
}

// sayPID writes pid to the file named for name in folder, whole or not at
// all.
func sayPID(folder, name string, pid int) {
	path := filepath.Join(folder, name+".pid")
	if os.WriteFile(path+".part", []byte(strconv.Itoa(pid)), 0o600) == nil {
		_ = os.Rename(path+".part", path)
	}
}

// startFleet starts a stand-in fleet's owner for the home at stateDir, and
// waits for every stand-in it starts. Each is ended by its pid when the test
// ends.
func startFleet(t *testing.T, stateDir string) (owner *exec.Cmd, folder string, members map[string]fleetIdentity) {
	t.Helper()
	folder = t.TempDir()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	owner = execx.Command(os.Args[0], "fleet-owner", stateDir, folder)
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	members = map[string]fleetIdentity{}
	t.Cleanup(func() {
		for _, member := range members {
			if member.isRunning() {
				end(member.PID)
			}
		}
		end(owner.Process.Pid)
		_ = owner.Wait()
	})
	ownerStarted, _ := proc.StartTime(owner.Process.Pid)
	members["owner"] = fleetIdentity{PID: owner.Process.Pid, Started: ownerStarted}
	for deadline := time.Now().Add(time.Minute); len(members) <= len(fleetRoles); time.Sleep(20 * time.Millisecond) {
		if failure, err := os.ReadFile(filepath.Join(folder, "failure")); err == nil {
			t.Fatalf("the stand-in fleet failed: %s", failure)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the stand-in fleet started only %v within a minute", members)
		}
		for _, role := range fleetRoles {
			if _, isKnown := members[role]; isKnown {
				continue
			}
			data, err := os.ReadFile(filepath.Join(folder, role+".pid"))
			if err != nil {
				continue
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatalf("%s.pid holds %q", role, data)
			}
			started, isRunning := proc.StartTime(pid)
			if !isRunning {
				t.Fatalf("the stand-in %s, pid %d, ended at once", role, pid)
			}
			members[role] = fleetIdentity{PID: pid, Started: started}
		}
	}
	for role, member := range members {
		isMember, err := fleetjob.Contains(stateDir, member.PID)
		if err != nil || !isMember {
			t.Fatalf("the stand-in %s, pid %d, is not in the fleet's job (in it: %t, %v)", role, member.PID, isMember, err)
		}
	}
	return owner, folder, members
}

// startOutsider starts a process the fleet did not start, as the Overlord's
// own programs are, ended by its pid when the test ends.
func startOutsider(t *testing.T, stateDir string) fleetIdentity {
	t.Helper()
	outsider := execx.Command(os.Args[0], "sleep-child")
	if err := outsider.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		end(outsider.Process.Pid)
		_ = outsider.Wait()
	})
	started, _ := proc.StartTime(outsider.Process.Pid)
	if isMember, err := fleetjob.Contains(stateDir, outsider.Process.Pid); err != nil || isMember {
		t.Fatalf("the outsider is in the fleet's job (in it: %t, %v)", isMember, err)
	}
	return fleetIdentity{PID: outsider.Process.Pid, Started: started}
}

// awaitEnded fails the test unless every one of members, but those named in
// spared, has ended within a bound.
func awaitEnded(t *testing.T, members map[string]fleetIdentity, spared ...string) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		var left []string
		for role, member := range members {
			if member.isRunning() && !slices.Contains(spared, role) {
				left = append(left, fmt.Sprintf("%s (pid %d)", role, member.PID))
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("still running a minute after the fleet ended: %v", left)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The Overlord, 2026-12-01, after restarting the PC to get his memory back:
// ending the board in Task Manager must end every process the fleet started.
// Task Manager's End task ends a process with TerminateProcess, so the
// supervisor runs none of its own code as it ends: the fleet's job, whose one
// handle it held, ends the rest. Before the fleet had a job each goblin's
// host left the supervisor's, its harness's Git Bash children left the
// terminal's, and the gate daemon was started detached, so all of them
// outlived the board.
func TestEndingTheFleetsOwnerAsTaskManagerDoesEndsEveryProcessTheFleetStarted(t *testing.T) {
	// Arrange
	stateDir := filepath.Join(t.TempDir(), "state")
	owner, _, members := startFleet(t, stateDir)
	outsider := startOutsider(t, stateDir)

	// Act
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(owner.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	err = windows.TerminateProcess(handle, 1)
	windows.CloseHandle(handle)
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	awaitEnded(t, members)
	if !outsider.isRunning() {
		t.Fatal("the process the fleet did not start ended with the fleet")
	}
	if _, err := fleetjob.Contains(stateDir, outsider.PID); !errors.Is(err, fleetjob.ErrNoFleet) {
		t.Fatalf("the fleet's job is still there once its owner ended: %v", err)
	}
}

// The supervisor puts in its fleet each process under a goblin's host by the
// pid and start it read, so a process Windows gave that pid since, which the
// fleet did not start, is never put in it and ended with it.
func TestAProcessJoinsTheFleetOnlyWhenItStartedWhenItWasRead(t *testing.T) {
	// Arrange
	stateDir := filepath.Join(t.TempDir(), "state")
	startFleet(t, stateDir)
	outsider := startOutsider(t, stateDir)

	// Act
	lateErr := fleetjob.Join(stateDir, outsider.PID, outsider.Started.Add(-time.Second))
	isLateIn, lateInErr := fleetjob.Contains(stateDir, outsider.PID)
	err := fleetjob.Join(stateDir, outsider.PID, outsider.Started)
	isIn, inErr := fleetjob.Contains(stateDir, outsider.PID)

	// Assert
	if lateErr == nil || lateInErr != nil || isLateIn {
		t.Errorf("a process read as started a second earlier joined the fleet: %v (in it: %t, %v)", lateErr, isLateIn, lateInErr)
	}
	if err != nil || inErr != nil || !isIn {
		t.Errorf("the process that started when it was read did not join the fleet: %v (in it: %t, %v)", err, isIn, inErr)
	}
}

// A goblin a stopped supervisor left running stays in the job that
// supervisor held, which no later fleet can take in, so a quit ends it by its
// host's record: the host and what its harness runs. A host of the fleet
// that runs now, a process no host record names and a process the fleet did
// not start are left to the rest of the quit, or running. A host whose
// record cannot be read is named as one that may still run.
func TestAQuitEndsTheGoblinsAStoppedSupervisorLeftRunningByTheirRecords(t *testing.T) {
	// Arrange
	stateDir := filepath.Join(t.TempDir(), "state")
	owner, folder, stopped := startFleet(t, stateDir)
	releaseFleet(t, folder)
	end(owner.Process.Pid)
	_, _, running := startFleet(t, stateDir)
	outsider := startOutsider(t, stateDir)
	if err := os.WriteFile(filepath.Join(stateDir, "hosts", "unreadable.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act: the quit reads the hosts outside the fleet, then ends each.
	trees, left, err := OutsideFleet(stateDir)
	var ended []proc.Entry
	for _, tree := range trees {
		treeEnded, treeErr := proc.EndTree(tree)
		ended = append(ended, treeEnded...)
		err = errors.Join(err, treeErr)
	}

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || !strings.HasPrefix(left[0], "The goblin host unreadable may still run, since its record could not be read: ") {
		t.Errorf("the quit says it left %q, want the host whose record could not be read", left)
	}
	awaitEnded(t, stopped, "owner", "gate-daemon", "gate-agent")
	for _, role := range []string{"host", "harness", "test"} {
		if !slices.ContainsFunc(ended, func(process proc.Entry) bool { return process.PID == stopped[role].PID }) {
			t.Errorf("the stopped fleet's %s (pid %d) is not among those ended: %+v", role, stopped[role].PID, ended)
		}
	}
	for _, role := range []string{"gate-daemon", "gate-agent"} {
		if !stopped[role].isRunning() {
			t.Errorf("the stopped fleet's %s, which no host record names, ended", role)
		}
	}
	for role, member := range running {
		if !member.isRunning() {
			t.Errorf("the running fleet's %s (pid %d) ended", role, member.PID)
		}
	}
	if !outsider.isRunning() {
		t.Error("the process the fleet did not start ended")
	}
}

// releaseFleet tells the owner of the stand-in fleet in folder to let it go,
// as a supervisor that stops does, and waits until it has.
func releaseFleet(t *testing.T, folder string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(folder, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(folder, "released.pid")); err == nil {
			return
		}
		if failure, err := os.ReadFile(filepath.Join(folder, "failure")); err == nil {
			t.Fatalf("the stand-in fleet failed: %s", failure)
		}
		if time.Now().After(deadline) {
			t.Fatal("the stand-in owner did not let its fleet go within a minute")
		}
	}
}

// isAfterEnd is whether the owner of the stand-in fleet in folder found the
// fleet before had ended with every process in it.
func isAfterEnd(t *testing.T, folder string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(folder, "after-end"))
	if err != nil {
		t.Fatal(err)
	}
	isAfter, err := strconv.ParseBool(string(data))
	if err != nil {
		t.Fatal(err)
	}
	return isAfter
}

// A relaunch after the fleet ended with its owner, as Task Manager's End
// task ends it, finds that it ended, so the comeback brings back each
// goblin it ended. A stop lets the fleet go first, so a relaunch after it
// does not, and the goblins it left running run on. A forced stop lets the
// fleet go for the supervisor before it ends it, with the same outcome. A
// supervisor an update restarts takes the same fleet over, and the fleet
// runs on meanwhile: the update holds the fleet's job open while the
// supervisor it stopped, which let the fleet go, ends.
func TestARelaunchFindsWhetherTheFleetBeforeEndedAndAnUpdateKeepsTheOneThatRuns(t *testing.T) {
	for _, c := range []struct {
		name         string
		isReleased   bool
		isForced     bool
		isHeld       bool
		wantAfterEnd bool
	}{
		{name: "a relaunch after the fleet ended with its owner", wantAfterEnd: true},
		{name: "a relaunch after a stop let the fleet go", isReleased: true},
		{name: "a relaunch after a forced stop", isForced: true},
		{name: "an update's restart of the supervisor", isReleased: true, isHeld: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			stateDir := filepath.Join(t.TempDir(), "state")
			owner, folder, members := startFleet(t, stateDir)
			if isAfterEnd(t, folder) {
				t.Fatal("the first fleet of a home found a fleet before it that ended")
			}
			if c.isHeld {
				held, err := fleetjob.Hold(stateDir)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Close()
			}
			if c.isReleased {
				releaseFleet(t, folder)
			}
			var forcedStop *fleetjob.Held
			if c.isForced {
				held, err := fleetjob.Hold(stateDir)
				if err != nil {
					t.Fatal(err)
				}
				if err := held.Release(); err != nil {
					held.Close()
					t.Fatal(err)
				}
				forcedStop = held
			}
			isLeftRunning := c.isReleased || c.isForced

			// Act
			end(owner.Process.Pid)
			if forcedStop != nil {
				forcedStop.Close()
			}
			if !isLeftRunning {
				awaitEnded(t, members)
			}
			_, relaunched, _ := startFleet(t, stateDir)

			// Assert
			if got := isAfterEnd(t, relaunched); got != c.wantAfterEnd {
				t.Errorf("the relaunched fleet found the one before ended: %t, want %t", got, c.wantAfterEnd)
			}
			for role, member := range members {
				if role == "owner" || !isLeftRunning {
					continue
				}
				if !member.isRunning() {
					t.Errorf("the fleet's %s (pid %d) ended, want it left running", role, member.PID)
					continue
				}
				if !c.isHeld {
					continue
				}
				if isMember, err := fleetjob.Contains(stateDir, member.PID); err != nil || !isMember {
					t.Errorf("the fleet's %s (pid %d) is not in the fleet the update's supervisor took over (in it: %t, %v)", role, member.PID, isMember, err)
				}
			}
		})
	}
}
