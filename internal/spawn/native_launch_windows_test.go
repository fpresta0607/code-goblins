package spawn

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/cutover/homesetting"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/install"
	"github.com/fpresta0607/code-goblins/internal/standin"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// The test binary plays every part of a native spawn: with nativeSpawnHost
// first it is the terminal's host, and linked onto PATH as codex.exe,
// claude.exe or pi.exe it is the harness, which cmd /c or the spawn finds
// there. With sleepChild first it is a process that only waits, a minute at
// most.
const (
	nativeSpawnHost = "native-spawn-host"
	sleepChild      = "sleep-child"
)

// The fake harness records what it sees to the file fakeCodexRecord names, and
// fakeCodexMode picks what it shows: codex's update prompt, then its trust
// prompt and composer by default, its composer at once ("ready"), or its hook
// review prompt ("hooks"), nothing
// a spawn would recognize ("silent"), or a screen nothing can read, the
// console's input waker ended ("unreadable"). Half
// drawn ("halfdrawn"), its update prompt shows its header alone at first, and
// no focus for a moment after a move. At its composer, a prompt can open as
// the typing starts ("late"), a submitted line can leave it looking idle
// ("unmoved"), each turn can end a moment after it starts ("turns"), typed
// text can show only once its console is resized ("undrawn"), an Enter with
// no End before it can be taken as part of the text ("swallow"), the first
// submit key can be taken seconds after it arrived ("slow"), or the first
// submit key can be lost, the text left in the composer ("lost-enter"), or
// every one ("enters-lost"), where by default a turn never ends, or it can
// take in no more of a line after its first than shortLine characters, each
// turn ending as in "turns" ("short-line"). One that
// loses its key draws a footer a live Codex drew, with no count of the context
// left: Codex 0.154's model and folder row ("lost-enter"), or Codex 0.160's
// model display name row over its shortcuts row ("enters-lost"), and takes an
// Enter no End came before, since the key it last lost, as part of the text.
// With "exitmenu", /exit opens the menu Claude
// Code shows over background work before it exits. With "claude-ready" it is
// Claude Code's composer, ready at once, and with "claude-lost-enter"
// it is Claude Code's composer taking the first Enter that ends typed text
// as a new line, with "claude-enters-lost" every one, with
// "claude-late-enter" taking the first seconds late, with "claude-asks"
// losing it to a list of choices it then shows under its composer, and with
// "claude-queues" queueing a line submitted during its turn until Ctrl+X
// Ctrl+S sends it at once, and with "claude-api-error" ending its first turn
// at once on an API error. With "pi-starting" it is
// pi 0.85.1 at its editor while its startup completes for a few seconds,
// with "pi-stuck" one whose startup never completes, and with "pi-stale" one
// whose first turn ends with the startup row still in its chat and which then
// leaves whatever is submitted in its editor.
const (
	fakeCodexRecord     = "SPAWN_TEST_CODEX_RECORD"
	fakeCodexMode       = "SPAWN_TEST_CODEX_MODE"
	fakeCodexTranscript = "SPAWN_TEST_CODEX_TRANSCRIPT"
	fakeCodexDraft      = "SPAWN_TEST_CODEX_DRAFT"
)

// shortLine is how much of a line the fake harness's composer takes in
// "short-line".
const shortLine = 60

// codexMention matches a line that ends in a $ word, over which Codex 0.160
// lists its skills.
var codexMention = regexp.MustCompile(`(^|\s)\$\S*$`)

func TestMain(m *testing.M) {
	switch {
	case len(os.Args) > 1 && os.Args[1] == nativeSpawnHost:
		if os.Getenv(fakeStreamMode) == "no-stream-host" && slices.Contains(os.Args, "--stream") {
			fmt.Fprintln(os.Stderr, "this host runs no stream session")
			os.Exit(1)
		}
		if err := host.RunArgs(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case len(os.Args) > 1 && os.Args[1] == sleepChild:
		time.Sleep(time.Minute)
	case slices.Contains([]string{"codex", "claude", "pi"}, strings.ToLower(strings.TrimSuffix(filepath.Base(os.Args[0]), filepath.Ext(os.Args[0])))):
		fakeHarness()
	default:
		os.Exit(m.Run())
	}
}

// codexEvent is one line of the fake codex's record.
type codexEvent struct {
	Event string             `json:"event"`
	Text  string             `json:"text,omitempty"`
	PID   int                `json:"pid,omitempty"`
	Env   map[string]*string `json:"env,omitempty"`
	Home  *home.Home         `json:"home,omitempty"`
}

// recordedEnv is what the fake codex records of its environment.
var recordedEnv = []string{"PATH", "CLAUDE_CONFIG_DIR", "GOBLINS_TASK_ID", "GOBLINS_ROLE", "GOTMPDIR", "TEMP", "TMP", "TMPDIR", "GOBLINS_HOME", "GOBLINS_STATE_OVERRIDE", "GOBLINS_PROJECTS_ROOT", "GOBLINS_HOST_ID", "FIXTURE_TOKEN", "PLAYWRIGHT_BROWSERS_PATH", "LOCALAPPDATA", "XDG_CACHE_HOME", "HOME", "UV_CACHE_DIR", "UV_EXCLUDE_NEWER", "PIP_UPLOADED_PRIOR_TO", "npm_config_before", "DATABASE_URL", "OPENAI_API_KEY", "HERDR_PANE_ID", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_GIT_BASH_PATH", "CODEX_SANDBOX_NETWORK_DISABLED", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN", "CLAUDE_PID", "HERDR_TAB_ID", "HERDR_WORKSPACE_ID", "A_SESSION_ONLY_VARIABLE", "USERS_OWN_SETTING", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_CONFIG_KEY_1", "GIT_CONFIG_VALUE_1", "GIT_CONFIG_KEY_2", "GIT_CONFIG_VALUE_2", "GIT_CONFIG_KEY_3", "GIT_CONFIG_VALUE_3", "GIT_CONFIG_KEY_4", "GIT_CONFIG_VALUE_4", "GIT_ATTR_SOURCE", standInDatabase, standInPayments, standInSource, standInStray}

// fakeHarness shows codex's own startup screens, as captured on this machine,
// and answers keys the way codex does. It records its environment, every key
// that reaches it before a screen that asks for one, each choice and each
// submitted line.
func fakeHarness() {
	file, err := os.OpenFile(os.Getenv(fakeCodexRecord), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(2)
	}
	var mu sync.Mutex
	record := func(event codexEvent) {
		mu.Lock()
		defer mu.Unlock()
		line, _ := json.Marshal(event)
		_, _ = file.Write(append(line, '\n'))
	}
	env := map[string]*string{}
	for _, name := range recordedEnv {
		if value, found := os.LookupEnv(name); found {
			env[name] = &value
		}
	}
	record(codexEvent{Event: "env", PID: os.Getpid(), Env: env, Text: strings.Join(os.Args[1:], " ")})
	// The home every goblins command run in the goblin's terminal resolves.
	if resolved, err := home.Resolve(); err != nil {
		record(codexEvent{Event: "home", Text: err.Error()})
	} else {
		record(codexEvent{Event: "home", Home: &resolved})
	}
	if slices.Contains(os.Args[1:], "--input-format") {
		fakeStreamClaude(record)
		return
	}
	mode := os.Getenv(fakeCodexMode)
	if mode == "unreadable" {
		// The console's input waker, which reads its screen, is the one
		// other process attached to it.
		pids := make([]uint32, 16)
		count, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
		for _, pid := range pids[:min(int(count), len(pids))] {
			if int(pid) == os.Getpid() {
				continue
			}
			if process, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid); err == nil {
				_ = windows.TerminateProcess(process, 1)
				_, _ = windows.WaitForSingleObject(process, 60000)
				_ = windows.CloseHandle(process)
			}
		}
		record(codexEvent{Event: "unreadable"})
		time.Sleep(time.Minute)
		return
	}
	// Raw input, as codex's TUI reads it: keys arrive as they are typed,
	// unechoed, and the arrows as escape sequences.
	_ = windows.SetConsoleMode(windows.Handle(os.Stdin.Fd()), windows.ENABLE_VIRTUAL_TERMINAL_INPUT)
	keys := make(chan string, 64)
	go func() {
		reader := bufio.NewReader(os.Stdin)
		for {
			var key string
			var err error
			if strings.HasPrefix(mode, "daybreak") || strings.HasPrefix(mode, "hooks-during-") || strings.HasPrefix(mode, "hooks-before-") || strings.HasPrefix(mode, "hooks-after-") {
				// This offer takes a bare Escape, with no arrow sequence.
				var character rune
				character, _, err = reader.ReadRune()
				key = string(character)
			} else {
				key, err = readKey(reader)
			}
			if err != nil {
				close(keys)
				return
			}
			keys <- key
		}
	}()
	draw := func(rows ...string) {
		fmt.Print("\x1b[2J\x1b[H" + strings.Join(rows, "\r\n"))
	}
	if mode == "silent" {
		draw("Starting up, please wait.")
		for key := range keys {
			record(codexEvent{Event: "typed blind", Text: key})
		}
		return
	}
	if mode == "daybreak-inline" {
		inlineSecurityComposer(keys, record, draw, 0)
		return
	}
	if mode == "daybreak-late-keys" {
		// This banner is drawn before the harness reads keys, as Codex drew
		// its hook review: a key sent the moment the rows show is lost.
		inlineSecurityComposer(keys, record, draw, time.Second) // stall-accepted: the stand-in's deaf moment starts before its rows are drawn, so a stall only shortens it, and the spawn's longer settle after it sees the rows outlasts it on the same clock.
		return
	}
	if mode == "daybreak-stale" {
		staleOfferComposer(keys, record, draw)
		return
	}
	if mode == "pi-ready" || mode == "pi-starting" || mode == "pi-stuck" || mode == "pi-stale" {
		startup := 8 * time.Second
		switch mode {
		case "pi-ready":
			startup = 0
		case "pi-stuck":
			startup = time.Hour
		}
		piStartup(startup, mode == "pi-stale", keys, record, draw) // stall-accepted: the stand-in pi's startup refuses the first Enter however short a stall cuts it, so a test that needs a refusal still gets one.
		return
	}
	if mode == "claude-ready" || mode == "claude-lost-enter" || mode == "claude-enters-lost" || mode == "claude-late-enter" || mode == "claude-asks" || mode == "claude-queues" || mode == "claude-api-error" {
		claudeComposer(mode, keys, record, draw)
		return
	}
	footer := []string{"  ? for shortcuts                                                                    100% context left"}
	switch mode {
	case "lost-enter":
		footer = []string{"  gpt-6-astra low · ~\\proof"}
	case "enters-lost":
		footer = []string{"  GPT-6.1 Sol xhigh · C:\\proof · Resume the task", "  ? for shortcuts"}
	}
	composer := func(text string) {
		draw(append([]string{"", "› " + text, ""}, footer...)...)
	}
	if strings.HasPrefix(mode, "hooks-during-") || strings.HasPrefix(mode, "hooks-before-") || strings.HasPrefix(mode, "hooks-after-") {
		lateHookComposer(mode, keys, record, draw, composer)
		return
	}
	if mode == "resumed-working" {
		if len(os.Args) > 1 && os.Args[1] == "resume" {
			mode = "working-at-start"
		} else {
			mode = "ready"
		}
	}
	if mode == "working-at-start" {
		// As cg-cards-stay-open was on 2026-10-15, when a goblins send reached it
		// before its spawn typed the instruction: in a turn from its first
		// screen, it takes what is typed as a message queued for the turn.
		working := func(text string) {
			draw("• Working (5s • esc to interrupt)", "", "› "+text, "", "  GPT-6.1-Sol xhigh · "+mustGetwd())
		}
		working("Ask Codex to do anything")
		var line strings.Builder
		for key := range keys {
			switch key {
			case "\r":
				recordQueuedPrompt(line.String(), record)
				line.Reset()
				working("Ask Codex to do anything")
			case "\x1b[A", "\x1b[B", "\x1b[F":
			default:
				line.WriteString(key)
				working(line.String())
			}
		}
		return
	}
	if mode != "ready" && !codexStartup(mode, keys, record, draw, composer) {
		return
	}
	composer("Ask Codex to do anything")
	var line strings.Builder
	late, hasPasteEnded, slow := false, false, mode == "slow"
	isShort := false
	lost := 0
	resized := make(chan struct{}, 1)
	if mode == "undrawn" {
		go watchWidth(resized)
	}
	for {
		var key string
		select {
		case next, open := <-keys:
			if !open {
				return
			}
			key = next
		case <-resized:
			// As an idle Codex 0.154 does, typed text shows only at a redraw.
			if line.Len() > 0 {
				composer(line.String())
			}
			continue
		}
		// A burst of typing is drawn once, as a terminal program does.
		burst := []string{key}
		for more := true; more; {
			select {
			case next, open := <-keys:
				if open {
					burst = append(burst, next)
				}
				more = open
			default:
				more = false
			}
		}
		for _, key := range burst {
			switch {
			case mode == "late":
				// A prompt opens as the typing starts, and takes the keys.
				if key == "\r" {
					record(codexEvent{Event: "entered at a late prompt"})
				}
				late = true
			case key == "\r" && (mode == "swallow" || mode == "lost-enter" || mode == "enters-lost") && !hasPasteEnded:
				// As Codex 0.154 does, an Enter that no End ended the paste
				// before is taken as part of it, and the text stays in the
				// composer.
				hasPasteEnded = true
				record(codexEvent{Event: "swallowed enter"})
			case key == "\r" && line.Len() > 0 && (mode == "enters-lost" || (mode == "lost-enter" && lost == 0)):
				// As a resumed Codex did, live, on 2026-10-31, the submit key
				// is lost: the text stays in the composer as it was, and no
				// turn starts (#1873).
				lost++
				hasPasteEnded = false
				record(codexEvent{Event: "lost enter", Text: line.String()})
			case key == "\r" && codexMention.MatchString(line.String()):
				// As Codex 0.160 does, an Enter while the line ends in a $
				// word picks from its list of skills, and the line stays
				// unsent.
				record(codexEvent{Event: "mention picked", Text: line.String()})
			case key == "\r":
				if slow {
					// A loaded runner can leave an idle Codex taking its
					// submit key seconds after it arrived, the text still
					// showing in its composer.
					time.Sleep(3 * time.Second)
					slow = false
				}
				record(codexEvent{Event: "submitted", Text: line.String()})
				isShort = mode == "short-line"
				// Like codex, it ends at a submitted /exit.
				if line.String() == "/exit" {
					if mode == "exitmenu" {
						exitOptions := []string{"1. Exit and stop tasks", "2. Move to background and exit", "3. Stay"}
						chosen := choose(keys, record, func(focus int) {
							draw(append([]string{"", "  Background work is running", "  The following will stop when you exit:", "    npm run dev (shell 1)", ""}, focusRows(exitOptions, focus)...)...)
						})
						record(codexEvent{Event: "exit menu", Text: exitOptions[chosen]})
					}
					return
				}
				// Unmoved, codex takes the line, which leaves its composer as a
				// submitted line does, and never shows it working, as it runs
				// a slash command itself with no turn.
				if mode == "unmoved" || strings.HasPrefix(line.String(), "/") {
					composer("Ask Codex to do anything")
				} else {
					draw("", "› "+line.String(), "", "• Working (0s • esc to interrupt)")
				}
				line.Reset()
				if mode == "turns" || mode == "short-line" {
					time.Sleep(8 * time.Second)
					composer("Ask Codex to do anything")
				}
			case key == harness.ClearLine:
				// As Codex 0.160 does, Ctrl+U takes the whole line back off
				// the composer.
				if line.Len() > 0 {
					record(codexEvent{Event: "cleared", Text: line.String()})
				}
				line.Reset()
				composer("Ask Codex to do anything")
			case key == "\x1b[F":
				// End ends a paste and leaves the text as it is.
				hasPasteEnded = true
			case key == "\x1b[A" || key == "\x1b[B":
			case isShort && line.Len() >= shortLine:
				// Once its first line is submitted, its composer takes no
				// more of a long line, so the line's end never shows, as a
				// long goblins send's never did, live, on 2026-11-05 (#2104).
			default:
				line.WriteString(key)
				if mode == "trickle" {
					// As a resumed Codex 0.154 did, typed text is taken
					// in a character at a time.
					time.Sleep(40 * time.Millisecond)
					composer(line.String())
				}
			}
		}
		switch {
		case late:
			draw("", "  Something needs an answer first. Continue? (y/n)")
		case line.Len() > 0 && mode != "undrawn":
			composer(line.String())
		}
	}
}

// inlineSecurityComposer shows codex's optional Daybreak offer above its
// composer. A banner drawn before the harness reads keys loses every key that
// arrives in its first drawBeforeReading, which is recorded rather than taken.
func inlineSecurityComposer(keys <-chan string, record func(codexEvent), draw func(...string), drawBeforeReading time.Duration) {
	draft := os.Getenv(fakeCodexDraft)
	isWorking, live := false, true
	show := func() {
		if isWorking {
			draw("› "+draft, "• Working (0s • esc to interrupt)")
			return
		}
		text := draft
		if text == "" {
			text = "Ask Codex to do anything"
		}
		rows := []string{"› " + text, "100% context left"}
		if live {
			rows = append([]string{"Set up security for Daybreak mode", "› 1. Set up security", "Press a number to choose · esc to dismiss · type to continue", ""}, rows...)
		}
		draw(rows...)
	}
	reading := time.Now().Add(drawBeforeReading)
	show()
	for key := range keys {
		if time.Now().Before(reading) {
			record(codexEvent{Event: "security key lost", Text: key})
			continue
		}
		if key == "\x1b" {
			select {
			case next := <-keys:
				if next == "[" {
					select {
					case end := <-keys:
						key += next + end
					case <-time.After(30 * time.Second):
						return
					}
				} else {
					return
				}
			case <-time.After(100 * time.Millisecond): // stall-accepted: the rest of an End sequence the spawn writes in the same input as its Escape follows at once, so only a stall between the stand-in's own reads can cut it, and that failure is accepted to citest's rerun.
				record(codexEvent{Event: "composer escape", Text: draft})
				if live {
					live = false
					show()
				}
				continue
			}
		}
		switch {
		case key == "\x1b[F":
		case key == "\r":
			record(codexEvent{Event: "submitted", Text: draft})
			isWorking = true
			show()
		case live && draft == "" && key >= "1" && key <= "9":
			record(codexEvent{Event: "security enrollment", Text: key})
		default:
			draft += key
			show()
		}
	}
}

// staleOfferComposer shows codex's composer under the rows of an optional
// Daybreak security offer that an earlier redraw drew and a later one no
// longer draws: the banner renders above the composer, so the rows it left sit
// in the console's buffer while the composer below them is ready and takes
// every key. Nothing reaches those rows any more, which is how a ready screen
// looked blocked on 2026-10-27 (#1432).
func staleOfferComposer(keys <-chan string, record func(codexEvent), draw func(...string)) {
	var line strings.Builder
	show := func() {
		text := line.String()
		if text == "" {
			text = "Ask Codex to do anything"
		}
		draw("Set up security for Daybreak mode", "Set up Advanced Account Security with a hardware security key. You can keep using Codex while you finish setup.", "", "\u203a 1. Set up security", "", "Press a number to choose \u00b7 esc to dismiss \u00b7 type to continue", "", "\u203a "+text, "100% context left")
	}
	show()
	for key := range keys {
		if key == "\x1b" {
			// A lone Escape is the dismissal the rows outlive; one followed by a
			// sequence is End or an arrow, which the composer takes.
			select {
			case <-keys:
				select {
				case <-keys:
				case <-time.After(30 * time.Second):
					return
				}
			case <-time.After(100 * time.Millisecond): // stall-accepted: the rest of an End sequence the spawn writes in the same input as its Escape follows at once, so only a stall between the stand-in's own reads can cut it, and that failure is accepted to citest's rerun.
				record(codexEvent{Event: "security dismissal attempted", Text: key})
			}
			continue
		}
		switch {
		case key == "\r" && line.Len() == 0:
		case key == "\r":
			record(codexEvent{Event: "submitted", Text: line.String()})
			draw("", "\u203a "+line.String(), "", "\u2022 Working (0s \u2022 esc to interrupt)")
			// Like codex, it stays at work: a spawn reads the screen after Enter.
			for range keys {
			}
			return
		case line.Len() == 0 && key >= "1" && key <= "9":
			// A live offer would take this key as its own choice.
			record(codexEvent{Event: "security enrollment", Text: key})
		default:
			line.WriteString(key)
			show()
		}
	}
}

// codexStartup shows codex's own startup screens, as captured on this
// machine, and reports whether they ended at its composer.
func codexStartup(mode string, keys <-chan string, record func(codexEvent), draw func(rows ...string), composer func(text string)) bool {
	if strings.HasPrefix(mode, "daybreak") {
		var draft strings.Builder
		offer := func() {
			text := draft.String()
			if text == "" {
				text = "Ask Codex to do anything"
			}
			draw("Set up security for Daybreak mode", "Set up Advanced Account Security with a hardware security key. You can keep using Codex while you finish setup.", "", "› 1. Set up security", "", "Press a number to choose · esc to dismiss · type to continue", "", "› "+text, "100% context left")
		}
		offer()
		for key := range keys {
			switch key {
			case "\x1b":
				record(codexEvent{Event: "security dismissal attempted", Text: key})
				record(codexEvent{Event: "security dismissed", Text: key})
				return true
			case "\r":
				record(codexEvent{Event: "security enrollment", Text: key})
			default:
				draft.WriteString(key)
				record(codexEvent{Event: "typed into security offer", Text: key})
				offer()
			}
		}
		return false
	}
	// Nothing may be typed before a screen asks for a key.
	pause := time.Second
	if mode == "halfdrawn" {
		draw("", "  ✨ Update available! 0.154.0 -> 0.157.0")
		pause = 1500 * time.Millisecond
	}
	time.Sleep(pause)
	for waiting := true; waiting; {
		select {
		case key := <-keys:
			record(codexEvent{Event: "typed blind", Text: key})
		default:
			waiting = false
		}
	}
	options := []string{"1. Update now (runs `npm install -g @openai/codex`)", "2. Skip", "3. Skip until next version"}
	update := func(focus int) {
		rows := []string{"", "  ✨ Update available! 0.154.0 -> 0.157.0", "", "  Release notes: https://github.com/openai/codex/releases/latest", ""}
		rows = append(rows, focusRows(options, focus)...)
		draw(append(rows, "", "  Press enter to continue")...)
	}
	chosen := choose(keys, record, func(focus int) {
		if mode == "halfdrawn" && focus > 0 {
			update(-1)
			time.Sleep(1500 * time.Millisecond)
		}
		update(focus)
	})
	record(codexEvent{Event: "update prompt", Text: options[chosen]})
	if chosen == 0 {
		return false
	}
	// hookReview shows the hook review and reports whether it was answered
	// with Continue without trusting.
	hookReview := func() bool {
		hooks := []string{"1. Review hooks", "2. Trust all and continue", "3. Continue without trusting (hooks won't run)"}
		review := func(focus int) {
			rows := []string{"", "  Hooks need review", "  2 hooks are new or changed.", "  Hooks can run outside the sandbox after you trust them.", ""}
			rows = append(rows, focusRows(hooks, focus)...)
			draw(append(rows, "", "  Press enter to confirm or esc to go back")...)
		}
		if mode == "hooks-deaf" {
			// As Codex 0.154 does, the review shows a moment before keys
			// reach it, and a key sent meanwhile is lost.
			review(0)
			for deaf := time.After(1500 * time.Millisecond); deaf != nil; { // stall-accepted: the stand-in's deaf moment, which the spawn's longer settle outlasts on the same clock.
				select {
				case key := <-keys:
					record(codexEvent{Event: "lost", Text: key})
				case <-deaf:
					deaf = nil
				}
			}
		}
		chosen := choose(keys, record, review)
		record(codexEvent{Event: "hook prompt", Text: hooks[chosen]})
		return chosen == 2
	}
	if (mode == "hooks" || mode == "hooks-deaf") && !hookReview() {
		return false
	}
	trust := []string{"1. Yes, continue", "2. No, quit"}
	chosen = choose(keys, record, func(focus int) {
		rows := []string{"> You are in " + mustGetwd(), "", "  Do you trust the contents of this directory? Working with untrusted contents comes with higher risk of prompt",
			"  injection. Trusting the directory allows project-local config, hooks, and exec policies to load.", ""}
		rows = append(rows, focusRows(trust, focus)...)
		draw(append(rows, "", "  Press enter to continue")...)
	})
	record(codexEvent{Event: "trust prompt", Text: trust[chosen]})
	if chosen != 0 {
		return false
	}
	if mode == "hooks-late" {
		// As Codex 0.154 does, the composer shows a moment before the hook
		// review is drawn over it, and keys typed meanwhile reach the review.
		composer("Ask Codex to do anything")
		time.Sleep(time.Second)
		if !hookReview() {
			return false
		}
	}
	return true
}

// piStartup shows pi 0.85.1's editor as it shows while its startup completes,
// which on a machine without fd and rg includes downloading them: it takes
// typed text at once, but until startup has run that long it answers Enter by
// putting the text back in its editor and saying "Startup is still in
// progress". After that, Enter submits the text and pi works on it. With
// isTurnEnding its first turn ends a second later, its chat still showing that
// row, and every later Enter leaves the text in its editor.
func piStartup(startup time.Duration, isTurnEnding bool, keys <-chan string, record func(codexEvent), draw func(rows ...string)) {
	rule := strings.Repeat("─", 40)
	footer := []string{`~\source\demo (detached)`, "0.0%/128k (auto)                                        stand-in"}
	status := ""
	editor := func(text string) {
		draw(append([]string{"", status, rule, " " + text, rule}, footer...)...)
	}
	editor("")
	started := time.Now().Add(startup)
	hasTurned, hasRefused := false, false
	var line strings.Builder
	for key := range keys {
		switch {
		case key == "\r" && (time.Now().Before(started) || (startup > 0 && !hasRefused)):
			record(codexEvent{Event: "refused while starting", Text: line.String()})
			status = " Startup is still in progress"
			hasRefused = true
		case key == "\r" && line.Len() > 0 && hasTurned:
			record(codexEvent{Event: "left in the editor", Text: line.String()})
		case key == "\r" && line.Len() > 0:
			record(codexEvent{Event: "submitted", Text: line.String()})
			draw(append([]string{"", " " + line.String(), "", "── ⠸ Working ──", "", rule}, footer...)...)
			line.Reset()
			if !isTurnEnding {
				continue
			}
			time.Sleep(time.Second)
			hasTurned = true
		case key == "\r":
			continue
		default:
			line.WriteString(key)
		}
		editor(line.String())
	}
}

// claudeComposer shows Claude Code's composer, between its rules above its
// permission mode, as a resumed goblin's was on a loaded machine on
// 2026-10-20: in mode "claude-lost-enter" the first Enter that ends typed
// text, and in "claude-enters-lost" every one, is taken as a new line,
// leaving the text in the composer over an empty row. In
// "claude-late-enter" the first Enter that ends typed text is taken seconds
// after it arrived, the text showing in the composer as it was until then,
// and submits it. In "claude-asks" every Enter that ends typed text is lost,
// adding no row, to a focused list of numbered choices that shows from the
// first one on under the composer, in its footer's place, while the composer
// holds the text as it was. An Enter that submits the text starts a turn that
// never ends. In "claude-queues" that turn goes on showing above the composer, as
// Claude Code 2.1.275's does, and a line submitted during it is queued, shown
// above the composer, until Ctrl+X Ctrl+S sends what is queued at once. While
// one waits its empty prompt line shows the hint Claude Code 2.1.314 drew
// there, live, on 2026-10-30. A /model command it runs at once beside that
// turn, as Claude Code 2.1.322 does, and queues none of it. In
// "claude-api-error" the first line submitted ends its turn at once on the
// API error Claude Code 2.1.331 showed when the network dropped, live, on
// 2026-11-24, and its empty prompt line shows the hint Claude Code draws
// there after one until a key is typed; a line submitted after it starts a
// turn as the API answers again. A draft fakeCodexDraft names shows in the
// composer as it starts.
func claudeComposer(mode string, keys <-chan string, record func(codexEvent), draw func(rows ...string)) {
	rule := strings.Repeat("─", 80)
	footer := "  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	var above []string
	composer := func(rows ...string) {
		draw(append(append(append(append([]string{}, above...), "", rule), rows...), rule, footer)...)
	}
	var line strings.Builder
	line.WriteString(os.Getenv(fakeCodexDraft))
	composer(strings.TrimSpace("> " + line.String()))
	lost, isLate := 0, mode == "claude-late-enter"
	var queued []string
	hasFailed := false
	turn := func(text string) {
		above = []string{"", "> " + text, "", "✽ Reticulating… (esc to interrupt)"}
		for _, waiting := range queued {
			above = append(above, "  "+waiting)
		}
	}
	isChord := false
	for key := range keys {
		switch {
		case mode == "claude-queues" && key == "\x18":
			isChord = true
			continue
		case mode == "claude-queues" && isChord && key == "\x13":
			isChord = false
			for _, waiting := range queued {
				record(codexEvent{Event: "sent now", Text: waiting})
			}
			if len(queued) > 0 {
				text := strings.Join(queued, "\n")
				queued = nil
				turn(text)
			}
		case mode == "claude-queues" && above != nil && key == "\r" && strings.HasPrefix(line.String(), "/model"):
			record(codexEvent{Event: "ran beside its turn", Text: line.String()})
			line.Reset()
		case mode == "claude-queues" && above != nil && key == "\r" && line.Len() > 0:
			record(codexEvent{Event: "queued", Text: line.String()})
			queued = append(queued, line.String())
			line.Reset()
			turn(strings.TrimPrefix(above[1], "> "))
		case key == "\r" && line.Len() > 0 && mode == "claude-asks":
			record(codexEvent{Event: "enter lost to a list of choices", Text: line.String()})
			draw("", rule, "> "+line.String(), rule, "> 1. Yes", "  2. No")
			continue
		case key == "\r" && line.Len() > 0 && (mode == "claude-enters-lost" || (mode == "claude-lost-enter" && lost == 0)):
			lost++
			record(codexEvent{Event: "enter taken as a new line", Text: line.String()})
		case key == "\r" && line.Len() > 0:
			if isLate {
				time.Sleep(3 * time.Second)
				isLate = false
			}
			record(codexEvent{Event: "submitted", Text: line.String()})
			if mode == "claude-queues" {
				turn(line.String())
				line.Reset()
				break
			}
			if mode == "claude-api-error" && !hasFailed {
				hasFailed = true
				above = []string{"", "> " + line.String(), "", "● API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)", "", strings.Repeat(" ", 40) + "× Auto-update failed · Run claude doctor"}
				line.Reset()
				break
			}
			draw("", "> "+line.String(), "", "✽ Reticulating… (esc to interrupt)", rule, ">", rule, footer)
			line.Reset()
			continue
		case key == "\r":
			record(codexEvent{Event: "enter on an empty composer"})
			continue
		default:
			line.WriteString(key)
		}
		rows := []string{"> " + line.String()}
		if line.Len() == 0 && len(queued) > 0 {
			rows = []string{"> Press up to edit queued messages"}
		}
		if line.Len() == 0 && hasFailed {
			rows = []string{"> Resend your message to try again"}
		}
		for range lost {
			rows = append(rows, "")
		}
		composer(rows...)
	}
}

// watchWidth signals resized each time its console's width changes.
func watchWidth(resized chan<- struct{}) {
	out := windows.Handle(os.Stdout.Fd())
	var last int16
	for {
		var info windows.ConsoleScreenBufferInfo
		if windows.GetConsoleScreenBufferInfo(out, &info) == nil {
			width := info.Window.Right - info.Window.Left
			if last != 0 && width != last {
				select {
				case resized <- struct{}{}:
				default:
				}
			}
			last = width
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// choose shows a list with the focus on its first option and moves the focus
// with the arrow keys until Enter chooses the focused option.
func choose(keys <-chan string, record func(codexEvent), show func(focus int)) int {
	focus := 0
	show(focus)
	for key := range keys {
		switch key {
		case "\x1b[B":
			focus = min(focus+1, 2)
		case "\x1b[A":
			focus = max(focus-1, 0)
		case "\r":
			return focus
		default:
			record(codexEvent{Event: "typed into a list", Text: key})
		}
		show(focus)
	}
	os.Exit(0)
	return focus
}

func focusRows(options []string, focus int) []string {
	rows := make([]string, len(options))
	for i, option := range options {
		rows[i] = "  " + option
		if i == focus {
			rows[i] = "› " + option
		}
	}
	return rows
}

// readKey reads one key: an escape sequence whole, or one character.
func readKey(reader *bufio.Reader) (string, error) {
	first, _, err := reader.ReadRune()
	if err != nil {
		return "", err
	}
	if first != '\x1b' {
		return string(first), nil
	}
	sequence := string(first)
	for {
		next, _, err := reader.ReadRune()
		if err != nil {
			return sequence, err
		}
		sequence += string(next)
		if next >= '@' && next <= '~' && next != '[' {
			return sequence, nil
		}
	}
}

func mustGetwd() string {
	wd, _ := os.Getwd()
	return wd
}

// nativeFixture is a native spawn of the fake codex.
type nativeFixture struct {
	*fixture
	record string
	// userEnv is what Windows gives a new process of this user: what a
	// native goblin starts from, where this test process's own environment
	// stands for the session that runs goblins spawn.
	userEnv []string
	// terminal is the host record the spawn started, once it recorded itself.
	terminal func() (host.Record, bool)
}

// newNativeFixture readies a native spawn of task-7 in the fake harness, as
// kind, shown mode, with a project credential and fleet variables a goblin
// must not get, both in the spawner's environment and in the user's.
func newNativeFixture(t *testing.T, kind harness.Kind, mode string) *nativeFixture {
	t.Helper()
	f := newFixture(t)
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Inside the spawning home, which is not the user's: a goblin of such a
	// home starts only a harness the home holds.
	bin := makeDir(t, filepath.Join(f.service.HomeRoot, "bin"))
	// Go's own removal refuses a name of the running test binary, which
	// fsx's takes while the test binary's own name keeps the file.
	standin.RemoveAtCleanup(t, bin)
	fake := filepath.Join(bin, string(kind)+".exe")
	// A link, never a copy: the host and its console's input waker start
	// from this test binary within the launch's 15 s bound, and a start just
	// after a copy of it was written waits while Microsoft Defender judges
	// that new program. On 2026-10-28 such a start took 2.3 to 3.2 s in 12 of
	// 16 tries, and none of 16 took 0.3 s just after a link, which writes no
	// new program (#1472).
	if err := os.Link(program, fake); err != nil {
		t.Fatalf("link the test binary as the fake %s: %v", kind, err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The premise: the harness this spawn starts is the fake, never the real
	// one on this machine.
	if found, err := exec.LookPath(string(kind)); err != nil || !strings.EqualFold(found, fake) {
		t.Fatalf("%s resolves to %q, %v; want the fake %s", kind, found, err, fake)
	}
	record := filepath.Join(t.TempDir(), "codex.jsonl")
	t.Setenv(fakeCodexRecord, record)
	t.Setenv(fakeCodexMode, mode)
	userEnv := append(standInUserEnvironment(), "OPENAI_API_KEY=a user-scope billing key", "ANTHROPIC_API_KEY=a user-scope billing key", "CLAUDECODE=1", "HERDR_SOCKET_PATH=a user-scope herdr socket")
	t.Setenv("OPENAI_API_KEY", "a billing key of the CEO's")
	t.Setenv("HERDR_PANE_ID", "w1:p9")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("GOBLINS_STATE_OVERRIDE", t.TempDir())
	f.service.Sleep = nil
	f.service.HostCommand = []string{program, nativeSpawnHost}
	f.service.Harness = harness.Registry{Adapters: map[harness.Kind]harness.Adapter{kind: nativeAdapter{kind: kind}}}
	f.service.Auth = fixtureCredentials{"FIXTURE_TOKEN": "t0ken"}
	f.request.Harness = kind
	f.request.Model = ""
	f.request.Effort = ""

	// The host's record is gone once it ends, so its pid is kept while it runs.
	var mu sync.Mutex
	var started host.Record
	found := false
	watching, stop := context.WithCancel(context.Background())
	go func() {
		for watching.Err() == nil {
			if running, err := host.ReadRecord(f.stateDir, "task-7"); err == nil {
				mu.Lock()
				started, found = running, true
				mu.Unlock()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	native := &nativeFixture{fixture: f, record: record, userEnv: userEnv, terminal: func() (host.Record, bool) {
		mu.Lock()
		defer mu.Unlock()
		return started, found
	}}
	f.service.UserEnvironment = func() ([]string, error) { return native.userEnv, nil }
	// Everything the spawn started ends before the fake's folder goes.
	t.Cleanup(func() {
		stop()
		// The first harness ran when its terminal's host recorded itself. With
		// no host recorded, whatever holds its pid now counts as it.
		harnessRunning := time.Now()
		if terminal, found := native.terminal(); found {
			harnessRunning = terminal.Started
			if err := host.Close(f.stateDir, terminal, nativeCloseWait); err != nil {
				t.Errorf("close the native terminal: %v", err)
			}
			if !ended(terminal.HostPID, terminal.Started) {
				t.Errorf("host pid %d is still running", terminal.HostPID)
			}
		}
		if data, err := os.ReadFile(record); err == nil {
			var first codexEvent
			if json.Unmarshal([]byte(strings.SplitN(string(data), "\n", 2)[0]), &first) == nil && first.PID != 0 && !ended(first.PID, harnessRunning) {
				t.Errorf("the fake harness, pid %d, is still running", first.PID)
			}
		}
	})
	return native
}

// The fake harness a native fixture puts on PATH is the test binary itself,
// never a new program: a copy written just before the spawn held the start
// of its host and input waker, which run from the test binary, while
// Microsoft Defender judged the copy, and under load past the launch's 15 s
// bound (#1472).
func TestANativeFixturesFakeHarnessIsTheTestBinaryItself(t *testing.T) {
	for _, kind := range []harness.Kind{harness.Codex, harness.Claude, harness.Pi} {
		t.Run(string(kind), func(t *testing.T) {
			// Arrange
			newNativeFixture(t, kind, "ready")
			program, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}

			// Act
			fake, err := exec.LookPath(string(kind))

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			fakeInfo, fakeErr := os.Stat(fake)
			programInfo, programErr := os.Stat(program)
			if fakeErr != nil || programErr != nil {
				t.Fatalf("stat the fake %s (%v) and the test binary %s (%v)", fake, fakeErr, program, programErr)
			}
			if !os.SameFile(fakeInfo, programInfo) {
				t.Errorf("the fake %s is a file of its own, want the test binary %s itself", fake, program)
			}
		})
	}
}

// newQuickFixture readies a native spawn of task-7 whose fake codex shows its
// composer at once, for a test about anything but how a spawn meets a
// harness's startup screens, with the composer's settle cut to two reads.
func newQuickFixture(t *testing.T) *nativeFixture {
	t.Helper()
	return newQuickFixtureOf(t, harness.Codex)
}

// newQuickFixtureOf is newQuickFixture with its fake harness standing in for
// kind; a fake pi shows its editor as it does once its startup has ended.
func newQuickFixtureOf(t *testing.T, kind harness.Kind) *nativeFixture {
	t.Helper()
	previous := nativeReadySettle
	nativeReadySettle = 2 * nativePoll
	t.Cleanup(func() { nativeReadySettle = previous })
	mode := "ready"
	if kind == harness.Pi {
		mode = "pi-ready"
	}
	return newNativeFixture(t, kind, mode)
}

// A check the caller ran beside the start, such as who else works in the
// task's area, refuses it before its terminal launches, and the start leaves
// no trace: no task record, no worktree, no terminal and no failure in its
// status log, which the board would show as a finished task.
func TestACheckThatRefusesBeforeLaunchLeavesNoTrace(t *testing.T) {
	// Arrange
	f := newQuickFixture(t)
	refusal := errors.New("a teammate works in this area")
	f.request.BeforeLaunch = func() error { return refusal }

	// Act
	_, err := f.service.Spawn(t.Context(), f.request)

	// Assert
	if !errors.Is(err, refusal) {
		t.Fatalf("spawn = %v, want the check's refusal", err)
	}
	if _, readErr := state.ReadTaskMeta(f.stateDir, f.request.ID); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("the refused start left its task record: %v", readErr)
	}
	if _, readErr := host.ReadRecord(f.stateDir, f.request.ID); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("the refused start launched a terminal: %v", readErr)
	}
	if lines, _ := state.TailStatus(f.stateDir, f.request.ID, 10); slices.ContainsFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, "failed:") || strings.Contains(line, " failed:")
	}) {
		t.Fatalf("status log = %q, want no failure for a refused start", lines)
	}
}

// A goblin of a scratch home whose PATH finds a harness outside the home,
// as a gate's live check found the real pi behind the stand-in it meant to
// run on 2026-11-05, is refused before its terminal launches, so the harness
// never runs on the user's profile and spends nothing (#2094).
func TestAScratchHomesSpawnRefusesAHarnessOutsideTheHome(t *testing.T) {
	// Arrange
	behind := linkACodexOutsideTheHome(t)
	f := newQuickFixture(t)
	putFirstOnPath(t, behind)
	t.Setenv(RealHarnessVariable, "")
	f.userEnv = append(f.userEnv, "GOBLINS_HOME="+t.TempDir())
	// The premise: the user's environment names another home.
	if users := usersHome(f.userEnv); users == "" || fsx.SamePath(users, f.service.HomeRoot) {
		t.Fatalf("the user's environment names %q, want a home other than %s", users, f.service.HomeRoot)
	}

	// Act
	_, err := f.service.Spawn(t.Context(), f.request)

	// Assert
	if err == nil || !strings.Contains(err.Error(), RealHarnessVariable+"=1") || !strings.Contains(err.Error(), behind) {
		t.Fatalf("spawn = %v, want refused for the codex at %s with how to ask for it", err, behind)
	}
	if _, readErr := host.ReadRecord(f.stateDir, f.request.ID); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("the refused start launched a terminal: %v", readErr)
	}
	if _, readErr := os.Stat(f.record); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("the harness outside the home ran: %v", readErr)
	}
}

// A goblin of the home the user's environment names, or of a scratch home
// whose spawner asks for the real harness, starts the harness PATH finds
// outside the home, as every installed goblin starts the real one.
func TestASpawnStartsAHarnessOutsideTheHomeInTheUsersOwnHomeOrWhenAskedFor(t *testing.T) {
	for _, test := range []struct {
		name string
		// isUsersHome has the user's environment name the spawning home by
		// GOBLINS_HOME, and another home otherwise.
		isUsersHome bool
		realHarness string
	}{
		{name: "the user's own home", isUsersHome: true},
		{name: "a scratch home whose spawner asks for the real harness", realHarness: "1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			behind := linkACodexOutsideTheHome(t)
			f := newQuickFixture(t)
			putFirstOnPath(t, behind)
			t.Setenv(RealHarnessVariable, test.realHarness)
			users := t.TempDir()
			if test.isUsersHome {
				users = f.service.HomeRoot
			}
			f.userEnv = append(f.userEnv, "GOBLINS_HOME="+users)

			// Act
			_, err := f.service.Spawn(t.Context(), f.request)

			// Assert
			if err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			if _, found := f.terminal(); !found {
				t.Error("the spawn started no terminal")
			}
			if submitted := named(f.events(t), "submitted"); len(submitted) != 1 {
				t.Errorf("submitted = %+v, want the instruction once to the harness outside the home", submitted)
			}
		})
	}
}

// linkACodexOutsideTheHome links a fake codex in a folder outside every home
// and returns its path. A test links it before its native fixture, so the
// fixture's cleanup ends the terminal before the folder goes.
func linkACodexOutsideTheHome(t *testing.T) string {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	standin.RemoveAtCleanup(t, outside)
	behind := filepath.Join(outside, "codex.exe")
	if err := os.Link(program, behind); err != nil {
		t.Fatalf("link the test binary as the codex outside the home: %v", err)
	}
	return behind
}

// putFirstOnPath puts the folder of the fake codex at path first on PATH.
func putFirstOnPath(t *testing.T, path string) {
	t.Helper()
	t.Setenv("PATH", filepath.Dir(path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if found, err := exec.LookPath("codex"); err != nil || !strings.EqualFold(found, path) {
		t.Fatalf("codex resolves to %q, %v; want %s", found, err, path)
	}
}

// events reads what the fake codex recorded.
func (f *nativeFixture) events(t *testing.T) []codexEvent {
	t.Helper()
	data, err := os.ReadFile(f.record)
	if err != nil {
		t.Fatalf("the fake codex recorded nothing: %v", err)
	}
	var events []codexEvent
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var event codexEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("record line %q: %v", line, err)
		}
		events = append(events, event)
	}
	return events
}

func named(events []codexEvent, name string) []codexEvent {
	var matched []codexEvent
	for _, event := range events {
		if event.Event == name {
			matched = append(matched, event)
		}
	}
	return matched
}

// ended reports whether the process that held pid at running has ended
// within thirty seconds. Windows gives an ended process's pid to a later
// one, which a wait on the pid alone takes for the process that ended, as
// host.Running does not: a process that started after running only took the
// pid, so the one that held it has ended.
func ended(pid int, running time.Time) bool {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(handle)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err == nil && time.Unix(0, creation.Nanoseconds()).After(running) {
		return true
	}
	event, _ := windows.WaitForSingleObject(handle, 30000)
	return event == windows.WAIT_OBJECT_0
}

// Windows gives an ended host's pid to a later program, which a check that
// waits on the pid alone takes for the host still running, as a contained
// switch's check of its first host can, thirty seconds on. A check of
// whether a process ended tells a process that started after it ran, which
// only took its pid, from the process itself, which it waits on until it
// ends.
func TestAnEndedCheckTellsALaterProcessThatTookAPidFromTheOneThatHeldIt(t *testing.T) {
	// Arrange
	beforeItStarted := time.Now()
	// Past the tick of the machine's clock that both times may be read at.
	time.Sleep(100 * time.Millisecond)
	sleeper := exec.Command(os.Args[0], sleepChild)
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sleeper.Process.Kill()
		_ = sleeper.Wait()
	})
	const endsAfter = time.Second
	pid, whileItRuns := sleeper.Process.Pid, time.Now()

	// Act
	isLaterOneEnded := ended(pid, beforeItStarted)
	waitStarted := time.Now()
	go func() {
		time.Sleep(endsAfter)
		_ = sleeper.Process.Kill()
	}()
	isItselfEnded := ended(pid, whileItRuns)
	waited := time.Since(waitStarted)

	// Assert
	if !isLaterOneEnded {
		t.Errorf("a process that started after %s holds pid %d and was taken for the one that held it then", beforeItStarted.Format(time.RFC3339Nano), pid)
	}
	if !isItselfEnded || waited < endsAfter {
		t.Errorf("the check of pid %d's own process returned %t after %s; want true once it ended, %s in", pid, isItselfEnded, waited, endsAfter)
	}
}

func TestANativeSpawnDismissesTheOptionalDaybreakOfferWithoutEnrollment(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "daybreak")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	_, err := f.service.Spawn(ctx, f.request)

	if err != nil {
		t.Errorf("native spawn: %v", err)
	}
	events := f.events(t)
	if dismissals := named(events, "security dismissed"); len(dismissals) != 1 || dismissals[0].Text != "\x1b" {
		t.Errorf("dismissals %v, want exactly one Escape", dismissals)
	}
	for _, event := range []string{"security enrollment", "typed into security offer"} {
		if got := named(events, event); len(got) != 0 {
			t.Errorf("unexpected %s: %d keys", event, len(got))
		}
	}
	if submissions := named(events, "submitted"); len(submissions) != 1 {
		t.Errorf("submissions %v, want exactly one instruction", submissions)
	}
}

func TestNativeSpawnPreservesAnUnrelatedDraftUnderAnInlineOffer(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "daybreak-inline")
	f.userEnv = append(f.userEnv, fakeCodexDraft+"=An unfinished user draft")

	_, err := f.service.Spawn(t.Context(), f.request)

	if err == nil || !strings.Contains(err.Error(), "holds a draft") {
		t.Fatalf("spawn = %v, want a refusal to type over the draft", err)
	}
	record, err := host.ReadRecord(f.stateDir, f.request.ID)
	if err != nil || !host.Running(record) {
		t.Fatalf("the terminal holding the draft was not kept: %v", err)
	}
	rows, err := host.ReadScreen(record)
	if err != nil || !strings.Contains(strings.Join(rows, "\n"), "An unfinished user draft") {
		t.Errorf("the draft was not preserved: %v", err)
	}
	if submitted := named(f.events(t), "submitted"); len(submitted) != 0 {
		t.Errorf("submitted the draft: %+v", submitted)
	}
}

func TestNativeSpawnPreservesAnExistingInstructionFileUnderAnInlineOffer(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "daybreak-inline")
	path := filepath.Join(f.stateDir, "tasktmp", f.request.ID, "instruction.md")
	f.request.BeforeLaunch = func() error { return os.WriteFile(path, []byte("pending instruction\n"), 0o600) }
	f.userEnv = append(f.userEnv, fakeCodexDraft+"="+instructionPointer(path))

	_, err := f.service.Spawn(t.Context(), f.request)

	if err == nil || !strings.Contains(err.Error(), "holds a draft") {
		t.Fatalf("spawn = %v, want a refusal to type over the draft", err)
	}
	if saved, err := os.ReadFile(path); err != nil || string(saved) != "pending instruction\n" {
		t.Errorf("saved instruction = %q, %v", saved, err)
	}
	if submitted := named(f.events(t), "submitted"); len(submitted) != 0 {
		t.Errorf("submitted the pending instruction: %+v", submitted)
	}
}

// A composer whose footer this spawn does not recognize cannot be proved
// empty, and it proves no draft either: the spawn types its instruction there
// as it always has, instead of refusing a ready composer as held text (#1432).
func TestANativeSpawnDeliversToAComposerWhoseFooterItCannotRead(t *testing.T) {
	f := newQuickFixture(t)
	f.service.ReadScreen = func(record host.Record) ([]string, error) {
		screen, err := host.ReadScreen(record)
		read := make([]string, 0, len(screen))
		for _, row := range screen {
			if strings.Contains(row, "for shortcuts") {
				continue
			}
			read = append(read, row)
		}
		return read, err
	}

	_, err := f.service.Spawn(t.Context(), f.request)

	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if submitted := named(f.events(t), "submitted"); len(submitted) != 1 || submitted[0].Text != spawnPointer(t, f.fixture) {
		t.Errorf("submitted = %+v, want the instruction once", submitted)
	}
}

// A goblin idle at a live Daybreak security offer takes a CEO message whose
// first key is a digit: the delivery dismisses the offer with its one Escape
// before it types, so the banner never takes that digit as its own choice and
// the whole message arrives once (#1432).
func TestANativeSendDismissesALiveInlineOfferBeforeTypingADigit(t *testing.T) {
	f := newQuickFixture(t)
	f.userEnv = append(f.userEnv, fakeCodexMode+"=daybreak-inline")
	meta := state.TaskMeta{ID: "task-7", Harness: string(harness.Codex), Worktree: f.worktree, TaskTmp: filepath.Join(f.stateDir, "tasktmp", "task-7"), Scratch: taskScratch(f.stateDir, "task-7"), SpawnGen: "s1"}
	launch, err := nativeAdapter{kind: harness.Codex}.Build(harness.LaunchSpec{BriefPath: f.brief, TaskTmp: meta.TaskTmp, Scratch: meta.Scratch})
	if err != nil {
		t.Fatal(err)
	}
	launch.Dir = f.worktree
	f.service.nativeEnvironment(launch.Env, meta)
	terminal, err := f.service.launchNativeHost(meta.ID, harness.Codex, launch, f.userEnv, auth.Result{}, false)
	if err != nil {
		t.Fatal(err)
	}
	screens, _ := harness.NativeScreens(harness.Codex)
	if _, err := f.service.awaitScreen(context.Background(), terminal, 30*time.Second, func(rows []string) bool {
		_, shown := screens.Offer(rows)
		return shown
	}); err != nil {
		t.Fatalf("the fake harness never showed its live offer: %v", err)
	}

	message := "1) run the tests and report back"
	sendErr := f.service.SendNative(context.Background(), meta, message)

	if sendErr != nil {
		t.Fatalf("SendNative: %v", sendErr)
	}
	events := f.events(t)
	if enrollment := named(events, "security enrollment"); len(enrollment) != 0 {
		t.Errorf("security enrollment = %+v, want the offer's option never chosen", enrollment)
	}
	if dismissed := named(events, "composer escape"); len(dismissed) != 1 {
		t.Errorf("offer dismissals = %+v, want exactly one Escape before typing", dismissed)
	}
	if submitted := named(events, "submitted"); len(submitted) != 1 || submitted[0].Text != message {
		t.Errorf("submitted = %+v, want the whole message once", submitted)
	}
}

// A goblin idle at a live Daybreak offer it only reads keys for after the
// banner was drawn, as Codex drew its hook review, takes a CEO message whose
// first key is a digit: the delivery lets the offer settle before its one
// Escape, as answerDialog does for a dialog, so the key is not lost while the
// banner starts and the whole message arrives once with no offer chosen
// (#1432).
func TestANativeSendSettlesALiveInlineOfferBeforeItsEscape(t *testing.T) {
	previousEffect, previousPace := nativeKeyEffect, nativeTypedPace
	nativeKeyEffect, nativeTypedPace = 3*time.Second, 0
	t.Cleanup(func() { nativeKeyEffect, nativeTypedPace = previousEffect, previousPace })
	f := newQuickFixture(t)
	f.userEnv = append(f.userEnv, fakeCodexMode+"=daybreak-late-keys")
	meta := state.TaskMeta{ID: "task-7", Harness: string(harness.Codex), Worktree: f.worktree, TaskTmp: filepath.Join(f.stateDir, "tasktmp", "task-7"), Scratch: taskScratch(f.stateDir, "task-7"), SpawnGen: "s1"}
	launch, err := nativeAdapter{kind: harness.Codex}.Build(harness.LaunchSpec{BriefPath: f.brief, TaskTmp: meta.TaskTmp, Scratch: meta.Scratch})
	if err != nil {
		t.Fatal(err)
	}
	launch.Dir = f.worktree
	f.service.nativeEnvironment(launch.Env, meta)
	terminal, err := f.service.launchNativeHost(meta.ID, harness.Codex, launch, f.userEnv, auth.Result{}, false)
	if err != nil {
		t.Fatal(err)
	}
	screens, _ := harness.NativeScreens(harness.Codex)
	if _, err := f.service.awaitScreen(context.Background(), terminal, 30*time.Second, func(rows []string) bool {
		_, shown := screens.Offer(rows)
		return shown
	}); err != nil {
		t.Fatalf("the fake harness never showed its live offer: %v", err)
	}

	message := "1) run the tests and report back"
	sendErr := f.service.SendNative(context.Background(), meta, message)

	if sendErr != nil {
		t.Fatalf("SendNative: %v", sendErr)
	}
	events := f.events(t)
	if lost := named(events, "security key lost"); len(lost) != 0 {
		t.Errorf("keys the starting banner lost = %+v, want the Escape to reach it once it reads keys", lost)
	}
	if enrollment := named(events, "security enrollment"); len(enrollment) != 0 {
		t.Errorf("security enrollment = %+v, want the offer's option never chosen", enrollment)
	}
	if dismissed := named(events, "composer escape"); len(dismissed) != 1 {
		t.Errorf("offer dismissals = %+v, want exactly one Escape before typing", dismissed)
	}
	if submitted := named(events, "submitted"); len(submitted) != 1 || submitted[0].Text != message {
		t.Errorf("submitted = %+v, want the whole message once", submitted)
	}
}

// A delivery that met a live Daybreak offer over an empty composer and could
// not press its Escape has typed nothing into the terminal, so goblins send's
// queue sends it again: the failure says nothing was typed.
func TestAFailedInlineOfferDismissalSaysNothingWasTyped(t *testing.T) {
	previousSettle := nativeDialogSettle
	nativeDialogSettle = 0
	t.Cleanup(func() { nativeDialogSettle = previousSettle })
	service := Service{StateDir: t.TempDir()}
	screens, ok := harness.NativeScreens(harness.Codex)
	if !ok {
		t.Fatal("codex has no screens")
	}
	service.ReadScreen = func(host.Record) ([]string, error) {
		return []string{
			"Set up security for Daybreak mode",
			"Set up Advanced Account Security with a hardware security key. You can keep using Codex while you finish setup.",
			"",
			"› 1. Set up security",
			"",
			"Press a number to choose · esc to dismiss · type to continue",
			"",
			"› Ask Codex to do anything",
			"100% context left",
		}, nil
	}

	_, err := service.submitNative(t.Context(), host.Record{ID: "task-7"}, screens, "1) run the tests and report back", 0, false)

	if !errors.Is(err, fleet.ErrNotTyped) {
		t.Fatalf("delivery = %v, want it to say nothing was typed", err)
	}
}

// A picker Codex draws in its composer's place owns Escape, so an offer's
// stale rows above it never send one into it: the dismissal leaves the screen
// to the delivery, which refuses to type into it.
func TestAnOpenPickerUnderAnOffersRowsKeepsItsEscape(t *testing.T) {
	service := Service{StateDir: t.TempDir()}
	screens, ok := harness.NativeScreens(harness.Codex)
	if !ok {
		t.Fatal("codex has no screens")
	}
	service.ReadScreen = func(host.Record) ([]string, error) {
		return []string{
			"Set up security for Daybreak mode",
			"",
			"› 1. Set up security",
			"",
			"Press a number to choose · esc to dismiss · type to continue",
			"",
			"Select a model",
			"› 1. Current",
			"  2. Another model",
			"Enter to confirm · Esc to exit",
		}, nil
	}

	_, dismissed, err := service.DismissOffer(t.Context(), host.Record{ID: "task-7"}, screens)

	if err != nil || dismissed {
		t.Fatalf("dismissal = %v, %v; want no key sent into the picker", dismissed, err)
	}
}

// A startup dialog Codex draws while an offer is being dismissed is what the
// terminal then shows, and Escape is that dialog's own key: the folder trust
// prompt quits Codex. The dismissal reads the screen again after the offer has
// had its settle, so it sends nothing there and leaves the dialog to the
// delivery that answers it (#1432).
func TestAStartupDialogDrawnWhileAnOfferSettlesKeepsItsEscape(t *testing.T) {
	previousSettle := nativeDialogSettle
	nativeDialogSettle = 0
	t.Cleanup(func() { nativeDialogSettle = previousSettle })
	service := Service{StateDir: t.TempDir()}
	screens, ok := harness.NativeScreens(harness.Codex)
	if !ok {
		t.Fatal("codex has no screens")
	}
	offer := []string{
		"Set up security for Daybreak mode",
		"",
		"\u203a 1. Set up security",
		"",
		"Press a number to choose \u00b7 esc to dismiss \u00b7 type to continue",
		"",
		"\u203a Ask Codex to do anything",
		"100% context left",
	}
	trust := []string{
		"  Do you trust the contents of this directory? Working with untrusted contents comes with higher risk of prompt",
		"  injection. Trusting the directory allows project-local config, hooks, and exec policies to load.",
		"",
		"\u203a 1. Yes, continue",
		"  2. No, quit",
		"",
		"  Press enter to continue",
	}
	reads := 0
	service.ReadScreen = func(host.Record) ([]string, error) {
		reads++
		if reads > 1 {
			return append(slices.Clone(offer[:6]), trust...), nil
		}
		return offer, nil
	}

	_, dismissed, err := service.DismissOffer(t.Context(), host.Record{ID: "task-7"}, screens)

	if err != nil || dismissed {
		t.Fatalf("dismissal = %v, %v; want no key sent into the dialog", dismissed, err)
	}
}

// Codex draws its optional Daybreak offer above the composer rather than in
// its place, and a screen keeps the rows of an offer an earlier redraw
// dismissed. The composer below them is ready, the rows are history no key
// reaches, and the spawn delivers its instruction there exactly once without
// ever choosing the offer (#1432).
func TestANativeSpawnDeliversOnceUnderADismissedOffersRows(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "daybreak-stale")

	_, err := f.service.Spawn(t.Context(), f.request)

	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	events := f.events(t)
	if attempts := named(events, "security dismissal attempted"); len(attempts) != 1 || attempts[0].Text != "\x1b" {
		t.Errorf("dismissal attempts = %+v, want exactly one Escape", attempts)
	}
	if enrollment := named(events, "security enrollment"); len(enrollment) != 0 {
		t.Errorf("security enrollment = %+v", enrollment)
	}
	if submitted := named(events, "submitted"); len(submitted) != 1 || submitted[0].Text != spawnPointer(t, f.fixture) {
		t.Errorf("submitted = %+v, want the instruction once", submitted)
	}
}

// A native spawn answers codex's update prompt with Skip and its trust prompt
// with Yes, each only once it shows, then types the instruction once and
// submits it once codex's composer shows it. The goblin gets its project
// credentials, the launch's variables and Claude Code's own settings, and
// nothing that names the fleet's own session: no billing key, no Herdr pane,
// no Claude Code or Codex session marker. A prompt still drawing, its options
// not shown yet or its focus not shown for a moment after a move, is read
// again until its focus shows, and answered as one drawn at once. A codex
// that takes its submit key seconds late, the text still in its composer, is
// sent that key once, so no second Enter reaches it after the instruction
// (#1171).
func TestANativeSpawnAnswersCodexsStartupAndDeliversItsInstructionOnce(t *testing.T) {
	for name, mode := range map[string]string{"drawn at once": "", "half drawn": "halfdrawn", "typing drawn only at a redraw": "undrawn", "a paste that only End ends": "swallow", "a submit key taken late": "slow"} {
		t.Run(name, func(t *testing.T) {
			f := newNativeFixture(t, harness.Codex, mode)
			t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
			gitBash := filepath.Join(t.TempDir(), "bash.exe")
			f.userEnv = append(f.userEnv, "CLAUDE_CODE_GIT_BASH_PATH="+gitBash)
			t.Setenv("CODEX_SANDBOX_NETWORK_DISABLED", "1")

			result, err := f.service.Spawn(context.Background(), f.request)

			if err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			meta, err := state.ReadTaskMeta(f.stateDir, "task-7")
			if err != nil || meta.Backend != "native" || meta.HerdrPaneID != "" || result.Meta.Backend != "native" {
				t.Fatalf("task record = %+v, %v; want a native task with no Herdr pane", meta, err)
			}
			events := f.events(t)
			if blind := append(named(events, "typed blind"), named(events, "typed into a list")...); len(blind) != 0 {
				t.Errorf("keys typed where no screen asked for them: %+v", blind)
			}
			if update := named(events, "update prompt"); len(update) != 1 || update[0].Text != "2. Skip" {
				t.Errorf("update prompt answers = %+v, want 2. Skip once", update)
			}
			if trust := named(events, "trust prompt"); len(trust) != 1 || trust[0].Text != "1. Yes, continue" {
				t.Errorf("trust prompt answers = %+v, want 1. Yes, continue once", trust)
			}
			pointer, written := typedBrief(t, f.fixture, "task-7")
			if submitted := named(events, "submitted"); len(submitted) != 1 || submitted[0].Text != pointer {
				t.Errorf("submitted = %+v, want the line pointing at the instruction once:\n%s", submitted, pointer)
			}
			cooldown := map[string]string{"PIP_UPLOADED_PRIOR_TO": "", "UV_EXCLUDE_NEWER": "", "npm_config_before": ""}
			if instruction := spawnInstruction(f.brief, nil, state.TaskMeta{ID: "task-7", Kind: "ship", Mode: meta.Mode, TaskTmp: filepath.Join(f.stateDir, "tasktmp", "task-7")}, nil, "") + cooldownInstruction(cooldown) + credentialsInstruction(f.project, auth.Grant{}); written != instruction+"\n" {
				t.Errorf("instruction.md = %q, want the whole instruction:\n%s", written, instruction)
			}
			env := named(events, "env")[0].Env
			want := map[string]string{"GOBLINS_TASK_ID": "task-7", "GOBLINS_ROLE": harness.RoleGoblin, "GOTMPDIR": taskScratch(f.stateDir, "task-7"), "TEMP": taskScratch(f.stateDir, "task-7"), "TMPDIR": taskScratch(f.stateDir, "task-7"), "TMP": home.SharedTempBeside(taskScratch(f.stateDir, "task-7")), "GOBLINS_STATE_OVERRIDE": f.stateDir, "GOBLINS_HOST_ID": "task-7", "FIXTURE_TOKEN": "t0ken", "CLAUDE_CODE_GIT_BASH_PATH": gitBash}
			for name, value := range want {
				if got := env[name]; got == nil || *got != value {
					t.Errorf("the goblin's %s = %v, want %q", name, got, value)
				}
			}
			for _, name := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "HERDR_PANE_ID", "HERDR_SOCKET_PATH", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_SANDBOX_NETWORK_DISABLED"} {
				if got := env[name]; got != nil {
					t.Errorf("the goblin got %s = %q, want it unset", name, *got)
				}
			}
			terminal, found := f.terminal()
			if !found {
				t.Fatal("the spawn's host never recorded itself")
			}
			screen, err := host.ReadScreen(terminal)
			if err != nil || !strings.Contains(host.ScreenTail(screen, 0), "Working") {
				t.Errorf("screen = %q, %v; want codex working", host.ScreenTail(screen, 0), err)
			}
		})
	}
}

// A harness that takes typed text in slowly keeps its delivery waiting while
// the text keeps arriving, however long the text: here each character takes
// 40 ms against a wait of a few seconds.
func TestTypedTextStillArrivingIsWaitedFor(t *testing.T) {
	previousEffect, previousPace := nativeKeyEffect, nativeTypedPace
	nativeKeyEffect, nativeTypedPace = 3*time.Second, 0
	t.Cleanup(func() { nativeKeyEffect, nativeTypedPace = previousEffect, previousPace })
	f := newNativeFixture(t, harness.Codex, "trickle")

	_, err := f.service.Spawn(context.Background(), f.request)

	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if submitted := named(f.events(t), "submitted"); len(submitted) != 1 {
		t.Errorf("submitted = %+v, want the pointer once", submitted)
	}
}

// typedBrief is the line a native Codex spawn types for task id, pointing at
// the task's instruction.md, and what that file holds.
func typedBrief(t *testing.T, f *fixture, id string) (string, string) {
	t.Helper()
	path := filepath.Join(f.stateDir, "tasktmp", id, "instruction.md")
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the written instruction: %v", err)
	}
	return instructionPointer(path), string(written)
}

// delivered is what a typed line delivered: the instruction a pointer line
// points at, or the line itself.
func delivered(t *testing.T, line string) string {
	t.Helper()
	start := strings.LastIndex(line, "Read ")
	path, pointed := strings.CutSuffix(line[max(start, 0):], " and follow it exactly: it is your instruction from the CEO.")
	path, found := strings.CutPrefix(path, "Read ")
	if !found || !pointed {
		return line
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the instruction %s points at: %v", line, err)
	}
	return string(written)
}

// spawnPointer is the line a native Codex spawn of task-7 typed.
func spawnPointer(t *testing.T, f *fixture) string {
	t.Helper()
	pointer, _ := typedBrief(t, f, "task-7")
	return pointer
}

// An instruction longer than a harness keeps as typed words, or of more than
// one line, is never typed whole into any harness: it is written to the
// task's instruction.md and one short line pointing at it is typed. Typed
// whole in one burst, Claude Code 2.1.29x collapsed it as "[Pasted text #1]"
// and handed its model a pasted block with nothing written beside it, which
// the model does not take as the operator's own words: on 2026-10-09 Uma,
// Wanda and Lyle each asked whether to proceed with what they were resumed
// with, and sat until someone said yes.
// On 2026-10-24 a resumed session was told its prior context was intact and to
// carry on, so it re-ran checks for a pull request the CEO had already merged
// while it was paused. Nothing in the note sent it to the brief as it stood
// then, so a resume now reconciles the current brief and the task's own record
// before it acts.
func TestAResumeReconcilesTheCurrentBriefBeforeActing(t *testing.T) {
	for _, c := range []struct {
		name      string
		briefPath string
		want      string
		refused   []string
	}{
		{name: "a resolved brief path", briefPath: filepath.Join("C:", "work", "data", "task-7", "brief.md"), want: filepath.Join("C:", "work", "data", "task-7", "brief.md")},
		{name: "no brief path at all", briefPath: "", want: "the task's own brief", refused: []string{"data" + string(filepath.Separator) + "task-7"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange: the worker's own worktree, where a relative path would
			// resolve to nothing.
			worktree := t.TempDir()
			previous, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chdir(worktree); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chdir(previous) })
			stateDir := t.TempDir()
			meta := state.TaskMeta{ID: "task-7", Harness: "pi", Model: "deepseek", Effort: "high", TaskTmp: filepath.Join(stateDir, "tasktmp", "task-7")}

			// Act
			resume := resumeInstruction(meta, switchTarget{Harness: harness.Pi, Model: "deepseek", Effort: "high"}, stateDir, c.briefPath)

			// Assert
			for _, want := range []string{"Before acting", c.want, filepath.Join(stateDir, "task-7.status"), meta.TaskTmp, "as it stands now", "nothing here overrides"} {
				if !strings.Contains(resume, want) {
					t.Fatalf("resume instruction %q does not name %q", resume, want)
				}
			}
			for _, refused := range append([]string{"continue the task where you left off"}, c.refused...) {
				if strings.Contains(resume, refused) {
					t.Fatalf("resume instruction still says %q", refused)
				}
			}
		})
	}
}

func TestAnInstructionIsTypedAsOneShortLineIntoEveryHarness(t *testing.T) {
	meta := state.TaskMeta{ID: "task-7", Harness: "claude", Model: "claude-opus-5-5", Effort: "xhigh"}
	resume := resumeInstruction(meta, switchTarget{Harness: harness.Claude, Model: "claude-opus-5-5", Effort: "xhigh"}, t.TempDir(), "brief.md")
	if len([]rune(resume)) <= typedInstructionLimit {
		t.Fatalf("the resume instruction is %d characters, so it proves nothing of a long one", len([]rune(resume)))
	}
	for _, kind := range []harness.Kind{harness.Claude, harness.Codex, harness.Pi} {
		for name, testCase := range map[string]struct {
			lead, instruction string
			isPointed         bool
		}{
			"what a goblin is resumed with":             {"", resume, true},
			"what a paused goblin is resumed with":      {harness.RESUME_LEAD, harness.RESUME_LEAD + "\n\n" + resume, true},
			"a short instruction with a note under it":  {"", "Continue the task.\nThe Overlord answered: Blue", true},
			"a short instruction of one line":           {"", harness.BriefInstruction(`C:\home\data\task-7\brief.md`), false},
			"a line as long as the longest typed whole": {"", strings.Repeat("x", typedInstructionLimit), false},
		} {
			t.Run(string(kind)+": "+name, func(t *testing.T) {
				// Arrange
				service := Service{StateDir: t.TempDir()}

				// Act
				typed, err := service.typedInstruction("task-7", testCase.lead, testCase.instruction)

				// Assert
				if err != nil {
					t.Fatal(err)
				}
				if !testCase.isPointed {
					if typed != testCase.instruction {
						t.Errorf("typed %q, want the instruction itself", typed)
					}
					return
				}
				path := filepath.Join(service.StateDir, "tasktmp", "task-7", "instruction.md")
				written, readErr := os.ReadFile(path)
				if typed != strings.TrimPrefix(testCase.lead+" "+instructionPointer(path), " ") || strings.ContainsAny(typed, "\r\n") || len([]rune(typed)) > typedInstructionLimit {
					t.Errorf("typed %d characters, want the one short line pointing at %s:\n%s", len([]rune(typed)), path, typed)
				}
				if readErr != nil || string(written) != testCase.instruction+"\n" {
					t.Errorf("instruction.md = %q, %v; want the whole instruction", written, readErr)
				}
			})
		}
	}
}

// A harness that can take typed text in slowly, as an idle Codex 0.154 took a
// 2,940-character brief at about 17 characters a second, is given time for
// each character; any other is given a key's effect.
func TestTypedTextIsGivenTimeByItsLengthWhereAHarnessTakesItInSlowly(t *testing.T) {
	codex, _ := harness.NativeScreens(harness.Codex)
	claude, _ := harness.NativeScreens(harness.Claude)
	brief := strings.Repeat("x", 2940)

	if got, want := typedWait(codex, brief), nativeKeyEffect+2940*nativeTypedPace; got != want {
		t.Errorf("codex: wait = %s, want %s", got, want)
	}
	if got := typedWait(claude, brief); got != nativeKeyEffect {
		t.Errorf("claude: wait = %s, want %s", got, nativeKeyEffect)
	}
}

// Codex asks at every start to review hooks that are new or changed. Trusting
// a hook is the Overlord's decision, never a spawn's, yet the goblin must not
// stop there: the spawn continues without trusting them, so they do not run,
// takes its brief on, and tells the CEO, as goblins notify does, which hooks the
// session loads.
func TestANativeSpawnContinuesPastTheHookReviewWithoutTrusting(t *testing.T) {
	for _, mode := range []string{"hooks", "hooks-deaf", "hooks-late"} {
		t.Run(mode, func(t *testing.T) { continuesPastTheHookReview(t, mode) })
	}
}

// continuesPastTheHookReview runs one spawn past the hook review: in mode
// "hooks-deaf" at a review that loses the keys it gets in its first second, and
// in mode "hooks-late" at a review drawn a second after the composer, both as
// Codex 0.154 did live.
func continuesPastTheHookReview(t *testing.T, mode string) {
	previous := nativeKeyEffect
	nativeKeyEffect = 5 * time.Second
	t.Cleanup(func() { nativeKeyEffect = previous })
	f := newNativeFixture(t, harness.Codex, mode)
	hooks := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"siqshift-hook --event session-start"}]}]}}`
	if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json"), []byte(hooks), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := f.service.Spawn(context.Background(), f.request)

	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	events := f.events(t)
	if answered := named(events, "hook prompt"); len(answered) != 1 || answered[0].Text != "3. Continue without trusting (hooks won't run)" {
		t.Errorf("hook prompt answers = %+v, want Continue without trusting once", answered)
	}
	if blind := append(named(events, "typed blind"), named(events, "typed into a list")...); len(blind) != 0 {
		t.Errorf("keys typed where no screen asked for them: %+v", blind)
	}
	if submitted := named(events, "submitted"); len(submitted) != 1 {
		t.Errorf("submitted = %+v, want the instruction once", submitted)
	}
	status, err := os.ReadFile(filepath.Join(f.stateDir, "task-7.status"))
	if err != nil || !strings.Contains(string(status), "working: codex started without trusting its hooks, so they do not run (2 hooks are new or changed); the hooks it loads: SessionStart: siqshift-hook --event session-start") {
		t.Errorf("status = %q, %v; want the untrusted hooks reported", status, err)
	}
	pending, err := wake.Pending(f.stateDir)
	if err != nil || !slices.ContainsFunc(pending, func(record wake.Record) bool {
		return record.Kind == "notify" && record.Key == "task-7" && strings.Contains(record.Detail, "siqshift-hook --event session-start")
	}) {
		t.Errorf("wake queue = %+v, %v; want a notify naming the untrusted hook", pending, err)
	}
}

// A hooks file that cannot be parsed never stops a spawn whose Codex already
// runs past the hook review: the report still reaches the CEO, naming the file
// in place of its hooks.
func TestANativeSpawnReportsHooksItCannotNameWithoutStopping(t *testing.T) {
	previous := nativeKeyEffect
	nativeKeyEffect = 5 * time.Second
	t.Cleanup(func() { nativeKeyEffect = previous })
	f := newNativeFixture(t, harness.Codex, "hooks")
	broken := filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json")
	if err := os.WriteFile(broken, []byte(`{"hooks":{"SessionStart":{"type":"command"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := f.service.Spawn(context.Background(), f.request)

	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if submitted := named(f.events(t), "submitted"); len(submitted) != 1 {
		t.Errorf("submitted = %+v, want the instruction once", submitted)
	}
	status, err := os.ReadFile(filepath.Join(f.stateDir, "task-7.status"))
	if err != nil || !strings.Contains(string(status), "working: codex started without trusting its hooks") || !strings.Contains(string(status), "not every hook could be named: harness: read Codex hooks in "+broken) {
		t.Errorf("status = %q, %v; want the untrusted hooks reported with the unreadable file named", status, err)
	}
	pending, err := wake.Pending(f.stateDir)
	if err != nil || !slices.ContainsFunc(pending, func(record wake.Record) bool {
		return record.Kind == "notify" && record.Key == "task-7" && strings.Contains(record.Detail, broken)
	}) {
		t.Errorf("wake queue = %+v, %v; want a notify naming the unreadable hooks file", pending, err)
	}
}

// A failed native spawn closes only a terminal it launched: one that already
// runs under the task's id refuses the spawn's host, and the spawn's teardown
// leaves it running while it returns the worktree and retires the task.
func TestAFailedNativeSpawnLeavesATerminalItDidNotStartRunning(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "")
	fake, err := exec.LookPath(string(harness.Codex))
	if err != nil {
		t.Fatal(err)
	}
	existing, err := host.Launch(f.stateDir, f.service.HostCommand, append(os.Environ(), fakeCodexMode+"=silent"), host.Spec{ID: "task-7", Args: []string{fake}, Dir: t.TempDir(), Cols: nativeCols, Rows: nativeRows})
	if err != nil {
		t.Fatalf("start the terminal that already runs: %v", err)
	}
	// Found while it runs, so the end below reaches it and no later process
	// that took its pid.
	existingHost, err := os.FindProcess(existing.HostPID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := host.Close(f.stateDir, existing, nativeCloseWait); err != nil {
			t.Errorf("close the terminal that already ran: %v", err)
			_ = existingHost.Kill()
		}
		_ = existingHost.Release()
	})

	_, err = f.service.Spawn(context.Background(), f.request)

	if err == nil || !strings.Contains(err.Error(), "native terminal task-7") {
		t.Fatalf("Spawn error = %v, want native terminal task-7 refused", err)
	}
	if log, _ := os.ReadFile(filepath.Join(f.stateDir, "hosts", "task-7.log")); !strings.Contains(string(log), fmt.Sprintf("terminal task-7 already runs in host pid %d", existing.HostPID)) {
		t.Errorf("host log = %q, want the terminal that already runs named", log)
	}
	if record, err := host.ReadRecord(f.stateDir, "task-7"); err != nil || record.HostPID != existing.HostPID {
		t.Fatalf("record = %+v, %v; want the terminal that already ran, host pid %d", record, err, existing.HostPID)
	}
	if _, err := host.ReadScreen(existing); err != nil {
		t.Errorf("read the terminal that already ran: %v", err)
	}
	if blind := named(f.events(t), "typed blind"); len(blind) != 0 {
		t.Errorf("keys typed into the terminal that already ran: %+v", blind)
	}
	if _, err := os.Stat(filepath.Join(f.stateDir, "task-7.meta")); !os.IsNotExist(err) {
		t.Errorf("the task record is still there: %v", err)
	}
	if f.git.returned != 1 {
		t.Errorf("worktree returned %d times, want once", f.git.returned)
	}
}

// A native terminal whose host runs but does not answer the close stops the
// teardown, since its harness may still run: the error names the terminal,
// and the worktree and task record stay, so the task can still be reached. A
// host that has ended has nothing left to close, and the teardown completes.
func TestATeardownKeepsANativeTaskWhoseHostMayStillRun(t *testing.T) {
	previous := nativeCloseWait
	nativeCloseWait = time.Second
	t.Cleanup(func() { nativeCloseWait = previous })
	exited := exec.Command(os.Args[0], "-test.run=^$")
	if err := exited.Run(); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		hostPID       int
		isKeptInPlace bool
	}{
		"its host runs":      {os.Getpid(), true},
		"its host has ended": {exited.ProcessState.Pid(), false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			launched := host.Record{ID: "task-7", Pipe: `\\.\pipe\spawn-test-nobody-serves-this`, Token: "t0ken", Version: host.Version, HostPID: test.hostPID, Started: time.Now().UTC()}
			record, err := json.Marshal(launched)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(makeDir(t, filepath.Join(f.stateDir, "hosts")), "task-7.json"), string(record))
			meta := filepath.Join(f.stateDir, "task-7.meta")
			writeFile(t, meta, "{}")

			err = f.service.teardownLaunch(context.Background(), launched, f.project, f.worktree, filepath.Join(f.stateDir, "scratch-task-7"), "task-7")

			_, metaErr := os.Stat(meta)
			if test.isKeptInPlace {
				if err == nil || !strings.Contains(err.Error(), "native terminal task-7") || f.git.returned != 0 || metaErr != nil {
					t.Errorf("teardown = %v, worktree returned %d times, task record %v; want the terminal named and the task kept", err, f.git.returned, metaErr)
				}
				return
			}
			if err != nil || f.git.returned != 1 || !os.IsNotExist(metaErr) {
				t.Errorf("teardown = %v, worktree returned %d times, task record %v; want the task retired", err, f.git.returned, metaErr)
			}
		})
	}
}

// The instruction is submitted only once the composer shows it: a prompt that
// opens as the typing starts never gets the Enter.
func TestANativeSpawnSubmitsOnlyWhatTheComposerShows(t *testing.T) {
	previous := nativeKeyEffect
	nativeKeyEffect = 3 * time.Second
	t.Cleanup(func() { nativeKeyEffect = previous })
	f := newNativeFixture(t, harness.Codex, "late")

	_, err := f.service.Spawn(context.Background(), f.request)

	if err == nil || !strings.Contains(err.Error(), "native terminal task-7") || !strings.Contains(err.Error(), "so it was not submitted") {
		t.Fatalf("Spawn error = %v, want the instruction left unsubmitted in native terminal task-7", err)
	}
	if entered := named(f.events(t), "entered at a late prompt"); len(entered) != 0 {
		t.Errorf("Enter reached the prompt that opened: %+v", entered)
	}
}

// A spawn succeeds only once the harness shows it working on the instruction,
// and it never types the instruction a second time.
func TestANativeSpawnSucceedsOnlyOnceTheHarnessWorks(t *testing.T) {
	previous := nativeAccepted
	nativeAccepted = 3 * time.Second
	t.Cleanup(func() { nativeAccepted = previous })
	f := newNativeFixture(t, harness.Codex, "unmoved")

	_, err := f.service.Spawn(context.Background(), f.request)

	if err == nil || !strings.Contains(err.Error(), "native terminal task-7") || !strings.Contains(err.Error(), "never showed its harness working") {
		t.Fatalf("Spawn error = %v, want native terminal task-7 never seen working", err)
	}
	if submitted := named(f.events(t), "submitted"); len(submitted) != 1 {
		t.Errorf("submitted = %+v, want the instruction submitted once", submitted)
	}
}

// A harness already in a turn when its spawn first reads it has started: a
// goblins send that reached it first started the turn. Its instruction is still
// handed to it, queued for the turn, once (#959).
func TestANativeSpawnCountsAHarnessAlreadyWorkingAsStarted(t *testing.T) {
	// Arrange
	previous := nativeStartup
	nativeStartup = 10 * time.Second
	t.Cleanup(func() { nativeStartup = previous })
	f := newNativeFixture(t, harness.Codex, "working-at-start")

	// Act
	_, err := f.service.Spawn(context.Background(), f.request)

	// Assert
	if err != nil {
		t.Fatalf("Spawn: %v, want a harness at work counted as started", err)
	}
	queued := named(f.events(t), "queued into the turn")
	if len(queued) != 1 || !strings.Contains(delivered(t, queued[0].Text), "follow it exactly") {
		t.Fatalf("queued = %+v, want the instruction handed to the turn once", queued)
	}
	status, err := os.ReadFile(filepath.Join(f.stateDir, f.request.ID+".status"))
	if err != nil && !os.IsNotExist(err) || strings.Contains(string(status), "failed:") {
		t.Errorf("status = %q, %v; want no failed start", status, err)
	}
}

// pi 0.85 takes typed text while its startup completes, which on a machine
// without fd and rg includes downloading them, but answers Enter by putting
// the text back in its editor and saying "Startup is still in progress". On
// 2026-10-14 a spawn on a clean runner pressed Enter once, and pi sat with its
// instruction unsent until the spawn gave up (issue 919). The spawn presses
// Enter again while pi says so, for longer than a submitted instruction is
// given to show pi working, and the instruction is submitted once.
func TestANativeSpawnSubmitsAgainWhilePiIsStillStarting(t *testing.T) {
	// Arrange
	previous := nativeAccepted
	nativeAccepted = 3 * time.Second
	t.Cleanup(func() { nativeAccepted = previous })
	f := newNativeFixture(t, harness.Pi, "pi-starting")

	// Act
	_, err := f.service.Spawn(context.Background(), f.request)

	// Assert
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	events := f.events(t)
	if refused := named(events, "refused while starting"); len(refused) == 0 {
		t.Fatal("no Enter reached pi while it was starting, so this proves nothing")
	}
	if submitted := named(events, "submitted"); len(submitted) != 1 || submitted[0].Text != spawnPointer(t, f.fixture) {
		t.Errorf("submitted = %+v, want the instruction once", submitted)
	}
}

// A pi whose startup never completes fails the spawn once it has said it is
// still starting for as long as a harness's startup is given, and the error
// shows what its screen says.
func TestANativeSpawnFailsWhenPiNeverFinishesStarting(t *testing.T) {
	// Arrange
	previousAccepted, previousStartup := nativeAccepted, nativeStartup
	nativeAccepted, nativeStartup = 3*time.Second, 15*time.Second
	t.Cleanup(func() { nativeAccepted, nativeStartup = previousAccepted, previousStartup })
	f := newNativeFixture(t, harness.Pi, "pi-stuck")

	// Act
	_, err := f.service.Spawn(context.Background(), f.request)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "native terminal task-7") || !strings.Contains(err.Error(), "still starting") || !strings.Contains(err.Error(), "Startup is still in progress") {
		t.Fatalf("Spawn error = %v, want native terminal task-7 named as still starting, with its screen", err)
	}
	if submitted := named(f.events(t), "submitted"); len(submitted) != 0 {
		t.Errorf("submitted = %+v, want nothing taken", submitted)
	}
}

// pi keeps "Startup is still in progress" in its chat after it takes the
// instruction, so a later goblins send can find that row already on its screen.
// That row turned an earlier submit away, not this one: Enter is pressed once,
// and a pi that never shows itself working fails the send once its acceptance
// window has run, not its startup budget.
func TestANativeSendIgnoresAStartupRowLeftFromAnEarlierSubmit(t *testing.T) {
	// Arrange
	previousAccepted, previousStartup := nativeAccepted, nativeStartup
	nativeAccepted, nativeStartup = 3*time.Second, 2*time.Minute
	t.Cleanup(func() { nativeAccepted, nativeStartup = previousAccepted, previousStartup })
	f := newNativeFixture(t, harness.Pi, "pi-stale")
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	meta, err := state.ReadTaskMeta(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	record, err := host.ReadRecord(f.stateDir, "task-7")
	if err != nil {
		t.Fatal(err)
	}
	screens, _ := harness.NativeScreens(harness.Pi)
	if _, err := f.service.awaitScreen(context.Background(), record, 30*time.Second, func(screen []string) bool {
		return screens.IsStarting(screen) && screens.ComposerEmpty(screen) && !screens.IsWorking(screen)
	}); err != nil {
		t.Fatalf("the fake pi never ended its turn with the startup row on its screen: %v", err)
	}

	// Act
	began := time.Now()
	err = f.service.SendNative(context.Background(), meta, "CEO: run the tests")
	took := time.Since(began)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "never showed its harness working") {
		t.Errorf("SendNative = %v, want the acceptance window's error", err)
	}
	if took >= time.Minute {
		t.Errorf("SendNative took %s, want it back once the %s acceptance window ran", took, nativeAccepted)
	}
	if left := named(f.events(t), "left in the editor"); len(left) != 1 || left[0].Text != "CEO: run the tests" {
		t.Errorf("Enter presses on the send = %+v, want one", left)
	}
}

// A screen the spawn recognizes nothing on is never typed into: the spawn
// fails, naming the terminal and quoting its screen. The budget leaves a
// loaded machine time to start the harness and draw it.
func TestANativeSpawnNeverTypesIntoAScreenItDoesNotKnow(t *testing.T) {
	previous := nativeStartup
	nativeStartup = 15 * time.Second
	t.Cleanup(func() { nativeStartup = previous })
	f := newNativeFixture(t, harness.Codex, "silent")

	_, err := f.service.Spawn(context.Background(), f.request)

	if err == nil || !strings.Contains(err.Error(), "native terminal task-7") || !strings.Contains(err.Error(), "Starting up, please wait.") {
		t.Fatalf("Spawn error = %v, want native terminal task-7 named with its screen", err)
	}
	if blind := named(f.events(t), "typed blind"); len(blind) != 0 {
		t.Errorf("keys typed into a screen the spawn did not know: %+v", blind)
	}
}

// A screen that cannot be read stops the spawn with the read's error: it
// never counts as a screen with no dialog on it. The console's input waker
// reads its screen, so with the waker ended nothing can.
func TestANativeSpawnStopsWhenItCannotReadTheScreen(t *testing.T) {
	previous := nativeReadGrace
	nativeReadGrace = 2 * time.Second
	t.Cleanup(func() { nativeReadGrace = previous })
	f := newNativeFixture(t, harness.Claude, "unreadable")

	_, err := f.service.Spawn(context.Background(), f.request)

	if err == nil || !strings.Contains(err.Error(), "terminal task-7") || !strings.Contains(err.Error(), "input waker") {
		t.Fatalf("Spawn error = %v, want the failed read of terminal task-7", err)
	}
}

// A screen read that fails for a moment, as a console does while it starts
// under load, is read again, and the read that succeeds is the screen; reads
// that keep failing past the grace are the error.
func TestAScreenReadThatFailsForAMomentIsReadAgain(t *testing.T) {
	previous := nativeReadGrace
	nativeReadGrace = 200 * time.Millisecond
	t.Cleanup(func() { nativeReadGrace = previous })
	refusal := fmt.Errorf("host: read the screen of terminal task-7: attach to the console: A device attached to the system is not functioning")
	for name, test := range map[string]struct {
		failures int
		want     error
	}{
		"fails twice":   {2, nil},
		"keeps failing": {1 << 30, refusal},
		"never fails":   {0, nil},
	} {
		t.Run(name, func(t *testing.T) {
			reads := 0
			service := Service{
				ReadScreen: func(host.Record) ([]string, error) {
					reads++
					if reads <= test.failures {
						return nil, refusal
					}
					return []string{"› Ask Codex to do anything"}, nil
				},
				Sleep: func(context.Context, time.Duration) error { return nil },
			}

			screen, err := service.readNativeScreen(context.Background(), host.Record{ID: "task-7"})

			if err != test.want || (err == nil) != (len(screen) == 1) {
				t.Errorf("readNativeScreen = %q, %v after %d reads; want error %v", screen, err, reads, test.want)
			}
		})
	}
}

// A native terminal starts claude.exe itself, and codex and pi by the path
// PATH finds them at, through cmd /c with arguments cmd reads as plain text; a
// claude found only as a script shim, or an argument cmd would interpret, is
// refused.
func TestANativeTerminalStartsEachHarnessAsItsProgramNeeds(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"claude.cmd", "codex.cmd", "pi.cmd"} {
		writeFile(t, filepath.Join(bin, name), "@echo off\r\n")
	}
	t.Setenv("PATH", bin)
	t.Setenv("ComSpec", `C:\Windows\System32\cmd.exe`)

	if program, err := nativeProgram(harness.Claude, harness.Launch{Args: []string{"--x"}}); err == nil {
		t.Errorf("claude as a script shim = %q, want refused", program)
	}
	program, err := nativeProgram(harness.Codex, harness.Launch{Executable: "codex", Args: []string{"--model", "gpt-6-astra", "-c", "model_reasoning_effort=high"}})
	if err != nil || !slices.Equal(program, []string{`C:\Windows\System32\cmd.exe`, "/c", filepath.Join(bin, "codex.cmd"), "--model", "gpt-6-astra", "-c", "model_reasoning_effort=high"}) {
		t.Errorf("codex = %q, %v; want the codex.cmd on PATH through cmd /c", program, err)
	}
	for _, arg := range []string{"a&b", `"quoted"`, "50%", "a|b"} {
		if program, err := nativeProgram(harness.Pi, harness.Launch{Executable: "pi", Args: []string{arg}}); err == nil {
			t.Errorf("pi with %q = %q, want refused", arg, program)
		}
	}
}

// A goblin's terminal starts from the user's own environment, so its harness
// runs on his profile and his sign-in. A home other than the one that
// environment names starts only a stand-in it holds itself: a harness PATH
// finds outside it, the real one behind a stand-in PATH did not put first, is
// refused with why, unless the spawner asks for the real one (#2094).
func TestAGoblinOfAnotherHomeStartsOnlyAHarnessInsideItUnlessAskedForTheRealOne(t *testing.T) {
	for _, test := range []struct {
		name string
		// isInside puts the harness PATH finds inside the spawning home.
		isInside bool
		// usersHome is the home the user's environment names: "own" for the
		// spawning home by GOBLINS_HOME, "default" for it as the per-user
		// home under LOCALAPPDATA, "old" for it by the name a release before
		// the rename set, and "other" for another home.
		usersHome   string
		realHarness string
		shouldStart bool
	}{
		{name: "a harness outside a scratch home", usersHome: "other"},
		{name: "a real harness asked for with a value other than 1", usersHome: "other", realHarness: "yes"},
		{name: "a stand-in inside a scratch home", isInside: true, usersHome: "other", shouldStart: true},
		{name: "the real harness a scratch home's spawner asks for", usersHome: "other", realHarness: "1", shouldStart: true},
		{name: "the harness of the user's own home", usersHome: "own", shouldStart: true},
		{name: "the harness of the user's per-user home", usersHome: "default", shouldStart: true},
		{name: "the harness of the home an older release named", usersHome: "old", shouldStart: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			local := makeDir(t, t.TempDir())
			root := makeDir(t, filepath.Join(local, "CodeGoblins"))
			bin := makeDir(t, t.TempDir())
			if test.isInside {
				bin = makeDir(t, filepath.Join(root, "bin"))
			}
			writeFile(t, filepath.Join(bin, "codex.cmd"), "@echo off\r\n")
			t.Setenv("PATH", bin)
			t.Setenv("ComSpec", `C:\Windows\System32\cmd.exe`)
			t.Setenv(RealHarnessVariable, test.realHarness)
			userEnv := map[string][]string{
				"own":     {"GOBLINS_HOME=" + root, "LOCALAPPDATA=" + t.TempDir()},
				"default": {"LOCALAPPDATA=" + local},
				"old":     {homesetting.Old + "=" + root},
				"other":   {"GOBLINS_HOME=" + t.TempDir(), "LOCALAPPDATA=" + local + "-other"},
			}[test.usersHome]
			service := Service{HomeRoot: root, StateDir: filepath.Join(root, "state")}

			// Act
			program, err := service.goblinProgram(harness.Codex, harness.Launch{Executable: "codex", Args: []string{"--model", "gpt-6-astra"}}, userEnv)

			// Assert
			want := []string{`C:\Windows\System32\cmd.exe`, "/c", filepath.Join(bin, "codex.cmd"), "--model", "gpt-6-astra"}
			if test.shouldStart {
				if err != nil || !slices.Equal(program, want) {
					t.Errorf("program = %q, %v; want %q", program, err, want)
				}
				return
			}
			if err == nil {
				t.Fatalf("program = %q, want refused", program)
			}
			for _, says := range []string{filepath.Join(bin, "codex.cmd"), root, "real model allowance", RealHarnessVariable + "=1"} {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("refusal %q does not say %q", err, says)
				}
			}
		})
	}
}

// A junction inside a scratch home to a folder outside it is outside the
// home: the harness PATH finds through it is the program outside, which
// still reads the user's profile.
func TestAJunctionInsideAScratchHomeToAHarnessOutsideItIsRefused(t *testing.T) {
	// Arrange
	root := makeDir(t, t.TempDir())
	outside := makeDir(t, t.TempDir())
	writeFile(t, filepath.Join(outside, "codex.cmd"), "@echo off\r\n")
	bin := filepath.Join(root, "bin")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", bin, outside).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	t.Setenv("PATH", bin)
	t.Setenv("ComSpec", `C:\Windows\System32\cmd.exe`)
	t.Setenv(RealHarnessVariable, "")
	service := Service{HomeRoot: root, StateDir: filepath.Join(root, "state")}

	// Act
	program, err := service.goblinProgram(harness.Codex, harness.Launch{Executable: "codex"}, []string{"GOBLINS_HOME=" + t.TempDir()})

	// Assert
	if err == nil {
		t.Errorf("program = %q, want refused", program)
	}
}

// A harness installed as a script shim that this process's PATH, where its
// spawn validated it, does not find is refused, never left to the terminal's
// PATH to find another.
func TestAShimHarnessNotOnThisProcessPathIsRefused(t *testing.T) {
	// Arrange
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ComSpec", `C:\Windows\System32\cmd.exe`)

	// Act
	program, err := nativeProgram(harness.Codex, harness.Launch{Executable: "codex", Args: []string{"--model", "gpt-6-astra"}})

	// Assert
	if err == nil {
		t.Errorf("codex not on PATH = %q, want refused", program)
	}
}

// NativeProgram, which starts the CEO's harness and the connection checks',
// starts a script shim by the path this process's PATH finds it at, so a
// terminal or command whose PATH is the user's never starts another (#1155),
// and refuses a name this PATH does not find.
func TestNativeProgramStartsAShimByThePathThisProcessFinds(t *testing.T) {
	// Arrange
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "codex.cmd"), "@echo off\r\n")
	t.Setenv("PATH", bin)
	t.Setenv("ComSpec", `C:\Windows\System32\cmd.exe`)

	// Act
	program, err := NativeProgram("codex", "mcp", "list")
	missing, missingErr := NativeProgram("pi", "--help")

	// Assert
	if err != nil || !slices.Equal(program, []string{`C:\Windows\System32\cmd.exe`, "/c", filepath.Join(bin, "codex.cmd"), "mcp", "list"}) {
		t.Errorf("codex = %q, %v; want the codex.cmd on PATH through cmd /c", program, err)
	}
	if missingErr == nil {
		t.Errorf("pi not on PATH = %q, want refused", missing)
	}
}

// A shim whose path has a space in it is quoted on cmd's command line, and
// once another argument is quoted too, cmd drops the path's opening quote and
// runs the path's first word instead. Such a shim starts by its short name,
// which has no space, and one on a volume that keeps no short names, such as
// a Dev Drive, is refused, never left to cmd to start another program.
func TestAShimAtAPathWithASpaceStartsAsItselfOrIsRefused(t *testing.T) {
	for name, program := range map[string]func() ([]string, error){
		"a goblin's harness": func() ([]string, error) {
			return nativeProgram(harness.Codex, harness.Launch{Executable: "codex", Args: []string{"--prompt", "a prompt with spaces"}})
		},
		"a named program": func() ([]string, error) { return NativeProgram("codex", "--prompt", "a prompt with spaces") },
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			bin := filepath.Join(t.TempDir(), "npm shims")
			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(bin, "codex.cmd"), "@echo args=[%*]\r\n")
			t.Setenv("PATH", bin)
			from, err := windows.UTF16PtrFromString(filepath.Join(bin, "codex.cmd"))
			if err != nil {
				t.Fatal(err)
			}
			buffer := make([]uint16, windows.MAX_LONG_PATH)
			length, err := windows.GetShortPathName(from, &buffer[0], uint32(len(buffer)))
			if err != nil {
				t.Fatal(err)
			}
			hasShortName := !strings.ContainsAny(windows.UTF16ToString(buffer[:length]), " \t")

			// Act
			command, err := program()

			// Assert
			if !hasShortName {
				if err == nil {
					t.Errorf("a shim at %s, which has no short name = %q, want refused", bin, command)
				}
				return
			}
			if err != nil {
				t.Fatalf("a shim at %s: %v", bin, err)
			}
			output, err := execx.Command(command[0], command[1:]...).CombinedOutput()
			if want := `args=[--prompt "a prompt with spaces"]`; err != nil || strings.TrimSpace(string(output)) != want {
				t.Errorf("%q printed %q, %v; want the shim at %s to print %s", command, output, err, bin, want)
			}
		})
	}
}

// On 2026-10-17 a rig proving Codex spawns with a stub codex first on its own
// PATH started six real Codex sessions (#1075): the spawn validated the stub,
// and its terminal ran cmd /c codex, which found the user's real codex on the
// PATH of the user's environment the terminal starts from. A spawn starts the
// codex it validated, the one first on its own PATH, whatever the terminal's
// PATH finds.
func TestANativeSpawnStartsTheHarnessItValidatedNotTheOneOnTheUsersPath(t *testing.T) {
	// Arrange
	f := newQuickFixture(t)
	t.Setenv("GOBLINS_CODEX_GUARD", "")
	users := t.TempDir()
	ran := filepath.Join(t.TempDir(), "users-codex-ran.txt")
	writeFile(t, filepath.Join(users, "codex.cmd"), "@echo ran> \""+ran+"\"\r\n")
	f.userEnv = slices.DeleteFunc(f.userEnv, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(name, "PATH")
	})
	f.userEnv = append(f.userEnv, "Path="+users)
	// The premise: codex started by name in the user's environment is the
	// user's own.
	premise := exec.Command(os.Getenv("ComSpec"), "/d", "/c", "codex")
	premise.Env = f.userEnv
	if output, err := premise.CombinedOutput(); err != nil {
		t.Fatalf("codex in the user's environment: %v: %s", err, output)
	}
	if err := os.Remove(ran); err != nil {
		t.Fatalf("codex in the user's environment is not the user's own: %v", err)
	}

	// Act
	_, err := f.service.Spawn(t.Context(), f.request)

	// Assert
	if _, statErr := os.Stat(ran); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the spawn started the codex on the user's PATH (%v)", statErr)
	}
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if started := named(f.events(t), "env"); len(started) != 1 {
		t.Errorf("the stub on the spawner's PATH started %d times, want once", len(started))
	}
}

// fixtureCredentials is a project's credentials preflight that returns them.
type fixtureCredentials map[string]string

func (c fixtureCredentials) Preflight(context.Context, string, auth.Need) (auth.Result, error) {
	return auth.Result{Env: c}, nil
}

// nativeAdapter builds kind's launch the way its adapter does: codex through
// its shim, claude started as its own program.
type nativeAdapter struct {
	kind    harness.Kind
	control harness.Control
	// specs, when set, records every launch spec built, and buildErr refuses
	// the build.
	specs    *[]harness.LaunchSpec
	buildErr error
}

func (a nativeAdapter) Kind() harness.Kind { return a.kind }

func (nativeAdapter) Validate(context.Context, execx.Runner) error { return nil }

func (a nativeAdapter) Control() harness.Control { return a.control }

func (a nativeAdapter) Build(spec harness.LaunchSpec) (harness.Launch, error) {
	if a.specs != nil {
		*a.specs = append(*a.specs, spec)
	}
	if a.buildErr != nil {
		return harness.Launch{}, a.buildErr
	}
	launch := harness.Launch{
		Args:       []string{"--dangerously-skip-permissions"},
		Env:        map[string]string{"GOTMPDIR": spec.Scratch, "TEMP": spec.Scratch, "TMPDIR": spec.Scratch, "TMP": home.SharedTempBeside(spec.Scratch), harness.RoleVariable: harness.RoleGoblin},
		PromptFile: spec.BriefPath,
	}
	if a.kind == harness.Codex {
		launch.Args, launch.Executable = []string{"--dangerously-bypass-approvals-and-sandbox"}, "codex"
	}
	return launch, nil
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	source, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(target, source); err != nil {
		t.Fatal(err)
	}
	if err := target.Close(); err != nil {
		t.Fatal(err)
	}
}

// On 2026-09-26 a CEO running in Claude Code spawned pd-chat-turn-died
// natively, and the goblin started with the CEO's whole session: Claude
// Code's child-session marker, so the goblin saved no transcript, the CEO's
// session id and messaging socket and token, its pid, and the CEO's own
// Herdr pane. A native goblin starts from the user's environment, as a Herdr
// goblin does from its pane, never from the process that ran goblins spawn.
func TestANativeGoblinStartsFromTheUsersEnvironmentNotTheSpawners(t *testing.T) {
	f := newNativeFixture(t, harness.Codex, "")
	f.userEnv = append(f.userEnv, "USERS_OWN_SETTING=kept")
	spawner := map[string]string{
		"CLAUDECODE":                   "1",
		"CLAUDE_CODE_CHILD_SESSION":    "1",
		"CLAUDE_CODE_SESSION_ID":       "the-ceos-session",
		"CLAUDE_CODE_MESSAGING_SOCKET": `\\.\pipe\the-ceos-socket`,
		"CLAUDE_CODE_MESSAGING_TOKEN":  "the-ceos-token",
		"CLAUDE_PID":                   "4242",
		"HERDR_PANE_ID":                "w9:p0",
		"HERDR_TAB_ID":                 "w9:t0",
		"HERDR_WORKSPACE_ID":           "w9",
		"GOBLINS_ROLE":                 "ceo",
		"A_SESSION_ONLY_VARIABLE":      "the spawner's",
	}
	for name, value := range spawner {
		t.Setenv(name, value)
	}

	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	env := named(f.events(t), "env")[0].Env
	for name := range spawner {
		if name == "GOBLINS_ROLE" {
			continue
		}
		if got := env[name]; got != nil {
			t.Errorf("the goblin started with the spawner's %s = %q", name, *got)
		}
	}
	if got := env["GOBLINS_ROLE"]; got == nil || *got != harness.RoleGoblin {
		t.Errorf("the goblin's GOBLINS_ROLE = %v, want %q", got, harness.RoleGoblin)
	}
	if got := env["USERS_OWN_SETTING"]; got == nil || *got != "kept" {
		t.Errorf("the goblin's USERS_OWN_SETTING = %v, want the user's own setting kept", got)
	}
}

// A server that authenticates by bearerTokenEnvVar reaches a native goblin
// only when the environment its host starts with sets that variable: one set
// only in the spawning process, as a CEO's session exports it, is withheld,
// and one the user configured is handed on.
func TestANativeSpawnHandsATokenServerOnlyWhenTheGoblinStartsWithItsToken(t *testing.T) {
	for _, test := range []struct {
		name         string
		isUserScoped bool
	}{
		{name: "set only in the spawning process"},
		{name: "set in the user's environment", isUserScoped: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newNativeFixture(t, harness.Codex, "")
			t.Setenv("FIXTURE_MCP_TOKEN", "the-ceos-token")
			if test.isUserScoped {
				f.userEnv = append(f.userEnv, "FIXTURE_MCP_TOKEN=the-users-token")
			}
			writeFile(t, filepath.Join(f.project, ".mcp.json"), `{"mcpServers":{"neon":{"url":"https://mcp.neon.tech/mcp","bearerTokenEnvVar":"FIXTURE_MCP_TOKEN"}}}`)

			result, err := f.service.Spawn(context.Background(), f.request)

			if err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			withheld := strings.Contains(result.Output, "withheld servers whose token variable is not set for the goblin: neon (FIXTURE_MCP_TOKEN)")
			if withheld == test.isUserScoped {
				t.Errorf("output names neon withheld = %v, want %v:\n%s", withheld, !test.isUserScoped, result.Output)
			}
		})
	}
}

// A native terminal whose host could not leave its launcher's job is named in
// the spawn's output, since it ends when that job closes; one that left is not.
func TestAContainedNativeTerminalIsReported(t *testing.T) {
	for contained, want := range map[bool]string{
		true:  "warning: native terminal task-7 could not leave the job of the process that ran goblins, so it ends when that job closes (see its host log)",
		false: "",
	} {
		if got := containedNotice(host.Record{ID: "task-7", Contained: contained}); got != want {
			t.Errorf("contained %v: notice = %q, want %q", contained, got, want)
		}
	}
}

// On 2026-09-30 the CEO's terminal rendered white: it had been started from a
// Codex tool shell carrying NO_COLOR, TERM=dumb and CODEX_CI. A goblin that
// goblins spawn, switch or resume starts from such a shell starts from the user's
// own logon environment instead, so none of those settings reaches it, while
// the user's PATH and the task's own variables do.
func TestANativeGoblinDoesNotInheritTheCallersTerminalSettings(t *testing.T) {
	// Arrange
	caller := map[string]string{"NO_COLOR": "1", "TERM": "dumb", "CODEX_CI": "1"}
	for name, value := range caller {
		t.Setenv(name, value)
	}
	service := Service{StateDir: t.TempDir()}

	// Act
	userEnv, err := service.userEnvironment()
	if err != nil {
		t.Fatalf("userEnvironment: %v", err)
	}
	env := service.nativeHostEnvironment(userEnv, harness.Launch{Env: map[string]string{harness.RoleVariable: harness.RoleGoblin, "GOBLINS_TASK_ID": "g1"}}, auth.Result{})

	// Assert
	for name := range caller {
		if hasNativeVariable(env, name) {
			t.Errorf("the goblin starts with the caller's %s", name)
		}
	}
	for _, name := range []string{"PATH", harness.RoleVariable, "GOBLINS_TASK_ID", "GOBLINS_STATE_OVERRIDE"} {
		if !hasNativeVariable(env, name) {
			t.Errorf("the goblin starts without %s", name)
		}
	}
}

// Every goblins command a goblin runs acts on the home that spawned it, root and
// state alike, whatever home the user's environment names. A second home on
// the machine spawns its goblins from a user environment whose GOBLINS_HOME is the
// first install's: on 2026-10-07 a scratch home's goblin resolved that home's
// root with its own home's state, so it merged its helper but could not
// retire it, and its goblins kill was refused as needing a primary home.
func TestANativeGoblinResolvesTheHomeThatSpawnedIt(t *testing.T) {
	// Arrange
	f := newQuickFixture(t)
	f.userEnv = append(f.userEnv, "GOBLINS_HOME="+t.TempDir())
	spawningRoot := filepath.Dir(f.stateDir)

	// Act
	if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	// Assert
	resolved := named(f.events(t), "home")
	if len(resolved) != 1 || resolved[0].Home == nil {
		t.Fatalf("the goblin's home.Resolve = %+v, want one resolved home", resolved)
	}
	if got := *resolved[0].Home; !strings.EqualFold(got.Root, spawningRoot) || !strings.EqualFold(got.State, f.stateDir) {
		t.Errorf("the goblin resolves root %s and state %s, want the spawning home's root %s and state %s", got.Root, got.State, spawningRoot, f.stateDir)
	}
}

// recordedValue is a recorded variable's value, or that it was not set.
func recordedValue(value *string) string {
	if value == nil {
		return "not set"
	}
	return *value
}

// A goblin's terminal names the projects root its spawner names, as the CEO's
// terminal does, so a home started with a projects root of its own never
// gives its goblins the machine's, which the user's environment names; a
// spawner that names none leaves the user's.
func TestANativeGoblinKeepsTheProjectsRootItsSpawnerNames(t *testing.T) {
	machineRoot := `C:\dev`
	for name, test := range map[string]struct {
		spawners string
		want     string
	}{
		"a projects root of its own": {`C:\scratch\projects`, `C:\scratch\projects`},
		"none of its own":            {"", machineRoot},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			f := newQuickFixture(t)
			f.userEnv = append(f.userEnv, install.ProjectsRootVariable+"="+machineRoot)
			f.service.ProjectsRoot = test.spawners

			// Act
			if _, err := f.service.Spawn(context.Background(), f.request); err != nil {
				t.Fatalf("Spawn: %v", err)
			}

			// Assert
			got := named(f.events(t), "env")[0].Env[install.ProjectsRootVariable]
			if got == nil || *got != test.want {
				t.Errorf("the goblin's %s is %v, want %q", install.ProjectsRootVariable, recordedValue(got), test.want)
			}
		})
	}
}

func recordQueuedPrompt(text string, record func(codexEvent)) {
	record(codexEvent{Event: "queued into the turn", Text: text})
	if path := os.Getenv(fakeCodexTranscript); path != "" {
		transcript, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			panic(err)
		}
		entry := map[string]any{"timestamp": time.Now().UTC(), "type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []map[string]string{{"type": "input_text", "text": text}}}}
		if err := json.NewEncoder(transcript).Encode(entry); err != nil {
			panic(err)
		}
		if err := transcript.Close(); err != nil {
			panic(err)
		}
	}
}
