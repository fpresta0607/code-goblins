package supervisor

import (
	"cmp"
	"crypto/subtle"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
)

// The most pictures a goblin's group holds in the CEO's pane.
const highlightsPerGoblin = 4

// Highlight is a picture one of a goblin's calls read, took or made, which
// the CEO's pane draws from the route the goblin's own chat reads it from:
// its id, the call's tool, the name of the file or page it shows, and when.
type Highlight struct {
	ID   string    `json:"id"`
	Tool string    `json:"tool"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

// GoblinHighlights is one goblin's group in the CEO's pane: its task and
// generation, the conversation its pictures belong to, and those pictures,
// newest first.
type GoblinHighlights struct {
	Task         string      `json:"task"`
	Generation   string      `json:"generation"`
	Conversation string      `json:"conversation"`
	Pictures     []Highlight `json:"pictures"`
}

// The phases of a task whose goblin is not at work, which has no group.
var restingPhases = []string{"queued", "paused", "failed", "done", "merged", "stopped", "ended", "settled"}

// The picture files a call can name, and the tools that read one by its
// file: Claude Code's and pi's Read and Codex's view_image. A page is named
// by its address only by a connector's tool, such as a browser's screenshot.
var pictureFiles = []string{".png", ".jpg", ".jpeg", ".gif", ".webp"}
var pictureReaders = []string{"read", "view_image"}

// The words of a tool, a file or an address that name a screen that could
// show a secret: a sign-in or account page, a password, secret, token, key,
// credential or cookie, a settings or billing page, a vault or a one-time
// code, a terminal, console or shell, or a whole desktop. A word that starts
// with one of secretStems names one, as authentication, LoginPage and tokens
// do, and so does one of secretWords whole, which as a stem would also catch
// ordinary words such as keyboard; signedPairs are the same said in two words.
var secretStems = []string{
	"login", "logon", "logout", "signin", "signon", "signup", "signout", "auth", "oauth",
	"password", "passwd", "passphrase", "passkey", "secret", "token", "apikey", "privatekey", "credential", "cookie",
	"setting", "preference", "account", "billing", "payment", "vault", "terminal", "console", "powershell",
}
var secretWords = []string{"sso", "ssh", "key", "keys", "otp", "totp", "mfa", "env", "shell", "shells", "pwsh", "cmd", "bash", "desktop", "computer"}
var signedPairs = [][2]string{{"sign", "in"}, {"sign", "on"}, {"sign", "up"}, {"sign", "out"}, {"log", "in"}, {"log", "on"}, {"log", "out"}, {"api", "key"}, {"api", "keys"}, {"2", "fa"}}

// words splits text into its lowercase words: at punctuation, between
// letters and digits, and at a capital that starts a word, after a lowercase
// letter or at the end of a run of capitals, as ApiKeys is api and keys,
// HTTPSettings http and settings, and token1 token and 1.
func words(text string) []string {
	var split []string
	var word []rune
	end := func() {
		if len(word) > 0 {
			split = append(split, strings.ToLower(string(word)))
			word = word[:0]
		}
	}
	runes := []rune(text)
	for at, each := range runes {
		if !unicode.IsLetter(each) && !unicode.IsDigit(each) {
			end()
			continue
		}
		if at > 0 {
			prior := runes[at-1]
			isNextLower := at+1 < len(runes) && unicode.IsLower(runes[at+1])
			switch {
			case unicode.IsDigit(each) != unicode.IsDigit(prior):
				end()
			case unicode.IsUpper(each) && (unicode.IsLower(prior) || unicode.IsUpper(prior) && isNextLower):
				end()
			}
		}
		word = append(word, each)
	}
	end()
	return split
}

// namesASecret says whether text holds a word that names a screen that could
// show a secret.
func namesASecret(text string) bool {
	split := words(text)
	for at, word := range split {
		isStem := slices.ContainsFunc(secretStems, func(stem string) bool { return strings.HasPrefix(word, stem) })
		if isStem || slices.Contains(secretWords, word) || at > 0 && slices.Contains(signedPairs, [2]string{split[at-1], word}) {
			return true
		}
	}
	return false
}

// highlightName is the name the CEO's pane shows a call's picture by, and
// whether it shows it at all: only when a tool that reads a picture file
// names its file, or a connector's tool names the page it shows, and neither
// the tool nor that name names a screen that could show a secret. A command
// is never shown, since its picture can be any screen. A file is named by its
// own name and a page by its address's host and path, never its query, which
// is screened all the same.
func highlightName(tool, subject string) (string, bool) {
	subject = strings.TrimSpace(subject)
	if namesASecret(tool) || namesASecret(subject) {
		return "", false
	}
	if strings.HasPrefix(tool, "mcp__") {
		address, err := url.Parse(subject)
		if err != nil || address.Scheme != "https" && address.Scheme != "http" || address.Host == "" {
			return "", false
		}
		return strings.TrimSuffix(address.Host+address.Path, "/"), true
	}
	name := filepath.Base(strings.ReplaceAll(subject, `\`, "/"))
	if !slices.Contains(pictureReaders, strings.ToLower(tool)) || !slices.Contains(pictureFiles, strings.ToLower(filepath.Ext(name))) {
		return "", false
	}
	return name, true
}

// goblinHighlights is the pictures of a goblin's messages its CEO's pane
// shows, newest first and at most highlightsPerGoblin: those its calls read,
// took or made that highlightName lets through, and never one pasted into a
// prompt, which can be any screen of his.
func goblinHighlights(messages []fleettree.Message) []Highlight {
	var kept []Highlight
	for _, message := range slices.Backward(messages) {
		for _, block := range slices.Backward(message.Blocks) {
			name, isShown := highlightName(block.Tool, block.Subject)
			if block.Kind != fleettree.BlockCall || !isShown {
				continue
			}
			for _, picture := range slices.Backward(block.Pictures) {
				kept = append(kept, Highlight{ID: picture.ID, Tool: block.Tool, Name: name, At: message.At})
				if len(kept) == highlightsPerGoblin {
					return kept
				}
			}
		}
	}
	return kept
}

// orderedHighlights is the groups that hold a picture, the goblin with the
// newest picture first.
func orderedHighlights(groups []GoblinHighlights) []GoblinHighlights {
	kept := slices.DeleteFunc(groups, func(group GoblinHighlights) bool { return len(group.Pictures) == 0 })
	slices.SortStableFunc(kept, func(a, b GoblinHighlights) int {
		return cmp.Or(b.Pictures[0].At.Compare(a.Pictures[0].At), strings.Compare(a.Task, b.Task))
	})
	return kept
}

// highlights answers, with the board's token, the screened pictures of each
// working goblin's newest page of messages, one group per goblin, read from
// its session as its own chat reads its newest page, from the tail of a long
// conversation rather than the whole. A goblin whose session cannot be
// read now has no group: the pane is for looking, and its own chat says why.
func (h *HTTP) highlights(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("token")), []byte(h.Service.Instance)) != 1 {
		apiError(w, http.StatusForbidden, "Refresh the board before reading its messages")
		return
	}
	if h.Service.Options.Tree == nil {
		apiError(w, 503, "Messages cannot be read")
		return
	}
	groups := []GoblinHighlights{}
	for task, evaluation := range h.Service.Store.Snapshot().Tasks {
		if evaluation.Generation == "" || slices.Contains(restingPhases, evaluation.Phase) {
			continue
		}
		locate, err := h.messagesLocator(r.Context(), url.Values{"task": {task}, "generation": {evaluation.Generation}})
		if err != nil {
			continue
		}
		session, err := locate()
		if err != nil || session.Path == "" {
			continue
		}
		page, _, err := h.Service.Options.Tree.MessagePage(session.Path, -1)
		if err != nil {
			continue
		}
		groups = append(groups, GoblinHighlights{Task: task, Generation: evaluation.Generation, Conversation: page.Conversation, Pictures: goblinHighlights(page.Messages)})
	}
	respond(w, 200, struct {
		Goblins []GoblinHighlights `json:"goblins"`
	}{orderedHighlights(groups)})
}
