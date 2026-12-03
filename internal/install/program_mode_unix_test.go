//go:build linux || darwin

package install

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/home"
)

// The program the install puts in bin can be run, by the hooks, a shell's
// PATH and the user unit, whether the install writes it or finds this build
// there already, as one an install before this fix wrote.
func TestTheInstalledProgramCanBeRun(t *testing.T) {
	for name, before := range map[string]func(t *testing.T, program string){
		"a new home": func(*testing.T, string) {},
		"this build there unrunnable": func(t *testing.T, program string) {
			writeFile(t, program, "build 1")
			if err := os.Chmod(program, 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := installedFixture(t, nil, minimalContract, minimalPolicy)
			program := filepath.Join(f.bin, home.Program)
			before(t, program)

			// Act
			f.install()

			// Assert
			info, err := os.Stat(program)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o755 {
				t.Errorf("%s has mode %v, want 0755 so it runs", program, info.Mode().Perm())
			}
		})
	}
}
