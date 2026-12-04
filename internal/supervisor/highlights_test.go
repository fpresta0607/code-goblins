package supervisor

import (
	"slices"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
)

func pictureCall(tool, subject string, ids ...string) fleettree.Block {
	block := fleettree.Block{Kind: fleettree.BlockCall, Tool: tool, Subject: subject, State: fleettree.CallDone}
	for _, id := range ids {
		block.Pictures = append(block.Pictures, fleettree.Picture{ID: id, MediaType: "image/png", Bytes: 1024})
	}
	return block
}

func pictureReply(at time.Time, blocks ...fleettree.Block) fleettree.Message {
	return fleettree.Message{Kind: fleettree.MessageReply, At: at, Blocks: blocks}
}

// A picture reaches the CEO's pane only when its call names the file or the
// page it shows and nothing in that name is a sign-in, settings, key or
// terminal screen, so a screenshot that could show a secret never does.
func TestHighlightNameKeepsOnlyPicturesThatCannotShowASecret(t *testing.T) {
	for _, tc := range []struct {
		name, tool, subject, want string
		isShown                   bool
	}{
		{"a page screenshot a goblin read", "Read", `shots\after-1440.png`, "after-1440.png", true},
		{"a concept picture by its full path", "Read", `C:\scratch\concepts\home-hero.webp`, "home-hero.webp", true},
		{"a word that only holds a refused one", "Read", "design.png", "design.png", true},
		{"a page by its address, without its query", "mcp__chrome__take_screenshot", "https://example.com/pricing?ref=a", "example.com/pricing", true},
		{"Codex's view_image of a file", "view_image", "out/board.jpg", "board.jpg", true},
		{"a sign-in page", "Read", "shots/sign-in.png", "", false},
		{"a login address", "mcp__chrome__take_screenshot", "https://example.com/login", "", false},
		{"a key page in camel case", "Read", "shots/ApiKeys.png", "", false},
		{"a settings page", "Read", "shots/settings-dark.png", "", false},
		{"a token in an address's query", "mcp__chrome__take_screenshot", "https://example.com/page?token=abc", "", false},
		{"a terminal", "Read", "shots/terminal_after.png", "", false},
		{"a console", "Read", "shots/console.png", "", false},
		{"a credential card", "Read", "shots/credential-card.png", "", false},
		{"a screenshot that names no page", "mcp__claude-in-chrome__computer", "", "", false},
		{"a desktop tool with a file", "mcp__computer-use__screenshot", "shots/home.png", "", false},
		{"a command that printed a picture", "Bash", "npx playwright test", "", false},
		{"a file that is no picture", "Read", "notes/plan.md", "", false},
		{"a Codex command that names a picture file", "exec_command", "some-cli capture --out shot.png", "", false},
		{"a connector's tool that names a file", "mcp__chrome__take_screenshot", "shots/home.png", "", false},
		{"a token with a number", "Read", "shots/token1.png", "", false},
		{"a login with a number", "Read", "shots/login2.png", "", false},
		{"settings after an acronym", "Read", "shots/HTTPSettings.png", "", false},
		{"an authentication step", "Read", "shots/authentication-step2.png", "", false},
		{"a login page in one word", "Read", "shots/LoginPage.png", "", false},
		{"a passkey", "Read", "shots/passkey.png", "", false},
		{"an ssh key page", "Read", "shots/ssh.png", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got, isShown := highlightName(tc.tool, tc.subject)

			// Assert
			if got != tc.want || isShown != tc.isShown {
				t.Errorf("highlightName(%q, %q) = %q, %t; want %q, %t", tc.tool, tc.subject, got, isShown, tc.want, tc.isShown)
			}
		})
	}
}

// A goblin's highlights are the screened pictures of its calls, newest first
// and at most four, and never a picture he pasted into its prompt.
func TestGoblinHighlightsAreItsNewestScreenedCallPictures(t *testing.T) {
	// Arrange
	start := time.Date(2026, 12, 3, 23, 0, 0, 0, time.UTC)
	pasted := fleettree.Message{Kind: fleettree.MessagePrompt, At: start, Pictures: []fleettree.Picture{{ID: "pasted", MediaType: "image/png"}}}
	messages := []fleettree.Message{
		pasted,
		pictureReply(start.Add(time.Minute), pictureCall("Read", "shots/one.png", "one"), pictureCall("Read", "shots/sign-in.png", "secret")),
		pictureReply(start.Add(2*time.Minute), pictureCall("Read", "shots/two.png", "two"), pictureCall("Bash", "npm test")),
		pictureReply(start.Add(3*time.Minute), pictureCall("Read", "shots/three.png", "three", "four"), pictureCall("Read", "shots/five.png", "five")),
	}

	// Act
	got := goblinHighlights(messages)

	// Assert
	var ids, names []string
	for _, each := range got {
		ids, names = append(ids, each.ID), append(names, each.Name)
	}
	if want := []string{"five", "four", "three", "two"}; !slices.Equal(ids, want) {
		t.Errorf("highlights = %v; want %v", ids, want)
	}
	if want := []string{"five.png", "three.png", "three.png", "two.png"}; !slices.Equal(names, want) {
		t.Errorf("names = %v; want %v", names, want)
	}
	if got[0].Tool != "Read" || !got[0].At.Equal(start.Add(3*time.Minute)) {
		t.Errorf("newest = %+v; want its call's tool and its reply's time", got[0])
	}
}

// One group per goblin, the goblin with the newest picture first, and none
// for a goblin whose pictures were all screened out.
func TestHighlightGroupsPutTheNewestGoblinFirst(t *testing.T) {
	// Arrange
	start := time.Date(2026, 12, 3, 23, 0, 0, 0, time.UTC)
	groups := []GoblinHighlights{
		{Task: "older", Pictures: []Highlight{{ID: "a", At: start}}},
		{Task: "empty"},
		{Task: "newer", Pictures: []Highlight{{ID: "b", At: start.Add(time.Minute)}}},
	}

	// Act
	got := orderedHighlights(groups)

	// Assert
	var tasks []string
	for _, group := range got {
		tasks = append(tasks, group.Task)
	}
	if want := []string{"newer", "older"}; !slices.Equal(tasks, want) {
		t.Errorf("groups = %v; want %v", tasks, want)
	}
}
