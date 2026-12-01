package spawn

import (
	"context"
	"strings"
	"testing"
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
