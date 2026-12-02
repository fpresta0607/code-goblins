package fleet

import (
	"slices"
	"strings"
	"testing"
)

// A brief's Delivery skills: line names the skills its goblin loads, each as
// its harness lists it, and skills: none or no line names none. A skills line
// outside Delivery is task text (#3067).
func TestBriefSkillsAreTheNamesOnTheDeliverySkillsLine(t *testing.T) {
	for _, test := range []struct {
		name, line string
		want       []string
	}{
		{name: "no skills line"},
		{name: "skills: none", line: "skills: none\n"},
		{name: "one skill", line: "skills: lavish\n", want: []string{"lavish"}},
		{name: "a plugin's skills, spaced and with CRLF", line: "Skills:  superpowers:systematic-debugging ,superpowers:test-driven-development\r\n", want: []string{"superpowers:systematic-debugging", "superpowers:test-driven-development"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			brief := "## Task\nskills: frontend-design\n## Delivery\nmode: no-mistakes\n" + test.line + "ready: true\n"

			// Act
			skills, err := BriefSkills(brief)

			// Assert
			if err != nil || !slices.Equal(skills, test.want) {
				t.Errorf("BriefSkills = %q, %v; want %q", skills, err, test.want)
			}
		})
	}
}

// A skills line that names something no skill is named, or a second one, is
// refused and says what to write instead.
func TestBriefSkillsRefusesALineItCannotTake(t *testing.T) {
	for _, test := range []struct {
		name, lines, want string
	}{
		{name: "an empty value", lines: "skills:\n", want: "write skills: none"},
		{name: "a description in place of names", lines: "skills: the Go code row\n", want: "name the skills the smart-routing skill's table gives this type of task"},
		{name: "an empty name between commas", lines: "skills: lavish,,stow\n", want: "separated by commas"},
		{name: "a second line", lines: "skills: lavish\nskills: none\n", want: "more than one skills line"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			skills, err := BriefSkills("## Delivery\n" + test.lines)

			// Assert
			if err == nil || !strings.Contains(err.Error(), test.want) || skills != nil {
				t.Errorf("BriefSkills = %q, %v; want a refusal that says %q", skills, err, test.want)
			}
		})
	}
}
