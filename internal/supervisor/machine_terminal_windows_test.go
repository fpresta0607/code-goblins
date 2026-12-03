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
)

// sshOnPath puts this test binary first on PATH as ssh.exe, which TestMain
// runs as sshStandIn.
func sshOnPath(t *testing.T) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	programBytes, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh.exe"), programBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The Overlord opens a real terminal on his laptop from Home (#3208): the
// board runs ssh to its name on his tailnet in a terminal it hosts, what he
// types there reaches the shell and its answers come back, opening it again
// shows the same terminal, and End ends it and closes its view.
func TestHisBoardOpensATerminalOnHisOtherMachine(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	sshOnPath(t)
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
	view.waitFor(t, "ssh stand-in to laptop.example.ts.net")
	view.send(t, websocket.MessageBinary, "hello laptop\r")
	view.waitFor(t, "you typed hello laptop")
	again, _ := ask("/api/machine-terminals/open")
	second, secondErr := host.ReadRecord(dir, "machine-laptop")
	ended, endedBody := ask("/api/machine-terminals/close")
	closed := view.waitForClose(t)
	_, goneErr := host.ReadRecord(dir, "machine-laptop")

	// Assert
	if opened != http.StatusOK || firstErr != nil {
		t.Fatalf("open = %d %s with its record %v, want 200 and a terminal hosted", opened, openedBody, firstErr)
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
// view closes saying why in ssh's own words, so the tile can offer to open
// it again rather than a blank terminal.
func TestATerminalOnAMachineThatRefusesSSHSaysWhy(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	sshOnPath(t)
	t.Setenv(SSH_REFUSED_VARIABLE, "1")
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

	// Act
	conn, _, err := dialNative(server, "machine=laptop&token=instance", server.URL)
	if err != nil {
		t.Fatalf("the view did not open: %v", err)
	}
	defer conn.CloseNow()
	_, _, readErr := conn.Read(t.Context())

	// Assert
	var closed websocket.CloseError
	want := "The terminal on laptop ended. ssh: connect to host laptop.example.ts.net port 22: Connection refused"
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
