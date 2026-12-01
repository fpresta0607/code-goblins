package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/harness"
)

// Which machines work for his board is the Overlord's choice, so a goblin's
// and a gate agent's terminal can neither print a link, cut a machine off,
// nor join a board, and none of them touches the home.
func TestPairingIsRefusedInAGoblinsOrAGateAgentsTerminal(t *testing.T) {
	for _, variable := range [][2]string{{harness.RoleVariable, harness.RoleGoblin}, {gateAgentVariable, "1"}} {
		t.Run(variable[0], func(t *testing.T) {
			// Arrange
			asTheCEO(t)
			t.Setenv(variable[0], variable[1])
			h := testHome(t)
			deps := testCommandRuntimeForHome(h)

			for _, args := range [][]string{{"link"}, {"link", "remove", "desk"}, {"join", "https://home.tail.example.ts.net:4311/link/join#token.print"}} {
				var stdout, stderr bytes.Buffer

				// Act
				exit := runWithRuntime(args, &stdout, &stderr, deps)

				// Assert
				if exit != 2 || !strings.Contains(stderr.String(), "never a goblin or a gate agent") {
					t.Errorf("%q: exit %d, stderr %q; want it refused", args, exit, stderr.String())
				}
			}
			if _, err := os.Stat(h.State); !os.IsNotExist(err) {
				t.Errorf("a refused pairing touched the home's state: %v", err)
			}
		})
	}
}

// Another machine reaches the board through remote access, so goblins link
// prints no link while it is off, and goblins join pairs nothing while this
// machine's Tailscale is not ready.
func TestPairingNeedsTheTailnet(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"a link while remote access is off":  {[]string{"link"}, "Turn remote access on first"},
		"a join without Tailscale":           {[]string{"join", "https://home.tail.example.ts.net:4311/link/join#token.print"}, "Tailscale is not ready"},
		"cutting off a machine never paired": {[]string{"link", "remove", "desk"}, `no machine named "desk"`},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			asTheCEO(t)
			t.Setenv(harness.RoleVariable, "")
			t.Setenv(gateAgentVariable, "")
			t.Setenv("PATH", t.TempDir())
			t.Setenv("ProgramFiles", t.TempDir())
			deps := testCommandRuntimeForHome(testHome(t))
			var stdout, stderr bytes.Buffer

			// Act
			exit := runWithRuntime(c.args, &stdout, &stderr, deps)

			// Assert
			if exit != 1 || !strings.Contains(stderr.String(), c.want) || strings.Contains(stdout.String(), "goblins join") {
				t.Errorf("exit %d, stdout %q, stderr %q; want it refused with %q", exit, stdout.String(), stderr.String(), c.want)
			}
		})
	}
}
