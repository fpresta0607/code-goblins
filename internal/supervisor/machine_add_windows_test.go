package supervisor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// pressAdd posts body to the Devices tab's Add the way the board's own page
// on this PC does.
func pressAdd(board *HTTP, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("POST", "http://"+board.Host+"/api/link/add", strings.NewReader(body))
	request.RemoteAddr = "127.0.0.1:50000"
	request.Header.Set("Origin", "http://"+board.Host)
	request.Header.Set("X-CEO-Token", "instance")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	board.ServeHTTP(response, request)
	return response
}

// addBody is a press of Add with the address he typed.
func addBody(address string, isNewHostKey bool) string {
	body, _ := json.Marshal(map[string]any{"address": address, "new_host_key": isNewHostKey})
	return string(body)
}

// #3314: the Devices tab adds a machine by the address he signs in to it
// with over SSH, with no visit there. It runs this home's goblins link add in
// a terminal of its own that the tab draws, as a Remote access fix runs, so
// he sees each step it takes, under this board's home, for the machine of
// his own on his tailnet that the address names, by its full name there. The
// run is never a Command Center item or a run History lists.
func TestAddingAMachineRunsGoblinsLinkAddInATerminalOfItsOwn(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	for _, c := range []struct {
		name         string
		address      string
		isNewHostKey bool
		wantAdd      string
	}{
		{name: "by its name on his tailnet", address: "you@laptop", wantAdd: "& " + quote(program) + " 'link' 'add' 'you@laptop.example.ts.net'"},
		{name: "by its full name, with its new host key", address: " you@Laptop.example.ts.net ", isNewHostKey: true, wantAdd: "& " + quote(program) + " 'link' 'add' 'you@laptop.example.ts.net' '--new-host-key'"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			launcher := &fakeRunLauncher{started: liveStart(t)}
			s, board, _ := fixBoard(t, Options{Runs: launcher})
			if _, err := s.Options.RemoteAccess.Enable(context.Background()); err != nil {
				t.Fatal(err)
			}

			// Act
			response := pressAdd(board, addBody(c.address, c.isNewHostKey))
			err := s.Store.ProcessOne(context.Background(), s.execute)

			// Assert
			var answer struct {
				RunID string `json:"run_id"`
			}
			if response.Code != http.StatusOK || err != nil || json.Unmarshal(response.Body.Bytes(), &answer) != nil {
				t.Fatalf("the press = %d %s, then %v; want its add started", response.Code, response.Body, err)
			}
			runs := s.Store.Snapshot().Runs
			if len(runs) != 1 || runs[0].ID != answer.RunID || runs[0].ForMachine != "you@laptop.example.ts.net" || runs[0].Shell != "powershell" || runs[0].State != "running" || runs[0].Title != "Add laptop to this board" {
				t.Fatalf("runs = %+v, answer named %q; want the one it names adding laptop in PowerShell", runs, answer.RunID)
			}
			home := s.Store.Home
			for _, line := range []string{"$env:GOBLINS_HOME = " + quote(home.Root), "$env:GOBLINS_STATE_OVERRIDE = " + quote(home.State), c.wantAdd, "exit $LASTEXITCODE"} {
				if !strings.Contains(runs[0].Command, "\n"+line+"\n") {
					t.Errorf("the script\n%s\nlacks the line %q", runs[0].Command, line)
				}
			}
			if launches := launcher.all(); len(launches) != 1 || launches[0].Script != filepath.Join(runDir(home.State, runs[0]), "command.ps1") || launches[0].Hidden || launches[0].Admin {
				t.Errorf("launched %+v, want its own script in a terminal he sees", launches)
			}
			if listed := listedRuns(runs); len(listed) != 0 {
				t.Errorf("History lists %+v, want the add's terminal left to the Devices tab", listed)
			}
		})
	}
}

// Only the board on this PC adds a machine, since the SSH that reaches it is
// this PC's, while remote access is on, since the machine reaches this board
// through it, for an address that names one of his own machines on his
// tailnet, and one at a time; anything else is refused with nothing run.
func TestAddingAMachineIsRefusedWhereItCannotRun(t *testing.T) {
	for _, c := range []struct {
		name      string
		body      string
		cannot    bool
		earlier   bool
		phone     bool
		accessOff bool
		want      int
		says      string
	}{
		{name: "from a phone", body: addBody("you@laptop", false), phone: true, want: http.StatusForbidden, says: "Add it from the board on this PC"},
		{name: "with remote access off", body: addBody("you@laptop", false), accessOff: true, want: http.StatusConflict, says: "Turn remote access on first"},
		{name: "with no address", body: addBody("  ", false), want: http.StatusBadRequest, says: "Type the address you sign in to that machine with over SSH"},
		{name: "a machine not his on his tailnet", body: addBody("you@stranger", false), want: http.StatusBadRequest, says: "is not one of your own machines online"},
		{name: "a user that reads as an ssh option", body: addBody("-oProxyCommand=calc@laptop", false), want: http.StatusBadRequest, says: "is not a user name"},
		{name: "a board that opens no terminal", body: addBody("you@laptop", false), cannot: true, want: http.StatusServiceUnavailable, says: "cannot open a terminal"},
		{name: "while another machine run runs", body: addBody("you@laptop", false), earlier: true, want: http.StatusConflict, says: "under way"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			options := Options{Runs: &fakeRunLauncher{started: liveStart(t)}}
			if c.cannot {
				options.Runs = nil
			}
			s, board, _ := fixBoard(t, options)
			if !c.accessOff {
				if _, err := s.Options.RemoteAccess.Enable(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if c.earlier {
				if response := pressAdd(board, addBody("you@laptop", false)); response.Code != http.StatusOK {
					t.Fatalf("the first press = %d %s", response.Code, response.Body)
				}
				if err := s.Store.ProcessOne(context.Background(), s.execute); err != nil {
					t.Fatal(err)
				}
			}
			before := len(s.Store.Snapshot().Runs)
			var handler http.Handler = board
			request := httptest.NewRequest("POST", "http://"+board.Host+"/api/link/add", strings.NewReader(c.body))
			request.Header.Set("Origin", "http://"+board.Host)
			if c.phone {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				handler = remoteaccess.NewGate(ctx, s.Options.RemoteAccess, board)
				request = httptest.NewRequest("POST", "https://pc.example.ts.net:4311/api/link/add", strings.NewReader(c.body))
				request.Header.Set("Origin", "https://pc.example.ts.net:4311")
				request.Header.Set("Tailscale-User-Login", "owner@example.com")
			}
			request.RemoteAddr = "127.0.0.1:50000"
			request.Header.Set("X-CEO-Token", "instance")
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			// Act
			handler.ServeHTTP(response, request)

			// Assert
			if response.Code != c.want || !strings.Contains(response.Body.String(), c.says) {
				t.Fatalf("the press = %d %s, want %d saying %q", response.Code, response.Body, c.want, c.says)
			}
			if after := len(s.Store.Snapshot().Runs); after != before {
				t.Errorf("run items went from %d to %d, want nothing new", before, after)
			}
		})
	}
}
