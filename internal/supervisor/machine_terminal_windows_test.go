package supervisor

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/standin"
)

// sshOnPath puts the repository's stand-in program first on PATH as ssh.exe,
// doing what rules say, and returns the file it records each start in, as
// its name and arguments.
func sshOnPath(t *testing.T, rules ...standin.Rule) string {
	t.Helper()
	dir := t.TempDir()
	standin.Put(t, filepath.Join(dir, "ssh.exe"))
	starts := filepath.Join(t.TempDir(), "ssh-starts.txt")
	for _, variable := range standin.Env(starts, rules...) {
		name, value, _ := strings.Cut(variable, "=")
		t.Setenv(name, value)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return starts
}

// The Overlord opens a real terminal on his laptop from Home (#3208): the
// board runs ssh to its name on his tailnet, once, with the keepalive and a
// log of its own, in a terminal it hosts, whose view draws what ssh prints,
// opening it again shows the same terminal, and End ends it and closes its
// view.
func TestHisBoardOpensATerminalOnHisOtherMachine(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	starts := sshOnPath(t, standin.Rule{Any: true, Stdout: "owner@laptop:~$ ", Hold: true})
	s := &Service{Store: store, Instance: "instance", done: make(chan struct{}), Options: Options{
		RemoteAccess: &remoteaccess.Manager{State: h.State, Target: "http://127.0.0.1:4310", Commands: &remoteCommands{}},
		Machines:     OSMachineLauncher{HostCommand: runHostCommand(t)},
	}}
	server := runBoard(t, s)
	ask := func(path string) (int, string) {
		request, err := http.NewRequest("POST", server.URL+path, strings.NewReader(`{"machine":"laptop"}`))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Origin", server.URL)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-CEO-Token", "instance")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, strings.TrimSpace(string(body))
	}
	dir := machineTerminalDir(h.State)

	// Act
	opened, openedBody := ask("/api/machine-terminals/open")
	first, firstErr := host.ReadRecord(dir, "machine-laptop")
	view := openNativeView(t, server, "machine=laptop&token=instance")
	view.ackAll()
	view.waitFor(t, "owner@laptop:~$")
	again, _ := ask("/api/machine-terminals/open")
	second, secondErr := host.ReadRecord(dir, "machine-laptop")
	ended, endedBody := ask("/api/machine-terminals/close")
	closed := view.waitForClose(t)
	_, goneErr := host.ReadRecord(dir, "machine-laptop")
	started, startedErr := os.ReadFile(starts)

	// Assert
	if opened != http.StatusOK || firstErr != nil {
		t.Fatalf("open = %d %s with its record %v, want 200 and a terminal hosted", opened, openedBody, firstErr)
	}
	want := "ssh -E " + machineSSHLog(dir, "machine-laptop") + " -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -t laptop.example.ts.net\r\n"
	if startedErr != nil || string(started) != want {
		t.Errorf("ssh started as %q (%v), want it started once as %q", started, startedErr, want)
	}
	if again != http.StatusOK || secondErr != nil || second.HostPID != first.HostPID {
		t.Errorf("a second open = %d with host %d (%v), want 200 and the first terminal's host %d", again, second.HostPID, secondErr, first.HostPID)
	}
	if ended != http.StatusOK || !errors.Is(goneErr, os.ErrNotExist) {
		t.Errorf("End = %d %s with the record left as %v, want 200 and the terminal gone", ended, endedBody, goneErr)
	}
	if closed.Code != websocket.StatusNormalClosure || !strings.HasPrefix(closed.Reason, "The terminal on laptop ended.") {
		t.Errorf("the view closed with %d %q, want it closed as its terminal ended", closed.Code, closed.Reason)
	}
}

// A machine that refuses ssh leaves a terminal that ended at once, and its
// view closes saying why in ssh's own words, from the log the board gave it,
// so the tile can offer to open it again rather than a blank terminal.
func TestATerminalOnAMachineThatRefusesSSHSaysWhy(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	sshOnPath(t, standin.Rule{Any: true, Exit: 255})
	s := &Service{Store: store, Instance: "instance", done: make(chan struct{}), Options: Options{
		RemoteAccess: &remoteaccess.Manager{State: h.State, Target: "http://127.0.0.1:4310", Commands: &remoteCommands{}},
		Machines:     OSMachineLauncher{HostCommand: runHostCommand(t)},
	}}
	server := runBoard(t, s)
	request, err := http.NewRequest("POST", server.URL+"/api/machine-terminals/open", strings.NewReader(`{"machine":"laptop"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", server.URL)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CEO-Token", "instance")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	eventually(t, "the refused terminal ending", func() bool { return !s.isMachineTerminalOpen("laptop") })
	// What ssh logs there for a machine that refuses it.
	if err := os.WriteFile(machineSSHLog(machineTerminalDir(h.State), "machine-laptop"), []byte("ssh: connect to host laptop.example.ts.net port 22: Connection refused\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	conn, _, err := dialNative(server, "machine=laptop&token=instance", server.URL)
	if err != nil {
		t.Fatalf("the view did not open: %v", err)
	}
	defer conn.CloseNow()
	_, _, readErr := conn.Read(t.Context())

	// Assert
	var closed websocket.CloseError
	want := "The terminal on laptop ended. ssh could not connect: Connection refused"
	if !errors.As(readErr, &closed) || closed.Code != websocket.StatusNormalClosure || closed.Reason != want {
		t.Errorf("the view ended with %v, want it closed as ended with %q", readErr, want)
	}
}

// A view of a terminal on another machine opens only on his own boards: a
// page reached through a proxy that is not his private board's gate is
// refused before it sees the terminal.
func TestOnlyHisBoardsViewATerminalOnAnotherMachine(t *testing.T) {
	// Arrange
	s := machineBoard(t, &machineLauncher{})
	s.done = make(chan struct{})
	server := runBoard(t, s)
	header := http.Header{}
	header.Set("Origin", server.URL)
	header.Set("X-Forwarded-For", "203.0.113.9")

	// Act
	conn, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http")+"/api/terminal/native?machine=laptop&token=test-instance", &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatalf("the view did not open: %v", err)
	}
	defer conn.CloseNow()
	_, _, readErr := conn.Read(t.Context())

	// Assert
	var closed websocket.CloseError
	if !errors.As(readErr, &closed) || closed.Code != websocket.StatusPolicyViolation || closed.Reason != ONLY_HIS_BOARDS {
		t.Errorf("the view ended with %v, want it refused with %q", readErr, ONLY_HIS_BOARDS)
	}
}
