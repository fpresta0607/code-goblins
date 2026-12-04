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

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// pairedLink is this board's link with his desk, added by its address, and
// his laptop, paired by a link, which left the board no address.
func pairedLink(t *testing.T) *fleetlink.Board {
	t.Helper()
	link := &fleetlink.Board{Dir: t.TempDir()}
	dir := filepath.Join(link.Dir, "machines")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, record := range map[string]string{
		"desk":   `{"name":"desk","key":"AAAA","address":"you@desk.example.ts.net"}`,
		"laptop": `{"name":"laptop","key":"AAAA"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(record), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return link
}

// machineRuns are Leave and Restart on a machine's row: what goblins link
// does there, the title of its run on the desk, and how a machine paired by
// a link is told to do it itself.
var machineRuns = []struct{ action, title, byLink string }{
	{"leave", "Make desk leave this board", "run goblins leave on laptop"},
	{"restart", "Restart Code Goblins on desk", "run goblins restart on laptop"},
}

// pressOnRow posts Leave or Restart, as action names, on a machine's row the
// way the board's own page on this PC does.
func pressOnRow(board *HTTP, action, machine string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("POST", "http://"+board.Host+"/api/link/"+action, strings.NewReader(`{"machine":"`+machine+`"}`))
	request.RemoteAddr = "127.0.0.1:50000"
	request.Header.Set("Origin", "http://"+board.Host)
	request.Header.Set("X-CEO-Token", "instance")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	board.ServeHTTP(response, request)
	return response
}

// #3314: Leave and Restart on a machine's row run this home's goblins link
// leave or goblins link restart in a terminal of its own that the row draws,
// as Add runs goblins link add, so he sees the machine stop and leave, or
// restart, under this board's home. Remote access need not be on, since the
// board makes the call. The run is never a Command Center item or a run
// History lists.
func TestLeaveAndRestartOnAMachinesRowRunGoblinsLinkInATerminalOfItsOwn(t *testing.T) {
	for _, c := range machineRuns {
		t.Run(c.action, func(t *testing.T) {
			// Arrange
			program, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
			launcher := &fakeRunLauncher{started: liveStart(t)}
			s, board, _ := fixBoard(t, Options{Runs: launcher, Link: pairedLink(t)})

			// Act
			response := pressOnRow(board, c.action, "desk")
			err = s.Store.ProcessOne(context.Background(), s.execute)

			// Assert
			var answer struct {
				RunID string `json:"run_id"`
			}
			if response.Code != http.StatusOK || err != nil || json.Unmarshal(response.Body.Bytes(), &answer) != nil {
				t.Fatalf("the press = %d %s, then %v; want its run started", response.Code, response.Body, err)
			}
			runs := s.Store.Snapshot().Runs
			if len(runs) != 1 || runs[0].ID != answer.RunID || runs[0].ForMachine != "desk" || runs[0].Shell != "powershell" || runs[0].State != "running" || runs[0].Title != c.title {
				t.Fatalf("runs = %+v, answer named %q; want the one it names, %q, in PowerShell", runs, answer.RunID, c.title)
			}
			home := s.Store.Home
			for _, line := range []string{"$env:GOBLINS_HOME = " + quote(home.Root), "$env:GOBLINS_STATE_OVERRIDE = " + quote(home.State), "& " + quote(program) + " 'link' '" + c.action + "' 'desk'", "exit $LASTEXITCODE"} {
				if !strings.Contains(runs[0].Command, "\n"+line+"\n") {
					t.Errorf("the script\n%s\nlacks the line %q", runs[0].Command, line)
				}
			}
			if launches := launcher.all(); len(launches) != 1 || launches[0].Script != filepath.Join(runDir(home.State, runs[0]), "command.ps1") || launches[0].Hidden || launches[0].Admin {
				t.Errorf("launched %+v, want its own script in a terminal he sees", launches)
			}
			if listed := listedRuns(runs); len(listed) != 0 {
				t.Errorf("History lists %+v, want its terminal left to the Devices tab", listed)
			}
		})
	}
}

// Only the board on this PC makes a machine leave or restart, since the SSH
// that reaches it is this PC's, only a paired machine added by its address,
// which is how the board reaches it, and one machine run at a time; anything
// else is refused with nothing run.
func TestLeaveAndRestartAreRefusedWhereTheyCannotRun(t *testing.T) {
	for _, run := range machineRuns {
		for _, c := range []struct {
			name    string
			machine string
			cannot  bool
			earlier bool
			phone   bool
			want    int
			says    string
		}{
			{name: "from a phone", machine: "desk", phone: true, want: http.StatusForbidden, says: "from the board on this PC"},
			{name: "a machine not paired", machine: "stranger", want: http.StatusNotFound, says: `No machine named "stranger"`},
			{name: "a machine paired by a link", machine: "laptop", want: http.StatusConflict, says: run.byLink},
			{name: "a board that opens no terminal", machine: "desk", cannot: true, want: http.StatusServiceUnavailable, says: "cannot open a terminal. Run goblins link " + run.action + " instead"},
			{name: "while another machine run runs", machine: "desk", earlier: true, want: http.StatusConflict, says: "under way"},
		} {
			t.Run(run.action+" "+c.name, func(t *testing.T) {
				// Arrange
				options := Options{Runs: &fakeRunLauncher{started: liveStart(t)}, Link: pairedLink(t)}
				if c.cannot {
					options.Runs = nil
				}
				s, board, _ := fixBoard(t, options)
				if c.earlier {
					if response := pressOnRow(board, "leave", "desk"); response.Code != http.StatusOK {
						t.Fatalf("the first press = %d %s", response.Code, response.Body)
					}
					if err := s.Store.ProcessOne(context.Background(), s.execute); err != nil {
						t.Fatal(err)
					}
				}
				before := len(s.Store.Snapshot().Runs)
				var handler http.Handler = board
				request := httptest.NewRequest("POST", "http://"+board.Host+"/api/link/"+run.action, strings.NewReader(`{"machine":"`+c.machine+`"}`))
				request.Header.Set("Origin", "http://"+board.Host)
				if c.phone {
					if _, err := s.Options.RemoteAccess.Enable(context.Background()); err != nil {
						t.Fatal(err)
					}
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					handler = remoteaccess.NewGate(ctx, s.Options.RemoteAccess, board)
					request = httptest.NewRequest("POST", "https://pc.example.ts.net:4311/api/link/"+run.action, strings.NewReader(`{"machine":"`+c.machine+`"}`))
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
				var answer struct {
					Error string `json:"error"`
				}
				if response.Code != c.want || json.Unmarshal(response.Body.Bytes(), &answer) != nil || !strings.Contains(answer.Error, c.says) {
					t.Fatalf("the press = %d %s, want %d saying %q", response.Code, response.Body, c.want, c.says)
				}
				if after := len(s.Store.Snapshot().Runs); after != before {
					t.Errorf("run items went from %d to %d, want nothing new", before, after)
				}
			})
		}
	}
}
