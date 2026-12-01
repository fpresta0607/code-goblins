package host

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/fpresta0607/code-goblins/internal/priority/prioritytest"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/vtscreen"
)

// The test binary plays every part. As the command in a terminal it answers
// typed lines ("echo-child") or just waits ("sleep-child"), and as the command
// of a stream session it answers JSON lines ("stream-child") or plays a
// recorded Claude Code session back ("stream-replay"); with hostRole set it is
// the host itself, or a launcher that starts a host and exits.
const hostRole = "HOST_TEST_ROLE"

// hostClassAtStart names the file a host of this test binary writes the
// priority class it was started at to, before any of its own code runs.
const hostClassAtStart = "HOST_TEST_CLASS_AT_START"

func TestMain(m *testing.M) {
	switch {
	case len(os.Args) > 3 && os.Args[1] == "fleet-owner":
		fleetOwner(os.Args[2], os.Args[3])
	case len(os.Args) > 2 && os.Args[1] == "fleet-harness":
		fleetHarness(os.Args[2])
	case len(os.Args) > 2 && os.Args[1] == "fleet-gate-daemon":
		fleetGateDaemon(os.Args[2])
	case len(os.Args) > 3 && os.Args[1] == "fleet-child":
		fleetChild(os.Args[2], os.Args[3])
	case len(os.Args) > 1 && os.Args[1] == "echo-child":
		echoChild()
	case len(os.Args) > 1 && os.Args[1] == "sleep-child":
		time.Sleep(time.Minute)
	case len(os.Args) > 1 && os.Args[1] == "stream-child":
		streamChild()
	case len(os.Args) > 2 && os.Args[1] == "stream-replay":
		streamReplay(os.Args[2])
	case len(os.Args) > 3 && os.Args[1] == "launch-host":
		launchFromTerminal(os.Args[2], os.Args[3])
	case len(os.Args) > 2 && os.Args[1] == "start-child":
		startFromTerminal(os.Args[2])
	case len(os.Args) > 3 && os.Args[1] == "launch-when-told":
		launchWhenTold(os.Args[2], os.Args[3])
	case os.Getenv(hostRole) == "host":
		if report := os.Getenv(hostClassAtStart); report != "" {
			class, err := windows.GetPriorityClass(windows.CurrentProcess())
			if err != nil || os.WriteFile(report, fmt.Appendf(nil, "%#x", class), 0o600) != nil {
				os.Exit(1)
			}
		}
		if err := RunArgs(os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case os.Getenv(hostRole) == "launch":
		launcher()
	default:
		os.Exit(m.Run())
	}
}

// echoChild answers one typed line at a time: the terminal its host says it
// runs in, its terminal's size, a grandchild it starts, an exit code, a flood
// of output before an exit code, a spill of output it keeps running after,
// two seconds of streamed lines, its screen as it reads it itself, a Ctrl-C,
// a file it waits for while it reads nothing, ending every other process
// attached to its console, or the line itself.
func echoChild() {
	// A Ctrl-C typed to the terminal is reported, not obeyed.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	fmt.Println("ready")
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		switch {
		case strings.HasPrefix(line, "screen "):
			// Written to a file, so the screen stays as it was read.
			rows, err := ownScreen()
			if err != nil {
				fmt.Println("screen error", err)
				continue
			}
			data, _ := json.Marshal(rows)
			path := strings.TrimPrefix(line, "screen ")
			if os.WriteFile(path+".part", data, 0o600) == nil {
				_ = os.Rename(path+".part", path)
			}
		case line == "wait-ctrl-c":
			// Waiting here rather than on input, which a Ctrl-C would end.
			fmt.Println("waiting for a ctrl-c")
			select {
			case <-interrupts:
				fmt.Println("interrupted")
			case <-time.After(time.Minute):
				fmt.Println("no interrupt")
			}
		case strings.HasPrefix(line, "wait-file "):
			// Reading nothing meanwhile, as a busy program does.
			fmt.Println("waiting for the file")
			for {
				if _, err := os.Stat(strings.TrimPrefix(line, "wait-file ")); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			fmt.Println("the file is there")
		case line == "end-waker":
			// The console's input waker is the one other process attached.
			ended := 0
			for _, pid := range consoleProcessIDs() {
				if int(pid) == os.Getpid() {
					continue
				}
				if process, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid); err == nil {
					if windows.TerminateProcess(process, 1) == nil {
						_, _ = windows.WaitForSingleObject(process, 60000)
						ended++
					}
					_ = windows.CloseHandle(process)
				}
			}
			fmt.Println("ended", ended, "other process")
		case line == "host-id":
			fmt.Println("host-id", os.Getenv(IDVariable))
		case line == "host-proof":
			sum := sha256.Sum256([]byte(os.Getenv(ProofVariable)))
			fmt.Println("host-proof", hex.EncodeToString(sum[:]))
		case line == "size":
			var info windows.ConsoleScreenBufferInfo
			if err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info); err != nil {
				fmt.Println("size error", err)
				continue
			}
			fmt.Printf("size %dx%d\n", info.Window.Right-info.Window.Left+1, info.Window.Bottom-info.Window.Top+1)
		case line == "measure":
			// How long the console takes to say where its cursor is, which
			// after a resize it asks its terminal.
			start := time.Now()
			var info windows.ConsoleScreenBufferInfo
			err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info)
			fmt.Printf("measured %d us at %dx%d %v\n", time.Since(start).Microseconds(), info.Window.Right-info.Window.Left+1, info.Window.Bottom-info.Window.Top+1, err)
		case strings.HasPrefix(line, "ask "):
			// A query as a program asks its terminal, and the answer it
			// reads back.
			query, end := queries[strings.TrimPrefix(line, "ask ")].query, queries[strings.TrimPrefix(line, "ask ")].end
			fmt.Printf("answered %q\n", ask(query, end))
		case line == "trim-flood":
			// A header at the top, then more output below it than a host
			// replays, drawn in place so the header is never drawn again.
			fmt.Print("\x1b[H\x1b[2JHEADER")
			filler := strings.Repeat("f", 70)
			for i := 0; i < 70000; i++ {
				fmt.Printf("\x1b[%d;1H%06d %s", 2+i%23, i, filler)
			}
			// On the last row, with no new line, which would scroll.
			fmt.Print("\x1b[25;1Hflooded")
		case line == "spawn":
			grandchild := exec.Command(os.Args[0], "sleep-child")
			// Detached from the console, like a dev server a harness leaves
			// running: closing the console does not end it, only the job does.
			grandchild.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
			if err := grandchild.Start(); err != nil {
				fmt.Println("spawn error", err)
				continue
			}
			fmt.Printf("grandchild %d\n", grandchild.Process.Pid)
		case strings.HasPrefix(line, "flood "):
			code, _ := strconv.Atoi(strings.TrimPrefix(line, "flood "))
			for i := 0; i < 2000; i++ {
				fmt.Println(strings.Repeat("f", 100))
			}
			fmt.Println("last words")
			os.Exit(code)
		case line == "stream":
			// Numbered lines for two seconds, as a busy program prints.
			// stall-accepted: a stall that ends the stream early still leaves the first lines a test waits for.
			for i, until := 0, time.Now().Add(2*time.Second); i <= 10 || time.Now().Before(until); i++ {
				fmt.Printf("line %06d %s\n", i, strings.Repeat("s", 60))
				time.Sleep(time.Millisecond)
			}
			fmt.Println("streamed")
		case line == "spill":
			for i := 0; i < 2000; i++ {
				fmt.Println(strings.Repeat("s", 100))
			}
			fmt.Println("spilled")
		case strings.HasPrefix(line, "exit "):
			code, _ := strconv.Atoi(strings.TrimPrefix(line, "exit "))
			os.Exit(code)
		default:
			fmt.Println("got", line)
		}
	}
}

// queries are what echo-child asks its terminal for "ask": each query and the
// byte its answer ends with.
var queries = map[string]struct {
	query string
	end   byte
}{
	// A cursor move first, so the answer says where the move left it.
	"cursor": {"\x1b[5;7H\x1b[6n", 'R'},
	// The kitty keyboard query, with the device attributes after it as
	// the answer every terminal gives, so a program learns at once that
	// the first is not supported.
	"keyboard": {"\x1b[?u\x1b[c", 'c'},
}

// ask writes query to this process's console, reads its terminal's answer
// as typed input up to and with end, and returns it.
func ask(query string, end byte) string {
	in := windows.Handle(os.Stdin.Fd())
	var mode uint32
	_ = windows.GetConsoleMode(in, &mode)
	_ = windows.SetConsoleMode(in, windows.ENABLE_VIRTUAL_TERMINAL_INPUT)
	defer windows.SetConsoleMode(in, mode)
	fmt.Print(query)
	var answer []byte
	one := make([]byte, 1)
	for len(answer) == 0 || answer[len(answer)-1] != end {
		if _, err := os.Stdin.Read(one); err != nil {
			return fmt.Sprintf("%s then %v", answer, err)
		}
		answer = append(answer, one[0])
	}
	return string(answer)
}

// launcher starts a host for the state directory and terminal id it is given,
// prints the host's pid, and exits.
func launcher() {
	record, err := Launch(os.Args[1], []string{os.Args[0]}, hostEnvironment(), Spec{ID: os.Args[2], Args: []string{os.Args[0], "echo-child"}, Cols: 80, Rows: 25})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(record.HostPID)
}

func hostEnvironment() []string {
	env := []string{hostRole + "=host"}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, hostRole+"=") {
			env = append(env, entry)
		}
	}
	return env
}

// launch starts a host running echo-child for the test and ends it, by pid,
// when the test does.
func launch(t *testing.T) (string, Record) {
	t.Helper()
	stateDir := t.TempDir()
	record, err := Launch(stateDir, []string{os.Args[0]}, hostEnvironment(), Spec{ID: "g1", Args: []string{os.Args[0], "echo-child"}, Cols: 80, Rows: 25})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	pin(t, record.HostPID)
	t.Cleanup(func() { end(record.HostPID) })
	// Every check of the terminal's process leans on this pid, and a pid
	// that names nothing reads as ended.
	if record.ChildPID == record.HostPID || !running(record.ChildPID) {
		t.Fatalf("record %+v does not name a running terminal process", record)
	}
	pin(t, record.ChildPID)
	return stateDir, record
}

// pin keeps pid the pid of the process it names now until the test ends.
// Windows hands an ended process's pid to a later one once no handle to the
// ended one is left, and every check here is by pid: unpinned, a later process
// under a host's pid would read as the host still running, and end would stop
// it.
func pin(t *testing.T, pid int) {
	t.Helper()
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatalf("pin pid %d: %v", pid, err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(handle) })
}

// end stops a process this test started, by its pid.
func end(pid int) {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(handle)
	_ = windows.TerminateProcess(handle, 1)
	_, _ = windows.WaitForSingleObject(handle, 60000)
}

// running reports whether pid is a process that has not ended.
func running(pid int) bool {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	event, _ := windows.WaitForSingleObject(handle, 0)
	return event == uint32(windows.WAIT_TIMEOUT)
}

// exited reports whether pid has ended within thirty seconds.
func exited(pid int) bool {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(handle)
	event, _ := windows.WaitForSingleObject(handle, 30000)
	return event == windows.WAIT_OBJECT_0
}

// viewer is a client and everything its terminal has shown it, with each
// size it was told marked "[size CxR]" at its place.
type viewer struct {
	*Client
	screen bytes.Buffer
	exit   *Event
}

func connect(t *testing.T, record Record) *viewer {
	t.Helper()
	client, err := Dial(record)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &viewer{Client: client}
}

// view connects a viewer that asks for sizes.
func view(t *testing.T, record Record) *viewer {
	t.Helper()
	client, err := View(record)
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &viewer{Client: client}
}

// show adds an event to what the viewer was shown.
func (v *viewer) show(event Event) {
	if event.Cols > 0 {
		fmt.Fprintf(&v.screen, "[size %dx%d]", event.Cols, event.Rows)
	}
	v.screen.Write(event.Output)
	if event.Exited {
		v.exit = &event
	}
}

// waitFor reads events until the screen matches pattern, and returns the
// match. It fails after a minute even while no event arrives.
func (v *viewer) waitFor(t *testing.T, pattern string) []string {
	t.Helper()
	expression := regexp.MustCompile(pattern)
	_ = v.pipe.SetReadDeadline(time.Now().Add(time.Minute))
	defer v.pipe.SetReadDeadline(time.Time{})
	for {
		if match := expression.FindStringSubmatch(v.screen.String()); match != nil {
			return match
		}
		if v.exit != nil {
			break
		}
		event, err := v.Next()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			break
		}
		if err != nil {
			t.Fatalf("Next: %v, while waiting for %q on:\n%q", err, pattern, v.screen.String())
		}
		v.show(event)
	}
	t.Fatalf("no %q on the screen:\n%q", pattern, v.screen.String())
	return nil
}

// waitForExit reads events until the terminal ends and returns its code.
func (v *viewer) waitForExit(t *testing.T) uint32 {
	t.Helper()
	for v.exit == nil {
		event, err := v.Next()
		if err != nil {
			t.Fatalf("Next: %v, while waiting for the terminal to end", err)
		}
		v.show(event)
	}
	return v.exit.Code
}

func typeLine(t *testing.T, v *viewer, line string) {
	t.Helper()
	if err := v.Input([]byte(line + "\r")); err != nil {
		t.Fatalf("Input %q: %v", line, err)
	}
}

// askForSize types "size" into the terminal every 200 ms until the returned
// stop is called. ConPTY applies a resize on its own thread, so the program
// can still read the old size just after one.
func askForSize(v *viewer) (stop func()) {
	stopped, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for v.Input([]byte("size\r")) == nil {
			select {
			case <-stopped:
				return
			case <-ticker.C:
			}
		}
	}()
	return func() {
		close(stopped)
		<-ended
	}
}

// The program in a terminal learns from its host which terminal it runs in,
// even when the host was launched from another host's terminal.
func TestTheTerminalKnowsWhichTerminalItIs(t *testing.T) {
	t.Setenv(IDVariable, "outer")
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	typeLine(t, v, "host-id")

	v.waitFor(t, "host-id g1")
}

// The terminal carries a proof value of its own, which its host's record
// proves by digest alone, even when the host was launched from another
// host's terminal; nothing else proves it.
func TestTheTerminalCarriesAProofOnlyItsHostsRecordProves(t *testing.T) {
	// Arrange
	t.Setenv(ProofVariable, "outer-proof")
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	// Act
	typeLine(t, v, "host-proof")

	// Assert
	v.waitFor(t, "host-proof "+record.ProofSum)
	if record.Proves("outer-proof") || record.Proves("") || (Record{}).Proves("outer-proof") {
		t.Errorf("record %+v proves another terminal's value, an empty one, or a record without a proof proves one", record)
	}
}

// A host's record goes when the host does, and what the terminal started may
// outlive both. The terminal's proofs still hold the digest of the value
// those processes carry, so they can be proven its own once the host has
// ended.
func TestTheTerminalsProofOutlastsItsHostsRecord(t *testing.T) {
	// Arrange
	stateDir, record := launch(t)

	// Act
	if err := Close(stateDir, record, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	_, recordErr := ReadRecord(stateDir, "g1")
	proofs, err := Proofs(stateDir, "g1")

	// Assert
	if !errors.Is(recordErr, os.ErrNotExist) {
		t.Fatalf("the ended host's record: %v, want it gone", recordErr)
	}
	if err != nil || !slices.Contains(proofs, record.ProofSum) {
		t.Fatalf("proofs after the host ended = %v, %v; want the digest %s its terminal carried", proofs, err, record.ProofSum)
	}
}

// The record names when the terminal's program was created, which tells the
// program from a later process that Windows gives its pid.
func TestTheRecordNamesWhenTheTerminalsProgramStarted(t *testing.T) {
	// Arrange
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	// Act
	started, ok := proc.StartTime(record.ChildPID)

	// Assert
	if !ok || record.ChildStart.IsZero() || !record.ChildStart.Equal(started) {
		t.Errorf("record names the program's start %v, want %v (found %t)", record.ChildStart, started, ok)
	}
}

// A viewer types into the terminal the host runs and sees its output.
func TestAViewerTypesIntoTheTerminalAndSeesItsOutput(t *testing.T) {
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	typeLine(t, v, "hello goblin")

	v.waitFor(t, "got hello goblin")
}

// A viewer's resize reaches the terminal.
func TestAViewerResizesTheTerminal(t *testing.T) {
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	if err := v.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	stop := askForSize(v)
	defer stop()

	v.waitFor(t, "size 100x30")
}

// A resize never stalls the program in the terminal. After each one the
// console server asks the terminal where its cursor is, the next time the
// program needs it, and waits up to 500 ms for the answer, which the host
// gives at once from its screen and no viewer ever sees.
func TestAResizeNeverStallsTheProgram(t *testing.T) {
	_, record := launch(t)
	v := view(t, record)
	v.waitFor(t, "ready")

	var slowest time.Duration
	for _, size := range [][2]int{{100, 30}, {90, 30}, {90, 20}, {120, 40}} {
		if err := v.Resize(size[0], size[1]); err != nil {
			t.Fatalf("Resize: %v", err)
		}
		// The console takes a resize on a thread of its own, so the program
		// is asked until it reads the new size.
		at := fmt.Sprintf("%dx%d", size[0], size[1])
		for read := ""; read != at; {
			typeLine(t, v, "measure")
			match := v.waitFor(t, `measured (\d+) us at (\d+x\d+) <nil>`)
			micros, _ := strconv.Atoi(match[1])
			slowest = max(slowest, time.Duration(micros)*time.Microsecond)
			read = match[2]
			v.screen.Reset()
		}
	}

	t.Logf("the slowest console call after a resize took %v", slowest)
	if slowest > 100*time.Millisecond {
		t.Fatalf("a console call after a resize took %v, want it unstalled", slowest)
	}
}

// What the program asks its terminal is answered by the host, as a terminal
// answers it, and kept from every viewer, which would otherwise type an
// answer of its own into the program, once for each viewer open and again
// for each one that replays the terminal later.
func TestTheHostAnswersTheProgramsQueriesAndKeepsThemFromViewers(t *testing.T) {
	for name, test := range map[string]struct {
		answer string
		kept   []string
	}{
		"cursor":   {"\x1b[5;7R", []string{"\x1b[6n"}},
		"keyboard": {"\x1b[?1;2c", []string{"\x1b[?u", "\x1b[c"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, record := launch(t)
			v := view(t, record)
			v.waitFor(t, "ready")

			typeLine(t, v, "ask "+name)
			match := v.waitFor(t, `answered "(.*)"`)
			late := replay(t, record)

			if answer, err := strconv.Unquote(`"` + match[1] + `"`); err != nil || answer != test.answer {
				t.Errorf("the program read %q (%v), want %q", answer, err, test.answer)
			}
			for _, seen := range []string{v.screen.String(), late} {
				for _, query := range test.kept {
					if strings.Contains(seen, query) {
						t.Errorf("a viewer was shown the query %q:\n%q", query, seen)
					}
				}
			}
		})
	}
}

// A viewer that connects once the host has trimmed its history shows the
// whole screen, though what is left of the history never draws all of it:
// the replay ends with the host's repaint.
func TestAViewerThatConnectsAfterTheHistoryIsTrimmedShowsTheWholeScreen(t *testing.T) {
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")
	typeLine(t, v, "trim-flood")
	var history string
	for deadline := time.Now().Add(60 * time.Second); !strings.Contains(history, "flooded"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the flood never reached the host's history")
		}
		history = replay(t, record)
	}
	screen, err := vtscreen.New(80, 25)
	if err != nil {
		t.Fatal(err)
	}

	screen.Write([]byte(history))

	if rows := screen.Rows(); !strings.HasPrefix(rows[0], "HEADER") || !strings.HasPrefix(rows[24], "flooded") {
		t.Fatalf("a viewer replaying the trimmed history shows %q, want the header on top and the last line at the bottom", rows)
	}
}

// A viewer that connects later first sees everything the terminal showed.
func TestALateViewerSeesTheTerminalsHistory(t *testing.T) {
	_, record := launch(t)
	first := connect(t, record)
	first.waitFor(t, "ready")
	typeLine(t, first, "before you came")
	first.waitFor(t, "got before you came")

	late := connect(t, record)
	history, err := late.Next()

	if err != nil || !strings.Contains(string(history.Output), "got before you came") {
		t.Fatalf("the late viewer's first event = %q, %v; want the history", history.Output, err)
	}
}

// Every viewer that asked for sizes is told each resize at its place in the
// output, whichever viewer made it and the one that made it too, so each
// draws the output before it at the old size and the output after it at the
// new one. A viewer that did not ask is sent no size, which its Next would
// refuse as an unknown frame.
func TestEveryViewerIsToldEachResizeAtItsPlaceInTheOutput(t *testing.T) {
	_, record := launch(t)
	watching := view(t, record)
	resizing := view(t, record)
	plain := connect(t, record)
	watching.waitFor(t, `^\[size 80x25\][\s\S]*ready`)
	typeLine(t, watching, "size")
	watching.waitFor(t, `size 80x25\r`)

	if err := resizing.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	stop := askForSize(watching)
	defer stop()

	for _, v := range []*viewer{watching, resizing} {
		v.waitFor(t, `size 80x25\r[\s\S]*\[size 100x30\][\s\S]*size 100x30`)
	}
	plain.waitFor(t, "size 100x30")
}

// Resizes made narrow and wide from another client while the terminal
// prints continuously never stall its output or the host, reach a
// size-aware viewer in the order they were made, and leave the program
// reading the last size once they stop. ConPTY takes each resize on a thread
// of its own and reports no boundary in its output, so output right around a
// resize can still be drawn for the size before it; the full repaints the
// program makes at the last size are what a viewer is left showing.
func TestResizesDuringContinuousOutputArriveInOrder(t *testing.T) {
	_, record := launch(t)
	watching := view(t, record)
	watching.waitFor(t, "ready")
	resizer, err := Dial(record)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer resizer.Close()
	typeLine(t, watching, "stream")
	watching.waitFor(t, "line 000010")

	var sizes []string
	for i := range 20 {
		cols, rows := 120+i, 40
		if i%2 == 1 {
			cols, rows = 60+i, 20
		}
		if err := resizer.Resize(cols, rows); err != nil {
			t.Fatalf("Resize %dx%d: %v", cols, rows, err)
		}
		sizes = append(sizes, fmt.Sprintf("%dx%d", cols, rows))
		time.Sleep(50 * time.Millisecond)
	}

	last := sizes[len(sizes)-1]
	watching.waitFor(t, "streamed")
	watching.waitFor(t, regexp.QuoteMeta("[size "+last+"]"))
	// The first size is the one the history starts at.
	marks := regexp.MustCompile(`\[size (\d+x\d+)\]`).FindAllStringSubmatch(watching.screen.String(), -1)
	if len(marks) < 2 {
		t.Fatalf("the viewer was told sizes %v, want the resizes after the first", marks)
	}
	marks = marks[1:]
	next := 0
	for _, mark := range marks {
		for next < len(sizes) && sizes[next] != mark[1] {
			next++
		}
		if next == len(sizes) {
			t.Fatalf("the viewer was told sizes %v, not in the order %v they were made", marks, sizes)
		}
	}
	if len(marks) == 0 || marks[len(marks)-1][1] != last {
		t.Fatalf("the viewer was told sizes ending %v, want the last resize %s", marks[max(0, len(marks)-1):], last)
	}
	stop := askForSize(watching)
	defer stop()
	watching.waitFor(t, "size "+last+"\r")
}

// A viewer that connects later replays the history at the sizes it was
// written at, each at its place, and is told how much of what it receives
// is that history.
func TestALateViewerReplaysTheHistoryAtItsSizes(t *testing.T) {
	_, record := launch(t)
	first := connect(t, record)
	first.waitFor(t, "ready")
	typeLine(t, first, "before")
	first.waitFor(t, "got before")
	if err := first.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	typeLine(t, first, "after")
	first.waitFor(t, "got after")

	late := view(t, record)
	replayed := &viewer{}
	for output := 0; output < late.History(); {
		event, err := late.Next()
		if err != nil {
			t.Fatalf("Next: %v, after %d of %d history bytes", err, output, late.History())
		}
		replayed.show(event)
		output += len(event.Output)
	}

	if pattern := `^\[size 80x25\][\s\S]*got before[\s\S]*\[size 100x30\][\s\S]*got after`; !regexp.MustCompile(pattern).MatchString(replayed.screen.String()) {
		t.Errorf("the replay is %q, want it to match %q", replayed.screen.String(), pattern)
	}
}

// frame is one frame a scripted host sends.
type frame struct {
	kind    byte
	payload []byte
}

// scriptedHost serves one connection as a host that answers the handshake
// with answer, sends frames and closes the connection, and returns the record
// that names it and the hello the client said.
func scriptedHost(t *testing.T, answer hello, frames ...frame) (Record, <-chan hello) {
	t.Helper()
	name, err := pipeName()
	if err != nil {
		t.Fatal(err)
	}
	pipes, err := listen(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(pipes.waiting) })
	said := make(chan hello, 1)
	go func() {
		defer close(said)
		connection, err := pipes.accept()
		if err != nil {
			return
		}
		defer connection.Close()
		greeting, err := readHello(connection)
		if err != nil {
			return
		}
		said <- greeting
		if writeHello(connection, answer) != nil {
			return
		}
		for _, f := range frames {
			if writeFrame(connection, f.kind, f.payload) != nil {
				return
			}
		}
	}()
	return Record{ID: "old", Pipe: name, Token: "token", Version: Version, HostPID: os.Getpid()}, said
}

// A host from before sizes were told answers View as it answers any viewer,
// with its history as its first output, so View counts that output as the
// history and Next still returns it first, then the live output.
func TestAViewOfAHostThatTellsNoSizesCountsItsFirstOutputAsTheHistory(t *testing.T) {
	record, said := scriptedHost(t, hello{Version: Version}, frame{frameOutput, []byte("old history")}, frame{frameOutput, []byte("live")})

	client, err := View(record)
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	defer client.Close()

	if greeting := <-said; !greeting.Sizes {
		t.Errorf("View said %+v, want it to ask for sizes", greeting)
	}
	if client.IsToldSizes() {
		t.Error("the client expects sizes from a host that tells none")
	}
	if client.History() != len("old history") {
		t.Errorf("History = %d, want the first output's %d bytes", client.History(), len("old history"))
	}
	for _, want := range []string{"old history", "live"} {
		event, err := client.Next()
		if err != nil || string(event.Output) != want || event.Cols != 0 || event.Exited {
			t.Fatalf("Next = %+v, %v; want the output %q", event, err, want)
		}
	}
}

// A host from before sizes were told that ends the connection before the
// history it owes every viewer is refused by View rather than viewed with no
// history.
func TestAViewOfAHostThatSendsNoHistoryIsAnError(t *testing.T) {
	record, _ := scriptedHost(t, hello{Version: Version})

	client, err := View(record)

	if err == nil {
		_ = client.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "read the history") {
		t.Fatalf("View error = %v, want the missing history named", err)
	}
}

func TestAWatchRefusesAHostWithoutSubmissionEvidenceBeforeInput(t *testing.T) {
	for _, isToldSizes := range []bool{false, true} {
		t.Run(fmt.Sprint(isToldSizes), func(t *testing.T) {
			record, _ := scriptedHost(t, hello{Version: Version, Sizes: isToldSizes}, frame{frameOutput, []byte("history")})

			client, err := Watch(record)

			if err == nil {
				client.Close()
			}
			if !errors.Is(err, ErrNoTurnEvidence) {
				t.Fatalf("Watch = %v, want the old host refused before a viewer can submit input", err)
			}
		})
	}
}

// A size frame whose payload is not a width and a height is refused by Next
// rather than read as a size.
func TestAMalformedSizeFrameIsRefused(t *testing.T) {
	for name, payload := range map[string][]byte{
		"short": {0, 100, 0},
		"long":  {0, 100, 0, 30, 0},
		"empty": {},
	} {
		t.Run(name, func(t *testing.T) {
			record, _ := scriptedHost(t, hello{Version: Version, Sizes: true}, frame{frameSize, payload})
			client, err := View(record)
			if err != nil {
				t.Fatalf("View: %v", err)
			}
			defer client.Close()

			event, err := client.Next()

			if err == nil || !strings.Contains(err.Error(), "malformed size frame") {
				t.Fatalf("Next = %+v, %v; want the size frame refused", event, err)
			}
		})
	}
}

// A client that types and never reads reaches the terminal, even while the
// host has more history for it than the pipe holds.
func TestAClientThatNeverReadsStillTypesIntoTheTerminal(t *testing.T) {
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")
	typeLine(t, v, "spill")
	v.waitFor(t, "spilled")

	typist, err := Dial(record)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if err := typist.Input([]byte("typed without reading\r")); err != nil {
		t.Fatalf("Input: %v", err)
	}
	_ = typist.Close()

	v.waitFor(t, "got typed without reading")
}

// A viewer that falls behind while the terminal prints a burst, as a window
// busy repainting does, still receives all of it. It reads nothing until the
// host holds the whole burst, which a late viewer's replay shows.
func TestAViewerThatFallsBehindDuringABurstStillReceivesIt(t *testing.T) {
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	typeLine(t, v, "spill")
	for deadline := time.Now().Add(time.Minute); !strings.Contains(replay(t, record), "spilled"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the spill never reached the host's history")
		}
	}

	v.waitFor(t, "spilled")
}

// replay is the history the host sends a viewer that attaches now.
func replay(t *testing.T, record Record) string {
	t.Helper()
	client, err := Dial(record)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	event, err := client.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	return string(event.Output)
}

// A host outlives the process that launched it.
func TestTheHostOutlivesItsLauncher(t *testing.T) {
	stateDir := t.TempDir()
	launcherProcess := exec.Command(os.Args[0], stateDir, "g1")
	launcherProcess.Env = append(os.Environ(), hostRole+"=launch")

	output, err := launcherProcess.Output()

	if err != nil {
		t.Fatalf("the launcher failed: %v", err)
	}
	hostPID, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		t.Fatalf("the launcher printed %q, want the host's pid", output)
	}
	pin(t, hostPID)
	t.Cleanup(func() { end(hostPID) })
	record, err := ReadRecord(stateDir, "g1")
	if err != nil || record.HostPID != hostPID {
		t.Fatalf("ReadRecord = %+v, %v; want the launched host", record, err)
	}
	v := connect(t, record)
	v.waitFor(t, "ready")
	typeLine(t, v, "still here")
	v.waitFor(t, "got still here")
}

// A host refuses a client with the wrong token or protocol version.
func TestTheHostRefusesAWrongTokenOrVersion(t *testing.T) {
	_, record := launch(t)
	for name, c := range map[string]struct {
		version int
		token   string
		want    string
	}{
		"a wrong token":   {Version, strings.Repeat("0", len(record.Token)), "token does not match"},
		"another version": {Version + 1, record.Token, "protocol"},
	} {
		client, _, err := dial(record, hello{Version: c.version, Token: c.token})
		if err == nil {
			_ = client.Close()
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: dial error = %v, want %q", name, err, c.want)
		}
	}
}

// Closing the terminal ends it and everything it started, tells the viewer,
// and the host leaves no process and no record behind.
func TestClosingTheTerminalLeavesNoProcess(t *testing.T) {
	stateDir, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")
	typeLine(t, v, "spawn")
	grandchild, err := strconv.Atoi(v.waitFor(t, `grandchild (\d+)`)[1])
	if err != nil {
		t.Fatal(err)
	}
	pin(t, grandchild)

	if err := v.CloseTerminal(); err != nil {
		t.Fatalf("CloseTerminal: %v", err)
	}

	v.waitForExit(t)
	for _, pid := range []int{record.ChildPID, grandchild, record.HostPID} {
		if !exited(pid) {
			t.Errorf("pid %d is still running after the terminal closed", pid)
		}
	}
	if _, err := ReadRecord(stateDir, "g1"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record is still there: %v", err)
	}
}

func TestClosingOneTerminalLeavesAnIndependentTerminalAndItsWorkRunning(t *testing.T) {
	_, ceo := launch(t)
	_, worker := launch(t)
	ceoView := connect(t, ceo)
	workerView := connect(t, worker)
	ceoView.waitFor(t, "ready")
	workerView.waitFor(t, "ready")
	typeLine(t, workerView, "spawn")
	child, err := strconv.Atoi(workerView.waitFor(t, `grandchild (\d+)`)[1])
	if err != nil {
		t.Fatal(err)
	}
	pin(t, child)
	if err := ceoView.CloseTerminal(); err != nil {
		t.Fatal(err)
	}
	ceoView.waitForExit(t)
	if !running(worker.HostPID) || !running(worker.ChildPID) || !running(child) {
		t.Fatal("closing the CEO's terminal ended independent work")
	}
	if err := workerView.CloseTerminal(); err != nil {
		t.Fatal(err)
	}
	workerView.waitForExit(t)
}

// A host that is killed takes its terminal and everything in it along.
func TestAKilledHostTakesItsTerminalWithIt(t *testing.T) {
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")
	typeLine(t, v, "spawn")
	grandchild, err := strconv.Atoi(v.waitFor(t, `grandchild (\d+)`)[1])
	if err != nil {
		t.Fatal(err)
	}
	pin(t, grandchild)

	end(record.HostPID)

	for _, pid := range []int{record.ChildPID, grandchild} {
		if !exited(pid) {
			t.Errorf("pid %d is still running after its host was killed", pid)
		}
	}
}

// When the terminal's process exits, the viewer hears its exit code and the
// host ends and removes its record.
func TestTheHostEndsWithItsTerminal(t *testing.T) {
	stateDir, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	typeLine(t, v, "exit 3")

	if code := v.waitForExit(t); code != 3 {
		t.Errorf("exit code = %d, want 3", code)
	}
	if !exited(record.HostPID) {
		t.Error("the host is still running after its terminal ended")
	}
	if _, err := ReadRecord(stateDir, "g1"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record is still there: %v", err)
	}
}

// The host records how its terminal's program ended, and the record outlasts
// the host's: the program's own exit code when it exited by itself, and that
// a viewer closed it when one did.
func TestTheHostRecordsHowItsTerminalEnded(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		end        func(t *testing.T, v *viewer)
		wantCode   uint32
		wantClosed bool
	}{
		{name: "exited by itself", end: func(t *testing.T, v *viewer) { typeLine(t, v, "exit 3") }, wantCode: 3},
		{name: "closed by a viewer", end: func(t *testing.T, v *viewer) {
			if err := v.CloseTerminal(); err != nil {
				t.Fatalf("CloseTerminal: %v", err)
			}
		}, wantClosed: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// Arrange
			stateDir, record := launch(t)
			v := connect(t, record)
			v.waitFor(t, "ready")

			// Act
			testCase.end(t, v)
			v.waitForExit(t)
			if !exited(record.HostPID) {
				t.Fatal("the host is still running after its terminal ended")
			}

			// Assert
			end, err := ReadEnd(stateDir, "g1")
			if err != nil {
				t.Fatalf("ReadEnd: %v", err)
			}
			if end.HostPID != record.HostPID || end.ChildPID != record.ChildPID || !end.ChildStart.Equal(record.ChildStart) || end.Closed != testCase.wantClosed || !testCase.wantClosed && end.Code != testCase.wantCode {
				t.Errorf("end = %+v, want host %d, program %d started %s, closed %v, code %d", end, record.HostPID, record.ChildPID, record.ChildStart, testCase.wantClosed, testCase.wantCode)
			}
		})
	}
}

// A viewer sees everything the terminal's process printed before it exited,
// the pseudo console's closing sequence included, then its exit code.
func TestTheViewerSeesTheTerminalsLastOutput(t *testing.T) {
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	typeLine(t, v, "flood 4")

	code := v.waitForExit(t)
	screen := v.screen.String()
	if !strings.Contains(screen, "last words") {
		t.Errorf("the screen before the exit ends %q, want the last words", screen[max(0, len(screen)-200):])
	}
	// The pseudo console turns win32 input mode off only as it closes; a
	// viewer that misses it is left with its keyboard garbled.
	if strings.Contains(screen, "\x1b[?9001h") && !strings.Contains(screen, "\x1b[?9001l") {
		t.Errorf("the screen before the exit ends %q, want the console's closing sequence", screen[max(0, len(screen)-200):])
	}
	if code != 4 {
		t.Errorf("exit code = %d, want 4", code)
	}
}

// A client refuses a pipe that is not served by the host its record names,
// so a process that took over the pipe cannot pose as the host.
func TestAClientRefusesAPipeAnotherProcessServes(t *testing.T) {
	_, record := launch(t)
	impostor := record
	impostor.HostPID = record.ChildPID

	client, err := Dial(impostor)

	if err == nil {
		_ = client.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "is not served by host pid") {
		t.Fatalf("Dial error = %v, want the pipe refused", err)
	}
}

// A second host for a terminal that already runs is refused before it starts
// anything, so the first host's record keeps finding the first host.
func TestASecondHostForARunningTerminalIsRefused(t *testing.T) {
	stateDir, record := launch(t)

	err := Run(stateDir, Spec{ID: "g1", Args: []string{os.Args[0], "echo-child"}, Cols: 80, Rows: 25})

	if err == nil || !strings.Contains(err.Error(), "already runs") {
		t.Fatalf("Run error = %v, want the running terminal named", err)
	}
	if again, err := ReadRecord(stateDir, "g1"); err != nil || again.HostPID != record.HostPID {
		t.Errorf("record after the refusal = %+v, %v; want the first host's", again, err)
	}
}

// A pipe name cannot be taken twice, so nothing can create the host's pipe
// before the host does and wait there for its viewers.
func TestAPipeNameCannotBeTakenTwice(t *testing.T) {
	name, err := pipeName()
	if err != nil {
		t.Fatal(err)
	}
	first, err := listen(name)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { windows.CloseHandle(first.waiting) })

	second, err := listen(name)

	if err == nil {
		windows.CloseHandle(second.waiting)
		t.Fatal("a second listener took a pipe name already in use")
	}
}

// unreadEvents reads client's events from now on and returns each thing it is
// told of unread key presses, in order.
func unreadEvents(client *Client) <-chan bool {
	told := make(chan bool, 8)
	go func() {
		defer close(told)
		for {
			event, err := client.Next()
			if err != nil || event.Exited {
				return
			}
			if event.Unread != nil {
				told <- *event.Unread
			}
		}
	}()
	return told
}

// A key typed while the terminal's program is busy sits unread in its input.
// A viewer that asked is told so, and told once the program has read it. A
// viewer that did not ask, as an older ceo's and goblins attach are, is told
// nothing, since a frame it does not know ends its view.
func TestOnlyAViewerThatAskedIsToldOfAKeyABusyProgramLeavesUnread(t *testing.T) {
	readNow := filepath.Join(t.TempDir(), "read-now")
	_, record := launch(t)
	typing := view(t, record)
	typing.waitFor(t, "ready")
	watching, err := Watch(record)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	t.Cleanup(func() { _ = watching.Close() })
	asked := unreadEvents(watching)
	plain, err := View(record)
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	t.Cleanup(func() { _ = plain.Close() })
	unasked := unreadEvents(plain)
	typeLine(t, typing, "wait-file "+readNow)
	typing.waitFor(t, "waiting for the file")

	typeLine(t, typing, "typed while busy")

	await := func(want bool) {
		t.Helper()
		select {
		case isUnread, open := <-asked:
			if !open || isUnread != want {
				t.Fatalf("the viewer that asked was told unread=%t (open %t), want %t", isUnread, open, want)
			}
		case <-time.After(time.Minute):
			t.Fatalf("the viewer that asked was not told unread=%t within a minute", want)
		}
	}
	await(true)
	if err := os.WriteFile(readNow, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	await(false)
	typing.waitFor(t, "got typed while busy")
	select {
	case isUnread := <-unasked:
		t.Fatalf("a viewer that did not ask was told unread=%t", isUnread)
	default:
	}
}

func priorityClass(t *testing.T, pid int) uint32 {
	t.Helper()
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatalf("open pid %d: %v", pid, err)
	}
	defer windows.CloseHandle(process)
	class, err := windows.GetPriorityClass(process)
	if err != nil {
		t.Fatalf("read the priority class of pid %d: %v", pid, err)
	}
	return class
}

// A host answers the handshake of everything that reaches its terminal and
// relays its keys and output. It ran at the priority of the builds in that
// terminal, so with every core busy it waited its turn behind them: on
// 2026-10-10 goblins send twice got no answer to its handshake in five seconds.
// It runs one class above them now, and the terminal's program runs at
// normal, where Windows starts the child of a raised process.
func TestAHostRunsOneClassAboveItsTerminalWhichRunsAtNormal(t *testing.T) {
	// Arrange
	// A host started by a process below normal is started below normal too,
	// and is left there, so this process starts it from normal.
	prioritytest.FromNormal(t)
	_, record := launch(t)
	v := connect(t, record)
	v.waitFor(t, "ready")

	// Act
	host := priorityClass(t, record.HostPID)
	program := priorityClass(t, record.ChildPID)

	// Assert
	if host != windows.ABOVE_NORMAL_PRIORITY_CLASS {
		t.Errorf("the host runs at priority class %#x, want above normal, %#x", host, uint32(windows.ABOVE_NORMAL_PRIORITY_CLASS))
	}
	if program != windows.NORMAL_PRIORITY_CLASS {
		t.Errorf("the terminal's program runs at priority class %#x, want normal, %#x", program, uint32(windows.NORMAL_PRIORITY_CLASS))
	}
}

// A launch waits on its host's start, and a host raised only once its own
// code ran came to exist at the priority of the work beside it: on a busy
// machine that start, and its input waker's, outlasted the launch's 15 s
// bound for a host that was on its way (issue #891). A host is started one
// class above the work, so it runs raised before its first instruction.
func TestALaunchedHostIsStartedOneClassAboveTheWork(t *testing.T) {
	// Arrange
	prioritytest.FromNormal(t)
	report := filepath.Join(t.TempDir(), "class")
	t.Setenv(hostClassAtStart, report)

	// Act
	launch(t)

	// Assert
	got, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("%#x", uint32(windows.ABOVE_NORMAL_PRIORITY_CLASS)); string(got) != want {
		t.Errorf("the host was started at priority class %s, want above normal, %s", got, want)
	}
}

// A host that does not record itself within the bound is one that did not
// answer in time, and the launch says so with the host's pid and log, and
// ends it, where a host that answers in time is served.
func TestALaunchSaysPlainlyWhenItsHostDoesNotAnswerInTime(t *testing.T) {
	// Arrange
	usual := LaunchTimeout
	LaunchTimeout = 500 * time.Millisecond
	t.Cleanup(func() { LaunchTimeout = usual })
	stateDir := t.TempDir()

	// Act
	// The test binary as "sleep-child" waits and never records itself.
	_, err := Launch(stateDir, []string{os.Args[0], "sleep-child"}, hostEnvironment(), Spec{ID: "g1", Args: []string{os.Args[0], "echo-child"}, Cols: 80, Rows: 25})

	// Assert
	match := regexp.MustCompile(`^host: host pid (\d+) did not record itself within 500ms; see (.+)$`).FindStringSubmatch(fmt.Sprint(err))
	if match == nil {
		t.Fatalf("err = %v, want that the host did not record itself within 500ms, with its pid and log", err)
	}
	if want := filepath.Join(stateDir, "hosts", "g1.log"); match[2] != want {
		t.Errorf("the error names the log %s, want %s", match[2], want)
	}
	pid, _ := strconv.Atoi(match[1])
	if !exited(pid) {
		end(pid)
		t.Errorf("the host pid %d that did not answer in time still runs", pid)
	}
	// The log the error names carries what was true at the bound, so a host
	// that never announced is not a launch with nothing to read: on
	// 2026-10-24 it held only the breakaway notice and the phase was lost.
	logged, readErr := os.ReadFile(match[2])
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(logged), "had not recorded itself after") || !strings.Contains(string(logged), "still running:") {
		t.Errorf("the host log does not say the host had not recorded itself: %s", logged)
	}
}

// A launch that ends a host which did not answer in time returns once that
// host has ended, so nothing it held outlives the launch: on 2026-10-24 the
// host's log was still open when the test that launched it removed its folder
// (issue #1472), since Kill only asks Windows to end a process.
func TestALaunchThatEndsAHostWhichDidNotAnswerReturnsOnceItHasEnded(t *testing.T) {
	// Arrange
	usual := LaunchTimeout
	LaunchTimeout = 300 * time.Millisecond
	t.Cleanup(func() { LaunchTimeout = usual })
	stateDir := t.TempDir()
	logPath := filepath.Join(stateDir, "hosts", "g1.log")

	// Act
	// The test binary as "sleep-child" waits and never records itself.
	_, err := Launch(stateDir, []string{os.Args[0], "sleep-child"}, hostEnvironment(), Spec{ID: "g1", Args: []string{os.Args[0], "echo-child"}, Cols: 80, Rows: 25})

	// Assert
	match := regexp.MustCompile(`^host: host pid (\d+) did not record itself within 300ms; see `).FindStringSubmatch(fmt.Sprint(err))
	if match == nil {
		t.Fatalf("err = %v, want that the host did not record itself within 300ms", err)
	}
	pid, _ := strconv.Atoi(match[1])
	if handle, openErr := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)); openErr == nil {
		event, _ := windows.WaitForSingleObject(handle, 0)
		windows.CloseHandle(handle)
		if event != windows.WAIT_OBJECT_0 {
			end(pid)
			t.Fatalf("the launch returned while the host pid %d it ended still ran", pid)
		}
	}
	logged, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !regexp.MustCompile(`host: pid \d+ ended \S+ after this launch ended it`).Match(logged) {
		t.Errorf("the host log does not say how long the host took to end: %s", logged)
	}
	if removeErr := os.Remove(logPath); removeErr != nil {
		t.Errorf("the host's log is still held once the launch returned: %v", removeErr)
	}
}

// A host whose terminal's program ends at once can record itself, serve and
// end between two of its launch's looks for its record, as hosts did by chance
// in CI (#1243). It served all the same, and its end names it, so the launch
// returns that host and never says it ended before it served.
func TestALaunchReturnsAHostThatServedAndEndedBetweenItsLooks(t *testing.T) {
	// Arrange
	usual := readLaunchRecord
	// The launch never finds the record, as when the host records itself,
	// serves and ends between two of its looks. The host runs in a process of
	// its own, which reads its records as it always does.
	readLaunchRecord = func(string, string) (Record, error) { return Record{}, os.ErrNotExist }
	t.Cleanup(func() { readLaunchRecord = usual })
	stateDir := t.TempDir()

	// Act
	record, err := Launch(stateDir, []string{os.Args[0]}, hostEnvironment(), Spec{ID: "g1", Args: []string{os.Getenv("ComSpec"), "/d", "/c", "exit 3"}, Cols: 80, Rows: 25})

	// Assert
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	ended, err := ReadEnd(stateDir, "g1")
	if err != nil {
		t.Fatalf("ReadEnd: %v", err)
	}
	if record.ID != "g1" || record.HostPID != ended.HostPID || record.ChildPID != ended.ChildPID || !record.ChildStart.Equal(ended.ChildStart) || ended.Code != 3 {
		t.Errorf("Launch returned %+v for a host whose end is %+v, want the host and program that end names, which ended with code 3", record, ended)
	}
}

// A host that ends before it serves leaves its reason in its log, and the
// launch says how the host ended and what its log ends with, rather than only
// where the log is, which a CI runner keeps to itself. The end an earlier host
// of the terminal left names that host, so it never passes for this one's.
func TestALaunchWhoseHostEndsBeforeItServesSaysWhy(t *testing.T) {
	// Arrange
	stateDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(stateDir, "hosts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeEnd(stateDir, End{ID: "g1", HostPID: os.Getpid(), ChildPID: 1, Ended: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing.exe")

	// Act
	_, err := Launch(stateDir, []string{os.Args[0]}, hostEnvironment(), Spec{ID: "g1", Args: []string{missing}, Cols: 80, Rows: 25})

	// Assert
	logPath := filepath.Join(stateDir, "hosts", "g1.log")
	data, readErr := os.ReadFile(logPath)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if readErr != nil || last == "" {
		t.Fatalf("the host's log is %q (%v), want the reason the host could not start its program", data, readErr)
	}
	if want := "host: the host ended before it served (exit status 1); " + logPath + " ends:\n"; !strings.HasPrefix(fmt.Sprint(err), want) || !strings.Contains(fmt.Sprint(err), last) {
		t.Errorf("err = %v, want %q followed by the log's last line %q", err, want, last)
	}
}

// A submission mark says the viewer's own keys are what the screen shows, and
// stands only until another writer types into the terminal: a delivery typed
// after the viewer's submission clears it, so a menu the harness draws then is
// never read as the viewer's own human-triggered one. The viewer's own later
// keys keep its mark, since choosing in the menu it opened is still its own
// input. Both frames go through the host's own serve and serveDelivery, so the
// wiring is what is checked, not typedFrom on its own.
func TestAViewersSubmissionStandsUntilAnotherConnectionTypes(t *testing.T) {
	// Arrange: a host of its own serves one real terminal, so every frame goes
	// through the same serve and serveDelivery the fleet runs.
	_, record := launch(t)
	his := view(t, record)
	his.waitFor(t, "ready")
	if err := his.MarkSubmission("menu", "claude"); err != nil {
		t.Fatal(err)
	}

	// Act: the viewer's own keys keep its mark, once its terminal has taken
	// them.
	if err := his.Input([]byte("his words\r")); err != nil {
		t.Fatal(err)
	}
	his.waitFor(t, "got his words")

	// Assert
	if _, submission, _, err := his.Screen(record, "menu"); err != nil || submission != "menu" {
		t.Fatalf("submission = %q, %v, want the viewer's own input to keep its mark", submission, err)
	}

	// Act: a delivery that is nobody's own input types into the terminal.
	delivery, err := DialDelivery(record)
	if err != nil {
		t.Fatal(err)
	}
	defer delivery.Close()
	if err := delivery.Write([]byte("other words\r")); err != nil {
		t.Fatal(err)
	}
	his.waitFor(t, "got other words")

	// Assert
	if _, submission, _, err := his.Screen(record, "menu"); err != nil || submission != "" {
		t.Fatalf("submission = %q, %v, want another writer's input to clear the mark", submission, err)
	}
}
