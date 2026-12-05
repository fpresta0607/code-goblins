package supervisor

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/coder/websocket"
	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/host/hosttest"
	"github.com/fpresta0607/code-goblins/internal/nativehook"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/pipeline/pipelinetest"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/spawn"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// viewQuery opens task-1's current generation with the board's token.
const viewQuery = "task=task-1&generation=g1&token=instance"

const NATIVE_EXIT_PHASES_FILE = "native-exit-phases.txt"

// TestNativeTerminalProgram is not a test but the program a native terminal
// test runs in its terminal: it records each typed line in the file it is
// given, prints its terminal's size for "size", registers as the CEO of the
// state directory it is given for "register" as Claude Code, or for "register
// by program" as whatever its terminal's program names, recording the
// outcome, prints
// more than the host's pipe holds for "spill", recording "spilled" after,
// runs any of its lines in a process whose parent has exited for "orphaned
// <line>", and exits for "exit N".
func TestNativeTerminalProgram(t *testing.T) {
	args := flag.Args()
	if len(args) != 3 || args[0] != "native-terminal-program" {
		t.Skip("runs only in a native terminal test's terminal")
	}
	phases := filepath.Join(args[2], NATIVE_EXIT_PHASES_FILE)
	if _, err := os.Stat(phases); errors.Is(err, os.ErrNotExist) {
		phases = ""
	} else if err != nil {
		t.Fatal(err)
	}
	// An orphaned program starts only once the relay that started it has
	// exited, as what Git Bash's timeout starts outlives the bash it replaced.
	if relay, err := strconv.Atoi(os.Getenv(orphanOf)); err == nil {
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, alive := proc.StartTime(relay); !alive {
				break
			}
		}
	}
	record := func(text string) {
		file, err := os.OpenFile(args[1], os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Println("record error", err)
			return
		}
		fmt.Fprintln(file, text)
		file.Close()
	}
	fmt.Println("program ready")
	// harness makes the program show Claude Code's composer, and each line
	// typed after it a turn in progress, so a native delivery can type into
	// it the way it types into Claude Code. turn shows a turn already in
	// progress, whose prompt hook reports nothing until it ends.
	harness := false
	// hooked raises a native prompt hook for every line taken, as a harness
	// with native hooks does, naming the terminal it runs in.
	hooked := false
	// composer is the harness whose composer the program draws: Claude Code's
	// unless a draw line names another, for a terminal registered as it.
	composer := "claude"
	// mode is the row Claude Code's footer names its permission mode on:
	// bypassed, as a goblin runs, unless a mode line names another.
	mode := "⏵⏵ bypass permissions on (shift+tab to cycle)"
	// footer is a line Claude Code's footer adds under its mode, such as the
	// one saying an update of it waits for a restart.
	footer := ""
	// status is what Claude Code draws at the right of the row over its
	// composer, its context gauge and notices, and turnRow its turn row.
	status, turnRow := "", "✽ Pondering… (esc to interrupt)"
	// hint is what Claude Code draws in its empty prompt line while no turn
	// runs: after a turn that ended on an API error, its hint to resend the
	// message under the error, as Claude Code 2.1.331 drew on 2026-11-24.
	hint := ""
	// said is the last line the harness took, which it shows in its
	// conversation above the composer, as Claude Code does, never on the
	// prompt line it empties for the turn.
	said := ""
	// keep leaves each line taken on the prompt line while the turn it starts
	// runs, as a screen that turns to work without clearing its input does,
	// such as one where Enter chose a dialog's option behind it.
	keep := false
	// redrawLate is how long each line taken stays drawn on the prompt line
	// before the screen drawn for it wipes it, as a harness on a loaded
	// machine draws late: none until a redraw after line names it.
	redrawLate := time.Duration(0)
	// A screen is drawn in one write, so a read never finds it half drawn. The
	// turn's line reads as a turn to both Claude Code's and Codex's screens.
	// The cursor then rests at the end of the prompt line, as a harness keeps
	// it, so what is typed shows on that line, as in a harness's composer. A
	// line it takes and draws nothing for is wiped from that line as the
	// screen it last drew is drawn again, as a harness that took it does.
	shownText, isShownWorking, isShown := "", false, false
	drawComposer := func(text string, isWorking bool) {
		shownText, isShownWorking, isShown = text, isWorking, true
		rows := []string{}
		if said != "" {
			rows = append(rows, "> "+said)
		}
		if isWorking {
			rows = append(rows, turnRow)
		}
		rule := strings.Repeat("─", 80)
		prompt, column := 0, 0
		switch composer {
		case "codex":
			// Typed keys are echoed over the placeholder, which a real Codex
			// replaces as they come, so words shorter than it leave its tail on
			// the prompt line beside them, where the CEO's delivery reads words
			// it never typed and submits nothing: a test types at least as much.
			prompt, column = len(rows), 3+len([]rune(text))
			if text == "" {
				text = "Ask Codex to do anything"
			}
			rows = append(rows, "› "+text, "100% context left")
		case "pi":
			if isWorking {
				rows = append(rows, "── ⠸ Working ──")
			}
			prompt, column = len(rows)+1, 1+len([]rune(text))
			rows = append(rows, rule, text, rule, "0.0%/1.0M (auto)")
		default:
			shown := text
			if hint != "" && text == "" && !isWorking {
				rows = append(rows, "● API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)")
				shown = hint
			}
			if status != "" {
				rows = append(rows, strings.Repeat(" ", 80-len([]rune(status)))+status)
			}
			prompt, column = len(rows)+1, 3+len([]rune(text))
			rows = append(rows, rule, "❯ "+shown, rule, mode)
			if footer != "" {
				rows = append(rows, footer)
			}
		}
		fmt.Printf("\x1b[2J\x1b[H%s\x1b[%d;%dH", strings.Join(rows, "\r\n"), prompt+1, column)
	}
	lines := bufio.NewScanner(os.Stdin)
	recordNativeExitPhase(t, phases, "scanner ready")
	for lines.Scan() {
		line := lines.Text()
		switch {
		case line == "harness":
			harness = true
			drawComposer("", false)
		case line == "hooked":
			hooked = true
			drawComposer("", false)
		case line == "keep":
			keep = true
			drawComposer("", false)
		case strings.HasPrefix(line, "draw "):
			composer = strings.TrimPrefix(line, "draw ")
			drawComposer("", false)
		case strings.HasPrefix(line, "draft "):
			// Words left on the prompt line unsent, as he types them in the
			// terminal itself.
			drawComposer(strings.TrimPrefix(line, "draft "), false)
		case line == "turn":
			harness, hooked = true, false
			drawComposer("", true)
		case line == "background":
			footer = "1 shell"
			drawComposer("", false)
		case line == "/model":
			fmt.Print("\x1b[2J\x1b[H" + strings.Join([]string{" Select model", " ❯ 1. Default", "   2. Another model", " Enter to confirm · Esc to cancel"}, "\r\n") + "\r\n")
		case line == "permission":
			// Claude Code's permission prompt, drawn in its composer's place.
			fmt.Print("\x1b[2J\x1b[H" + strings.Join([]string{"● Write(nine.txt)", " Do you want to create nine.txt?", " ❯ 1. Yes", "   2. No"}, "\r\n") + "\r\n")
		case line == "approval":
			// A permission prompt whose question the terminal wrapped, under
			// a reply that ends in a picture drawn with a variation selector,
			// a mark of no width.
			fmt.Print("\x1b[2J\x1b[H" + strings.Join([]string{"● Saved it ❤\uFE0F", " This command needs approval because", " it reads the network.", " ❯ 1. Yes", "   2. No"}, "\r\n") + "\r\n")
		case line == "quick question":
			fmt.Print("\x1b[2J\x1b[H✽ Pondering… (esc to interrupt)\r\n\x1b[2J\x1b[HDo you want to create nine.txt?\r\n ❯ 1. Yes\r\n   2. No\r\n")
		case line == "quick completion":
			rule := strings.Repeat("─", 80)
			fmt.Print("\x1b[2J\x1b[H✽ Pondering… (esc to interrupt)\r\n\x1b[2J\x1b[H" + strings.Join([]string{rule, "❯ ", rule, mode}, "\r\n") + "\r\n")
		case line == "panel":
			// A panel of Claude Code's own, made up in the shape of its
			// permissions panel, drawn in its composer's place.
			fmt.Print("\x1b[2J\x1b[H" + strings.Join([]string{" Permissions:  Allow   Ask   Deny", "", "  ❯ Add a new rule…", "    Bash(go test:*)", "", " Press ↑↓ to navigate · Esc to cancel"}, "\r\n") + "\r\n")
		case line == "count":
			// A row under the screen counts every 100 ms, 20 times, so the
			// output never pauses while the rest of the screen stays, and
			// then says it counted.
			for frame := range 20 {
				time.Sleep(100 * time.Millisecond)
				fmt.Printf("\rcount %02d", frame)
			}
			fmt.Print("\rcounted \r\n")
		case strings.HasPrefix(line, "turn for "):
			// A turn whose spinner redraws its line every 100 ms, as Claude
			// Code's does, so its output never pauses while it lasts. It
			// draws as many frames as fill its length, so a stall only makes
			// it longer.
			lasts, err := time.ParseDuration(strings.TrimPrefix(line, "turn for "))
			if err != nil {
				record("turn error: " + err.Error())
				continue
			}
			drawComposer("", true)
			for frame := range int(lasts / (100 * time.Millisecond)) {
				time.Sleep(100 * time.Millisecond)
				fmt.Print("\x1b[H" + string([]rune("·✢✳✶✻✽")[frame%6]))
			}
			record("turn ended")
		case strings.HasPrefix(line, "status"):
			status = strings.TrimSpace(strings.TrimPrefix(line, "status"))
			drawComposer("", false)
		case line == "api error":
			// The turn ended on an API error, with the context gauge Claude
			// Code draws once a session is long.
			hint, status = "Resend your message to try again", "1% until auto-compact"
			drawComposer("", false)
		case strings.HasPrefix(line, "retry "):
			// Claude Code 2.1.322's turn row while it waits to send a
			// request that failed again.
			turnRow = "✻ 529 Overloaded · Retrying in 3s · attempt " + strings.TrimPrefix(line, "retry ")
			drawComposer("", true)
			turnRow = "✽ Pondering… (esc to interrupt)"
		case line == "update installed":
			footer = "✓ Update installed · Restart to update"
			drawComposer("", false)
		case strings.HasPrefix(line, "mode "):
			mode = strings.TrimPrefix(line, "mode ")
			drawComposer("", false)
		case strings.HasPrefix(line, "ask "):
			if _, err := goblinAsker(args[2], strings.TrimPrefix(line, "ask ")); err != nil {
				record("ask error: " + err.Error())
				continue
			}
			record("asked")
		case line == "present":
			now := time.Now().UTC()
			a := BoardActivity{ID: "ceo-walkthrough", Kind: "browser", State: "active", URL: "http://127.0.0.1:4387/walkthrough", At: now, Until: now.Add(time.Minute)}
			if err := PublishPresentation(home.Home{Root: filepath.Dir(args[2]), State: args[2]}, a); err != nil {
				record("present error: " + err.Error())
				continue
			}
			record("presented")
		case strings.HasPrefix(line, "send "):
			if err := PrepareSendActivity(home.Home{Root: filepath.Dir(args[2]), State: args[2]}, strings.TrimPrefix(line, "send ")).Taken(); err != nil {
				record("send error: " + err.Error())
				continue
			}
			record("sent")
		case line == "register", line == "register by program", line == "register by hand":
			// A CEO runs plain goblins register, which names no harness, so the
			// terminal's program has to say which harness it is; by hand it
			// names no session either.
			named, session := "claude", "session-1"
			if line != "register" {
				named = ""
			}
			if line == "register by hand" {
				session = ""
			}
			described, err := Register(args[2], named, session)
			if err != nil {
				record("register error: " + err.Error())
				continue
			}
			record("registered " + described)
			drawComposer("", false)
		case strings.HasPrefix(line, "orphaned "), strings.HasPrefix(line, "orphaned-in-herdr "):
			// Git Bash runs an MSYS program such as timeout by replacing its own
			// Windows process, so whatever timeout starts has a parent that
			// already exited: a relay starts this program on the one line and
			// exits at once. orphaned-in-herdr also gives it a Herdr pane's
			// variable, as a Herdr server started from this terminal would.
			where, rest, _ := strings.Cut(line, " ")
			input := filepath.Join(filepath.Dir(args[1]), "orphaned.txt")
			if err := os.WriteFile(input, []byte(rest+"\nexit 0\n"), 0o600); err != nil {
				record("orphan error: " + err.Error())
				continue
			}
			if err := exec.Command(os.Args[0], "-test.run=^TestNativeTerminalRelay$", "--", "native-terminal-relay", input, args[1], args[2], where).Run(); err != nil {
				record("orphan error: " + err.Error())
			}
		case line == "size":
			var info windows.ConsoleScreenBufferInfo
			if err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info); err != nil {
				fmt.Println("size error", err)
				continue
			}
			fmt.Printf("size %dx%d\n", info.Window.Right-info.Window.Left+1, info.Window.Bottom-info.Window.Top+1)
		case strings.HasPrefix(line, "redraw after "):
			late, err := time.ParseDuration(strings.TrimPrefix(line, "redraw after "))
			if err != nil {
				record("redraw error: " + err.Error())
				continue
			}
			redrawLate = late
			drawComposer("", false)
		case strings.HasPrefix(line, "start a tool for "):
			// A harness starting a tool reads nothing meanwhile, as Claude
			// Code read nothing for a second or more in the Overlord's
			// terminal on 2026-10-09, and keeps its screen drawn, so keys typed
			// meanwhile show on its prompt line only once it reads them.
			busy, err := time.ParseDuration(strings.TrimPrefix(line, "start a tool for "))
			if err != nil {
				record("tool error: " + err.Error())
				continue
			}
			if isShown {
				drawComposer(shownText, isShownWorking)
			}
			record("starting a tool")
			time.Sleep(busy)
			record("started the tool")
		case line == "spill":
			for i := 0; i < 2000; i++ {
				fmt.Println(strings.Repeat("s", 100))
			}
			record("spilled")
		case strings.HasPrefix(line, "exit "):
			code, _ := strconv.Atoi(strings.TrimPrefix(line, "exit "))
			recordNativeExitPhase(t, phases, "exit received")
			os.Exit(code)
		default:
			record(line)
			hint = ""
			time.Sleep(redrawLate)
			if harness && keep {
				drawComposer(line, true)
			} else if harness {
				if line != "busy" {
					said = line
				}
				drawComposer("", true)
			} else if hooked {
				drawComposer("", false)
			} else if isShown {
				drawComposer(shownText, isShownWorking)
			}
			if hooked {
				input, _ := json.Marshal(map[string]string{"session_id": "session-1", "cwd": args[2], "hook_event_name": "UserPromptSubmit"})
				event, err := nativehook.Normalize(strings.NewReader(string(input)), nativehook.Context{Harness: "claude", HostID: os.Getenv(host.IDVariable)})
				if err == nil {
					err = nativehook.Spool(args[2], event)
				}
				if err != nil {
					record("hook error: " + err.Error())
				}
			}
		}
	}
	recordNativeExitPhase(t, phases, fmt.Sprintf("scanner ended error=%v", lines.Err()))
	os.Exit(0)
}

func recordNativeExitPhase(t *testing.T, path, phase string) {
	t.Helper()
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), phase)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		t.Fatal(err)
	}
}

// orphanOf names, for a program a relay started, the relay it waits out.
const orphanOf = "NATIVE_TERMINAL_ORPHAN_OF"

// TestNativeTerminalRelay is not a test but the relay an "orphaned" line runs:
// it starts the terminal's program on the lines of its input file, outside
// the terminal's job, and exits without waiting, so the program's parent is a
// process that has exited, as Git Bash leaves what timeout runs.
func TestNativeTerminalRelay(t *testing.T) {
	args := flag.Args()
	if len(args) != 5 || args[0] != "native-terminal-relay" {
		t.Skip("runs only as a native terminal test's relay")
	}
	input, err := os.Open(args[1])
	if err != nil {
		os.Exit(1)
	}
	program := exec.Command(os.Args[0], "-test.run=^TestNativeTerminalProgram$", "--", "native-terminal-program", args[2], args[3])
	program.Stdin = input
	program.Env = append(os.Environ(), orphanOf+"="+strconv.Itoa(os.Getpid()))
	if args[4] == "orphaned-in-herdr" {
		program.Env = append(program.Env, "HERDR_PANE_ID=w9:p9")
	}
	// The MSYS runtime starts its programs outside the terminal's job, which
	// lets a process break away, so the relay's program leaves it too.
	program.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB}
	if err := program.Start(); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// nativeBoard serves a board whose task-1 is a native task in mode.
func nativeBoard(t *testing.T, mode string) (*HTTP, *httptest.Server) {
	t.Helper()
	store, _ := testStore(t)
	meta, err := state.ReadTaskMeta(store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Backend, meta.Mode = "native", mode
	meta.HerdrSession, meta.HerdrWorkspaceID, meta.HerdrTabID, meta.HerdrPaneID = "", "", "", ""
	if err := state.WriteTaskMeta(store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	h := NewHTTP(&Service{Store: store, Instance: "instance", done: make(chan struct{})}, "", nil)
	server := httptest.NewServer(h)
	h.Host = strings.TrimPrefix(server.URL, "http://")
	t.Cleanup(server.Close)
	return h, server
}

// hostedTerminal is a terminal hosted in this test process as goblins host hosts
// one, running this test binary as TestNativeTerminalProgram.
type hostedTerminal struct {
	stateDir, id string
	// typed is the file where the program records each line typed into it.
	typed  string
	ended  chan struct{}
	phases string
	child  windows.Handle
}

// hostTask hosts task-1's terminal.
func hostTask(t *testing.T, h *HTTP) hostedTerminal {
	t.Helper()
	return hostTerminal(t, h.Service.Store.Home.State, "task-1")
}

func hostTerminal(t *testing.T, stateDir, id string) hostedTerminal {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	typed := filepath.Join(t.TempDir(), "typed.txt")
	return hostProgram(t, stateDir, id, typed, program, "-test.run=^TestNativeTerminalProgram$", "--", "native-terminal-program", typed, stateDir)
}

// hostProgram hosts terminal id running args, a command line that ends up
// running this test binary as TestNativeTerminalProgram recording into typed.
func hostProgram(t *testing.T, stateDir, id, typed string, args ...string) hostedTerminal {
	t.Helper()
	terminal := hostedTerminal{stateDir: stateDir, id: id, typed: typed, ended: make(chan struct{})}
	terminal.phases = filepath.Join(stateDir, NATIVE_EXIT_PHASES_FILE)
	if _, err := os.Stat(terminal.phases); errors.Is(err, os.ErrNotExist) {
		terminal.phases = ""
	} else if err != nil {
		t.Fatal(err)
	}
	phases := terminal.phases
	go func() {
		defer close(terminal.ended)
		if phases != "" {
			t.Logf("native exit phase host entered at=%s", time.Now().UTC().Format(time.RFC3339Nano))
		}
		err := host.Run(stateDir, host.Spec{ID: id, Args: args, Cols: 80, Rows: 24})
		if phases != "" {
			t.Logf("native exit phase host returned at=%s error=%v", time.Now().UTC().Format(time.RFC3339Nano), err)
		}
		if err != nil {
			t.Errorf("the host ended with %v", err)
		}
	}()
	t.Cleanup(func() {
		defer func() {
			if terminal.child != 0 {
				if err := windows.CloseHandle(terminal.child); err != nil {
					t.Error(err)
				}
			}
		}()
		if phases != "" {
			terminal.exitSnapshot(t, "before owned fixture cleanup")
		}
		if record, err := host.ReadRecord(stateDir, id); err == nil {
			if client, err := host.Dial(record); err == nil {
				closeErr := errors.Join(client.CloseTerminal(), client.Close())
				if phases != "" {
					t.Logf("native exit phase cleanup close requested at=%s error=%v", time.Now().UTC().Format(time.RFC3339Nano), closeErr)
				}
			}
		}
		select {
		case <-terminal.ended:
		case <-time.After(time.Minute):
			t.Error("the terminal's host did not end")
		}
	})
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		if record, err := host.ReadRecord(stateDir, id); err == nil {
			if phases != "" {
				terminal.child, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(record.ChildPID))
				if err != nil {
					t.Fatal(err)
				}
				var creation, exit, kernel, user windows.Filetime
				if err := windows.GetProcessTimes(terminal.child, &creation, &exit, &kernel, &user); err != nil {
					t.Fatal(err)
				}
				if started := time.Unix(0, creation.Nanoseconds()).UTC(); !started.Equal(record.ChildStart) {
					t.Fatal("the retained fixture child does not match its host record")
				}
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the host never recorded itself")
		}
	}
	return terminal
}

// standIn makes this test process the program of the terminal: its host's
// record names this process, so what the test calls is proven to run in that
// terminal, while the host still serves it and its program still records what
// is typed into it.
func (terminal hostedTerminal) standIn(t *testing.T) {
	t.Helper()
	terminal.runs(t, os.Getpid())
}

// runs makes the host's record name pid as the terminal's program.
func (terminal hostedTerminal) runs(t *testing.T, pid int) {
	t.Helper()
	hosttest.Rewrite(t, terminal.stateDir, terminal.id, func(record *host.Record) {
		// A record names its program by pid and creation time.
		record.ChildPID, record.ChildStart = pid, time.Time{}
		if started, ok := proc.StartTime(pid); ok {
			record.ChildStart = started
		}
	})
}

// startTurn puts the terminal's program inside a long turn, as a harness
// whose screen shows work and whose hooks report no prompt until it ends.
func (terminal hostedTerminal) startTurn(t *testing.T) {
	t.Helper()
	terminal.typeLine(t, "turn")
	terminal.showsTurn(t)
}

// showsTurn waits until the terminal's screen, read through its host, shows a
// turn under way.
func (terminal hostedTerminal) showsTurn(t *testing.T) {
	t.Helper()
	record, err := host.ReadRecord(terminal.stateDir, terminal.id)
	if err != nil {
		t.Fatal(err)
	}
	screens, _ := harness.NativeScreens(harness.Claude)
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if rows, err := host.ReadScreen(record); err == nil && screens.IsWorking(rows) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the terminal never showed a turn under way")
		}
	}
}

// drawsComposer has the terminal's program draw the empty composer of the
// named harness, the one its CEO is registered as, and waits until that
// harness's screen reads it as ready: a delivery types only into one.
func (terminal hostedTerminal) drawsComposer(t *testing.T, name string) {
	t.Helper()
	terminal.typeLine(t, "draw "+name)
	terminal.showsComposer(t, name)
}

// drawsDraft has the terminal's program draw the named harness's composer
// holding words that were never sent, and waits until that harness's screen
// reads them there.
func (terminal hostedTerminal) drawsDraft(t *testing.T, name, words string) {
	t.Helper()
	terminal.typeLine(t, "draft "+words)
	record, err := host.ReadRecord(terminal.stateDir, terminal.id)
	if err != nil {
		t.Fatal(err)
	}
	screens, _ := harness.NativeScreens(harness.Kind(name))
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if rows, err := host.ReadScreen(record); err == nil && screens.IsReady(rows) && screens.ComposerHoldsText(rows) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the terminal never showed words on a %s prompt line", name)
		}
	}
}

// showsComposer waits until the terminal's screen, read through its host,
// shows the named harness's empty composer ready for input. typeLine returns
// once a line is written into the terminal's input, before its program has
// read it, and the program records a line before it draws for it. A delivery
// reads the screen once: it types only into such a composer, and waits in the
// board's queue when it reads none.
func (terminal hostedTerminal) showsComposer(t *testing.T, name string) {
	t.Helper()
	record, err := host.ReadRecord(terminal.stateDir, terminal.id)
	if err != nil {
		t.Fatal(err)
	}
	screens, _ := harness.NativeScreens(harness.Kind(name))
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if rows, err := host.ReadScreen(record); err == nil && screens.IsReady(rows) && screens.ComposerEmpty(rows) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the terminal never showed an empty %s composer", name)
		}
	}
}

// typeLine types line and Enter into the terminal directly, not through a
// view.
func (terminal hostedTerminal) typeLine(t *testing.T, line string) {
	t.Helper()
	record, err := host.ReadRecord(terminal.stateDir, terminal.id)
	if err != nil {
		t.Fatal(err)
	}
	client, err := host.Dial(record)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Input([]byte(line + "\r")); err != nil {
		t.Fatal(err)
	}
}

// typeKeys types keys into the terminal directly, not through a view, as he
// presses them in it.
func (terminal hostedTerminal) typeKeys(t *testing.T, keys string) {
	t.Helper()
	record, err := host.ReadRecord(terminal.stateDir, terminal.id)
	if err != nil {
		t.Fatal(err)
	}
	client, err := host.Dial(record)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Input([]byte(keys)); err != nil {
		t.Fatal(err)
	}
}

// exit ends the terminal by typing into it directly, not through a view, and
// returns every line the program recorded before it exited.
func (terminal hostedTerminal) exit(t *testing.T) []string {
	t.Helper()
	if terminal.phases != "" {
		t.Logf("native exit phase input begins at=%s", time.Now().UTC().Format(time.RFC3339Nano))
	}
	terminal.typeLine(t, "exit 0")
	if terminal.phases != "" {
		t.Logf("native exit phase input submitted and client disconnected at=%s", time.Now().UTC().Format(time.RFC3339Nano))
	}
	select {
	case <-terminal.ended:
	case <-time.After(time.Minute):
		terminal.exitSnapshot(t, "exit wait timed out before cleanup")
		t.Fatal("the terminal did not exit")
	}
	terminal.exitSnapshot(t, "exit wait completed before final readback")
	return terminal.lines(t)
}

func (terminal hostedTerminal) exitSnapshot(t *testing.T, phase string) {
	t.Helper()
	if terminal.phases == "" {
		return
	}
	if terminal.child == 0 {
		t.Logf("native exit phase %s: the owned child handle was not retained", phase)
		return
	}
	var exitCode uint32
	exitErr := windows.GetExitCodeProcess(terminal.child, &exitCode)
	wait, waitErr := windows.WaitForSingleObject(terminal.child, 0)
	isEnded := false
	select {
	case <-terminal.ended:
		isEnded = true
	default:
	}
	file, err := os.Open(terminal.phases)
	if err != nil {
		t.Error(err)
		return
	}
	phases, readErr := io.ReadAll(io.LimitReader(file, 4097))
	if err := errors.Join(readErr, file.Close()); err != nil {
		t.Error(err)
		return
	}
	if len(phases) > 4096 {
		t.Error("the fixture phase log exceeds 4096 bytes")
		return
	}
	t.Logf("native exit phase %s at=%s child_exit_code=%d exit_error=%v wait_result=%d wait_error=%v host_ended=%t typed=%q child_phases=%q", phase, time.Now().UTC().Format(time.RFC3339Nano), exitCode, exitErr, wait, waitErr, isEnded, terminal.lines(t), phases)
	if exitErr != nil || waitErr != nil {
		t.Errorf("the retained fixture child state could not be read: %v", errors.Join(exitErr, waitErr))
	}
}

func (terminal hostedTerminal) lines(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(terminal.typed)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' || r == '\r' })
}

// waitForLines waits until the program recorded want lines.
func (terminal hostedTerminal) waitForLines(t *testing.T, want int) []string {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		if lines := terminal.lines(t); len(lines) >= want || time.Now().After(deadline) {
			return lines
		}
	}
}

// taskWorktree is task-1's worktree, where a gate's custody check reads its
// branch.
func taskWorktree(t *testing.T, h *HTTP) string {
	t.Helper()
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	return meta.Worktree
}

// nativeView is a test's view of a native terminal: everything the terminal
// showed, its output alone, each text message with how much output came
// before it, and how the view closed. Once acking is set it acknowledges each
// output message as a browser does.
type nativeView struct {
	conn    *websocket.Conn
	mu      sync.Mutex
	screen  strings.Builder
	printed strings.Builder
	told    []toldMessage
	acking  atomic.Bool
	closed  chan struct{}
	err     error
}

// toldMessage is a text message a view was sent and how many bytes of output
// it had received when the message arrived.
type toldMessage struct {
	text   string
	output int
}

func dialNative(server *httptest.Server, query, origin string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/terminal/native?"+query, &websocket.DialOptions{HTTPHeader: header})
}

func openNativeView(t *testing.T, server *httptest.Server, query string) *nativeView {
	t.Helper()
	conn, _, err := dialNative(server, query, server.URL)
	if err != nil {
		t.Fatalf("the view did not open: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	// A browser takes a message of any size; the relay's are at most 256 KiB.
	conn.SetReadLimit(1 << 20)
	v := &nativeView{conn: conn, closed: make(chan struct{})}
	go func() {
		defer close(v.closed)
		for {
			kind, data, err := conn.Read(context.Background())
			v.mu.Lock()
			if err != nil {
				v.err = err
				v.mu.Unlock()
				return
			}
			v.screen.Write(data)
			if kind == websocket.MessageBinary {
				v.printed.Write(data)
			} else {
				v.told = append(v.told, toldMessage{text: string(data), output: v.printed.Len()})
			}
			output := int64(v.printed.Len())
			v.mu.Unlock()
			if kind == websocket.MessageBinary && v.acking.Load() {
				v.acknowledge(output)
			}
		}
	}()
	return v
}

// acknowledge tells the board the view has shown output bytes of output.
func (v *nativeView) acknowledge(output int64) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_ = v.conn.Write(ctx, websocket.MessageText, []byte(fmt.Sprintf(`{"type":"ack","bytes":%d}`, output)))
}

// ackAll acknowledges everything received so far and each message after.
func (v *nativeView) ackAll() {
	v.acking.Store(true)
	v.mu.Lock()
	output := int64(v.printed.Len())
	v.mu.Unlock()
	v.acknowledge(output)
}

// shows reports whether the view was sent text, as one text message or as
// output, whose bytes a text message sent meanwhile can fall between.
func (v *nativeView) shows(text string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return strings.Contains(v.screen.String(), text) || strings.Contains(v.printed.String(), text)
}

// toldBetween reports whether the view was told message after output that
// holds before and ahead of output that holds after, wherever the view's other
// text messages fell among the output's bytes (#2232).
func (v *nativeView) toldBetween(before, message, after string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	printed := v.printed.String()
	return slices.ContainsFunc(v.told, func(told toldMessage) bool {
		return told.text == message && strings.Contains(printed[:told.output], before) && strings.Contains(printed[told.output:], after)
	})
}

func (v *nativeView) waitFor(t *testing.T, text string) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		if v.shows(text) {
			return
		}
		v.mu.Lock()
		screen := v.screen.String()
		v.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("the terminal never showed %q; it shows %q", text, screen[max(0, len(screen)-300):])
		}
	}
}

// withoutHeldNotices is what a view was sent but for each line telling it
// whether typing is held, which comes and goes as custody is read.
func withoutHeldNotices(screen string) string {
	var kept strings.Builder
	for rest := screen; ; {
		at := strings.Index(rest, `{"type":"held",`)
		if at < 0 {
			kept.WriteString(rest)
			return kept.String()
		}
		kept.WriteString(rest[:at])
		end := strings.Index(rest[at:], "}")
		if end < 0 {
			return kept.String()
		}
		rest = rest[at+end+1:]
	}
}

// waitForAfter is waitFor for a line that says the same thing twice, such as a
// hold that clears, opens again and clears once more: only what arrived after
// the marker counts, so an earlier equal line cannot answer it.
func (v *nativeView) waitForAfter(t *testing.T, marker, text string) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		v.mu.Lock()
		screen := v.screen.String()
		v.mu.Unlock()
		if at := strings.LastIndex(screen, marker); at >= 0 && strings.Contains(screen[at:], text) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the terminal never showed %q after %q; it shows %q", text, marker, screen[max(0, len(screen)-300):])
		}
	}
}

// waitForSize asks the program its size until it reads size, such as
// "100x30": ConPTY applies a resize on its own, so the program can still read
// the old size just after one.
func (v *nativeView) waitForSize(t *testing.T, size string) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); !v.shows("size " + size); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the program never read its size as %s", size)
		}
		v.send(t, websocket.MessageBinary, "size\r")
	}
}

func (v *nativeView) send(t *testing.T, kind websocket.MessageType, text string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := v.conn.Write(ctx, kind, []byte(text)); err != nil {
		t.Fatalf("sending %q: %v", text, err)
	}
}

// waitForClose returns how the board closed the view.
func (v *nativeView) waitForClose(t *testing.T) websocket.CloseError {
	t.Helper()
	select {
	case <-v.closed:
	case <-time.After(time.Minute):
		t.Fatal("the view never closed")
	}
	var closed websocket.CloseError
	if !errors.As(v.err, &closed) {
		t.Fatalf("the view ended with %v, not a close with a reason", v.err)
	}
	return closed
}

// processesStarted puts this test process in a job of its own and returns a
// count of the processes that have joined the job since: every process this
// one starts from then on.
func processesStarted(t *testing.T) func() uint32 {
	t.Helper()
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(job) })
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		t.Fatal(err)
	}
	return func() uint32 {
		// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION, which x/sys does not define.
		var accounting struct {
			TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
			TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
		}
		if err := proc.QueryJobInformation(job, windows.JobObjectBasicAccountingInformation, unsafe.Pointer(&accounting), unsafe.Sizeof(accounting)); err != nil {
			t.Fatal(err)
		}
		return accounting.TotalProcesses
	}
}

// Only the board's own page, holding the board's token, opens a terminal.
func TestANativeTerminalRefusesCrossOriginAndTokenlessViews(t *testing.T) {
	_, server := nativeBoard(t, "direct")
	for name, view := range map[string]struct{ origin, query string }{
		"another origin": {"http://evil.example", viewQuery},
		"no origin":      {"", viewQuery},
		"no token":       {server.URL, "task=task-1&generation=g1"},
		"a wrong token":  {server.URL, "task=task-1&generation=g1&token=stale"},
	} {
		t.Run(name, func(t *testing.T) {
			conn, response, err := dialNative(server, view.query, view.origin)
			if err == nil {
				_ = conn.CloseNow()
				t.Fatal("the view opened")
			}
			if response == nil || response.StatusCode != http.StatusForbidden {
				t.Fatalf("the view was refused with %v, want 403", response)
			}
		})
	}
}

// A thousand keys reach the terminal in order and start no process: the view
// was bound to its terminal when it connected, so a key is only relayed.
func TestANativeTerminalCarriesAThousandKeysInOrderAndStartsNoProcess(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	terminal := hostTask(t, h)
	h.terminalTick = time.Hour
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	started := processesStarted(t)
	before := started()

	var want []string
	for line := range 100 {
		text := fmt.Sprintf("key%06d", line)
		want = append(want, text)
		for _, key := range text + "\r" {
			v.send(t, websocket.MessageBinary, string(key))
		}
	}
	got := terminal.waitForLines(t, len(want))

	if !reflect.DeepEqual(got, want) {
		t.Errorf("the terminal received %d lines %q, want the %d typed in order", len(got), got, len(want))
	}
	if after := started(); after != before {
		t.Errorf("typing started %d processes, want none", after-before)
	}
}

// A view is told first how many bytes of what follows are the replayed
// history, so it can stay out of sight until the live repaint after it.
func TestANativeViewIsToldWhereTheHistoryEnds(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	terminal := hostTask(t, h)
	early := openNativeView(t, server, viewQuery)
	early.waitFor(t, "program ready")
	terminal.typeLine(t, "before the view")
	// The host keeps output in its history before any view sees it.
	early.waitFor(t, "before the view")
	conn, _, err := dialNative(server, viewQuery, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	conn.SetReadLimit(1 << 20)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	kind, first, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		Type  string `json:"type"`
		Bytes int    `json:"bytes"`
	}
	if kind != websocket.MessageText || json.Unmarshal(first, &header) != nil || header.Type != "history" {
		t.Fatalf("the view's first message is %v %q, want the history's length", kind, first)
	}
	var replay []byte
	for len(replay) < header.Bytes {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.MessageBinary {
			replay = append(replay, data...)
		}
	}
	if !strings.Contains(string(replay[:header.Bytes]), "program ready") || !strings.Contains(string(replay[:header.Bytes]), "before the view") {
		t.Errorf("the %d history bytes are %q, want the terminal's output so far", header.Bytes, replay[:header.Bytes])
	}
}

// A resize from the view reaches the terminal.
func TestANativeTerminalResizesTheTerminal(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	v.send(t, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)

	v.waitForSize(t, "100x30")
}

// The Overlord pressed Enter on a row of Claude Code's permissions screen on
// 2026-10-09 and nothing was approved: his Enter reached the terminal at once
// and sat unread there while Claude Code started a tool, and nothing on the
// board said so. A key a busy program leaves unread is told to the view while
// it waits, and the view is told once the program has read it.
func TestANativeViewIsToldOfAKeyABusyProgramLeavesUnreadUntilItIsRead(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "start a tool for 2s\r")
	if lines := terminal.waitForLines(t, 1); !slices.Contains(lines, "starting a tool") {
		t.Fatalf("the program never started its tool; it recorded %q", lines)
	}

	v.send(t, websocket.MessageBinary, "\r")

	v.waitFor(t, `{"type":"unread","unread":true}`)
	v.waitFor(t, `{"type":"unread","unread":false}`)
	if lines := terminal.waitForLines(t, 2); !slices.Contains(lines, "started the tool") {
		t.Fatalf("the program never came back from its tool; it recorded %q", lines)
	}
}

// A view is told when the harness waits on an answer at a screen of its own,
// as Claude Code's permission prompt, which only its terminal takes, and told
// again once it is back at its composer: read from the terminal's screen once
// its output pauses, with what it asks and its choices, so the board can
// offer them as a list.
func TestANativeViewIsToldWhileItsHarnessAsksAtItsOwnScreen(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\r")
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions"}`)

	v.send(t, websocket.MessageBinary, "permission\r")
	v.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his","panel":{"rows":["Do you want to create nine.txt?"],"choices":[{"text":"Yes","number":1,"focused":true},{"text":"No","number":2}],"cols":79}}`)
	v.send(t, websocket.MessageBinary, "harness\r")

	asking, back := `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his",`, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions"}`
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		v.mu.Lock()
		screen := v.screen.String()
		v.mu.Unlock()
		if strings.LastIndex(screen, back) > strings.LastIndex(screen, asking) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the view was never told the harness was back at its composer")
		}
	}
}

// A view is told while a panel of the harness's own is open in its
// composer's place, one that asks nothing, with its rows, its list and its
// keys, and told again once its composer is back.
func TestANativeViewIsToldWhileAPanelOfItsHarnessIsOpen(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\r")
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions"}`)

	v.send(t, websocket.MessageBinary, "panel\r")
	v.waitFor(t, `{"type":"screen","asking":false,"open":true,"working":false,"submission":"his","panel":{"rows":["Permissions:  Allow   Ask   Deny"],"choices":[{"text":"Add a new rule…","focused":true},{"text":"Bash(go test:*)"}],"hints":["Press ↑↓ to navigate · Esc to cancel"],"cols":79}}`)
	v.send(t, websocket.MessageBinary, "harness\r")

	open, back := `{"type":"screen","asking":false,"open":true,"working":false,"submission":"his",`, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions"}`
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		v.mu.Lock()
		screen := v.screen.String()
		v.mu.Unlock()
		if strings.LastIndex(screen, back) > strings.LastIndex(screen, open) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the view was never told the panel closed and the harness was back at its composer")
		}
	}
}

// A panel carries the width in cells its rows wrapped at: the terminal's, as
// its screen was read, less the indent the rows shared and lost, and never
// widened by a mark of no width on a row above it (#2223).
func TestANativeViewsPanelCarriesTheWidthItsRowsWrapAt(t *testing.T) {
	// Arrange
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\r")
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions"}`)

	// Act
	v.send(t, websocket.MessageBinary, "approval\r")

	// Assert: 80 columns less the one the rows shared.
	v.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his","panel":{"rows":["This command needs approval because","it reads the network."],"choices":[{"text":"Yes","number":1,"focused":true},{"text":"No","number":2}],"cols":79}}`)
}

func TestANativeViewDistinguishesBackgroundWorkFromAHarnessTurn(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "background\r")
	v.waitFor(t, "1 shell")
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions"}`)

	v.send(t, websocket.MessageBinary, "/model\r")
	v.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his",`)
	v.send(t, websocket.MessageBinary, "harness\r")
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		v.mu.Lock()
		screen := v.screen.String()
		v.mu.Unlock()
		if strings.LastIndex(screen, `"open":false,"working":false`) > strings.LastIndex(screen, `"open":true,"working":false`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the view was never told the model picker closed")
		}
	}

	v.send(t, websocket.MessageBinary, "turn for 20s\r")
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":true,"submission":"his","mode":"bypass permissions","doing":"Pondering"}`)
	if slices.Contains(terminal.lines(t), "turn ended") {
		t.Error("the view learned of the turn only after its spinner stopped")
	}
}

// A view is told the context gauge and notices Claude Code draws over its
// composer and the attempt its turn row shows while it retries, and told
// again without them once the terminal no longer shows them (#2236). A failed
// update is one notice that names the check the supervisor runs for it, and
// has the install read against its publisher's newest (#2333).
func TestANativeViewIsToldTheStatusAndRetryTheTerminalShows(t *testing.T) {
	// Arrange
	h, server := nativeBoard(t, "direct")
	read := make(chan harness.Kind, 1)
	h.Service.Options.HarnessCurrent = func(_ context.Context, kind harness.Kind) (bool, error) {
		read <- kind
		return false, nil
	}
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	status := `"status":{"gauge":"83% context used","notices":[{"text":"Auto-update failed","check":"update"}]}`

	// Act and Assert: the status shows, then a retry under it, then neither.
	v.send(t, websocket.MessageBinary, "status 83% context used · ✘ Auto-update failed · Run claude doctor\r")
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions",`+status+`}`)
	select {
	case kind := <-read:
		if kind != harness.Claude {
			t.Errorf("the install read = %s, want Claude Code's", kind)
		}
	case <-time.After(time.Minute):
		t.Error("the install was never read against its publisher's newest")
	}
	v.send(t, websocket.MessageBinary, "retry 3/10\r")
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":true,"submission":"his","mode":"bypass permissions",`+status+`,"retry":{"reason":"529 Overloaded","attempt":3,"attempts":10}}`)
	v.send(t, websocket.MessageBinary, "status\r")
	v.waitForAfter(t, `"retry":`, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions"}`)
}

func TestANativeViewCorrelatesScreensWithSubmittedInput(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	for _, submission := range []string{"turn-one", "turn-two"} {
		v.send(t, websocket.MessageText, `{"type":"submit","submission":"`+submission+`"}`)
		v.send(t, websocket.MessageBinary, "turn\r")
		v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":true,"submission":"`+submission+`",`)
	}
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"model"}`)
	v.send(t, websocket.MessageBinary, "harness\r/model\r")
	v.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"model",`)

	second := openNativeView(t, server, viewQuery)
	second.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his",`)
}

func TestANativeViewKeepsATurnBetweenScreenReads(t *testing.T) {
	for _, ending := range []string{"question", "completion"} {
		t.Run(ending, func(t *testing.T) {
			h, server := nativeBoard(t, "direct")
			meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			meta.Harness = "claude"
			if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
				t.Fatal(err)
			}
			hostTask(t, h)
			v := openNativeView(t, server, viewQuery)
			v.waitFor(t, "program ready")
			v.send(t, websocket.MessageBinary, "harness\r")
			v.waitFor(t, `"open":false,"working":false,"submission":"his"`)
			v.send(t, websocket.MessageText, `{"type":"submit","submission":"quick"}`)
			v.send(t, websocket.MessageBinary, "quick "+ending+"\r")
			v.waitFor(t, fmt.Sprintf(`"asking":%t,"open":%t,"working":false,"submission":"quick"`, ending == "question", ending == "question"))
			v.mu.Lock()
			seen := v.screen.String()
			v.mu.Unlock()
			if !strings.Contains(seen, `"submission":"quick","started":true`) {
				t.Fatal("the screen lost the turn that preceded it")
			}
			if ending == "completion" {
				v.send(t, websocket.MessageBinary, "panel\r")
				v.waitFor(t, `"asking":false,"open":true,"working":false,"submission":"quick","started":true`)
			}
		})
	}
}

func TestANativeViewRejectsAnInvalidSubmissionID(t *testing.T) {
	for _, control := range []string{"submit", "enter"} {
		for _, submission := range []string{"", strings.Repeat("x", 129)} {
			t.Run(control+"/"+strconv.Itoa(len(submission)), func(t *testing.T) {
				h, server := nativeBoard(t, "direct")
				hostTask(t, h)
				v := openNativeView(t, server, viewQuery)
				v.waitFor(t, "program ready")
				v.send(t, websocket.MessageText, `{"type":"`+control+`","submission":"`+submission+`","text":"please run /ship"}`)
				if closed := v.waitForClose(t); closed.Code != websocket.StatusUnsupportedData {
					t.Fatalf("invalid submission closed with %d, want unsupported data", closed.Code)
				}
			})
		}
	}
}

// A message the view typed as keys takes its Enter from the relay, which
// waits for the words to show on the terminal's screen, reads it again once
// they settled and presses it only while the prompt line holds the message's
// words alone, under no question, and tells the view
// whether it did, and whether it typed keys since it took the message's
// submission (#2848's review): pressed over words typed behind them it sends
// those too, and pressed under a question it answers it.
func TestTheRelayPressesATypedMessagesEnterOnlyWhileItsPromptLineHoldsItsWordsAlone(t *testing.T) {
	for _, test := range []struct {
		name string
		// before is typed ahead of the message, behind right behind its
		// words, and enter names the submission whose Enter the view asks for.
		before, behind, enter string
		isPressed             bool
	}{
		{name: "its words alone", before: "harness\r", enter: "words", isPressed: true},
		{name: "its words over a list under the prompt line", before: "harness\rmode   /ship    Ship the branch\r", enter: "words", isPressed: true},
		{name: "words typed behind its own", before: "harness\r", behind: " and more", enter: "words"},
		{name: "a question in the prompt line's place", before: "harness\rpermission\r", enter: "words"},
		{name: "the Enter of a submission it never took", before: "harness\r", enter: "another"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h, server := nativeBoard(t, "direct")
			meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			meta.Harness = "claude"
			if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
				t.Fatal(err)
			}
			terminal := hostTask(t, h)
			record, err := host.ReadRecord(h.Service.Store.Home.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			v := openNativeView(t, server, viewQuery)
			v.waitFor(t, "program ready")
			v.send(t, websocket.MessageBinary, test.before)
			v.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
			v.send(t, websocket.MessageBinary, "please run /ship"+test.behind)
			for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
				screen, err := host.ReadScreen(record)
				if err == nil && strings.Contains(strings.Join(screen, "\n"), "please run /ship"+test.behind) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the terminal never showed the typed words; it shows %q, %v", screen, err)
				}
			}

			// Act
			v.send(t, websocket.MessageText, `{"type":"enter","submission":"`+test.enter+`","text":"please run /ship"}`)

			// Assert
			v.waitFor(t, fmt.Sprintf(`{"type":"entered","submission":%q,"pressed":%t,"typed":%t}`, test.enter, test.isPressed, test.enter == "words"))
			var want []string
			if test.isPressed {
				want = []string{"please run /ship"}
			}
			if got := terminal.waitForLines(t, len(want)); !slices.Equal(got, want) {
				t.Fatalf("the program took %q, want %q", got, want)
			}
		})
	}
}

// A gate that takes the task while a typed message's Enter waits holds that
// Enter, though the relay took the message's submission, so no Enter goes
// into a branch the gate owns (#2848's review). The relay says whether it
// typed the message's keys before the hold, which drops keys that come after
// it: words it typed wait on the prompt line, and the box takes back words it
// never typed.
func TestTheRelayPressesNoTypedMessagesEnterOnceAGateHoldsTyping(t *testing.T) {
	for _, test := range []struct {
		name string
		// isTypedFirst is whether the message's keys reach the relay before
		// the gate takes the task, or after it.
		isTypedFirst bool
	}{
		{name: "a hold after its keys were typed", isTypedFirst: true},
		{name: "a hold between its submission and its keys"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h, server := nativeBoard(t, "no-mistakes")
			gitFixture(t, taskWorktree(t, h))
			gate := &takingGate{}
			h.Service.Options.Gate = gate
			h.terminalTick = 10 * time.Millisecond
			meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			meta.Harness = "claude"
			if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
				t.Fatal(err)
			}
			terminal := hostTask(t, h)
			record, err := host.ReadRecord(h.Service.Store.Home.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			v := openNativeView(t, server, viewQuery)
			v.waitFor(t, "program ready")
			v.send(t, websocket.MessageBinary, "harness\r")
			v.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
			// The relay took the submission once its screens are bound to it.
			v.waitFor(t, `"submission":"words"`)
			if test.isTypedFirst {
				v.send(t, websocket.MessageBinary, "please run /ship")
				for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
					screen, err := host.ReadScreen(record)
					if err == nil && strings.Contains(strings.Join(screen, "\n"), "please run /ship") {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("the terminal never showed the typed words; it shows %q, %v", screen, err)
					}
				}
			}

			// Act: the gate takes the task, and the view asks for the Enter.
			gate.taken.Store(true)
			v.waitFor(t, `{"type":"held","reason":"pipeline owns this task"}`)
			if !test.isTypedFirst {
				v.send(t, websocket.MessageBinary, "please run /ship")
			}
			v.send(t, websocket.MessageText, `{"type":"enter","submission":"words","text":"please run /ship"}`)

			// Assert
			v.waitFor(t, fmt.Sprintf(`{"type":"entered","submission":"words","pressed":false,"typed":%t}`, test.isTypedFirst))
			if got := terminal.lines(t); len(got) != 0 {
				t.Fatalf("the program took %q, want nothing", got)
			}
		})
	}
}

// A typed message's Enter waits for its words to show on the prompt line, as
// the board's own typed delivery waits for its words (sendNative): a Claude
// Code that reads nothing while it starts a tool, as one does on a loaded
// machine, shows them only seconds after the view asked, and a relay that
// read its screen once as it was asked found no words and pressed nothing,
// which left them unsent (#2848's review). The wait runs beside the view's
// connection, which goes on meanwhile: a resize the view sends then reaches
// the terminal before the Enter is answered.
func TestTheRelayPressesATypedMessagesEnterOnceItsWordsShowLate(t *testing.T) {
	// Arrange: Claude Code's composer, and a tool that reads nothing for 2 s.
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\rstart a tool for 2s\r")
	if lines := terminal.waitForLines(t, 1); !slices.Equal(lines, []string{"starting a tool"}) {
		t.Fatalf("the program never started its tool; it recorded %q", lines)
	}
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
	v.send(t, websocket.MessageBinary, "please run /ship")

	// Act: the view asks for the Enter as it types the words, and resizes the
	// terminal while the Enter waits.
	v.send(t, websocket.MessageText, `{"type":"enter","submission":"words","text":"please run /ship"}`)
	v.send(t, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)

	// Assert
	v.waitFor(t, `{"type":"entered","submission":"words"`)
	v.mu.Lock()
	seen := v.screen.String()
	v.mu.Unlock()
	entered := strings.Index(seen, `{"type":"entered"`)
	if answer := seen[entered:]; !strings.HasPrefix(answer, `{"type":"entered","submission":"words","pressed":true,"typed":true}`) {
		t.Fatalf("the relay answered %q, want the Enter pressed once the words showed", answer[:min(len(answer), 80)])
	}
	if resized := strings.Index(seen, `{"type":"size","cols":100,"rows":30}`); resized < 0 || resized > entered {
		t.Fatal("the view's resize reached the terminal only once the Enter was answered, want it to while the Enter waits")
	}
	if got, want := terminal.waitForLines(t, 3), []string{"starting a tool", "started the tool", "please run /ship"}; !slices.Equal(got, want) {
		t.Fatalf("the program took %q, want %q", got, want)
	}
}

// A typed message whose words never show on the prompt line takes no Enter:
// the relay waits for them at most nativeShown, as the board's own typed
// delivery does, and then says it pressed none, so the box says they wait
// unsent (#2848's review). The answer to an Enter refused once its keys were
// typed waits for the words to show within that bound, and no longer.
func TestTheRelayPressesNoTypedMessagesEnterWhoseWordsNeverShow(t *testing.T) {
	// Arrange: the wait is cut to 1 s, and a tool reads nothing for 4 s.
	previous := nativeShown
	nativeShown = time.Second
	t.Cleanup(func() { nativeShown = previous })
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\rstart a tool for 4s\r")
	if lines := terminal.waitForLines(t, 1); !slices.Equal(lines, []string{"starting a tool"}) {
		t.Fatalf("the program never started its tool; it recorded %q", lines)
	}
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
	v.send(t, websocket.MessageBinary, "please run /ship")
	asked := time.Now()

	// Act
	v.send(t, websocket.MessageText, `{"type":"enter","submission":"words","text":"please run /ship"}`)

	// Assert
	v.waitFor(t, `{"type":"entered","submission":"words","pressed":false,"typed":true}`)
	if waited := time.Since(asked); waited < nativeShown {
		t.Fatalf("the relay answered %s after it was asked, want it to wait %s for the words", waited, nativeShown)
	}
	if slices.Contains(terminal.lines(t), "started the tool") {
		t.Fatal("the relay answered once the words could show, past its bound, want it answered as the bound ended")
	}
	if got, want := terminal.waitForLines(t, 2), []string{"starting a tool", "started the tool"}; !slices.Equal(got, want) {
		t.Fatalf("the program took %q, want %q", got, want)
	}
}

// The relay answers a typed message's Enter it pressed once the screen shows
// the words gone from the prompt line, or once the wait for that ends, which
// shares the bound of the wait for them to show: a harness that leaves them
// there, as one whose Enter chose a dialog's option behind them does, holds
// the board's deliveries to its terminal no longer (#2848's review). A read
// taken as the harness redraws, torn or showing them twice, as a loaded
// runner's reads are, does not show them gone (#2978).
func TestTheRelayAnswersATypedMessagesEnterWhoseWordsStayOnThePromptLineOnceItsBoundEnds(t *testing.T) {
	for _, test := range []struct {
		name string
		tear func([]string) ([]string, bool)
	}{
		{name: "each screen read whole"},
		{name: "its prompt line read as a rule", tear: ruleOverRowAbove},
		{name: "its prompt line read twice", tear: promptLineTwice},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange: the bound is cut to 1 s, and the harness keeps each
			// line it takes on its prompt line.
			previous := nativeShown
			nativeShown = time.Second
			t.Cleanup(func() { nativeShown = previous })
			h, server := nativeBoard(t, "direct")
			h.Service.Options.CEO = &CEOConnection{State: h.Service.Store.Home.State}
			meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			meta.Harness = "claude"
			if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
				t.Fatal(err)
			}
			terminal := hostTask(t, h)
			if test.tear != nil {
				h.Service.Options.ReadScreen = tornOnce(host.ReadScreen, test.tear, func() bool { return len(terminal.lines(t)) > 0 })
			}
			v := openNativeView(t, server, viewQuery)
			v.waitFor(t, "program ready")
			v.send(t, websocket.MessageBinary, "harness\rkeep\r")
			v.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
			v.send(t, websocket.MessageBinary, "please run /ship")
			asked := time.Now()

			// Act
			v.send(t, websocket.MessageText, `{"type":"enter","submission":"words","text":"please run /ship"}`)

			// Assert
			v.waitFor(t, `{"type":"entered","submission":"words","pressed":true,"typed":true}`)
			if waited := time.Since(asked); waited < nativeShown {
				t.Fatalf("the relay answered %s after it was asked, want it to wait %s for the words to leave the prompt line", waited, nativeShown)
			}
			if got, want := terminal.waitForLines(t, 1), []string{"please run /ship"}; !slices.Equal(got, want) {
				t.Fatalf("the program took %q, want %q", got, want)
			}
			for deadline := time.Now().Add(30 * time.Second); h.Service.Options.CEO.isEnterAwaited("task-1"); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the board still holds its deliveries once the relay answered the Enter")
				}
			}
		})
	}
}

func TestCodexWarningFooterRelayWaitsThroughATornRead(t *testing.T) {
	for _, test := range []struct {
		name   string
		mode   string
		prompt string
	}{
		{"stale command", "display-model", "› /status"},
		{"cleared command with shortcut hint", "display-model-shortcuts", "› Ask Codex to do anything"},
		{"stale command with separators missing", "display-model-narrow", "› /status"},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, server := nativeBoard(t, "direct")
			stateDir := h.Service.Store.Home.State
			h.Service.Options.CEO = &CEOConnection{State: stateDir}
			terminal := nativeCEOComposer(t, stateDir, test.mode)
			record, err := host.ReadRecord(stateDir, "ceo")
			if err != nil {
				t.Fatal(err)
			}
			initial, err := host.ReadScreen(record)
			if err != nil {
				t.Fatal(err)
			}
			torn, found := blankMiddleCodexStatus(initial, test.prompt)
			if !found {
				t.Fatal("fixture did not draw its three status rows")
			}
			var showedTorn, showedComplete atomic.Bool
			h.Service.Options.ReadScreen = func(record host.Record) ([]string, error) {
				if showedTorn.CompareAndSwap(false, true) {
					return torn, nil
				}
				screen, err := host.ReadScreen(record)
				screenText := strings.Join(screen, "\n")
				if err == nil && strings.Contains(screenText, "› Ask Codex to do anything") &&
					(strings.Contains(screenText, "averylongprojectname · Inspect") || strings.Contains(screenText, "· project · Inspect")) &&
					strings.Contains(screenText, "⚠ 3") {
					showedComplete.Store(true)
				}
				return screen, err
			}
			view := openNativeView(t, server, ceoQuery)
			view.waitFor(t, "Ask Codex to do anything")
			view.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
			view.send(t, websocket.MessageBinary, "/status")

			view.send(t, websocket.MessageText, `{"type":"enter","submission":"words","text":"/status"}`)

			view.waitFor(t, `{"type":"entered","submission":"words","pressed":true,"typed":true}`)
			if !showedComplete.Load() {
				t.Fatal("the relay acknowledged Enter before the complete redraw")
			}
			if lines := terminal.waitForLines(t, 2); len(lines) != 2 || lines[1] != "accepted /status" {
				t.Fatalf("terminal input = %q; want one accepted command", lines)
			}
		})
	}
}

// A gate that takes the task while a typed message's Enter waits for its
// words holds that Enter at once, though the words show on the prompt line
// later, so no Enter goes into a branch the gate owns. The relay answers only
// once the words show, since the keys it typed sit unread meanwhile and show
// nothing there: a delivery the Enter held, released as the gate took the
// task, typed behind them, and its own Enter sent both as one message
// (#2848's review).
func TestTheRelayPressesNoTypedMessagesEnterOnceAGateTakesTheTaskAndAnswersItOnceItsWordsShow(t *testing.T) {
	// Arrange: a tool that reads nothing for 3 s, the message's keys typed and
	// unread, its Enter asked for, and a notice for the goblin waiting for its
	// answer.
	h, server := nativeBoard(t, "no-mistakes")
	gitFixture(t, taskWorktree(t, h))
	gate := &takingGate{}
	h.Service.Options.Gate = gate
	h.Service.Options.CEO = &CEOConnection{State: h.Service.Store.Home.State}
	h.terminalTick = 10 * time.Millisecond
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	terminal := hostTask(t, h)
	record, err := host.ReadRecord(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\rstart a tool for 3s\r")
	if lines := terminal.waitForLines(t, 1); !slices.Equal(lines, []string{"starting a tool"}) {
		t.Fatalf("the program never started its tool; it recorded %q", lines)
	}
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
	v.send(t, websocket.MessageBinary, "please run /ship")
	v.send(t, websocket.MessageText, `{"type":"enter","submission":"words","text":"please run /ship"}`)
	// The relay typed the keys once it says they sit unread.
	v.waitFor(t, `{"type":"unread","unread":true}`)
	for deadline := time.Now().Add(30 * time.Second); !h.Service.Options.CEO.isEnterAwaited("task-1"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the board never held its deliveries for the Enter")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	told := make(chan error, 1)
	go func() {
		_, err := h.Service.Options.CEO.SendGoblin(ctx, meta.ID, goblinIdentity(meta), "and /review it")
		told <- err
	}()

	// Act
	gate.taken.Store(true)

	// Assert: the Enter is refused, the notice finds the words on the prompt
	// line once the tool ends and types nothing onto them, and the words take
	// no Enter.
	v.waitFor(t, `{"type":"entered","submission":"words","pressed":false,"typed":true}`)
	if err := <-told; !errors.Is(err, spawn.ErrUnsentWords) {
		t.Errorf("the notice returned %v, want it refused onto the words the refused Enter left", err)
	}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		screen, err := host.ReadScreen(record)
		if err == nil && strings.Contains(strings.Join(screen, "\n"), "please run /ship") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the terminal never showed the typed words; it shows %q, %v", screen, err)
		}
	}
	time.Sleep(2 * nativeSubmitSettle)
	if got, want := terminal.lines(t), []string{"starting a tool", "started the tool"}; !slices.Equal(got, want) {
		t.Fatalf("the program took %q, want %q", got, want)
	}
}

// A submission the relay takes while it lets Claude Code settle typed words
// it already shows ends the wait with no Enter, as one it takes before they
// show does: just before it presses, it reads again whether typing is free
// and the submission still the message's (#2848's review).
func TestTheRelayPressesNoTypedMessagesEnterOnceItTakesAnotherSubmissionAsItsWordsSettle(t *testing.T) {
	// Arrange: Claude Code's prompt line shows the message's words.
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	terminal := hostTask(t, h)
	record, err := host.ReadRecord(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\r")
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
	v.send(t, websocket.MessageBinary, "please run /ship")
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		screen, err := host.ReadScreen(record)
		if err == nil && strings.Contains(strings.Join(screen, "\n"), "❯ please run /ship") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the prompt line never showed the typed words; the screen shows %q, %v", screen, err)
		}
	}

	// Act: the view asks for the Enter, and the relay takes another
	// submission within the settle.
	v.send(t, websocket.MessageText, `{"type":"enter","submission":"words","text":"please run /ship"}`)
	time.Sleep(nativeSubmitSettle / 3)
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"next"}`)

	// Assert
	v.waitFor(t, `{"type":"entered","submission":"words","pressed":false,"typed":true}`)
	if lines := terminal.lines(t); len(lines) != 0 {
		t.Fatalf("the program took %q, want nothing", lines)
	}
}

// No board delivery types into a terminal while a view of it waits to press
// the Enter of a message it typed as keys, as none types onto words its
// prompt line holds: keys Claude Code has not read yet show nothing there,
// and words typed behind them joined the message's, which one Enter then sent
// as one message, or none did, though the box said they wait unsent (#2848's
// review). A goblin's delivery waits for the relay's answer, which comes once
// the screen shows the message's words gone from the prompt line, though the
// harness draws that late, and is then typed as a message of its own; the
// CEO's is queued, as one is while its input holds words.
func TestNoBoardDeliveryTypesIntoATerminalWhileAViewWaitsToPressATypedMessagesEnter(t *testing.T) {
	for name, test := range map[string]struct {
		query, key string
		// start makes the terminal's program Claude Code, and it records
		// recorded lines meanwhile.
		start    string
		recorded int
		deliver  func(*testing.T, context.Context, *HTTP) error
		// refusal is how the delivery is refused while the Enter waits, or
		// nil for one typed once the Enter is answered.
		refusal error
	}{
		"a goblin's": {viewQuery, "task-1", "harness\rredraw after 1s", 0, func(t *testing.T, ctx context.Context, h *HTTP) error {
			meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			_, err = h.Service.Options.CEO.SendGoblin(ctx, meta.ID, goblinIdentity(meta), "and /review it")
			return err
		}, nil},
		"the CEO's": {ceoQuery, NativeCEOTerminal, "register", 1, func(t *testing.T, ctx context.Context, h *HTTP) error {
			_, err := h.Service.Options.CEO.Send(ctx, registrationIdentity(t, h.Service.Store.Home.State), "and /review it")
			return err
		}, ErrDeferred},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange: a tool that reads nothing for 2 s, the message's keys
			// typed and unread, and its Enter asked for.
			h, server := nativeBoard(t, "direct")
			stateDir := h.Service.Store.Home.State
			h.Service.Options.CEO = &CEOConnection{State: stateDir}
			meta, err := state.ReadTaskMeta(stateDir, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			meta.Harness = "claude"
			if err := state.WriteTaskMeta(stateDir, meta); err != nil {
				t.Fatal(err)
			}
			terminal := hostTerminal(t, stateDir, test.key)
			v := openNativeView(t, server, test.query)
			v.waitFor(t, "program ready")
			v.send(t, websocket.MessageBinary, test.start+"\rstart a tool for 2s\r")
			if lines := terminal.waitForLines(t, test.recorded+1); len(lines) != test.recorded+1 || lines[test.recorded] != "starting a tool" {
				t.Fatalf("the program never started its tool; it recorded %q", lines)
			}
			v.send(t, websocket.MessageText, `{"type":"submit","submission":"words"}`)
			v.send(t, websocket.MessageBinary, "please run /ship")
			v.send(t, websocket.MessageText, `{"type":"enter","submission":"words","text":"please run /ship"}`)
			v.waitFor(t, `{"type":"unread","unread":true}`)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			// Act
			err = test.deliver(t, ctx, h)

			// Assert: the Enter goes over the words alone once the tool ends,
			// and a delivery typed after it goes as a message of its own,
			// after which the board holds nothing.
			if test.refusal != nil && !errors.Is(err, test.refusal) {
				t.Errorf("the delivery returned %v, want it refused as %v while the Enter waits", err, test.refusal)
			}
			if test.refusal == nil && err != nil && !errors.Is(err, fleet.ErrQueuedForToolCall) {
				t.Errorf("the delivery returned %v, want it typed once the Enter was answered", err)
			}
			v.waitFor(t, `{"type":"entered","submission":"words","pressed":true,"typed":true}`)
			want := []string{"starting a tool", "started the tool", "please run /ship"}
			if test.refusal == nil {
				want = append(want, goblinLine("and /review it"))
			}
			if got := terminal.waitForLines(t, test.recorded+len(want))[test.recorded:]; !slices.Equal(got, want) {
				t.Fatalf("the program took %q, want %q", got, want)
			}
			for deadline := time.Now().Add(30 * time.Second); h.Service.Options.CEO.isEnterAwaited(test.key); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the board still holds its deliveries once the relay pressed the Enter")
				}
			}
		})
	}
}

// A view that opens while the harness already asks at a screen of its own is
// told so as it opens, though output that never pauses follows: no output
// puts off the read its opening makes due, as its history's replay did.
func TestANativeViewThatOpensWhileItsHarnessAsksIsToldAsItOpens(t *testing.T) {
	// The read the opening makes due waits until output has followed it.
	screenAtOpen = 250 * time.Millisecond
	t.Cleanup(func() { screenAtOpen = 0 })
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	hostTask(t, h)
	first := openNativeView(t, server, viewQuery)
	first.waitFor(t, "program ready")
	first.send(t, websocket.MessageBinary, "permission\r")
	first.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his",`)
	first.send(t, websocket.MessageBinary, "count\r")
	first.waitFor(t, "count 00")

	second := openNativeView(t, server, viewQuery)
	second.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his",`)

	if second.shows("counted") {
		t.Error("the view was told the harness asks only once the output after its opening paused, want it told as it opens")
	}
}

// A view of the CEO's terminal opened while the CEO starts, before it
// registers, is told when the harness it registers as asks at a screen of its
// own: the relay reads the screens of the CEO's harness as it is when it
// reads, not as it was when the view opened.
func TestANativeViewOfACEOOpenedWhileItStartsIsToldWhenItsHarnessAsks(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	ceo := hostTerminal(t, h.Service.Store.Home.State, NativeCEOTerminal)
	v := openNativeView(t, server, ceoQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "register\r")
	if lines := ceo.waitForLines(t, 1); len(lines) != 1 || !strings.HasPrefix(lines[0], "registered ") {
		t.Fatalf("the CEO recorded %q, want its registration", lines)
	}

	v.send(t, websocket.MessageBinary, "permission\r")

	v.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his",`)
}

// A view told the harness asks is told it no longer does while the turn the
// answer started still draws, though its spinner never lets the output
// pause.
func TestANativeViewIsToldItsHarnessNoLongerAsksWhileTheTurnItsAnswerStartedDraws(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "permission\r")
	v.waitFor(t, `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his","panel":{"rows":["Do you want to create nine.txt?"],"choices":[{"text":"Yes","number":1,"focused":true},{"text":"No","number":2}],"cols":79}}`)

	v.send(t, websocket.MessageBinary, "turn for 20s\r")

	asking, back := `{"type":"screen","asking":true,"open":true,"working":false,"submission":"his",`, `{"type":"screen","asking":false,"open":false,"working":true,"submission":"his","mode":"bypass permissions","doing":"Pondering"}`
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		v.mu.Lock()
		screen := v.screen.String()
		v.mu.Unlock()
		if strings.LastIndex(screen, back) > strings.LastIndex(screen, asking) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the view was never told the harness no longer asks")
		}
	}
	if slices.Contains(terminal.lines(t), "turn ended") {
		t.Error("the view was told the harness no longer asks only once its turn ended")
	}
}

// A view of a terminal whose harness's screens the relay does not know is
// told nothing of its screen.
func TestANativeViewOfAnUnknownHarnessIsToldNothingOfItsScreen(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "unknown"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	v.send(t, websocket.MessageBinary, "permission\r")

	v.waitFor(t, "nine.txt")
	time.Sleep(time.Second)
	if v.shows(`"type":"screen"`) {
		t.Fatal("the view was told of a screen whose harness the relay does not know")
	}
}

// A key the program reads as usual tells a view nothing, so ordinary typing
// shows nothing on the board.
func TestANativeViewIsToldNothingOfKeysItsProgramReadsAtOnce(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	for _, line := range []string{"one", "two", "three"} {
		v.send(t, websocket.MessageBinary, line+"\r")
	}

	terminal.waitForLines(t, 3)
	time.Sleep(time.Second)
	if v.shows(`"type":"unread"`) {
		t.Fatal("the view was told of unread keys its program read at once")
	}
}

// A resize from any view reaches every view of the terminal, the one that
// sent it too, as the size the terminal took, so each view sizes its screen
// when the terminal did rather than ahead of it.
func TestANativeTerminalTellsEveryViewItsNewSize(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	hostTask(t, h)
	first := openNativeView(t, server, viewQuery)
	second := openNativeView(t, server, viewQuery)
	first.waitFor(t, "program ready")
	second.waitFor(t, "program ready")

	first.send(t, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)

	second.waitFor(t, `{"type":"size","cols":100,"rows":30}`)
	first.waitFor(t, `{"type":"size","cols":100,"rows":30}`)
	first.waitForSize(t, "100x30")
}

// A resize made straight through the host, as goblins attach in the Open window
// makes one, reaches the board's views as the size the terminal took, so a
// view never draws the terminal's output on a grid of another size.
func TestANativeViewIsToldOfAResizeMadeThroughTheHost(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	record, err := host.ReadRecord(terminal.stateDir, terminal.id)
	if err != nil {
		t.Fatal(err)
	}
	attached, err := host.Dial(record)
	if err != nil {
		t.Fatal(err)
	}
	defer attached.Close()

	if err := attached.Resize(120, 30); err != nil {
		t.Fatal(err)
	}

	v.waitFor(t, `{"type":"size","cols":120,"rows":30}`)
}

// A view is told a size between the output the terminal drew before it and
// the output after it, even while that earlier output still waits for the
// view to acknowledge what it has, so it never draws old output on the new
// grid.
func TestANativeViewIsToldEachSizeBetweenTheOutputDrawnBeforeAndAfterIt(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	h.terminalWindow = 16
	hostTask(t, h)
	resizing := openNativeView(t, server, viewQuery)
	resizing.ackAll()
	resizing.waitFor(t, "program ready")
	held := openNativeView(t, server, viewQuery)
	resizing.send(t, websocket.MessageBinary, "size\r")
	resizing.waitFor(t, "size 80x24")

	resizing.send(t, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)
	resizing.waitForSize(t, "100x30")
	held.ackAll()

	held.waitFor(t, "size 100x30")
	if !held.toldBetween("size 80x24", `{"type":"size","cols":100,"rows":30}`, "size 100x30") {
		held.mu.Lock()
		screen := held.screen.String()
		held.mu.Unlock()
		t.Errorf("the held view was shown %q, want the new size between the output before and after it", screen)
	}
}

// A test's native view reads the terminal's output whole and in order with
// the size it was told, however the board's text messages fell among the
// output's bytes, as a status message sent while a line is still being
// written splits it (#2232).
func TestANativeViewReadsOutputWholeWhateverTextMessagesFallInsideIt(t *testing.T) {
	const told = `{"type":"size","cols":100,"rows":30}`
	for name, test := range map[string]struct {
		messages      []string
		isToldBetween bool
	}{
		"a status message inside the line before the size": {[]string{"size ", `{"type":"screen","working":true}`, "80x24\r\n", told, "size ", `{"type":"held","reason":""}`, "100x30\r\n"}, true},
		"the size told before the line it follows":         {[]string{told, "size ", `{"type":"screen","working":true}`, "80x24\r\n", "size 100x30\r\n"}, false},
		"the size told after the line it precedes":         {[]string{"size 80x24\r\n", "size ", `{"type":"screen","working":true}`, "100x30\r\n", told}, false},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				for _, message := range test.messages {
					kind := websocket.MessageBinary
					if strings.HasPrefix(message, "{") {
						kind = websocket.MessageText
					}
					if conn.Write(r.Context(), kind, []byte(message)) != nil {
						return
					}
				}
				_, _, _ = conn.Read(context.Background())
			}))
			t.Cleanup(server.Close)
			view := openNativeView(t, server, viewQuery)

			view.waitFor(t, "size 80x24")
			view.waitFor(t, "size 100x30")
			view.waitFor(t, told)

			if isBetween := view.toldBetween("size 80x24", told, "size 100x30"); isBetween != test.isToldBetween {
				t.Errorf("toldBetween = %v, want %v", isBetween, test.isToldBetween)
			}
		})
	}
}

// oldHost serves task-1's terminal to views viewers as a host from before
// hosts told their viewers sizes: a plain hello whatever a viewer asked, the
// history as its first output, then the output before, and the output after
// once after closes. It never tells a size.
func oldHost(t *testing.T, h *HTTP, views int, after <-chan struct{}) {
	oldHostTold(t, h, views, after, nil)
}

// oldHostTold is oldHost, and when typed is not nil it reports every chunk a
// viewer sends into it there.
func oldHostTold(t *testing.T, h *HTTP, views int, after <-chan struct{}, typed chan<- string) {
	t.Helper()
	name := fmt.Sprintf(`\\.\pipe\code-goblins-old-host-%d-%d`, os.Getpid(), time.Now().UnixNano())
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	frame := func(kind byte, payload string) []byte {
		return append(binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(payload))), payload...)
	}
	ended := t.Context()
	for range views {
		pipe, err := windows.CreateNamedPipe(path, windows.PIPE_ACCESS_DUPLEX, windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT, windows.PIPE_UNLIMITED_INSTANCES, 64<<10, 64<<10, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		connection := os.NewFile(uintptr(pipe), name)
		go func() {
			defer connection.Close()
			if err := windows.ConnectNamedPipe(pipe, nil); err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
				return
			}
			var header [5]byte
			if _, err := io.ReadFull(connection, header[:]); err != nil {
				return
			}
			if _, err := io.CopyN(io.Discard, connection, int64(binary.BigEndian.Uint32(header[1:]))); err != nil {
				return
			}
			for _, message := range [][]byte{frame('h', fmt.Sprintf(`{"version":%d}`, host.Version)), frame('o', "old history"), frame('o', "before the resize")} {
				if _, err := connection.Write(message); err != nil {
					return
				}
			}
			if typed != nil {
				go func() {
					buffer := make([]byte, 512)
					for {
						read, err := connection.Read(buffer)
						if err != nil {
							return
						}
						if read > 0 {
							typed <- string(buffer[:read])
						}
					}
				}()
			}
			select {
			case <-after:
				_, _ = connection.Write(frame('o', "after the resize"))
			case <-ended.Done():
				return
			}
			<-ended.Done()
		}()
	}
	record, err := json.Marshal(host.Record{ID: "task-1", Pipe: name, Token: "token", Version: host.Version, HostPID: os.Getpid()})
	if err != nil {
		t.Fatal(err)
	}
	hosts := filepath.Join(h.Service.Store.Home.State, "hosts")
	if err := os.MkdirAll(hosts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hosts, "task-1.json"), record, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A host from before turn tracking cannot say which turn a submission started,
// so the view is still read and typed into and a submission is never refused in
// a way that closes it: the words and the Enter land, and only the evidence of
// the turn they started is missing.
func TestAnOldHostTakesTypingAndSkipsOnlyTheSubmissionsEvidence(t *testing.T) {
	// Arrange: an old host, and a view of it.
	h, server := nativeBoard(t, "direct")
	after := make(chan struct{})
	defer close(after)
	typed := make(chan string, 8)
	oldHostTold(t, h, 4, after, typed)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "before the resize")

	// Act: a typed line, and then a submission the host cannot mark.
	v.send(t, websocket.MessageBinary, "typed\r")
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"while-untracked"}`)
	ping, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Assert: the view is still open, and the line reached the host.
	if err := v.conn.Ping(ping); err != nil {
		t.Fatalf("the view closed on an old host's submission: %v", err)
	}
	select {
	case got := <-typed:
		if !strings.Contains(got, "typed") {
			t.Fatalf("the host was sent %q, want the words typed into it", got)
		}
	case <-time.After(time.Minute):
		t.Fatal("the words typed into an old host never reached it")
	}
}

// A host from before hosts told their viewers sizes tells none, so the board
// tells every view of it, the one that resized it too, the size the
// terminal took, after the output read before the resize and before the
// output after it, even while that earlier output waits on acknowledgement.
func TestEveryNativeViewOfAnOldHostIsToldItsNewSizeAfterTheOutputBeforeIt(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	h.terminalWindow = 16
	after := make(chan struct{})
	// Two views, and the screen read each one's relay makes as it opens.
	oldHost(t, h, 4, after)
	watching := openNativeView(t, server, viewQuery)
	watching.ackAll()
	held := openNativeView(t, server, viewQuery)
	watching.waitFor(t, "before the resize")
	// The held view's window of 16 bytes ends within the output before, so
	// the board read all of it.
	held.waitFor(t, "old historybefor")

	held.send(t, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)
	held.ackAll()
	held.waitFor(t, `{"type":"size","cols":100,"rows":30}`)
	close(after)

	// A host from before turn tracking is read and typed into like any other,
	// and only its submission's turn evidence is skipped. What a view is told
	// about a hold, which lasts a probe's length here, is not this test's
	// subject: the history, the output and the size are.
	want := `{"type":"history","bytes":11}old historybefore the resize{"type":"size","cols":100,"rows":30}after the resize`
	for name, v := range map[string]*nativeView{"watching": watching, "held": held} {
		v.waitFor(t, "after the resize")
		v.mu.Lock()
		screen := withoutHeldNotices(v.screen.String())
		v.mu.Unlock()
		if screen != want {
			t.Errorf("the %s view was shown %q, want %q", name, screen, want)
		}
	}
}

// A view measured while hidden reports a size no terminal can use; the
// terminal keeps its size rather than shrinking to it.
func TestANativeTerminalKeepsItsSizeForAViewTooSmallToUse(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	v.send(t, websocket.MessageText, `{"type":"resize","cols":1,"rows":1}`)
	v.send(t, websocket.MessageBinary, "size\r")

	v.waitFor(t, "size 80x24")
	if v.shows(`"cols":1,`) {
		t.Error("the views were told of a size the terminal never took")
	}
}

// The board sends a view no more output than it has acknowledged plus its
// window, and the rest once it catches up, so a slow window never holds an
// unbounded queue.
func TestANativeTerminalHoldsOutputAViewHasNotAcknowledged(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	h.terminalWindow = 2 << 10
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	v.send(t, websocket.MessageBinary, "spill\r")
	v.send(t, websocket.MessageBinary, "size\r")
	time.Sleep(time.Second)

	if v.shows("size 80x24") {
		t.Fatal("the view received everything without acknowledging any of it")
	}
	v.mu.Lock()
	output := v.printed.Len()
	v.mu.Unlock()
	if output > h.terminalWindow {
		t.Fatalf("the view received %d bytes it had not acknowledged, beyond its %d-byte window", output, h.terminalWindow)
	}
	v.ackAll()
	v.waitFor(t, "size 80x24")
}

// The board keeps every goblin terminal the Overlord opened live so switching
// between them is instant, so native views have a limit of their own, far above
// Herdr's eight streams, and never take a Herdr stream's place.
func TestNativeViewsKeepManyTerminalsLiveWithoutTakingHerdrStreams(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	hostTask(t, h)
	var views []*nativeView
	for range 6 {
		views = append(views, openNativeView(t, server, viewQuery))
	}

	for _, v := range views {
		v.waitFor(t, "program ready")
	}
	if len(h.terminalSlots) != 0 {
		t.Errorf("native views hold %d of Herdr's stream slots, want none", len(h.terminalSlots))
	}
	// Take every slot the six views left, and give them back before the
	// views close and return their own.
	filled := 0
	for ; len(h.nativeSlots) < cap(h.nativeSlots); filled++ {
		h.nativeSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range filled {
			<-h.nativeSlots
		}
	})
	closed := openNativeView(t, server, viewQuery).waitForClose(t)
	if closed.Code != websocket.StatusTryAgainLater || closed.Reason != "Too many terminal views are open." {
		t.Errorf("a view past the native limit closed with %d %q, want the limit's reason", closed.Code, closed.Reason)
	}
}

// A view that falls further behind than the board holds for it is closed with
// a reason that tells the browser to reconnect, and no output is dropped from
// a view that stays open.
func TestANativeViewThatFallsBehindIsToldToReconnect(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	h.terminalWindow, h.terminalBacklog = 1<<10, 16<<10
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	v.send(t, websocket.MessageBinary, "spill\r")

	closed := v.waitForClose(t)
	if closed.Code != websocket.StatusTryAgainLater || closed.Reason != "The view fell behind the terminal's output." {
		t.Errorf("the view closed with %d %q, want a try-again close for falling behind", closed.Code, closed.Reason)
	}
}

// The terminal's end closes the view with its exit code as the reason.
func TestANativeTerminalClosesWithItsExitCode(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	v.send(t, websocket.MessageBinary, "exit 7\r")

	closed := v.waitForClose(t)
	if closed.Code != websocket.StatusNormalClosure || closed.Reason != "The terminal ended with exit code 7." {
		t.Errorf("the view closed with %d %q, want a normal close with exit code 7", closed.Code, closed.Reason)
	}
}

// A view that cannot open closes with the reason, which a browser can read. A
// view of a terminal that no longer runs closes as ended, a normal close the
// board offers no Reconnect for, since none brings it back, and one refused
// for any other reason closes as refused.
func TestANativeViewClosesWithTheReasonItCannotOpen(t *testing.T) {
	for name, view := range map[string]struct {
		backend, query, reason string
		code                   websocket.StatusCode
	}{
		"a replaced task": {"native", "task=task-1&generation=g0&token=instance", "This task restarted or was replaced. Select its current session.", websocket.StatusNormalClosure},
		"a Herdr task":    {"herdr", viewQuery, "This task's terminal runs in Herdr, not natively.", websocket.StatusPolicyViolation},
		"no running host": {"native", viewQuery, "No terminal is running for this task.", websocket.StatusNormalClosure},
	} {
		t.Run(name, func(t *testing.T) {
			h, server := nativeBoard(t, "direct")
			meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			meta.Backend = view.backend
			if view.backend == "herdr" {
				meta.HerdrSession, meta.HerdrWorkspaceID, meta.HerdrTabID, meta.HerdrPaneID = "test", "w1", "tab1", "p1"
			}
			if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
				t.Fatal(err)
			}

			closed := openNativeView(t, server, view.query).waitForClose(t)

			if closed.Code != view.code || closed.Reason != view.reason {
				t.Errorf("the view closed with %d %q, want %d %q", closed.Code, closed.Reason, view.code, view.reason)
			}
		})
	}
}

// A host that does not answer may be starting or busy, so its view is told
// to try again, which the board does by itself a few times, rather than
// refused, which it leaves to Reconnect.
func TestANativeViewOfAHostThatDoesNotAnswerIsToldToTryAgain(t *testing.T) {
	// Arrange: a record naming a pipe no host serves.
	h, server := nativeBoard(t, "direct")
	record, err := json.Marshal(host.Record{ID: "task-1", Pipe: `\\.\pipe\cg-test-no-host-` + strconv.Itoa(os.Getpid()), Token: "unanswered", Version: host.Version, HostPID: os.Getpid()})
	if err != nil {
		t.Fatal(err)
	}
	hosts := filepath.Join(h.Service.Store.Home.State, "hosts")
	if err := os.MkdirAll(hosts, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hosts, "task-1.json"), record, 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	closed := openNativeView(t, server, viewQuery).waitForClose(t)

	// Assert
	if closed.Code != websocket.StatusTryAgainLater || closed.Reason != "The terminal of this task did not answer." {
		t.Errorf("the view closed with %d %q, want a try-again close saying the terminal did not answer", closed.Code, closed.Reason)
	}
}

// The board shows a starting goblin's session the moment its task record is
// written, a second or more before its terminal's host runs, and opens its
// terminal then: the view waits for the host while the start runs, rather
// than closing with No terminal is running.
func TestANativeViewOfAStartingGoblinWaitsForItsTerminal(t *testing.T) {
	// Arrange
	h, server := nativeBoard(t, "direct")
	h.Service.starts.Lock()
	h.Service.starting = "task-1"
	h.Service.starts.Unlock()

	// Act
	v := openNativeView(t, server, viewQuery)
	time.Sleep(3 * launchWatchEvery)
	hostTask(t, h)

	// Assert
	v.waitFor(t, "program ready")
}

// A start that ends without a terminal, as a failed one does, closes the view
// that waited for it with the reason, rather than leaving it waiting.
func TestANativeViewOfAStartThatEndsWithoutATerminalCloses(t *testing.T) {
	// Arrange
	h, server := nativeBoard(t, "direct")
	h.Service.starts.Lock()
	h.Service.starting = "task-1"
	h.Service.starts.Unlock()
	v := openNativeView(t, server, viewQuery)
	time.Sleep(3 * launchWatchEvery)

	// Act
	h.Service.starts.Lock()
	h.Service.starting = ""
	h.Service.starts.Unlock()

	// Assert
	closed := v.waitForClose(t)
	if closed.Code != websocket.StatusNormalClosure || closed.Reason != "No terminal is running for this task." {
		t.Errorf("the view closed with %d %q, want it ended: No terminal is running", closed.Code, closed.Reason)
	}
}

// A task replaced while its view is open closes the view on the next tick, as
// ended: the board opens the task's new session by itself.
func TestANativeViewClosesWhenItsTaskIsReplaced(t *testing.T) {
	h, server := nativeBoard(t, "direct")
	hostTask(t, h)
	h.terminalTick = 10 * time.Millisecond
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.SpawnGen = "g2"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}

	closed := v.waitForClose(t)
	if closed.Code != websocket.StatusNormalClosure || closed.Reason != "This task restarted or was replaced. Select its current session." {
		t.Errorf("the view closed with %d %q, want it ended with the replaced task's reason", closed.Code, closed.Reason)
	}
}

// A view of a task whose gate owns it stays open and live: it is told typing
// is held, and what it sends is dropped with nothing typed, a key or input
// xterm makes by itself, such as a focus report or a reply to a query. Until
// 22 October 2026 the first of them closed the view, so a goblin a gate owned
// showed only Reconnect as its panel opened (#1304).
func TestANativeViewUnderAGateStaysOpenAndTypesNothing(t *testing.T) {
	// Arrange
	h, server := nativeBoard(t, "no-mistakes")
	gitFixture(t, taskWorktree(t, h))
	h.Service.Options.Gate = fakeProgress{value: pipeline.Progress{Status: "running"}}
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	// Act: a focus report, a reply to a device attributes query, and a key.
	for _, input := range []string{"\x1b[I", "\x1b[?62;22c", "typed under the gate\r"} {
		v.send(t, websocket.MessageBinary, input)
	}

	// Assert: the relay answers a ping only after its loop has handled the
	// input before it, so the pong proves the view stayed open through it.
	v.waitFor(t, `{"type":"held","reason":"pipeline retains custody"}`)
	ping, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := v.conn.Ping(ping); err != nil {
		t.Fatalf("the view closed under the gate: %v", err)
	}
	if typed := terminal.exit(t); len(typed) != 0 {
		t.Errorf("the terminal received %q under the gate, want nothing", typed)
	}
}

// A new no-mistakes task's worktree starts on a detached HEAD. What he types
// into its terminal reaches it once the gate proves no run of its own works
// there and HEAD has not moved since the worktree was made; a worktree a gate
// run works in, one whose gate records cannot be read and one whose HEAD has
// moved stay held, the view open and told why (#1987).
func TestTypingIntoANewTasksDetachedWorktreeReachesItsTerminalOnlyOnceProvedFresh(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is not installed")
	}
	for _, test := range []struct{ name, held string }{
		{name: "a new task"},
		{name: "a gate run works in it", held: `{"type":"held","reason":"` + pipeline.ErrCustodyHeld.Error() + `"}`},
		{name: "its gate records cannot be read", held: `{"type":"held","reason":"HEAD is detached at `},
		{name: "its HEAD moved", held: `{"type":"held","reason":"HEAD is detached at `},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			h, server := nativeBoard(t, "no-mistakes")
			worktree := taskWorktree(t, h)
			git := func(dir string, args ...string) {
				t.Helper()
				if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			git(gitFixture(t), "worktree", "add", "-q", "--detach", worktree, "HEAD")
			if test.name == "its HEAD moved" {
				git(worktree, "switch", "-q", "--create", "feat/previous")
				git(worktree, "switch", "-q", "--detach")
			}
			root := t.TempDir()
			database := filepath.Join(root, "state.sqlite")
			runs := "CREATE TABLE runs(id TEXT, repo_id TEXT, worktree_dir TEXT);"
			if test.name == "a gate run works in it" {
				runs += "INSERT INTO runs VALUES('run-one','repo-one','" + strings.ReplaceAll(worktree, "'", "''") + "');"
			}
			if test.name == "its gate records cannot be read" {
				if err := os.WriteFile(database, []byte("not a database"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if out, err := exec.Command("sqlite3", database, runs).CombinedOutput(); err != nil {
				t.Fatalf("disposable gate records: %v\n%s", err, out)
			}
			h.Service.Options.Gate = pipeline.Reader{Root: root, Commands: pipelinetest.FixtureCommands{Runner: execx.OSRunner{}}}
			terminal := hostTask(t, h)
			v := openNativeView(t, server, viewQuery)
			v.waitFor(t, "program ready")

			// Act
			v.send(t, websocket.MessageBinary, "typed into a new task\r")

			// Assert
			if test.held == "" {
				if typed := terminal.waitForLines(t, 1); len(typed) != 1 || typed[0] != "typed into a new task" {
					t.Fatalf("the terminal received %q, want the line he typed", typed)
				}
				return
			}
			v.waitFor(t, test.held)
			ping, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if err := v.conn.Ping(ping); err != nil {
				t.Fatalf("the view closed while typing was held: %v", err)
			}
			if typed := terminal.exit(t); len(typed) != 0 {
				t.Errorf("the terminal received %q while typing was held, want nothing", typed)
			}
		})
	}
}

// Custody is checked again on every tick: a gate that takes a task over after
// its view opened holds its typing, and one that lets it go frees it, and the
// view is told each time while it stays open.
func TestANativeViewIsToldOfAGateTakingOverAndLettingGoOnItsTick(t *testing.T) {
	// Arrange
	h, server := nativeBoard(t, "no-mistakes")
	gitFixture(t, taskWorktree(t, h))
	gate := &takingGate{}
	h.Service.Options.Gate = gate
	h.terminalTick = 10 * time.Millisecond
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "before\r")
	terminal.waitForLines(t, 1)
	ping, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// Act: a key while the gate owns the task, handled before it lets go.
	gate.taken.Store(true)
	v.waitFor(t, `{"type":"held","reason":"pipeline owns this task"}`)
	v.send(t, websocket.MessageBinary, "after\r")
	if err := v.conn.Ping(ping); err != nil {
		t.Fatalf("the view closed under the gate: %v", err)
	}
	gate.taken.Store(false)
	// The view was told the hold cleared when it first opened, so the wait reads
	// the screen after the refusal, which is this clearance and not that one.
	v.waitForAfter(t, `{"type":"held","reason":"pipeline owns this task"}`, `{"type":"held","reason":""}`)
	v.send(t, websocket.MessageBinary, "again\r")

	// Assert
	terminal.waitForLines(t, 2)
	if typed := terminal.exit(t); !reflect.DeepEqual(typed, []string{"before", "again"}) {
		t.Errorf("the terminal received %q, want the lines typed before and after the gate", typed)
	}
}

// A resize is a control action, so a view of a task whose gate owns it cannot
// resize the terminal; the resize is dropped, and the first one after custody
// ends applies.
func TestANativeTerminalHoldsItsSizeWhileAGateOwnsTheTask(t *testing.T) {
	h, server := nativeBoard(t, "no-mistakes")
	gitFixture(t, taskWorktree(t, h))
	gate := &takingGate{}
	gate.taken.Store(true)
	h.Service.Options.Gate = gate
	h.terminalTick = 10 * time.Millisecond
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	v.send(t, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)
	// The relay answers a ping only after its loop has handled the resize, so the pong proves it arrived under custody.
	ping, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := v.conn.Ping(ping); err != nil {
		t.Fatalf("pinging the view: %v", err)
	}
	gate.taken.Store(false)
	// The first allowance is kept before the next check starts.
	for deadline := time.Now().Add(time.Minute); gate.allowed.Load() < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no tick checked custody after the gate released the task")
		}
	}
	v.send(t, websocket.MessageBinary, "size\r")
	v.waitFor(t, "size 80x24")

	v.send(t, websocket.MessageText, `{"type":"resize","cols":100,"rows":30}`)
	v.waitForSize(t, "100x30")
}

// takingGate has no run for the branch until taken is set, and then owns the
// task, counting each custody check it refused and each it allowed.
type takingGate struct {
	taken   atomic.Bool
	refused atomic.Int32
	allowed atomic.Int32
}

func (g *takingGate) Progress(context.Context, string, string) (pipeline.Progress, error) {
	return pipeline.Progress{}, pipeline.ErrNoProgress
}

func (*takingGate) CanTypeFreshDetached(context.Context, string) error { return errNotProvedFresh }

func (g *takingGate) CanSteer(context.Context, string, string, string) error {
	if g.taken.Load() {
		g.refused.Add(1)
		return errors.New("pipeline owns this task")
	}
	g.allowed.Add(1)
	return nil
}

// A reason too long for a close frame is cut on a character boundary, since
// a close frame refused for its length would reach the view with no reason.
func TestACloseReasonFitsACloseFrame(t *testing.T) {
	for _, reason := range []string{"pipeline retains custody", strings.Repeat("é", 100)} {
		fitted := closeReason(reason)

		if len(fitted) > 123 || !utf8.ValidString(fitted) || (len(reason) <= 123 && fitted != reason) {
			t.Errorf("closeReason(%d bytes) = %d bytes %q, want the reason itself or a valid cut of at most 123", len(reason), len(fitted), fitted)
		}
	}
}

// blockingGate answers custody only when the test lets it, and says when the
// first check has returned, so a test can prove that check was still running
// when the view's output arrived rather than having timed out first.
type blockingGate struct {
	entered      chan struct{}
	release      chan struct{}
	returned     chan struct{}
	enteredOnce  sync.Once
	releaseOnce  sync.Once
	returnedOnce sync.Once
}

// newBlockingGate is a gate nothing has asked yet.
func newBlockingGate() *blockingGate {
	return &blockingGate{entered: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{})}
}

// free releases the blocked check, and is safe to call more than once, so a
// failing test still lets its probe go.
func (g *blockingGate) free() { g.releaseOnce.Do(func() { close(g.release) }) }

func (g *blockingGate) Progress(context.Context, string, string) (pipeline.Progress, error) {
	return pipeline.Progress{}, pipeline.ErrNoProgress
}

func (*blockingGate) CanTypeFreshDetached(context.Context, string) error { return errNotProvedFresh }

func (g *blockingGate) CanSteer(ctx context.Context, _, _, _ string) error {
	g.enteredOnce.Do(func() { close(g.entered) })
	defer g.returnedOnce.Do(func() { close(g.returned) })
	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// A custody check the gate answers slowly keeps nothing from the view: its
// history and the program's output arrive while that first check is still
// running, the view opens readable, and nothing is typed or submitted until a
// clear answer arrives. The test proves the check was still pending when the
// output arrived, so a view that only opens once the check answers, or after
// its own budget expires, fails here rather than passing late.
func TestANativeTerminalShowsItsOutputWhileCustodyIsStillPending(t *testing.T) {
	h, server := nativeBoard(t, "no-mistakes")
	gitFixture(t, taskWorktree(t, h))
	gate := newBlockingGate()
	t.Cleanup(gate.free)
	h.Service.Options.Gate = gate
	h.terminalTick = 50 * time.Millisecond
	hostTask(t, h)

	// Act: the view opens while the check is blocked.
	v := openNativeView(t, server, viewQuery)

	// Assert: the check started, and the program's output reached the view
	// while it was still running rather than after it gave up.
	select {
	case <-gate.entered:
	case <-time.After(time.Minute):
		t.Fatal("the custody check never started")
	}
	v.waitFor(t, "program ready")
	select {
	case <-gate.returned:
		t.Fatal("the output arrived only after the custody check returned")
	default:
	}
	select {
	case <-v.closed:
		t.Fatal("the view closed while custody was still pending")
	default:
	}

	// Act: typing and a submission while the answer is pending.
	v.send(t, websocket.MessageBinary, "leak\r")
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"while-pending"}`)
	time.Sleep(300 * time.Millisecond)

	// Assert: neither the text nor the submission reached the terminal.
	if v.shows("leak") {
		t.Fatal("raw input reached the terminal before custody was answered")
	}
	if v.shows("submission while-pending") {
		t.Fatal("a submission was delivered before custody was answered")
	}

	// Act: the gate answers clear. Nothing is announced, because a view that
	// opened on the silent hold has no notice to take back.
	gate.free()

	// Assert: the text typed while the answer was pending waited for it rather
	// than being dropped, and is typed now that the branch is the goblin's.
	v.waitFor(t, "leak")
	// Assert: once clear, typing reaches the terminal.
	v.send(t, websocket.MessageBinary, "after\r")
	v.waitFor(t, "after")
}

// stoppingGate refses with custody on the first ask and lets the task's
// generation go on the second, so a view's identity revocation can be proved.
type stoppingGate struct {
	asks    atomic.Int32
	refused atomic.Int32
}

func (g *stoppingGate) Progress(context.Context, string, string) (pipeline.Progress, error) {
	return pipeline.Progress{}, pipeline.ErrNoProgress
}

func (*stoppingGate) CanTypeFreshDetached(context.Context, string) error { return errNotProvedFresh }

func (g *stoppingGate) CanSteer(context.Context, string, string, string) error {
	if g.asks.Add(1) == 1 {
		g.refused.Add(1)
		return errors.New("pipeline owns this task")
	}
	return nil
}

// The second result of a custody check means the session the view names is
// gone, so the view closes as it always did: a replaced generation does not
// leave a readable view over a session that no longer exists.
func TestANativeTerminalClosesWhenItsGenerationIsReplaced(t *testing.T) {
	h, server := nativeBoard(t, "no-mistakes")
	gitFixture(t, taskWorktree(t, h))
	gate := &stoppingGate{}
	h.Service.Options.Gate = gate
	h.terminalTick = 50 * time.Millisecond
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")

	// Act: the task is replaced under the open view.
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.SpawnGen = "g2"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	closed := v.waitForClose(t)

	// Assert: it closed with the replaced-session reason, not a hold.
	if !strings.Contains(closed.Reason, "restarted or was replaced") {
		t.Fatalf("the view closed with %q, want the replaced session named", closed.Reason)
	}
}

// Claude Code 2.1.331 leaves a hint to resend his message in its empty prompt
// line once a turn ends on an API error, which is nothing anyone typed: the
// view is told the line holds no words, so Modern Chat types his next message
// into it and submits it, where it held the message as one that would join
// words never sent and had him switch to the classic view to type (#2862).
func TestANativeViewTypesIntoAPromptLineShowingClaudesResendHint(t *testing.T) {
	// Arrange: a goblin whose turn ended on an API error.
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	terminal := hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\r")
	v.send(t, websocket.MessageBinary, "api error\r")
	v.waitFor(t, "Resend your message to try again")

	// Assert: the line reads as holding nothing.
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions","status":{"gauge":"1% until auto-compact"}}`)

	// Act: Modern Chat types his message into the terminal and submits it.
	v.send(t, websocket.MessageText, `{"type":"submit","submission":"next"}`)
	v.send(t, websocket.MessageBinary, "carry on from where you stopped\r")

	// Assert
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":true,"submission":"next",`)
	if lines := terminal.waitForLines(t, 1); !slices.Equal(lines, []string{"carry on from where you stopped"}) {
		t.Fatalf("the harness took %q, want his message alone", lines)
	}
}

// A view is told when its harness's prompt line holds words never sent, as he
// types them in the terminal itself, which anything typed now would join, and
// told again once the line is empty, so the board's box holds a message
// rather than typing it onto them (the Overlord, 2026-10-28: "it's sending and
// appending messages together that were sent previously").
func TestANativeViewIsToldWhileItsPromptLineHoldsUnsentWords(t *testing.T) {
	// Arrange
	h, server := nativeBoard(t, "direct")
	meta, err := state.ReadTaskMeta(h.Service.Store.Home.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	meta.Harness = "claude"
	if err := state.WriteTaskMeta(h.Service.Store.Home.State, meta); err != nil {
		t.Fatal(err)
	}
	hostTask(t, h)
	v := openNativeView(t, server, viewQuery)
	v.waitFor(t, "program ready")
	v.send(t, websocket.MessageBinary, "harness\r")
	empty := `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions"}`
	v.waitFor(t, empty)

	// Act
	v.send(t, websocket.MessageBinary, "draft half a thought\r")

	// Assert
	v.waitFor(t, `{"type":"screen","asking":false,"open":false,"working":false,"submission":"his","mode":"bypass permissions","draft":true}`)

	// Act: the line is empty again.
	v.send(t, websocket.MessageBinary, "harness\r")

	// Assert
	v.waitFor(t, empty)
}
