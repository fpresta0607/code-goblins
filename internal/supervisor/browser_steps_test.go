package supervisor

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/browserlogin"
)

// stepWords is the words of steps, in order.
func stepWords(steps []browserStep) []string {
	words := make([]string, 0, len(steps))
	for _, step := range steps {
		words = append(words, step.Words)
	}
	return words
}

// shopPage answers the board's look at a checkout page: a press at any place
// lands on the text inside its Checkout button, and the field its keys go to
// is Full name until fields says another.
func shopPage(fields *[]string) func(string, json.RawMessage) any {
	return func(method string, params json.RawMessage) any {
		var asked struct {
			Backend int `json:"backendNodeId"`
		}
		_ = json.Unmarshal(params, &asked)
		switch method {
		case "DOM.getNodeForLocation":
			return map[string]int{"backendNodeId": 7}
		case "Runtime.evaluate":
			return map[string]any{"result": map[string]string{"type": "object", "subtype": "node", "objectId": "focused"}}
		case "DOM.describeNode":
			return map[string]any{"node": map[string]int{"backendNodeId": 100 + len(*fields)}}
		case "Accessibility.getPartialAXTree":
			if asked.Backend == 7 {
				return map[string]any{"nodes": []map[string]any{
					{"nodeId": "text", "parentId": "button", "backendDOMNodeId": 7, "ignored": false, "role": map[string]string{"value": "generic"}, "name": map[string]string{"value": ""}},
					{"nodeId": "button", "parentId": "form", "backendDOMNodeId": 6, "ignored": false, "role": map[string]string{"value": "button"}, "name": map[string]string{"value": "Checkout"}},
					{"nodeId": "form", "backendDOMNodeId": 5, "ignored": false, "role": map[string]string{"value": "form"}, "name": map[string]string{"value": "Your order"}},
				}}
			}
			return map[string]any{"nodes": []map[string]any{
				{"nodeId": "field", "backendDOMNodeId": asked.Backend, "ignored": false, "role": map[string]string{"value": "textbox"}, "name": map[string]string{"value": (*fields)[len(*fields)-1]}},
			}}
		}
		return nil
	}
}

// A goblin's steps in its browser reach its view as it takes them: the page
// it opened by its host alone, the button it pressed, once for a double
// click, and each field it typed in, once for all the keys it typed there,
// never what it typed nor the rest of the address, and a new step once Tab
// moves it to another field (#3208).
func TestABrowsersStepsNameThePageItOpenedWhatItPressedAndTheFieldItTypedIn(t *testing.T) {
	// Arrange
	fields := []string{"Full name"}
	browser := newFakeBrowser(targetInfo{ID: "shop", Type: "page", Title: "Shop", URL: "https://shop.example.test/"})
	browser.answer = shopPage(&fields)
	chrome := &fakeGoblinChrome{browser: browser}
	board := newScreenBoard(t, screenService(t), chrome, false)
	view := board.open(t)
	view.next(t)
	hear := goblinCommands(t, board.service, chrome)
	send := func(method, params string) {
		hear(browserlogin.Command{Method: method, Target: "shop", Params: json.RawMessage(params)})
	}
	mouse := func(kind string, clicks int) {
		send("Input.dispatchMouseEvent", fmt.Sprintf(`{"type":%q,"x":120,"y":64,"button":"left","clickCount":%d}`, kind, clicks))
	}
	key := func(kind, text string) {
		send("Input.dispatchKeyEvent", fmt.Sprintf(`{"type":%q,"text":%q}`, kind, text))
	}
	named := func(words ...string) []screenSaid {
		return view.nextUntil(t, func(said screenSaid) bool { return slices.Equal(stepWords(said.Steps), words) })
	}

	// Act
	send("Page.navigate", `{"url":"https://shop.example.test/checkout?code=one-time-code"}`)
	mouse("mouseMoved", 0)
	mouse("mousePressed", 1)
	mouse("mouseReleased", 1)
	mouse("mousePressed", 2)
	mouse("mouseReleased", 2)
	told := named("Opened shop.example.test", "Pressed Checkout")
	key("keyDown", "S")
	key("keyUp", "")
	key("keyDown", "a")
	key("keyUp", "")
	send("Input.insertText", `{"text":"m Rivera"}`)
	told = append(named("Opened shop.example.test", "Pressed Checkout", "Typed in Full name"), told...)
	fields = append(fields, "Street address")
	send("Runtime.callFunctionOn", `{"functionDeclaration":"function() { this.focus(); }"}`)
	key("keyDown", "1")
	key("keyUp", "")
	told = append(named("Opened shop.example.test", "Pressed Checkout", "Typed in Full name", "Typed in Street address"), told...)
	fields = append(fields, "City")
	send("Input.dispatchKeyEvent", `{"type":"rawKeyDown","key":"Tab"}`)
	send("Input.dispatchKeyEvent", `{"type":"keyUp","key":"Tab"}`)
	key("keyDown", "L")
	told = append(named("Opened shop.example.test", "Pressed Checkout", "Typed in Full name", "Typed in Street address", "Typed in City"), told...)

	// Assert
	last := told[0]
	if !last.IsStepping || slices.IndexFunc(last.Steps, func(step browserStep) bool { return step.Number < 1 || step.Number > 5 }) >= 0 {
		t.Fatalf("told %s, want five steps numbered from 1, the newest underway", last.raw)
	}
	for _, said := range told {
		for _, typed := range []string{"one-time-code", "checkout", "Rivera", `"S"`, `"L"`} {
			if strings.Contains(said.raw, typed) {
				t.Fatalf("told %s, which carries %s, want no more than the host and never what was typed", said.raw, typed)
			}
		}
	}
	if detached := len(browser.named("Target.detachFromTarget")); detached != 4 {
		t.Fatalf("the board's look detached %d times, want once for each of its 4 looks", detached)
	}
}

// The board names a step from the page as the goblin's command finds it,
// before the command goes on to the browser, since a press on a link can
// leave the page it pressed on for one with another control at that place.
func TestABrowsersStepIsNamedFromThePageItsCommandActsOn(t *testing.T) {
	// Arrange
	fields := []string{"Full name"}
	shop := shopPage(&fields)
	var hasLeft atomic.Bool
	browser := newFakeBrowser(targetInfo{ID: "shop", Type: "page", Title: "Shop", URL: "https://shop.example.test/"})
	browser.answer = func(method string, params json.RawMessage) any {
		if hasLeft.Load() && method == "Accessibility.getPartialAXTree" {
			return map[string]any{"nodes": []map[string]any{
				{"nodeId": "banner", "backendDOMNodeId": 7, "ignored": false, "role": map[string]string{"value": "button"}, "name": map[string]string{"value": "Accept cookies"}},
			}}
		}
		return shop(method, params)
	}
	chrome := &fakeGoblinChrome{browser: browser}
	board := newScreenBoard(t, screenService(t), chrome, false)
	hear := goblinCommands(t, board.service, chrome)

	// Act: the press goes on, and its link leaves the page.
	hear(browserlogin.Command{Method: "Input.dispatchMouseEvent", Target: "shop", Params: json.RawMessage(`{"type":"mousePressed","x":120,"y":64,"button":"left","clickCount":1}`)})
	hasLeft.Store(true)
	steps, _ := board.service.screens.stepsOf(board.browser)

	// Assert
	if words := stepWords(steps); !slices.Equal(words, []string{"Pressed Checkout"}) {
		t.Fatalf("steps = %q as the press went on, want it named from the page it pressed on", words)
	}
}

// A goblin's keys into one field are one step until a key that types
// nothing, such as Tab, may move it to another, as any command but its keys
// does, while a key's release changes nothing.
func TestTypingIntoOneFieldEndsAtAKeyThatTypesNothing(t *testing.T) {
	for _, test := range []struct {
		name, method, params string
		wasTyping, isTyping  bool
	}{
		{"text", "Input.insertText", `{"text":"a"}`, false, true},
		{"a key that types", "Input.dispatchKeyEvent", `{"type":"keyDown","text":"a"}`, false, true},
		{"a key's release while typing", "Input.dispatchKeyEvent", `{"type":"keyUp"}`, true, true},
		{"Tab's release", "Input.dispatchKeyEvent", `{"type":"keyUp","key":"Tab"}`, false, false},
		{"Tab", "Input.dispatchKeyEvent", `{"type":"rawKeyDown","key":"Tab"}`, true, false},
		{"a press", "Input.dispatchMouseEvent", `{"type":"mousePressed","clickCount":1}`, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			isTyping := typingAfter(browserlogin.Command{Method: test.method, Target: "page", Params: json.RawMessage(test.params)}, test.wasTyping)

			// Assert
			if isTyping != test.isTyping {
				t.Fatalf("typing = %t, want %t", isTyping, test.isTyping)
			}
		})
	}
}

// A step the board cannot name, as on a page that does not answer its look,
// keeps the plain words it was told with.
func TestABrowsersStepItCannotNameKeepsItsPlainWords(t *testing.T) {
	// Arrange
	browser := newFakeBrowser(targetInfo{ID: "shop", Type: "page", Title: "Shop", URL: "https://shop.example.test/"})
	chrome := &fakeGoblinChrome{browser: browser}
	board := newScreenBoard(t, screenService(t), chrome, false)
	hear := goblinCommands(t, board.service, chrome)

	// Act
	hear(browserlogin.Command{Method: "Input.dispatchMouseEvent", Target: "shop", Params: json.RawMessage(`{"type":"mousePressed","x":5,"y":6,"clickCount":1}`)})
	hear(browserlogin.Command{Method: "Input.insertText", Target: "shop", Params: json.RawMessage(`{"text":"secret"}`)})
	eventually(t, "both looks ending", func() bool { return len(browser.named("Target.detachFromTarget")) == 2 })
	steps, _ := board.service.screens.stepsOf(board.browser)

	// Assert
	if words := stepWords(steps); !slices.Equal(words, []string{"Pressed on the page", "Typed in a field"}) {
		t.Fatalf("steps = %q, want the plain words", words)
	}
}

// A view is told its goblin's last 50 steps, numbered from its browser's
// start, so a long run never fills it.
func TestABrowsersViewIsToldItsLast50Steps(t *testing.T) {
	// Arrange
	chrome := &fakeGoblinChrome{browser: newFakeBrowser(targetInfo{ID: "shop", Type: "page", URL: "https://shop.example.test/"})}
	board := newScreenBoard(t, screenService(t), chrome, false)
	view := board.open(t)
	view.next(t)
	hear := goblinCommands(t, board.service, chrome)

	// Act
	for page := 1; page <= 55; page++ {
		hear(browserlogin.Command{Method: "Page.navigate", Target: "shop", Params: json.RawMessage(fmt.Sprintf(`{"url":"https://page%d.example.test/"}`, page))})
	}
	told := view.nextUntil(t, func(said screenSaid) bool { return len(said.Steps) > 0 && said.Steps[len(said.Steps)-1].Number == 55 })[0]

	// Assert
	if len(told.Steps) != 50 || told.Steps[0] != (browserStep{Number: 6, Words: "Opened page6.example.test"}) {
		t.Fatalf("told %d steps from %+v, want the last 50 from step 6", len(told.Steps), told.Steps[0])
	}
}

// The newest step reads as underway while its goblin uses its browser, and
// its view hears once it no longer does.
func TestABrowsersNewestStepIsUnderwayOnlyWhileItsGoblinUsesIt(t *testing.T) {
	// Arrange
	chrome := &fakeGoblinChrome{browser: newFakeBrowser(targetInfo{ID: "shop", Type: "page", URL: "https://shop.example.test/"})}
	board := newScreenBoard(t, screenService(t), chrome, false)
	board.service.screens.inUse = 200 * time.Millisecond
	view := board.open(t)
	view.next(t)
	hear := goblinCommands(t, board.service, chrome)

	// Act
	hear(browserlogin.Command{Method: "Page.navigate", Target: "shop", Params: json.RawMessage(`{"url":"https://shop.example.test/cart"}`)})
	underway := view.nextUntil(t, func(said screenSaid) bool { return len(said.Steps) == 1 })[0]
	done := view.nextUntil(t, func(said screenSaid) bool { return !said.IsStepping })[0]

	// Assert
	if !underway.IsStepping || len(done.Steps) != 1 {
		t.Fatalf("told %s then %s, want the step underway, then done", underway.raw, done.raw)
	}
}

// Only a command that does something a person would name is a step.
func TestOnlyACommandThatDoesSomethingIsAStep(t *testing.T) {
	for _, test := range []struct {
		name, method, params string
		isTyping             bool
		words                string
	}{
		{"an address", "Page.navigate", `{"url":"https://shop.example.test/a?b=c"}`, false, "Opened shop.example.test"},
		{"a new tab with an address", "Target.createTarget", `{"url":"https://docs.example.test/"}`, false, "Opened docs.example.test"},
		{"a new blank tab", "Target.createTarget", `{"url":"about:blank"}`, false, ""},
		{"a file", "Page.navigate", `{"url":"file:///C:/report.html"}`, false, "Opened a page"},
		{"a reload", "Page.reload", `{}`, false, "Reloaded the page"},
		{"a press", "Input.dispatchMouseEvent", `{"type":"mousePressed","clickCount":1}`, false, "Pressed on the page"},
		{"a double click's second press", "Input.dispatchMouseEvent", `{"type":"mousePressed","clickCount":2}`, false, ""},
		{"a move", "Input.dispatchMouseEvent", `{"type":"mouseMoved"}`, false, ""},
		{"a key that types", "Input.dispatchKeyEvent", `{"type":"keyDown","text":"a"}`, false, "Typed in a field"},
		{"a key after keys", "Input.dispatchKeyEvent", `{"type":"keyDown","text":"b"}`, true, ""},
		{"a key that types nothing", "Input.dispatchKeyEvent", `{"type":"rawKeyDown","key":"Enter"}`, false, ""},
		{"a key's release", "Input.dispatchKeyEvent", `{"type":"keyUp","text":"a"}`, false, ""},
		{"text", "Input.insertText", `{"text":"hello"}`, false, "Typed in a field"},
		{"a script", "Runtime.evaluate", `{"expression":"1"}`, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			words, _, _ := commandStep(browserlogin.Command{Method: test.method, Target: "page", Params: json.RawMessage(test.params)}, test.isTyping)

			// Assert
			if words != test.words {
				t.Fatalf("step = %q, want %q", words, test.words)
			}
		})
	}
}

// A step's name is one line of at most 60 characters.
func TestAStepsNameIsOneShortLine(t *testing.T) {
	for _, test := range []struct{ name, want string }{
		{"  Continue \n to   payment ", "Continue to payment"},
		{strings.Repeat("a", 60), strings.Repeat("a", 60)},
		{strings.Repeat("é", 61), strings.Repeat("é", 59) + "…"},
	} {
		if got := stepName(test.name); got != test.want {
			t.Fatalf("stepName(%q) = %q, want %q", test.name, got, test.want)
		}
	}
}
