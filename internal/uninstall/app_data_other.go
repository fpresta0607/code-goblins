//go:build !windows

package uninstall

import (
	"os"

	"github.com/fpresta0607/code-goblins/internal/userunit"
)

// appData is the folder of the user's settings off Windows, which has no
// APPDATA: $XDG_CONFIG_HOME, or ~/.config.
func appData() (string, error) {
	return userunit.ConfigHome(os.Getenv)
}
