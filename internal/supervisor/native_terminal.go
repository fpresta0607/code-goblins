package supervisor

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/fpresta0607/code-goblins/internal/awake"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/vtscreen"
)

// The sizes a view may give a terminal: a smaller one was measured while the
// view was hidden, and a larger one is no window.
const (
	minTerminalCols, minTerminalRows = 20, 5
	maxTerminalCols, maxTerminalRows = 1000, 500
)

// relayMessage bounds one output message to a view.
const relayMessage = 256 << 10

// screenSettle is how long after output the relay reads the screen to tell
// its views whether the harness asks, has a screen open or runs a turn.
// Further output does not postpone that read.
const screenSettle = 300 * time.Millisecond

// screenAtOpen is how long after a view opens its relay reads the screen: at
// once, and a test holds the read back so output follows the opening first.
var screenAtOpen time.Duration

// nativeRelay is one view's side of a native terminal: the output read from
// the host and not yet sent, the sizes the terminal took at their places in
// it, and how much of what was sent the view has acknowledged. One goroutine
// writes to the view, and each size goes out between the output before it and
// the output after it, as the host told it.
type nativeRelay struct {
	mu      sync.Mutex
	pending []byte
	// received counts every output byte read from the host, and sent and
	// acked the ones sent to the view and acknowledged by it.
	received, sent, acked int64
	sizes                 []relaySize
	// history tells the view, before any output, how many of the bytes that
	// follow replay the terminal's history.
	history []byte
	// unread tells the view whether key presses sit unread in the terminal's
	// input, while the view has not been told that yet.
	unread []byte
	// held tells the view whether typing is held, and why, while the view has
	// not been told that yet.
	held []byte
	// entered tells the view whether the Enter it asked for a message typed
	// as keys was pressed, while the view has not been told that yet.
	entered []byte
	// screen tells the view what its harness's screen shows, while the view
	// has not been told that yet, told is what the view was last told,
	// and looking says a read of the screen is due. screenAt is how much
	// output had been received when the screen was read: the report goes out
	// only once that output has, since a panel's rows are the screen's own
	// text and must never reach the view ahead of output its window holds.
	screen     []byte
	screenAt   int64
	told       []byte
	looking    bool
	submission string
	// closing is how the view closes once everything before it is sent.
	closing *websocket.CloseError
	wake    chan struct{}
}

// screenState is what a view is told of its harness's screen: whether the
// harness waits on an answer at a screen of its own, and whether something of
// its own is open in its input line's place or a turn is running. Panel is
// what is open, read so the board can offer it as a list he picks from, and
// Mode the permission mode its composer's footer names, which Shift+Tab
// cycles. HasDraft says its prompt line holds words never sent, as he types
// them in the terminal itself or as a harness puts them back when stopped,
// which anything typed now would join, read as a delivery reads them, so the
// board's box holds a message rather than typing it onto them. Doing is what its turn row says it is doing, as
// Claude Code's whimsical verb, which the board shows beside its dither.
// Status is the context gauge and notices it draws over its composer, and
// Retry the failure and attempt its turn row shows while it waits to send a
// request again, which the board's chat shows as the terminal does (#2236).
type screenState struct {
	Asking     bool            `json:"asking"`
	Open       bool            `json:"open"`
	Working    bool            `json:"working"`
	Submission string          `json:"submission"`
	HasStarted bool            `json:"started,omitempty"`
	Panel      *harness.Panel  `json:"panel,omitempty"`
	Mode       string          `json:"mode,omitempty"`
	HasDraft   bool            `json:"draft,omitempty"`
	Doing      string          `json:"doing,omitempty"`
	Status     *harness.Status `json:"status,omitempty"`
	Retry      *harness.Retry  `json:"retry,omitempty"`
}

// relaySize is a size to tell the view once the output before it is sent.
type relaySize struct {
	at      int64
	message []byte
}

// heldNotice tells a view whether typing is held, by custody, and why: a gate
// that owns the task, or a worktree on a detached HEAD it cannot prove fresh
// (#1987). An empty reason says typing is no longer held.
func heldNotice(custody error) []byte {
	notice := struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
	}{Type: "held"}
	if custody != nil {
		notice.Reason = custody.Error()
	}
	data, _ := json.Marshal(notice)
	return data
}

func (r *nativeRelay) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// size queues the terminal's size at the end of the output read so far. The
// caller holds r.mu.
func (r *nativeRelay) size(cols, rows int) {
	r.sizes = append(r.sizes, relaySize{at: r.received, message: []byte(fmt.Sprintf(`{"type":"size","cols":%d,"rows":%d}`, cols, rows))})
}

// announce tells every view of the terminal key names, the sender's too, the
// size the terminal took, for a host from before hosts told their viewers
// each resize themselves.
func (h *HTTP) announce(key string, cols, rows int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for relay := range h.relays[key] {
		relay.mu.Lock()
		relay.size(cols, rows)
		relay.mu.Unlock()
		relay.signal()
	}
}

// nativeTerminal relays one view of a native task's terminal, or of the
// registered CEO's, over a WebSocket: the host's output goes out as binary
// messages, typing comes back as binary messages, and a resize or an
// acknowledgement as a JSON text message. The host's history comes first; a view repaints the screen by
// sending its size, since the pseudo console redraws its whole window on every
// resize. Every view, the one that sent it too, is told each size the
// terminal took at its place in the output, whichever viewer resized it, so
// it draws each output at the size it was written for. A view is told as
// `{"type":"unread","unread":true}` when key presses have sat unread in the
// terminal's input, as a busy program leaves them, and with false once its
// program has read them. The view is sent
// at most terminalWindow bytes it has not acknowledged, and one that falls
// terminalBacklog bytes behind is closed so it reconnects, so the host never
// waits on a slow window and no byte is dropped from a view that stays. The
// view is bound to its terminal once, when it connects, by the host's own
// pipe, so a key costs no check and starts no process; what it is bound to is
// checked again on every tick. While custody holds typing, as a gate that
// owns the task does, the view stays open and live: it is told
// `{"type":"held","reason":"..."}` when it opens and whenever that changes,
// an empty reason once typing is free, and its typing and resizes are
// dropped. xterm sends input by itself, a focus report or a reply to a query
// the replayed history holds, so closing the view on input under custody
// closed every view of a task a gate owned as it opened (#1304). For a
// harness whose screens it knows, the relay reads the terminal's screen as
// the view opens and soon after output, and tells the view as
// `{"type":"screen","asking":true,"open":true,"working":false}` when that changes: asking
// while the harness waits on an answer at a screen of its own, which only its
// terminal takes, as Claude Code's permission prompt, and open while
// something of its own is drawn in its input line's place, as a picker, a
// panel or that question, and working while a turn runs. While something is
// open the report carries it as a panel: its rows, its choices with the one in
// focus, and the keys its footer names (harness.ReadPanel), so the board offers
// it as a list he picks from, and the terminal's columns as its screen was
// read, where its words wrapped. A message the view typed as keys takes its
// Enter from the relay (#2848): the view asks with
// `{"type":"enter","submission":"...","text":"..."}` as it types the words,
// and the relay waits for them to show on the terminal's screen and settle
// before it presses Enter, as the board's own typed deliveries wait before
// their submit key, beside the view's input and acknowledgements, which go
// on meanwhile. It presses Enter only while typing is free, the submission
// is the one it took last, no question takes the prompt line's place and
// that line holds the message's words alone, and tells the view as
// `{"type":"entered","submission":"...","pressed":true,"typed":true}` whether
// it did, and whether it typed keys since it took that submission. A
// goblin's session on stream-json pipes has no terminal, and streamView
// relays its view instead.
// custodyProbeBudget is how long a custody check has. no-mistakes'
// sync --check reads the whole branch state and takes several seconds, and a
// probe shorter than it reports every check as a failure of the check rather
// than of custody.
const custodyProbeBudget = 8 * time.Second

// custodyUnasked is the hold a view opens on, before any custody answer has
// arrived: nothing is typed until one does, and the composer keeps what he
// writes as a board action meanwhile.
var custodyUnasked = errors.New("the gate has not answered yet")

func (h *HTTP) nativeTerminal(w http.ResponseWriter, r *http.Request) {
	// A browser cannot send the board's token in a WebSocket header, so it
	// comes in the query.
	if r.Header.Get("Origin") != "http://"+h.Host || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("token")), []byte(h.Service.Instance)) != 1 {
		apiError(w, 403, "Refresh the board before opening a terminal")
		return
	}
	view, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer view.CloseNow()
	// From here every refusal closes the view with its reason, which a
	// browser can read where it cannot read a refused upgrade's body.
	select {
	case h.nativeSlots <- struct{}{}:
		defer func() { <-h.nativeSlots }()
	default:
		_ = view.Close(websocket.StatusTryAgainLater, "Too many terminal views are open.")
		return
	}
	// A terminal on another of his machines opens only on his own boards,
	// refused before anything about it is read.
	if r.URL.Query().Get("machine") != "" && h.isOffHisBoards(r) {
		_ = view.Close(websocket.StatusPolicyViolation, ONLY_HIS_BOARDS)
		return
	}
	binding, err := h.Service.nativeBinding(r.URL.Query())
	if err != nil {
		_ = view.Close(closeCode(err), err.Error())
		return
	}
	if binding.localOnly != "" && offMachine(r, h.Host) != "" {
		_ = view.Close(websocket.StatusPolicyViolation, binding.localOnly)
		return
	}
	// A goblin's session shows on the board as soon as its start or resume
	// writes it, a second or more before its terminal's host runs, so its
	// view waits for the host while the start or resume runs.
	var record host.Record
	for {
		isLaunching := binding.isLaunching != nil && binding.isLaunching()
		record, err = host.ReadRecord(binding.dir, binding.id)
		if err == nil || !isLaunching {
			break
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(launchWatchEvery):
		}
	}
	if err != nil {
		_ = view.Close(websocket.StatusNormalClosure, "No terminal is running for "+binding.name+".")
		return
	}
	if record.Stream {
		h.streamView(r.Context(), view, binding, record)
		return
	}
	// A host that did not answer may be starting or busy, so the view tries
	// again, as the board does for a view that may come back.
	terminal, err := host.Watch(record)
	// A terminal from before turn tracking cannot say which turn a submission
	// started, so it is read and typed into like any other and only that
	// evidence is skipped. Refusing its input would leave a composer he can
	// see and press untypable until he restarts the terminal.
	untracked := errors.Is(err, host.ErrNoTurnEvidence)
	if untracked {
		terminal, err = host.View(record)
	}
	if err != nil {
		_ = view.Close(websocket.StatusTryAgainLater, "The terminal of "+binding.name+" did not answer.")
		return
	}
	defer terminal.Close()
	_ = terminal.MarkHis()

	// entering counts the waits for a typed message's Enter, which end once
	// the view has gone, before the terminal they press it in is closed.
	var entering sync.WaitGroup
	defer entering.Wait()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// mu guards custody: the hold until a first answer arrives, then the latest
	// one. Its non-nil guard is what keeps queued and raw input out of a branch
	// the gate may own, so no second state variable exists.
	var mu sync.Mutex
	custody := error(custodyUnasked)
	// asked closes once the first answer has arrived, so input typed while it
	// was still being read waits for it instead of being dropped.
	asked := make(chan struct{})
	var askOnce sync.Once
	// The relay opens before custody is asked, so history, scrolling and the
	// composer never wait on a check the gate answers slowly. Until the first
	// answer arrives nothing is released: typing stays held, which is what
	// keeps queued and raw input out of a branch the gate may own.
	relay := &nativeRelay{wake: make(chan struct{}, 1), history: []byte(fmt.Sprintf(`{"type":"history","bytes":%d}`, terminal.History())), looking: true}
	// Opened before any custody answer exists, and held until one says the
	// branch is the goblin's: a check the gate answers slowly must never keep
	// history, scrolling or the composer waiting, while nothing is released
	// into a branch the gate may own. Nothing is said about that first hold,
	// which lasts one check: a notice that always flashed up and cleared would
	// break the history it is drawn beside. A hold that lasts is announced by
	// the answer that finds it.
	look := time.AfterFunc(screenAtOpen, func() {
		relay.mu.Lock()
		relay.looking = false
		submission := relay.submission
		relay.mu.Unlock()
		if binding.harness == nil {
			return
		}
		screens, readable := harness.NativeScreens(harness.Kind(binding.harness()))
		if !readable {
			return
		}
		rows, observed, hasStarted, err := terminal.Screen(record, submission)
		if err != nil {
			return
		}
		state := screenState{Asking: screens.IsAsking(rows), Open: screens.IsOpen(rows), Working: screens.IsWorking(rows), Submission: observed, HasStarted: hasStarted}
		if state.Open {
			cols := 0
			for _, row := range rows {
				cols = max(cols, vtscreen.Width(row))
			}
			panel := harness.ReadPanel(rows, cols)
			state.Panel = &panel
		}
		state.Mode = screens.Mode(rows)
		state.HasDraft = screens.ComposerHoldsText(rows)
		state.Doing = screens.WorkingWords(rows)
		if status, isShown := screens.Status(rows); isShown {
			state.Status = &status
			if slices.ContainsFunc(status.Notices, func(notice harness.Notice) bool { return notice.Check == "update" }) {
				h.Service.noticeUpdateFailure(harness.Kind(binding.harness()))
			}
		}
		if retry, isRetrying := screens.Retry(rows); isRetrying {
			state.Retry = &retry
		}
		message, _ := json.Marshal(struct {
			Type string `json:"type"`
			screenState
		}{"screen", state})
		relay.mu.Lock()
		if submission == relay.submission && !bytes.Equal(relay.told, message) {
			relay.told = message
			relay.screen = message
			relay.screenAt = relay.received
		}
		relay.mu.Unlock()
		relay.signal()
	})
	defer look.Stop()
	h.mu.Lock()
	if h.relays[binding.key] == nil {
		h.relays[binding.key] = map[*nativeRelay]struct{}{}
	}
	h.relays[binding.key][relay] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.relays[binding.key], relay)
		if len(h.relays[binding.key]) == 0 {
			delete(h.relays, binding.key)
		}
		h.mu.Unlock()
	}()

	go func() {
		defer relay.signal()
		for {
			event, err := terminal.Next()
			relay.mu.Lock()
			switch {
			case err != nil:
				relay.closing = &websocket.CloseError{Code: websocket.StatusGoingAway, Reason: "The terminal's host stopped answering."}
			case event.Exited:
				why := fmt.Sprintf("The terminal ended with exit code %d.", event.Code)
				if binding.ended != nil {
					why = binding.ended()
				}
				relay.closing = &websocket.CloseError{Code: websocket.StatusNormalClosure, Reason: why}
			case event.Cols > 0:
				relay.size(event.Cols, event.Rows)
			case event.Unread != nil:
				relay.unread = []byte(fmt.Sprintf(`{"type":"unread","unread":%t}`, *event.Unread))
			case len(relay.pending)+len(event.Output) > h.terminalBacklog:
				relay.pending = nil
				relay.closing = &websocket.CloseError{Code: websocket.StatusTryAgainLater, Reason: "The view fell behind the terminal's output."}
			default:
				relay.pending = append(relay.pending, event.Output...)
				relay.received += int64(len(event.Output))
				if !relay.looking {
					relay.looking = true
					look.Reset(screenSettle)
				}
			}
			closing := relay.closing != nil
			relay.mu.Unlock()
			if closing {
				return
			}
			relay.signal()
		}
	}()
	go func() {
		defer cancel()
		for {
			relay.mu.Lock()
			history, unread, held, entered := relay.history, relay.unread, relay.held, relay.entered
			relay.history, relay.unread, relay.held, relay.entered = nil, nil, nil, nil
			var size, output []byte
			if len(relay.sizes) > 0 && relay.sizes[0].at == relay.sent {
				size = relay.sizes[0].message
				relay.sizes = relay.sizes[1:]
			}
			if unacknowledged := relay.sent - relay.acked; size == nil && len(relay.pending) > 0 && unacknowledged < int64(h.terminalWindow) {
				n := min(len(relay.pending), relayMessage, h.terminalWindow-int(unacknowledged))
				// Output stops at the next size, which goes out before the rest.
				if len(relay.sizes) > 0 {
					n = min(n, int(relay.sizes[0].at-relay.sent))
				}
				output = append([]byte(nil), relay.pending[:n]...)
				relay.pending = relay.pending[n:]
				if len(relay.pending) == 0 {
					relay.pending = nil
				}
				relay.sent += int64(n)
			}
			var screen []byte
			if relay.screen != nil && relay.sent >= relay.screenAt {
				screen, relay.screen = relay.screen, nil
			}
			closing := relay.closing
			if len(relay.pending) > 0 || output != nil || size != nil || history != nil || unread != nil || held != nil || screen != nil || entered != nil {
				closing = nil
			}
			relay.mu.Unlock()
			for _, message := range []struct {
				kind websocket.MessageType
				data []byte
			}{{websocket.MessageText, history}, {websocket.MessageText, held}, {websocket.MessageText, size}, {websocket.MessageBinary, output}, {websocket.MessageText, unread}, {websocket.MessageText, screen}, {websocket.MessageText, entered}} {
				if message.data == nil {
					continue
				}
				write, stop := context.WithTimeout(ctx, 5*time.Second)
				err := view.Write(write, message.kind, message.data)
				stop()
				if err != nil {
					return
				}
			}
			if closing != nil {
				_ = view.Close(closing.Code, closing.Reason)
				return
			}
			if history == nil && size == nil && output == nil && unread == nil && held == nil && screen == nil && entered == nil {
				select {
				case <-relay.wake:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	go func() {
		tick := time.NewTicker(h.terminalTick)
		defer tick.Stop()
		// The first ask, and then one each tick. Its first result is delivery
		// custody, which may be an unreadable check, and its second means the
		// generation, session or run this view was opened for is gone.
		ask := func() bool {
			check, stop := context.WithTimeout(ctx, custodyProbeBudget)
			refused, revoked := binding.check(check)
			stop()
			if revoked != nil {
				_ = view.Close(closeCode(revoked), closeReason(revoked.Error()))
				return false
			}
			mu.Lock()
			// The first answer is quiet when it is clear, since the view opened on
			// that silent hold and there is no notice to take back; a hold that
			// lasts is announced by the answer that found it.
			isChanged := refused != nil
			if custody != custodyUnasked {
				isChanged = (custody == nil) != (refused == nil) || custody != nil && refused != nil && custody.Error() != refused.Error()
			}
			custody = refused
			askOnce.Do(func() { close(asked) })
			mu.Unlock()
			if isChanged {
				relay.mu.Lock()
				relay.held = heldNotice(refused)
				relay.mu.Unlock()
				relay.signal()
			}
			return true
		}
		if !ask() {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-h.Service.done:
				_ = view.Close(websocket.StatusGoingAway, "The board is restarting.")
				return
			case <-tick.C:
				if !ask() {
					return
				}
			}
		}
	}()

	// settled is what typing is judged by: the answer now, or the first answer
	// once it exists, since input typed while the check is still reading waits
	// for it rather than being dropped. It reports false when the view ended
	// before any answer arrived.
	settled := func() (error, bool) {
		mu.Lock()
		refused := custody
		mu.Unlock()
		if refused != custodyUnasked {
			return refused, true
		}
		select {
		case <-asked:
		case <-ctx.Done():
			return nil, false
		}
		mu.Lock()
		defer mu.Unlock()
		return custody, true
	}
	// pressTyped presses the Enter of a message the view typed as keys and
	// says whether it did. It waits for the terminal's screen to show the
	// words, read every nativeKeyPoll until shown ends, and reads it again
	// nativeSubmitSettle later, as the CEO's typed delivery does
	// (sendNative), since a harness busy or slow to read shows typed words
	// seconds late, and takes an Enter that reaches it with them as part of
	// them: read once as the view asked, the screen showed no words, and the
	// relay pressed none (#2848's review). The screen is read, not taken from
	// what the view was last told, which can be 300 ms or more behind: words
	// another delivery typed behind keys the harness had not read yet join the
	// message's, and a question drawn meanwhile in the prompt line's place
	// would take the Enter as its answer. The wait ends with no Enter once
	// the view has gone, typing is held, the relay took another submission
	// or the harness asks.
	pressTyped := func(shown context.Context, submission, text string) bool {
		if refused, isReading := settled(); !isReading || refused != nil || binding.harness == nil {
			return false
		}
		screens, readable := harness.NativeScreens(harness.Kind(binding.harness()))
		if !readable {
			return false
		}
		isFree := func() bool {
			mu.Lock()
			refused := custody
			mu.Unlock()
			relay.mu.Lock()
			defer relay.mu.Unlock()
			return refused == nil && relay.submission == submission
		}
		for {
			screen, err := host.ReadScreen(record)
			if err != nil || screens.IsAsking(screen) || !isFree() {
				return false
			}
			if screens.Shows(screen, text) {
				break
			}
			select {
			case <-shown.Done():
				return false
			case <-time.After(nativeKeyPoll):
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(nativeSubmitSettle):
		}
		screen, err := host.ReadScreen(record)
		return err == nil && ctx.Err() == nil && isFree() && typedAlone(screens, screen, text)
	}
	// awaitScreen reads the terminal's screen every nativeKeyPoll, within
	// shown, until isSettled says it shows what the deliveries a typed
	// message's Enter held must find once that Enter is answered, or the
	// screen cannot be read.
	awaitScreen := func(shown context.Context, isSettled func(harness.Screens, []string) bool) {
		screens, readable := harness.NativeScreens(harness.Kind(binding.harness()))
		if !readable {
			return
		}
		for {
			screen, err := h.Service.readScreen(record)
			if err != nil || isSettled(screens, screen) {
				return
			}
			select {
			case <-shown.Done():
				return
			case <-time.After(nativeKeyPoll):
			}
		}
	}
	view.SetReadLimit(1 << 20)
	// isSubmissionTyped is whether keys were typed into the terminal since the
	// relay took its last submission, which its answer to that submission's
	// Enter tells the view: words a refused Enter left on the prompt line wait
	// there, and the box takes back words a hold dropped (#2848's review).
	isSubmissionTyped := false
	for {
		kind, data, err := view.Read(ctx)
		if err != nil {
			return
		}
		if kind == websocket.MessageText {
			var control struct {
				Type       string `json:"type"`
				Cols       int    `json:"cols"`
				Rows       int    `json:"rows"`
				Bytes      int64  `json:"bytes"`
				Submission string `json:"submission"`
				Text       string `json:"text"`
			}
			if json.Unmarshal(data, &control) != nil || control.Type != "resize" && control.Type != "ack" && control.Type != "submit" && control.Type != "enter" {
				_ = view.Close(websocket.StatusUnsupportedData, "A text message must be a resize, an acknowledgement, a submission or its Enter.")
				return
			}
			if (control.Type == "submit" || control.Type == "enter") && (control.Submission == "" || len(control.Submission) > 128) {
				_ = view.Close(websocket.StatusUnsupportedData, "A submission needs an ID of at most 128 bytes.")
				return
			}
			if control.Type == "enter" {
				// The Enter waits beside the view's input, so its
				// acknowledgements and resizes go on meanwhile. Its keys came
				// before it, so whether the relay typed them is known now. No
				// board delivery types into the terminal until it is answered
				// (CEOConnection.awaitEnter).
				relay.mu.Lock()
				isTaken := control.Submission == relay.submission
				relay.mu.Unlock()
				submission, text, isTyped := control.Submission, control.Text, isTaken && isSubmissionTyped
				answered := func() {}
				if ceo := h.Service.Options.CEO; ceo != nil {
					answered = ceo.awaitEnter(binding.key)
				}
				entering.Add(1)
				go func() {
					defer entering.Done()
					defer answered()
					// One bound holds both the wait for the words to show and
					// the one for the screen the answer waits for, so the
					// deliveries the Enter holds wait for its answer no longer
					// than that bound and the settle before the Enter.
					shown, cancelShown := awake.WithTimeout(ctx, nativeShown)
					defer cancelShown()
					isPressed := isTaken && pressTyped(shown, submission, text)
					if isPressed && terminal.Input([]byte("\r")) != nil {
						_ = view.Close(websocket.StatusGoingAway, "Input outcome is unknown. Inspect the terminal before typing again.")
						return
					}
					// The answer releases the deliveries the Enter held, so it
					// waits until the screen shows what they must find: once
					// the Enter went, the words gone from the prompt line, as a
					// harness draws them away late, which a read taken as it
					// redraws, torn or showing them twice, does not show
					// (#2978), and once an Enter whose keys the relay typed
					// was refused, the words drawn there, since keys the
					// harness has not read yet show nothing, and a delivery
					// typed behind them joined them, which its own Enter then
					// sent as one message (#2848's review).
					switch {
					case isPressed:
						awaitScreen(shown, func(screens harness.Screens, screen []string) bool {
							return !screens.IsTorn(screen) && !screens.ComposerHoldsPartOf(screen, text) && !screens.ComposerHoldsAllOf(screen, text)
						})
					case isTyped:
						awaitScreen(shown, func(screens harness.Screens, screen []string) bool {
							return screens.Shows(screen, text)
						})
					}
					answer, _ := json.Marshal(struct {
						Type       string `json:"type"`
						Submission string `json:"submission"`
						IsPressed  bool   `json:"pressed"`
						IsTyped    bool   `json:"typed"`
					}{"entered", submission, isPressed, isTyped})
					relay.mu.Lock()
					relay.entered = answer
					relay.mu.Unlock()
					relay.signal()
				}()
				continue
			}
			if control.Type == "submit" {
				refused, isReading := settled()
				// The hold until the first answer refuses every submission, and
				// so does every later refusal.
				if !isReading || refused != nil || binding.harness == nil {
					continue
				}
				// A host from before turn tracking has no viewer to mark the
				// submission with, so the words and the Enter still go in and
				// only the evidence of which turn they started is skipped.
				if !untracked {
					if err := terminal.MarkSubmission(control.Submission, binding.harness()); err != nil {
						_ = view.Close(websocket.StatusPolicyViolation, closeReason(err.Error()))
						return
					}
				}
				relay.mu.Lock()
				relay.submission = control.Submission
				if !relay.looking {
					relay.looking = true
					look.Reset(screenSettle)
				}
				relay.mu.Unlock()
				isSubmissionTyped = false
				continue
			}
			if control.Type == "ack" {
				relay.mu.Lock()
				relay.acked = max(relay.acked, min(control.Bytes, relay.sent))
				relay.mu.Unlock()
				relay.signal()
				continue
			}
			refused, isReading := settled()
			if !isReading || refused != nil || control.Cols < minTerminalCols || control.Rows < minTerminalRows || control.Cols > maxTerminalCols || control.Rows > maxTerminalRows {
				continue
			}
			if terminal.Resize(control.Cols, control.Rows) != nil {
				_ = view.Close(websocket.StatusGoingAway, "The terminal's host stopped answering.")
				return
			}
			if !terminal.IsToldSizes() {
				h.announce(binding.key, control.Cols, control.Rows)
			}
			continue
		}
		refused, isReading := settled()
		if !isReading || refused != nil {
			continue
		}
		if terminal.Input(data) != nil {
			_ = view.Close(websocket.StatusGoingAway, "Input outcome is unknown. Inspect the terminal before typing again.")
			return
		}
		isSubmissionTyped = true
	}
}

// typedAlone reports whether screen shows the prompt line holding typed, the
// words of a message sent as keys, and nothing beside them, under no question
// that would take an Enter as its answer: what the relay presses that
// message's Enter over. The words show to their end, so the harness has read
// them all, and the line holds them or a run of them alone, as the CEO's
// delivery submits only over its own words alone (#2541). Only a prompt line
// the screen reads can show words beside them, so a screen whose prompt line
// cannot be read takes the Enter once the words show, as that delivery
// submits over one (#2848's review). A list the harness draws under that
// line, as Claude Code suggests the skills a /word names, asks nothing, and
// the Enter still sends the words over it (#2848).
func typedAlone(screens harness.Screens, screen []string, typed string) bool {
	return !screens.IsAsking(screen) && screens.Shows(screen, typed) && (!screens.ComposerHoldsText(screen) || screens.ComposerHoldsPartOf(screen, typed))
}

// nativeBinding is the terminal a native view shows: a task's, the
// registered CEO's, a run item's on its card, or the board's terminal on one
// of his other machines. Its host records itself as
// id in the state directory dir, and key names it among every view's: every
// run item's terminal is recorded as run, in the item's own directory. check
// repeats what opening it proved: it returns an error once the view must
// close, and custody, the reason typing is held while a gate owns the task.
// localOnly, when set, is why a view opens only on the board's own page on
// this PC: a terminal where values are typed, or one that mends remote
// access, which only this PC does. isLaunching, when set, says the terminal's host may not run
// yet because its goblin starts or resumes now. harness, when set, returns the
// harness the terminal runs at the moment, whose screens the relay reads: for
// the CEO, the one it registered as. A run item's terminal has none. ended,
// when set, says why the terminal ended once its program exits, in place of
// its exit code: for a terminal on another machine, what ssh last logged.
type nativeBinding struct {
	id, name, dir, key string
	harness            func() string
	localOnly          string
	check              func(ctx context.Context) (custody, err error)
	isLaunching        func() bool
	ended              func() string
}

func (s *Service) nativeBinding(query url.Values) (nativeBinding, error) {
	// A view of a run item's terminal names the item, which shows its
	// terminal while its command runs.
	if id := query.Get("run"); id != "" {
		r, found := s.runOnCard(id, "")
		if !found {
			return nativeBinding{}, terminalEnded("This command is not running.")
		}
		localOnly := ""
		switch {
		case r.CredentialRequest != "":
			localOnly = "Values are typed only on the board's own page on this PC."
		case r.RemoteFix != "":
			localOnly = "Remote access is mended only on the board's own page on this PC."
		case r.ForMachine != "":
			localOnly = "A machine is added, restarted or made to leave only from the board's own page on this PC."
		case r.Billing != nil:
			localOnly = "GitHub billing consent is completed only on the board's own page on this PC."
		}
		return nativeBinding{id: runTerminal, name: "this command", dir: runDir(s.Store.Home.State, r), key: "run:" + id, localOnly: localOnly, check: func(context.Context) (error, error) {
			if _, found := s.runOnCard(id, r.RunAction); !found {
				return nil, terminalEnded("The command ended.")
			}
			return nil, nil
		}}, nil
	}
	if machine := query.Get("machine"); machine != "" {
		return s.machineBinding(machine)
	}
	// A view of the CEO names the terminal it expects the CEO in, so a CEO
	// that moved is opened again rather than shown in a view of another.
	if want := query.Get("ceo"); want != "" {
		id := readCEOState(s.Store.Home.State).terminal
		if id == "" {
			return nativeBinding{}, terminalEnded("The CEO does not run in a native terminal.")
		}
		if id != want {
			return nativeBinding{}, terminalEnded("The CEO runs in another terminal now. Open the CEO again.")
		}
		return nativeBinding{id: id, name: "the CEO", dir: s.Store.Home.State, key: id, harness: func() string {
			return readCEOState(s.Store.Home.State).harness
		}, check: func(context.Context) (error, error) {
			if readCEOState(s.Store.Home.State).terminal != id {
				return nil, terminalEnded("The CEO no longer runs in this terminal. Open the CEO again.")
			}
			return nil, nil
		}}, nil
	}
	selection := terminalSelection{Task: query.Get("task"), Generation: query.Get("generation")}
	meta, err := s.nativeTask(selection)
	if err != nil {
		return nativeBinding{}, err
	}
	return nativeBinding{id: meta.ID, name: "this task", dir: s.Store.Home.State, key: meta.ID, harness: func() string { return meta.Harness }, check: func(ctx context.Context) (error, error) {
		current, err := s.nativeTask(selection)
		if err != nil {
			return nil, err
		}
		return s.boardTerminalControl(ctx, current), nil
	}, isLaunching: func() bool {
		s.starts.Lock()
		defer s.starts.Unlock()
		return s.starting == meta.ID || s.changing[meta.ID] == "resume"
	}}, nil
}

// runOnCard is the run item id while its command runs in its terminal, and,
// when action is set, still under the Run that action pressed.
func (s *Service) runOnCard(id, action string) (Run, bool) {
	runs := s.Store.Snapshot().Runs
	i := slices.IndexFunc(runs, func(r Run) bool {
		return r.ID == id && r.State == "running" && r.Terminal && (action == "" || r.RunAction == action)
	})
	if i < 0 {
		return Run{}, false
	}
	return runs[i], true
}

// nativeTask is the task a view selected, while that generation is current
// and its terminal is native.
func (s *Service) nativeTask(selected terminalSelection) (state.TaskMeta, error) {
	if state.ValidTaskID(selected.Task) != nil || selected.Generation == "" {
		return state.TaskMeta{}, errors.New("Select a task's current session to open its terminal.")
	}
	meta, err := state.ReadTaskMeta(s.Store.Home.State, selected.Task)
	if err != nil || meta.SpawnGen != selected.Generation {
		return state.TaskMeta{}, terminalEnded("This task restarted or was replaced. Select its current session.")
	}
	if meta.Backend != "native" {
		return state.TaskMeta{}, errors.New("This task's terminal runs in Herdr, not natively.")
	}
	return meta, nil
}

// endedTerminal is why a view closes when the terminal it names no longer
// runs: its command or its task's session ended or was replaced, or the CEO
// left it. No reconnect brings such a terminal back, so the view closes as
// ended, a normal close, which the board shows without Reconnect, and a new
// session or terminal is one the board opens by itself.
type endedTerminal struct{ reason string }

func (ended endedTerminal) Error() string { return ended.reason }

func terminalEnded(reason string) error { return endedTerminal{reason} }

// closeCode is how a view closes for err: as ended for a terminal that no
// longer runs, and as refused for anything else, which Reconnect may get past.
func closeCode(err error) websocket.StatusCode {
	if errors.As(err, new(endedTerminal)) {
		return websocket.StatusNormalClosure
	}
	return websocket.StatusPolicyViolation
}

// closeReason fits text into a WebSocket close frame, which carries at most
// 123 bytes of it.
func closeReason(text string) string {
	if len(text) <= 123 {
		return text
	}
	cut := 120
	for !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "..."
}
