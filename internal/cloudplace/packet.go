package cloudplace

import (
	"fmt"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/handoff"
)

// Packet is the one prompt a task at a cloud place is sent, and nothing else
// of the home: it carries no brief, decision, status line or memory, since
// the issue is the ask.
type Packet struct {
	// Task is the task id, for the pull request's marker.
	Task string
	// Repository is owner/name, where the work lands.
	Repository string
	// Issue is the issue's address, https://github.com/owner/name/issues/N.
	Issue         string
	DefaultBranch string
	// Mode is the delivery mode frozen at intake, and Commands the
	// verification commands frozen with it.
	Mode     string
	Commands []handoff.Command
}

// Text is the packet as plain markdown. A start screens it with
// handoff.Refusal before it sends it.
func (packet Packet) Text() string {
	partOf := packet.Issue
	if match := issueAddress.FindStringSubmatch(packet.Issue); match != nil {
		partOf = "#" + match[2]
		if !strings.EqualFold(match[1], packet.Repository) {
			partOf = match[1] + partOf
		}
	}
	var text strings.Builder
	line := func(format string, values ...any) { fmt.Fprintf(&text, format+"\n", values...) }
	line("## Task %s", packet.Task)
	line("")
	line("The issue at %s is the whole ask: read it and do what it asks, nothing else.", packet.Issue)
	line("")
	line("Repository: `%s`, default branch `%s`.", packet.Repository, packet.DefaultBranch)
	line("")
	line("Delivery mode: `%s`.", packet.Mode)
	line("")
	line("### Verification")
	line("")
	for _, command := range packet.Commands {
		line("%s", command.Line())
	}
	if len(packet.Commands) == 0 {
		line("- none frozen")
	}
	line("")
	line("Run the tests of the packages you change that are not on the Linux CI job's EXCEPT list.")
	line("")
	line("### Rules")
	line("")
	line("- Branch from `%s`.", packet.DefaultBranch)
	line("- Push only to your own branch.")
	line("- Open one pull request into `%s`, ready, whose body says `Part of %s` and holds this line: `%s`", packet.DefaultBranch, partOf, Marker(packet.Task))
	line("- Say in its body what you ran with what result and what you could not run.")
	line("- Never merge anything, and never mark any other pull request ready.")
	return text.String()
}
