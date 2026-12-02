package janitor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/gatehome"
	"github.com/fpresta0607/code-goblins/internal/reap"
)

// junction makes link a directory junction to target, as a gate home moved
// by hand reaches the Dev Drive.
func junction(t *testing.T, link, target string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := execx.CommandContext(context.Background(), filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/d", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
}

// A gate home that is one junction to its folder on the Dev Drive, as a home
// carried in place is, is measured once: the link is not followed, so the
// bytes it leads to count only where they are (#3025).
func TestMeasureGateCountsAGateHomeLinkedToTheOtherOnce(t *testing.T) {
	// Arrange
	devDrive := filepath.Join(t.TempDir(), "no-mistakes")
	if err := os.MkdirAll(filepath.Join(devDrive, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devDrive, "tmp", "file"), make([]byte, 5), 0o644); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(t.TempDir(), ".no-mistakes")
	junction(t, gate, devDrive)

	// Act
	measured := MeasureGate([]string{gate, devDrive})

	// Assert
	if measured.Bytes != 5 || measured.Parts["tmp"] != 5 || measured.IsIncomplete {
		t.Errorf("gate = %+v, want the 5 bytes on the Dev Drive counted once", measured)
	}
}

// The gate's tmp reached through a junction is swept where the junction leads,
// and a folder in it a process names by either path, the junction's as gate
// runs have it for TMP or the one it leads to, stays (#3025).
func TestSweepKeepsAGateTempFolderAProcessNamesByEitherPathOfItsJunction(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	target := filepath.Join(t.TempDir(), "no-mistakes", "tmp")
	gateTemp := filepath.Join(t.TempDir(), ".no-mistakes", "tmp")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	junction(t, gateTemp, target)
	resolved, err := fsx.Canonical(target)
	if err != nil {
		t.Fatal(err)
	}
	leak := folder(t, filepath.Join(target, "fallow-audit-base-cache-1"), true)
	namedByJunction := folder(t, filepath.Join(target, "Test1111111"), true)
	namedByTarget := folder(t, filepath.Join(target, "Test2222222"), true)
	cfg := f.config(reap.Inventory{Processes: []reap.Process{
		selfProcess(t),
		{PID: 77, CommandLine: `pkg.test.exe -test.testlogfile=` + filepath.Join(gateTemp, "Test1111111", "log")},
		{PID: 78, CommandLine: `pkg.test.exe -test.testlogfile=` + filepath.Join(resolved, "Test2222222", "log")},
	}})
	cfg.GateTemp = gateTemp

	// Act
	record := Sweep(context.Background(), cfg)

	// Assert
	if _, err := os.Stat(leak); !os.IsNotExist(err) {
		t.Errorf("the old leak %s survived: %v; notes %v", leak, err, record.Notes)
	}
	for _, kept := range []string{namedByJunction, namedByTarget} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s, which a process names, was removed: %v", kept, err)
		}
	}
}

// A checkout fallow linked to no repository whose gitdir names the checkout
// through a junction to it is the same folder, so it goes, while a checkout
// whose gitdir names another folder of the same name keeps it (#3025).
func TestSweepMatchesAnUnregisteredCheckoutToItsGitdirByFolder(t *testing.T) {
	cases := []struct {
		name       string
		named      func(t *testing.T, checkout string) string
		shouldTake bool
	}{
		{
			name: "the checkout through a junction to it",
			named: func(t *testing.T, checkout string) string {
				link := filepath.Join(t.TempDir(), "linked", filepath.Base(checkout))
				junction(t, link, checkout)
				return link
			},
			shouldTake: true,
		},
		{
			name: "another folder of the checkout's name",
			named: func(t *testing.T, checkout string) string {
				other := filepath.Join(t.TempDir(), filepath.Base(checkout))
				if err := os.MkdirAll(other, 0o755); err != nil {
					t.Fatal(err)
				}
				return other
			},
			shouldTake: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			f := newSweepFixture(t)
			temp := t.TempDir()
			checkout := folder(t, filepath.Join(temp, "fallow-audit-base-cache-1"), false)
			gitdir := filepath.Join(tc.named(t, checkout), ".git", "fallow-audit-unregistered")
			if err := os.WriteFile(filepath.Join(checkout, ".git"), []byte("gitdir: "+gitdir+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			makeOld(t, checkout)
			cfg := f.config(reap.Inventory{Processes: []reap.Process{selfProcess(t)}})
			cfg.TempDir = temp

			// Act
			record := Sweep(context.Background(), cfg)

			// Assert
			_, err := os.Stat(checkout)
			if isTaken := os.IsNotExist(err); isTaken != tc.shouldTake {
				t.Errorf("taken = %v, want %v; kept %+v, notes %v", isTaken, tc.shouldTake, record.Kept, record.Notes)
			}
		})
	}
}

// While a move of the gate's home holds the lock in the fleet's state, as
// goblins dev-drive's move does for its whole run, the sweep leaves what
// earlier moves left on the Dev Drive and says why (#3025).
func TestSweepRemovesNoGateHomeLeftoversWhileAMoveHoldsItsLock(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	f.home.DevDrive = filepath.Join(t.TempDir(), "CodeGoblins")
	gateRoot := folder(t, filepath.Join(t.TempDir(), ".no-mistakes"), false)
	copied := folder(t, filepath.Join(gatehome.Target(f.home.DevDrive), "worktrees", "a1", "r1"), true)
	aside := folder(t, filepath.Join(f.home.DevDrive, gatehome.DevDriveFolder+".left-1"), true)
	if err := os.WriteFile(filepath.Join(gatehome.Target(f.home.DevDrive), ".ceo-gate-home-move"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(f.home.State, gatehome.MoveLock), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := windows.LockFileEx(windows.Handle(lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped)); err != nil {
		t.Fatal(err)
	}
	cfg := f.config(reap.Inventory{Processes: []reap.Process{selfProcess(t)}})
	cfg.GateRoot = gateRoot

	// Act
	record := Sweep(context.Background(), cfg)

	// Assert
	for _, kept := range []string{copied, aside} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s was removed while a move ran: %v", kept, err)
		}
	}
	if notes := strings.Join(record.Notes, "\n"); !strings.Contains(notes, "a move of the gate's home runs") {
		t.Errorf("notes = %q, want the running move named", notes)
	}
}
