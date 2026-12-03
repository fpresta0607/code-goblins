//go:build linux || darwin

package uninstall

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/installbase"
)

// Linux and macOS have no LOCALAPPDATA or APPDATA, so the uninstall plans
// with the user's XDG data and configuration folders in their place.
func TestThisMachineOffWindowsPlansWithTheUsersXDGFolders(t *testing.T) {
	// Arrange
	user := t.TempDir()
	data, config := filepath.Join(user, "data"), filepath.Join(user, "config")
	t.Setenv("HOME", user)
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_CONFIG_HOME", config)
	for _, name := range []string{"LOCALAPPDATA", "APPDATA", "GOBLINS_HOME", "GOBLINS_STATE_OVERRIDE"} {
		t.Setenv(name, "")
	}
	t.Setenv(installbase.UserEnvFileVariable, filepath.Join(user, "user-env.json"))

	// Act
	machine, err := ThisMachine()
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewPlan(context.Background(), machine, Choices{})

	// Assert
	if err != nil {
		t.Errorf("NewPlan = %v, want a plan", err)
	}
	if machine.LocalAppData != data || machine.AppData != config {
		t.Errorf("the machine's folders are %q and %q, want %q and %q", machine.LocalAppData, machine.AppData, data, config)
	}
}
