package proc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestAncestryIncludesSelfAndParent(t *testing.T) {
	entries, err := Ancestry(os.Getpid(), 16)
	if err != nil {
		t.Fatalf("Ancestry: %v", err)
	}
	if len(entries) < 1 || entries[0].PID != os.Getpid() {
		t.Fatalf("first entry must be self, got %+v", entries)
	}
	if entries[0].ExeBase == "" || entries[0].Start.IsZero() {
		t.Errorf("self entry incomplete: %+v", entries[0])
	}
	if len(entries) >= 2 && entries[1].PID != entries[0].ParentPID {
		t.Errorf("chain broken: %+v", entries[:2])
	}
}

func TestFindAncestorFindsSelfByName(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	base := baseNoExe(self)
	e, ok := FindAncestor(os.Getpid(), 16, base)
	if !ok || e.PID != os.Getpid() {
		t.Errorf("FindAncestor(%q) = %+v %v, want self", base, e, ok)
	}
}

func TestFindAncestorMissReturnsFalse(t *testing.T) {
	if _, ok := FindAncestor(os.Getpid(), 16, "no-such-process-name-xyz"); ok {
		t.Error("found an ancestor that cannot exist")
	}
}

func TestAncestryOfChildProcessSeesUs(t *testing.T) {
	cmd := exec.Command("ping", "-n", "3", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()
	entries, err := Ancestry(cmd.Process.Pid, 16)
	if err != nil {
		t.Fatalf("Ancestry(child): %v", err)
	}
	found := false
	for _, e := range entries {
		if e.PID == os.Getpid() {
			found = true
		}
	}
	if !found {
		t.Errorf("test process missing from child ancestry: %+v", entries)
	}
}

// Processes gives each process the start Identify proves it by, so an entry
// can go straight to Identify. Left zero, every process was refused.
func TestProcessesGivesEachProcessTheStartIdentifyProvesItBy(t *testing.T) {
	// Arrange
	child := exec.Command("ping", "-n", "3", "127.0.0.1")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _, _ = child.Process.Wait() }()
	created, ok := StartTime(child.Process.Pid)
	if !ok {
		t.Fatal("premise: the child's start time cannot be read")
	}

	// Act
	processes, err := Processes()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(processes, func(entry Entry) bool { return entry.PID == child.Process.Pid })
	if at < 0 {
		t.Fatalf("the child, pid %d, is not listed", child.Process.Pid)
	}
	listed := processes[at]
	if listed.ParentPID != os.Getpid() || !strings.EqualFold(listed.ExeBase, "PING.EXE") || !listed.Start.Equal(created) {
		t.Fatalf("child = %+v, want parent %d, PING.EXE and start %s", listed, os.Getpid(), created)
	}
	if _, err := Identify(listed.PID, listed.Start); err != nil {
		t.Fatalf("Identify refuses the listed child: %v", err)
	}
}

// Windows PowerShell's Start-Process -Wait waits for every process in the job
// it puts the started process in, including one whose parent has already
// exited, the way a harness leaves a server behind. JobProcesses lists
// exactly those for the waiting shell, and they can be named by their
// command line. The shell puts the cmd in its job only after starting it,
// and a process the cmd starts before that is in no job the shell waits on,
// which a loaded runner showed when its shell took longer than the second the
// cmd used to wait (issue 2268). So the cmd starts its background ping only
// once the test has seen the cmd in the shell's job, and the shell's
// -PassThru output holds that back for two seconds, as that runner did.
func TestJobProcessesListsWhatStartProcessWaitIsWaitingOn(t *testing.T) {
	signal := filepath.Join(t.TempDir(), "start-the-ping")
	shell := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `Start-Process -FilePath cmd.exe -ArgumentList '/c for /l %i in (1,1,180) do @if exist "%JOB_TEST_SIGNAL%" (start /b ping -n 30 127.0.0.1 >NUL & exit) else ping -n 2 127.0.0.1 >NUL' -Wait -NoNewWindow -PassThru | ForEach-Object { Start-Sleep -Seconds 2 }`)
	shell.Env = append(os.Environ(), "JOB_TEST_SIGNAL="+signal)
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = shell.Process.Kill(); _, _ = shell.Process.Wait() })
	listed := func(isWanted func(Entry) bool) Entry {
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); {
			time.Sleep(250 * time.Millisecond)
			jobbed, err := JobProcesses(shell.Process.Pid)
			if err != nil {
				t.Fatal(err)
			}
			if at := slices.IndexFunc(jobbed, isWanted); at >= 0 {
				return jobbed[at]
			}
		}
		return Entry{}
	}

	cmd := listed(func(entry Entry) bool {
		return strings.EqualFold(entry.ExeBase, "cmd.exe") && entry.ParentPID == shell.Process.Pid
	})
	if cmd.PID == 0 {
		t.Fatal("the waiting shell's job never listed the cmd it started")
	}
	// Found before the signal, while the cmd still waits for it, so a test
	// that fails ends the cmd's loop and no later process that took its pid.
	waiting, err := os.FindProcess(cmd.PID)
	if err != nil {
		t.Fatalf("find the cmd, pid %d: %v", cmd.PID, err)
	}
	t.Cleanup(func() {
		_ = waiting.Kill()
		_ = waiting.Release()
	})
	if err := os.WriteFile(signal, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ping := listed(func(entry Entry) bool {
		if !strings.EqualFold(entry.ExeBase, "PING.EXE") || !entry.Start.After(time.Now().Add(-time.Minute)) {
			return false
		}
		line, err := CommandLine(entry.PID)
		return err == nil && strings.Contains(line, "-n 30 127.0.0.1")
	})
	if ping.PID == 0 {
		t.Fatal("the waiting shell's job never listed the ping its exited cmd left running")
	}
	// Found while it runs, so the end below reaches it and no later process
	// that took its pid.
	pinging, err := os.FindProcess(ping.PID)
	if err != nil {
		t.Fatalf("find the ping, pid %d: %v", ping.PID, err)
	}
	t.Cleanup(func() {
		_ = pinging.Kill()
		_ = pinging.Release()
	})
	if jobbed, err := JobProcesses(os.Getpid()); err != nil || len(jobbed) != 0 {
		t.Fatalf("a process with no wait of its own = %+v, %v; want nothing", jobbed, err)
	}
}

func TestCustodyJobListingRejectsUnidentifiedMembers(t *testing.T) {
	for _, test := range []struct {
		name      string
		unread    []uint32
		unlisted  uint32
		wantError bool
	}{
		{name: "identified"},
		{name: "unreadable", unread: []uint32{2}, wantError: true},
		{name: "unlisted", unlisted: 1, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := checkCustodyJobListing(test.unread, test.unlisted); (err != nil) != test.wantError {
				t.Fatalf("error = %v, want error %v", err, test.wantError)
			}
		})
	}
}

// A processor-time FILETIME is a duration, not a date: read as a date it
// loses the 1601 epoch offset, and every reading comes back hugely negative.
// Deltas on one process hid that; a sum across processes does not.
func TestCPUTimeIsTheProcessorTimeUsedSinceStart(t *testing.T) {
	start, ok := StartTime(os.Getpid())
	if !ok {
		t.Fatal("StartTime of this process failed")
	}
	deadline := time.Now().Add(50 * time.Millisecond) // stall-accepted: the test means this busy spell to run out, and one a stall cuts short still spends processor time.
	for time.Now().Before(deadline) {
	}

	used, ok := CPUTime(os.Getpid())
	if !ok {
		t.Fatal("CPUTime of this process failed")
	}
	if used <= 0 {
		t.Fatalf("CPUTime = %s, want the positive processor time this test just spent", used)
	}
	if limit := time.Since(start) * time.Duration(runtime.NumCPU()); used > limit {
		t.Fatalf("CPUTime = %s, more than %s of processor time since the process started", used, limit)
	}
}

// heldHandleCount is how many handles holdHandles opens: three times what the
// busiest process on a quiet machine holds (Microsoft Defender's, about
// 9,000 on 2026-11-11), so this process holds the most.
const heldHandleCount = 30000

// holdHandles opens count event handles in this process until the test ends.
func holdHandles(t *testing.T, count int) {
	t.Helper()
	events := make([]windows.Handle, 0, count)
	t.Cleanup(func() {
		for _, event := range events {
			windows.CloseHandle(event)
		}
	})
	for range count {
		event, err := windows.CreateEvent(nil, 0, 0, nil)
		if err != nil {
			t.Fatalf("open an event: %v", err)
		}
		events = append(events, event)
	}
}

// The process holding the most handles is read from the system process
// list, by its pid, its program and its start.
func TestTopHandleHolderIsTheProcessHoldingTheMostHandles(t *testing.T) {
	// Arrange
	holdHandles(t, heldHandleCount)
	started, ok := StartTime(os.Getpid())
	if !ok {
		t.Fatal("StartTime of this process failed")
	}

	// Act
	holder, err := TopHandleHolder()

	// Assert
	if err != nil {
		t.Fatalf("TopHandleHolder: %v", err)
	}
	if holder.PID != os.Getpid() || holder.Handles < heldHandleCount || !holder.Start.Equal(started) || holder.ExeBase == "" {
		t.Fatalf("TopHandleHolder = %+v, want this process, started %s, with at least %d handles", holder, started, heldHandleCount)
	}
}
