package install

import (
	"path/filepath"
	"testing"
)

// The unit's PATH has the home's programs first, once, and no empty entry,
// which would have serve run programs from its working folder.
func TestTheUnitsPATHPutsTheHomesProgramsFirstAndNoEmptyEntry(t *testing.T) {
	// Arrange
	service := Service{Root: filepath.Join(t.TempDir(), "code-goblins")}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", "/usr/bin::"+service.bin()+":/opt/tools:")

	// Act
	unit, err := service.unit()

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if want := service.bin() + ":/usr/bin:/opt/tools"; unit.Path != want {
		t.Errorf("the unit's PATH = %q, want %q", unit.Path, want)
	}
}
