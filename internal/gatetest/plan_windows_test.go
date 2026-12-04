package gatetest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// A module reached under its 8.3 short name, as GitHub runners spell their
// temp directory, still has its changed package chosen: go list spells each
// package from the short directory while git reports the long root. A volume
// without 8.3 names skips it locally, but under CI (GitHub Actions sets
// CI=true) it fails instead, so a green CI run means the test ran and passed.
func TestReadChoosesTheChangedPackageUnderAShortName(t *testing.T) {
	// Arrange
	dir := newModule(t)
	path, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, syscall.MAX_LONG_PATH)
	n, err := syscall.GetShortPathName(path, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		t.Fatalf("short name of %s: %v", dir, err)
	}
	short := syscall.UTF16ToString(buf[:n])
	if filepath.Clean(short) == filepath.Clean(fsx.LongPath(dir)) {
		if os.Getenv("CI") == "true" {
			t.Fatalf("CI's volume has no 8.3 short name for %s, so the short-name path went untested", dir)
		}
		t.Skipf("outside CI the volume has no 8.3 short name for %s", dir)
	}
	write(t, filepath.Join(dir, "c", "c.go"), "package c\n\nconst C = 1\n")

	// Act
	plan, err := Read(context.Background(), execx.OSRunner{}, short, "")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, choice := range plan.Choices {
		got = append(got, choice.String())
	}
	if want := []string{"example.com/m/c (changed)"}; !slices.Equal(got, want) {
		t.Errorf("Read under %s = %q; want %q", short, got, want)
	}
}

// A repository reached through a junction, as a gate home moved to the Dev
// Drive is, plans what it plans from its real path (#2295): git names the top
// directory with the junction resolved while go list spells each package's
// folder through it, so the root is the folder the plan runs in, not git's.
// A changed package is chosen, not read as in no package, and a file a
// contract of the policy names still selects the contract's packages.
func TestReadChoosesTheSamePackagesThroughAJunction(t *testing.T) {
	// Arrange
	dir := newModule(t)
	write(t, filepath.Join(dir, "config", "verify.json"), `{"version": 1, "contracts": [{"paths": ["README.md"], "packages": [".", "c"], "why": "a test reads the README"}]}`)
	write(t, filepath.Join(dir, "m.go"), "package m\n")
	commitToMain(t, dir)
	write(t, filepath.Join(dir, "a", "a.go"), "package a\n\nfunc A() int { return 2 }\n")
	write(t, filepath.Join(dir, "README.md"), "readme\n")
	link := filepath.Join(t.TempDir(), "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, dir).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	t.Cleanup(func() { os.Remove(link) })

	// Act
	plan, err := Read(context.Background(), execx.OSRunner{}, link, "")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, choice := range plan.Choices {
		got = append(got, choice.String())
	}
	want := []string{"example.com/m/a (changed)", "example.com/m (a test reads the README: README.md)", "example.com/m/c (a test reads the README: README.md)", "example.com/m/b (imports example.com/m/a)"}
	if plan.Level != Affected || len(plan.Unknown) > 0 || !slices.Equal(got, want) {
		t.Errorf("Read through a junction = level %s, unknown %q, choices %q; want affected, none unknown and %q", plan.Level, plan.Unknown, got, want)
	}
}
