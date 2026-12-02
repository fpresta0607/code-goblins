package fleet

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const briefSkillsKey = "skills"

// skillName is a skill's name as a harness lists it, its plugin's name
// before a colon included, as superpowers:test-driven-development.
var skillName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)

// BriefSkills is the skills a brief's Delivery section names on its skills:
// line for its goblin to load before it starts, as the smart-routing skill's
// table gives them for the task's type (#3067), and none for skills: none or
// no such line. A line that names something no skill is named, or a second
// line, is refused.
func BriefSkills(brief string) ([]string, error) {
	section, isStated := "", false
	var skills []string
	for line := range strings.Lines(brief) {
		if heading, isHeading := strings.CutPrefix(line, "## "); isHeading {
			section = strings.TrimSpace(heading)
			continue
		}
		key, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if section != "Delivery" || !found || !strings.EqualFold(strings.TrimSpace(key), briefSkillsKey) {
			continue
		}
		if isStated {
			return nil, errors.New("the brief's Delivery section has more than one " + briefSkillsKey + " line")
		}
		isStated = true
		if value = strings.TrimSpace(value); strings.EqualFold(value, "none") {
			continue
		}
		for name := range strings.SplitSeq(value, ",") {
			if name = strings.TrimSpace(name); !skillName.MatchString(name) {
				return nil, fmt.Errorf("the brief's %s line says %q: name the skills the smart-routing skill's table gives this type of task, separated by commas, or write %s: none", briefSkillsKey, value, briefSkillsKey)
			}
			skills = append(skills, name)
		}
	}
	return skills, nil
}
