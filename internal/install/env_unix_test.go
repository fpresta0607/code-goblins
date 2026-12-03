//go:build linux || darwin

package install

import "testing"

// Off Windows a broadcast is what writes the shell script and the profile
// lines, so a re-install that changes no variable still broadcasts, which puts
// back a line the user removed or one that failed to be written.
func TestAReinstallThatChangesNoVariableStillBroadcasts(t *testing.T) {
	// Arrange
	f := newFixture(t, adopterSettings, nil)
	f.install()
	f.env.broadcasts = 0
	f.env.setCalls = nil

	// Act
	f.install()

	// Assert
	if len(f.env.setCalls) != 0 || f.env.broadcasts != 1 {
		t.Errorf("a re-install set %v and broadcast %d times, want nothing set and one broadcast", f.env.setCalls, f.env.broadcasts)
	}
}
