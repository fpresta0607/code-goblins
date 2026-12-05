package cloudplace

import (
	"fmt"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/handoff"
	"github.com/fpresta0607/code-goblins/internal/tickets"
)

func fullPacket() Packet {
	return Packet{
		Task:          "dark-mode",
		Repository:    "owner/demo",
		Issue:         "https://github.com/owner/demo/issues/12",
		DefaultBranch: "main",
		Mode:          "direct-PR",
		Commands: []handoff.Command{
			{Text: "go test ./internal/cloudplace"},
			{Text: "go test ./cmd/goblins", IsWindowsOnly: true},
			{Text: "goblins gate test", NeedsGoblins: true},
			{Text: "goblins gate full", IsWindowsOnly: true, NeedsGoblins: true},
		},
	}
}

// The start packet names the issue as the whole ask, the repository and its
// default branch, the delivery mode, each frozen command with the notes the
// handoff gives it, and the rules, in that order.
func TestPacketTextNamesTheIssueTheVerificationAndTheRules(t *testing.T) {
	// Arrange
	packet := fullPacket()

	// Act
	text := packet.Text()

	// Assert
	inOrder := []string{
		"https://github.com/owner/demo/issues/12",
		"`owner/demo`",
		"default branch `main`",
		"Delivery mode: `direct-PR`.",
		"- `go test ./internal/cloudplace`\n",
		"- `go test ./cmd/goblins` (Windows only: its packages are on the Linux CI job's EXCEPT list)\n",
		"- `goblins gate test` (needs goblins, which a cloud session does not have)\n",
		"- `goblins gate full` (Windows only: its packages are on the Linux CI job's EXCEPT list; needs goblins, which a cloud session does not have)\n",
		"Run the tests of the packages you change that are not on the Linux CI job's EXCEPT list.",
		"Branch from `main`",
		"Push only to your own branch",
		"Open one pull request into `main`, ready",
		"`Part of #12`",
		Marker("dark-mode"),
		"what you ran with what result and what you could not run",
		"Never merge anything",
		"never mark any other pull request ready",
	}
	at := 0
	for _, want := range inOrder {
		found := strings.Index(text[at:], want)
		if found < 0 {
			t.Fatalf("packet has no %q after offset %d:\n%s", want, at, text)
		}
		at += found + len(want)
	}
	if !strings.HasPrefix(text, "## ") {
		t.Errorf("packet starts %q, want a heading line", strings.SplitN(text, "\n", 2)[0])
	}
}

// The pull request says it is part of the issue, by its repository too when
// that is not the repository the work lands in.
func TestPacketTextNamesTheIssuesRepositoryWhenItIsNotTheWorkRepository(t *testing.T) {
	for name, c := range map[string]struct {
		issue, want string
	}{
		"the repository of the work":  {"https://github.com/owner/demo/issues/12", "`Part of #12`"},
		"the same repository by case": {"https://github.com/Owner/Demo/issues/12", "`Part of #12`"},
		"another repository":          {"https://github.com/owner/issues/issues/12", "`Part of owner/issues#12`"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			packet := fullPacket()
			packet.Issue = c.issue

			// Act
			text := packet.Text()

			// Assert
			if !strings.Contains(text, c.want) {
				t.Errorf("packet has no %s:\n%s", c.want, text)
			}
		})
	}
}

func TestPacketTextSaysNoCommandIsFrozenWhenThereIsNone(t *testing.T) {
	// Arrange
	packet := fullPacket()
	packet.Commands = nil

	// Act
	text := packet.Text()

	// Assert
	if !strings.Contains(text, "- none frozen\n") {
		t.Errorf("packet has no none-frozen line:\n%s", text)
	}
}

// A start refuses a packet that holds what the screen of a public issue
// refuses, whichever repository it is for, and names the packet's line that
// holds it, so a frozen command that names a secret, a teammate or a path of
// this machine never reaches a cloud place.
func TestAPacketThatHoldsWhatTheScreenRefusesIsRefusedNamingItsLine(t *testing.T) {
	const credential = "plainvalue1234567890"
	screen := tickets.Screen{IsPublic: false, Private: []string{"secretproject"}, People: []string{"Jane Roe"}, Account: "owner", Secrets: []string{credential}}
	for name, c := range map[string]struct {
		command, want string
	}{
		"a credential value":         {"deploy --token " + credential, "credential value"},
		"a private key block start":  {"echo -----BEGIN " + "OPENSSH PRIVATE KEY-----", "private key"},
		"a key-shaped word":          {"deploy ghp_" + strings.Repeat("A1", 18), "shape of a key"},
		"a path on this machine":     {"C:" + string(rune(92)) + "Users" + string(rune(92)) + "x" + string(rune(92)) + "tool.exe", "path on this machine"},
		"a teammate's name":          {"echo Jane Roe", "a teammate"},
		"a mention other than owner": {"echo @someone-else", "mentions @someone-else"},
		"a private project's name":   {"cd secretproject", "names secretproject"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			packet := fullPacket()
			packet.Commands = []handoff.Command{{Text: c.command}}
			text := packet.Text()
			wantLine := 0
			for number, line := range strings.Split(text, "\n") {
				if strings.Contains(line, c.command) {
					wantLine = number + 1
				}
			}

			// Act
			refusal := handoff.Refusal(screen, text)

			// Assert
			if wantLine == 0 {
				t.Fatal("the packet does not carry its frozen command")
			}
			if !strings.HasPrefix(refusal, fmt.Sprintf("line %d of the packet is refused:", wantLine)) || !strings.Contains(refusal, c.want) {
				t.Errorf("refusal = %q, want line %d refused for %q", refusal, wantLine, c.want)
			}
			if strings.Contains(refusal, credential) {
				t.Errorf("refusal %q repeats the credential", refusal)
			}
		})
	}
}

func TestACleanPacketPassesTheScreen(t *testing.T) {
	// Arrange
	screen := tickets.Screen{IsPublic: false, Private: []string{"secretproject"}, People: []string{"Jane Roe"}, Account: "owner", Secrets: []string{"plainvalue1234567890"}}

	// Act
	refusal := handoff.Refusal(screen, fullPacket().Text())

	// Assert
	if refusal != "" {
		t.Errorf("refusal = %q, want none", refusal)
	}
}
