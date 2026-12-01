//go:build linux || darwin

package gatetest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// A repository reached through a link, as every folder under macOS's
// temporary folder is, through /var to /private/var, has its changed package
// chosen as one reached directly does: its top directory is reached through
// the link, as go list reaches the folders of its packages.
func TestReadChoosesTheChangedPackageOfARepositoryReachedThroughALink(t *testing.T) {
	// Arrange
	dir := newModule(t)
	write(t, filepath.Join(dir, "a", "a.go"), "package a\n\nfunc A() int { return 2 }\n")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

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
	if want := []string{"example.com/m/a (changed)", "example.com/m/b (imports example.com/m/a)"}; plan.Everything || !slices.Equal(got, want) {
		t.Errorf("Read through a link = %q, everything %v; want %q", got, plan.Everything, want)
	}
}
