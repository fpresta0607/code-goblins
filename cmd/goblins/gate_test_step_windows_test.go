package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// A gate test step whose temp folders lie below a junction, as below a gate
// home's tmp a move by hand linked into a Dev Drive, gives go vet and go test
// each temp folder by the real path of the junction's target, so a test that
// resolves a temp path finds it (#2283).
func TestGateTestNamesATempFolderBelowAJunctionByItsRealPath(t *testing.T) {
	// Arrange
	dir := testStepModule(t, nil, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 }\n"})
	t.Chdir(dir)
	t.Setenv("NO_MISTAKES_GATE", "")
	root := t.TempDir()
	linked := filepath.Join(root, "dev", "no-mistakes", "tmp")
	if err := os.MkdirAll(filepath.Join(linked, "step-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(root, "tmp")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, linked).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	want, err := fsx.Canonical(filepath.Join(linked, "step-1"))
	if err != nil {
		t.Fatal(err)
	}
	variables := []string{"TMP", "TEMP", "GOTMPDIR"}
	for _, variable := range variables {
		t.Setenv(variable, filepath.Join(junction, "step-1"))
	}
	runtime := standIn()
	envs := map[string][]string{}
	runtime.gateRun = func(command []string, _ string, env []string, _, _ io.Writer) (int, error) {
		envs[command[1]] = env
		return 0, nil
	}
	var stdout, stderr bytes.Buffer

	// Act
	exit := gateTestWith(runtime, &stdout, &stderr, "--level", "affected")

	// Assert
	if exit != 0 || len(envs) != 2 {
		t.Fatalf("exit = %d with %d go command(s) run, stderr = %q; want go vet and go test to pass", exit, len(envs), stderr.String())
	}
	for _, command := range []string{"vet", "test"} {
		for _, variable := range variables {
			if got := environmentValue(envs[command], variable); got != want {
				t.Errorf("go %s got %s=%q, want the junction's target %q", command, variable, got, want)
			}
		}
	}
}
