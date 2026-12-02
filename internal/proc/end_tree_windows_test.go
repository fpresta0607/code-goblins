package proc_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/proc"
)

// lastingUnder starts a program with no window that runs for two minutes
// and does nothing else, under the process parent when it is not 0, and
// ends it by its own handle when the test ends.
func lastingUnder(t *testing.T, parent int) int {
	t.Helper()
	program := execx.Command("ping", "-n", "120", "127.0.0.1")
	if parent != 0 {
		handle, err := windows.OpenProcess(windows.PROCESS_CREATE_PROCESS|windows.PROCESS_DUP_HANDLE, false, uint32(parent))
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(handle)
		program.SysProcAttr.ParentProcess = syscall.Handle(handle)
	}
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = program.Process.Kill(); _ = program.Wait() })
	return program.Process.Pid
}

// hasEnded says whether the process pid ended within a minute.
func hasEnded(t *testing.T, pid int) bool {
	t.Helper()
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(handle)
	event, err := windows.WaitForSingleObject(handle, uint32(time.Minute.Milliseconds()))
	return err == nil && event == windows.WAIT_OBJECT_0
}

// A process of a tree that starts a child as the tree ends, after the tree
// was read, leaves that child running unless the end reads the machine's
// processes again: EndTree ends it too.
func TestEndTreeEndsAChildStartedAfterTheTreeWasRead(t *testing.T) {
	// Arrange
	parent := lastingUnder(t, 0)
	tree, _, err := proc.ProcessTree(parent)
	if err != nil {
		t.Fatal(err)
	}
	child := lastingUnder(t, parent)

	// Act
	ended, err := proc.EndTree(tree)

	// Assert
	if err != nil {
		t.Fatalf("EndTree: %v", err)
	}
	for _, pid := range []int{parent, child} {
		if !slices.ContainsFunc(ended, func(process proc.Entry) bool { return process.PID == pid }) {
			t.Errorf("pid %d is not among those ended: %+v", pid, ended)
		}
		if !hasEnded(t, pid) {
			t.Errorf("pid %d still runs after the tree ended", pid)
		}
	}
}

// A process of the tree that cannot be ended, as one whose security refuses
// this user its end, is tried once and named once, for what refused it,
// never as one that started while the tree ended.
func TestEndTreeNamesAProcessItCannotEndOnce(t *testing.T) {
	// Arrange
	parent := lastingUnder(t, 0)
	child := lastingUnder(t, parent)
	refuseEnd(t, child)
	tree, _, err := proc.ProcessTree(parent)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	_, err = proc.EndTree(tree)

	// Assert
	if err == nil {
		t.Fatal("EndTree ended a tree with a process it may not end, want it named")
	}
	if named := strings.Count(err.Error(), fmt.Sprintf("(pid %d)", child)); named != 1 || strings.Contains(err.Error(), "started as the tree ended") {
		t.Errorf("EndTree said %q, naming pid %d %d times, want it named once for what refused its end", err, child, named)
	}
	if !hasEnded(t, parent) {
		t.Error("the tree's first process still runs")
	}
}

// refuseEnd sets the security of process pid to refuse every account its
// end, as a process of another account's refuses this user. The test's own
// handle on it, opened as it started, still ends it when the test ends.
func refuseEnd(t *testing.T, pid int) {
	t.Helper()
	handle, err := windows.OpenProcess(windows.WRITE_DAC, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	descriptor, err := windows.SecurityDescriptorFromString("D:(D;;0x1;;;WD)(A;;0x1fffff;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetSecurityInfo(handle, windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if check, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
		windows.CloseHandle(check)
		t.Skip("this test process may end any process, as one with the debug privilege may, so a refused end cannot be staged")
	}
}

// A process started from no package, as this test is, runs from none.
func TestPackageFamilyOfAProcessFromNoPackageIsNone(t *testing.T) {
	// Act
	family, err := proc.PackageFamily(os.Getpid())

	// Assert
	if err != nil || family != "" {
		t.Errorf("PackageFamily(this test) = %q, %v, want none", family, err)
	}
}

// A process whose token this user may not read runs as another account, as
// Windows audio's does, so it runs from none of his packages: its package
// reads as none, never as an error, which would leave every WSL distribution
// a quit could stop running.
func TestPackageFamilyOfAProcessWhoseTokenItMayNotReadIsNone(t *testing.T) {
	// Arrange
	pid := lastingUnder(t, 0)
	refuseTokenQuery(t, pid)

	// Act
	family, err := proc.PackageFamily(pid)

	// Assert
	if err != nil || family != "" {
		t.Errorf("PackageFamily of a process whose token may not be read = %q, %v, want none", family, err)
	}
}

// refuseTokenQuery sets the security of the token of process pid to refuse
// every account a read of it, as the token of another account's process
// refuses this user.
func refuseTokenQuery(t *testing.T, pid int) {
	t.Helper()
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.WRITE_DAC, &token); err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	descriptor, err := windows.SecurityDescriptorFromString("D:(D;;0x8;;;WD)(A;;0xf01ff;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetSecurityInfo(windows.Handle(token), windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	var check windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &check); err == nil {
		check.Close()
		t.Skip("this test process may read any token, as one with the debug privilege may, so a refused read cannot be staged")
	}
}
