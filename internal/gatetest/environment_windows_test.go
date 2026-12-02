package gatetest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// A gate step's temp folder below the gate home's tmp, which a move by hand
// made a junction to the Dev Drive, is named by its real path, so a test that
// resolves a temp path finds it (#2283); any other variable stays as it was,
// and a temp folder that is not there keeps its name.
func TestEnvironmentNamesATempFolderBelowAJunctionByItsRealPath(t *testing.T) {
	// Arrange
	root := t.TempDir()
	home := filepath.Join(root, "profile", ".no-mistakes")
	tmp := filepath.Join(root, "dev", "no-mistakes", "tmp")
	for _, folder := range []string{home, filepath.Join(tmp, "step-1")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(home, "tmp"), tmp).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	step := filepath.Join(home, "tmp", "step-1")
	missing := filepath.Join(home, "tmp", "gone")
	real, err := fsx.Canonical(filepath.Join(tmp, "step-1"))
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=C:\\bin", "TMP=" + step, "temp=" + step, "TMPDIR=" + step, "GOTMPDIR=" + missing, "WORK=" + step}

	// Act
	kept := Environment(env)

	// Assert
	if want := []string{"PATH=C:\\bin", "TMP=" + real, "temp=" + real, "TMPDIR=" + real, "GOTMPDIR=" + missing, "WORK=" + step}; !slices.Equal(kept, want) {
		t.Fatalf("Environment = %q, want %q", kept, want)
	}
	if _, err := filepath.EvalSymlinks(real); err != nil {
		t.Errorf("the step's temp folder %s does not resolve: %v", real, err)
	}
}
