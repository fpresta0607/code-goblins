package spawn

import (
	"context"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// A goblin's first instruction names the skills its brief's Delivery skills:
// line names, for it to load before it starts and no other that repeats
// them, and names none for skills: none (#3067).
func TestSpawnNamesTheSkillsTheBriefGivesItsGoblin(t *testing.T) {
	for _, test := range []struct {
		name, line, want string
	}{
		{name: "skills named", line: "skills: lavish, superpowers:test-driven-development\n", want: " Your brief names the skills this task loads: lavish, superpowers:test-driven-development. Load each of them before you start"},
		{name: "skills: none", line: "skills: none\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newQuickFixture(t)
			writeFile(t, f.brief, strings.Replace(completedSpawnBrief, "ready: true\n", test.line+"ready: true\n", 1))

			// Act
			_, err := f.service.Spawn(context.Background(), f.request)

			// Assert
			if err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			_, written := typedBrief(t, f.fixture, "task-7")
			if isNamed := strings.Contains(written, "Your brief names the skills"); isNamed != (test.want != "") || !strings.Contains(written, test.want) {
				t.Errorf("instruction = %q, want it to say %q", written, test.want)
			}
		})
	}
}

// A goblin relaunched from a handoff starts a fresh session that holds none
// of its first instruction, so it is told its brief's skills as its spawn
// was, and none for skills: none (#3067).
func TestASwitchFromAHandoffNamesTheSkillsTheBriefGivesItsGoblin(t *testing.T) {
	for _, test := range []struct {
		name, line, want string
	}{
		{name: "skills named", line: "skills: lavish, superpowers:test-driven-development\n", want: " Your brief names the skills this task loads: lavish, superpowers:test-driven-development. Load each of them before you start"},
		{name: "skills: none", line: "skills: none\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newSwitchFixture(t, harness.Control{StopCommand: "/exit"})
			writeFile(t, f.brief, strings.Replace(completedSpawnBrief, "ready: true\n", test.line+"ready: true\n", 1))

			// Act
			result, err := f.service.Switch(t.Context(), SwitchRequest{ID: f.meta.ID, Model: "gpt-9"})

			// Assert
			if err != nil || result.Handoff == "" || result.Resumed {
				t.Fatalf("result = %+v, %v; want a relaunch from a handoff", result, err)
			}
			instruction := delivered(t, submittedLines(t, f.nativeFixture, 1)[0])
			if isNamed := strings.Contains(instruction, "Your brief names the skills"); isNamed != (test.want != "") || !strings.Contains(instruction, test.want) {
				t.Errorf("instruction = %q, want it to say %q", instruction, test.want)
			}
		})
	}
}

// A skills line edited after the spawn to name no skill is refused before the
// switch stops the goblin, which is left running as it was (#3067).
func TestSwitchRefusesASkillsLineThatNamesNoSkillBeforeStoppingTheHarness(t *testing.T) {
	// Arrange
	f, terminal := newRunningGoblin(t)
	before, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, f.brief, strings.Replace(completedSpawnBrief, "ready: true\n", "skills: the Go code row\nready: true\n", 1))

	// Act
	_, err = f.service.Switch(t.Context(), SwitchRequest{ID: "task-7", Model: "gpt-9"})

	// Assert
	if err == nil || !strings.Contains(err.Error(), "the brief's skills line says") || !strings.Contains(err.Error(), "left running") {
		t.Fatalf("err = %v, want the skills line refused and the goblin left running", err)
	}
	assertLeftRunning(t, f, terminal, before)
}
