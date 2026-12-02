package janitor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/gatehome"
	"github.com/fpresta0607/code-goblins/internal/reap"
)

// A copy of the gate's home that a move left on the Dev Drive, which its
// marker names, is removed and reported with its size, while the gate's home
// itself is never touched (#3025).
func TestSweepRemovesTheCopyAnEarlierGateHomeMoveLeft(t *testing.T) {
	// Arrange
	f := newSweepFixture(t)
	f.home.DevDrive = filepath.Join(t.TempDir(), "CodeGoblins")
	gateRoot := filepath.Join(t.TempDir(), ".no-mistakes")
	live := folder(t, filepath.Join(gateRoot, "worktrees", "a1", "r1"), true)
	copied := filepath.Join(gatehome.Target(f.home.DevDrive), "worktrees", "a1", "r1")
	folder(t, copied, true)
	if err := os.WriteFile(filepath.Join(gatehome.Target(f.home.DevDrive), ".ceo-gate-home-move"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := f.config(reap.Inventory{Processes: []reap.Process{selfProcess(t)}})
	cfg.GateRoot = gateRoot

	// Act
	record := Sweep(context.Background(), cfg)

	// Assert
	if _, err := os.Stat(copied); !os.IsNotExist(err) {
		t.Errorf("the earlier move's copy %s survived: %v; notes %v", copied, err, record.Notes)
	}
	if _, err := os.Stat(filepath.Join(live, "file")); err != nil {
		t.Errorf("the gate's home lost a file: %v", err)
	}
	var reported int64
	for _, item := range record.Removed {
		if item.Kind == "gate-move" {
			reported += item.Bytes
		}
	}
	if reported == 0 {
		t.Errorf("removed = %+v, want the copy reported with its size", record.Removed)
	}
}

// The gate's home is measured by part, each of its folders by name and the
// files beside them together, summed across both of its homes.
func TestMeasureGateNamesEachFolderOfTheGatesHome(t *testing.T) {
	// Arrange
	system, devDrive := t.TempDir(), t.TempDir()
	for path, size := range map[string]int{
		filepath.Join(system, "worktrees", "a1", "r1", "file"): 3,
		filepath.Join(system, "config.yaml"):                   2,
		filepath.Join(devDrive, "tmp", "Test1", "file"):        5,
		filepath.Join(devDrive, "worktrees", "a1", "r2", "x"):  7,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	gate := MeasureGate([]string{system, devDrive})

	// Assert
	want := map[string]int64{"worktrees": 10, "files": 2, "tmp": 5}
	if gate.Bytes != 17 || len(gate.Parts) != len(want) {
		t.Fatalf("gate = %+v, want 17 bytes in %v", gate, want)
	}
	for part, bytes := range want {
		if gate.Parts[part] != bytes {
			t.Errorf("parts[%s] = %d, want %d", part, gate.Parts[part], bytes)
		}
	}
}
