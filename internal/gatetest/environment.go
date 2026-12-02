package gatetest

import (
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// excludedVariables are kept from the step's go. GOBLINS_HOME and
// GOBLINS_STATE_OVERRIDE point goblins at the running fleet: a gate step inherits
// them from the goblin's pane, and a test that runs goblins with them writes into
// the live fleet, as a test step's goblins notify once did. NO_MISTAKES_GATE
// marks a gate agent's process, under which every goblins hook does nothing, so
// the step's hook tests would test nothing. GOBLINS_TEST_EVIDENCE picks the
// step's own default level, and a test of that default would read the gate's.
var excludedVariables = []string{"GOBLINS_HOME", "GOBLINS_STATE_OVERRIDE", "NO_MISTAKES_GATE", "GOBLINS_TEST_EVIDENCE"}

// temporaryVariables name the step's temp folder, which the gate puts below
// its home's tmp. When a junction stands above it, as when the gate's tmp was
// linked into a Dev Drive by hand, every test that resolves a temp path fails
// for no reason of its own (#2283), so each names the folder's real path.
var temporaryVariables = []string{"TMP", "TEMP", "TMPDIR", "GOTMPDIR"}

// Environment is env without the excluded variables, compared without
// regard to case as Windows does, with each temp folder named by its real
// path. A temp folder that cannot be resolved, such as one that is not there,
// keeps its name, and the step's tests meet it as they would have.
func Environment(env []string) []string {
	kept := make([]string, 0, len(env))
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if isNamed(excludedVariables, name) {
			continue
		}
		if value != "" && isNamed(temporaryVariables, name) {
			if real, err := fsx.Canonical(value); err == nil {
				entry = name + "=" + real
			}
		}
		kept = append(kept, entry)
	}
	return kept
}

func isNamed(variables []string, name string) bool {
	for _, variable := range variables {
		if strings.EqualFold(name, variable) {
			return true
		}
	}
	return false
}
