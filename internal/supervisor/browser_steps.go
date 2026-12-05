package supervisor

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fpresta0607/code-goblins/internal/browserlogin"
)

const (
	// browserSteps is how many of a goblin's last steps in its browser its
	// views are told of.
	browserSteps = 50
	// stepNaming bounds the board's look at what a step pressed or typed in,
	// which holds the goblin's command until it ends.
	stepNaming = time.Second
	// maxStepName is the most characters of a name a step carries.
	maxStepName = 60
	// stepObjects is the object group the board's look at a page holds its
	// one object in, released as it ends.
	stepObjects = "goblins-steps"
)

// browserStep is one thing a goblin did in its browser, in words for its
// views (#3208): a page it opened, by its host alone, since an address can
// carry a sign-in's code, what it pressed and the field it typed in, never
// what it typed, which may be a secret. Number counts its steps from its
// browser's start.
type browserStep struct {
	Number int    `json:"number"`
	Words  string `json:"words"`
}

// stepFinder names what a step acted on, from the board's own session on
// the page it acted on, or answers empty.
type stepFinder func(ctx context.Context, client screenClient, session string) string

// commandStep is the step command is, in words that need no look at its
// page, with what names it and the verb its name follows once named; empty
// for a command that is no step. A press counts once, not again for each
// click of a double click, and the keys typed into one field are one step,
// so a key starts one only when isTyping says the goblin was not already
// typing into a field.
func commandStep(command browserlogin.Command, isTyping bool) (words, verb string, find stepFinder) {
	var params struct {
		Type       string  `json:"type"`
		X          float64 `json:"x"`
		Y          float64 `json:"y"`
		ClickCount int     `json:"clickCount"`
		Text       string  `json:"text"`
		URL        string  `json:"url"`
	}
	if json.Unmarshal(command.Params, &params) != nil {
		return "", "", nil
	}
	switch command.Method {
	case "Page.navigate", "Target.createTarget":
		if isBlank(params.URL) {
			return "", "", nil
		}
		if host := pageHost(params.URL); host != "" {
			return "Opened " + host, "", nil
		}
		return "Opened a page", "", nil
	case "Page.reload":
		return "Reloaded the page", "", nil
	case "Input.dispatchMouseEvent":
		if params.Type != "mousePressed" || params.ClickCount > 1 {
			return "", "", nil
		}
		return "Pressed on the page", "Pressed", pressedAt(params.X, params.Y)
	case "Input.insertText", "Input.dispatchKeyEvent":
		if params.Text == "" || params.Type == "keyUp" || isTyping {
			return "", "", nil
		}
		return "Typed in a field", "Typed in", typedIn
	}
	return "", "", nil
}

// typingAfter says whether a goblin still types into one field after
// command, from wasTyping, whether it did before: text and a key that types
// keep it typing, a key's release changes nothing, and a key that types
// nothing, such as Tab, ends it, since it may move to another field, as any
// other command does.
func typingAfter(command browserlogin.Command, wasTyping bool) bool {
	switch command.Method {
	case "Input.insertText":
		return true
	case "Input.dispatchKeyEvent":
		var key struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(command.Params, &key) != nil {
			return false
		}
		if key.Type == "keyUp" {
			return wasTyping
		}
		return key.Text != ""
	}
	return false
}

// pressedAt names what is at x, y on a page: the control under that place,
// such as a button or a link, by its accessible name.
func pressedAt(x, y float64) stepFinder {
	return func(ctx context.Context, client screenClient, session string) string {
		var node struct {
			Backend int `json:"backendNodeId"`
		}
		if client.Call(ctx, session, "DOM.getNodeForLocation", map[string]any{"x": int(x), "y": int(y), "ignorePointerEventsNone": true}, &node) != nil || node.Backend == 0 {
			return ""
		}
		return controlName(ctx, client, session, node.Backend, true)
	}
}

// focusedField finds the element the page's keys go to, inside any shadow
// root it is in.
const focusedField = `(() => { let field = document.activeElement; while (field && field.shadowRoot && field.shadowRoot.activeElement) field = field.shadowRoot.activeElement; return field; })()`

// typedIn names the field a page's keys go to by its accessible name, its
// label or placeholder, and never reads its value.
func typedIn(ctx context.Context, client screenClient, session string) string {
	var focused struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if client.Call(ctx, session, "Runtime.evaluate", map[string]any{"expression": focusedField, "objectGroup": stepObjects}, &focused) != nil || focused.Result.ObjectID == "" {
		return ""
	}
	defer client.Call(ctx, session, "Runtime.releaseObjectGroup", map[string]string{"objectGroup": stepObjects}, nil)
	var described struct {
		Node struct {
			Backend int `json:"backendNodeId"`
		} `json:"node"`
	}
	if client.Call(ctx, session, "DOM.describeNode", map[string]string{"objectId": focused.Result.ObjectID}, &described) != nil || described.Node.Backend == 0 {
		return ""
	}
	return controlName(ctx, client, session, described.Node.Backend, false)
}

// namedRoles are the roles a step names what it acted on by: the controls a
// press or keys reach.
var namedRoles = []string{"button", "link", "checkbox", "radio", "switch", "tab", "menuitem", "menuitemcheckbox", "menuitemradio", "option", "combobox", "textbox", "searchbox", "slider", "spinbutton", "treeitem"}

// controlName is the accessible name of the control that node is, or with
// isWithin the nearest one it is inside of, such as a button around a
// press's text.
func controlName(ctx context.Context, client screenClient, session string, node int, isWithin bool) string {
	var tree struct {
		Nodes []axNode `json:"nodes"`
	}
	if client.Call(ctx, session, "Accessibility.getPartialAXTree", map[string]any{"backendNodeId": node, "fetchRelatives": isWithin}, &tree) != nil {
		return ""
	}
	at := slices.IndexFunc(tree.Nodes, func(each axNode) bool { return each.Backend == node })
	for seen := 0; at >= 0 && seen < len(tree.Nodes); seen++ {
		each := tree.Nodes[at]
		if name := stepName(each.Name.text()); !each.Ignored && name != "" && slices.Contains(namedRoles, each.Role.text()) {
			return name
		}
		if !isWithin || each.Parent == "" {
			break
		}
		at = slices.IndexFunc(tree.Nodes, func(candidate axNode) bool { return candidate.ID == each.Parent })
	}
	return ""
}

// axNode is a node of a page's accessibility tree, as a step reads it.
type axNode struct {
	ID      string  `json:"nodeId"`
	Parent  string  `json:"parentId"`
	Backend int     `json:"backendDOMNodeId"`
	Ignored bool    `json:"ignored"`
	Role    axValue `json:"role"`
	Name    axValue `json:"name"`
}

// axValue is a value of the accessibility tree, of which a step reads text.
type axValue struct {
	Value any `json:"value"`
}

func (v axValue) text() string {
	text, _ := v.Value.(string)
	return text
}

// stepName is name on one line, cut to maxStepName characters.
func stepName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(name) > maxStepName {
		name = strings.TrimSpace(string([]rune(name)[:maxStepName-1])) + "…"
	}
	return name
}
