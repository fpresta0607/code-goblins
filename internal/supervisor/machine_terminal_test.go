package supervisor

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
)

// sshStandIn is the ssh this test binary plays when started under that name:
// it says where it was asked to connect, answers each line typed with what
// was typed, and ends at exit or at the end of its input.
func sshStandIn(args []string) int {
	fmt.Println("ssh stand-in to " + strings.Join(args, " "))
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if line == "exit" {
			return 0
		}
		fmt.Println("you typed " + line)
	}
	return 0
}

// machineLauncher stands in for the board's ssh: it records each terminal it
// was asked to open, and opens none.
type machineLauncher struct {
	opened []string
}

func (l *machineLauncher) Open(dir, id, address string) (host.Record, error) {
	l.opened = append(l.opened, id+" to "+address)
	return host.Record{}, nil
}

// machineBoard is a board on this PC whose owner's tailnet lists his laptop
// online, with launcher opening its terminals on other machines.
func machineBoard(t *testing.T, launcher MachineLauncher) *Service {
	t.Helper()
	store, h := testStore(t)
	return &Service{Store: store, Instance: "test-instance", Options: Options{RemoteAccess: &remoteaccess.Manager{State: h.State, Target: "http://127.0.0.1:4310", Commands: &remoteCommands{}}, Machines: launcher}}
}

// askThisPCsBoard sends a request to path on board as this PC's own page
// does, with change made to it.
func askThisPCsBoard(board http.Handler, method, path, body string, change func(*http.Request)) (int, string) {
	request := httptest.NewRequest(method, "http://127.0.0.1:4310"+path, strings.NewReader(body))
	request.RemoteAddr = "127.0.0.1:55432"
	request.Header.Set("Origin", "http://127.0.0.1:4310")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CEO-Token", "test-instance")
	if change != nil {
		change(request)
	}
	response := httptest.NewRecorder()
	board.ServeHTTP(response, request)
	return response.Code, strings.TrimSpace(response.Body.String())
}

// His other machines are listed to his own boards, this PC's page and his
// private board, and to no other: a page reached through a proxy that is not
// his private board's gate reads none.
func TestHisBoardsListHisOtherMachinesOnline(t *testing.T) {
	for _, tc := range []struct {
		name string
		ask  func(s *Service) (int, string)
		want string
	}{
		{"this PC's own page", func(s *Service) (int, string) {
			return askThisPCsBoard(NewHTTP(s, "127.0.0.1:4310", nil), "GET", "/api/machine-terminals", "", nil)
		}, `{"machines":["laptop"]}`},
		{"his private board", func(s *Service) (int, string) {
			request := httptest.NewRequest("GET", "https://pc.example.ts.net:4311/api/machine-terminals", nil)
			request.RemoteAddr = "127.0.0.1:55432"
			request.Header.Set("Tailscale-User-Login", "owner@example.com")
			response := httptest.NewRecorder()
			throughTheGate(t, s).ServeHTTP(response, request)
			return response.Code, strings.TrimSpace(response.Body.String())
		}, `{"machines":["laptop"]}`},
		{"a page through another proxy", func(s *Service) (int, string) {
			return askThisPCsBoard(NewHTTP(s, "127.0.0.1:4310", nil), "GET", "/api/machine-terminals", "", func(r *http.Request) { r.Header.Set("X-Forwarded-For", "203.0.113.9") })
		}, `{"machines":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := machineBoard(t, &machineLauncher{})

			// Act
			code, body := tc.ask(s)

			// Assert
			if code != http.StatusOK || body != tc.want {
				t.Errorf("GET /api/machine-terminals = %d %s, want 200 %s", code, body, tc.want)
			}
		})
	}
}

// A terminal opens on his laptop from his own boards, as ssh to its name on
// his tailnet, and a second open while it runs is the same terminal. It opens
// on no machine his tailnet does not list online, by no name but a machine's,
// and from no page but his own boards'.
func TestOnlyHisBoardsOpenATerminalOnHisOtherMachine(t *testing.T) {
	for _, tc := range []struct {
		name    string
		open    func(t *testing.T, s *Service) (int, string)
		code    int
		message string
		opened  []string
	}{
		{"this PC's own page", func(t *testing.T, s *Service) (int, string) {
			return askThisPCsBoard(NewHTTP(s, "127.0.0.1:4310", nil), "POST", "/api/machine-terminals/open", `{"machine":"laptop"}`, nil)
		}, http.StatusOK, "", []string{"machine-laptop to laptop.example.ts.net"}},
		{"his private board", func(t *testing.T, s *Service) (int, string) {
			return postOnHisPhone(t, throughTheGate(t, s), "/api/machine-terminals/open", `{"machine":"laptop"}`, nil)
		}, http.StatusOK, "", []string{"machine-laptop to laptop.example.ts.net"}},
		{"a page through another proxy", func(t *testing.T, s *Service) (int, string) {
			return askThisPCsBoard(NewHTTP(s, "127.0.0.1:4310", nil), "POST", "/api/machine-terminals/open", `{"machine":"laptop"}`, func(r *http.Request) { r.Header.Set("X-Forwarded-For", "203.0.113.9") })
		}, http.StatusForbidden, onlyHisBoards, nil},
		{"a machine his tailnet does not list online", func(t *testing.T, s *Service) (int, string) {
			return askThisPCsBoard(NewHTTP(s, "127.0.0.1:4310", nil), "POST", "/api/machine-terminals/open", `{"machine":"desktop"}`, nil)
		}, http.StatusNotFound, "No machine of yours named desktop is online on your tailnet.", nil},
		{"a name that is not a machine's", func(t *testing.T, s *Service) (int, string) {
			return askThisPCsBoard(NewHTTP(s, "127.0.0.1:4310", nil), "POST", "/api/machine-terminals/open", `{"machine":"laptop.example.ts.net -o ProxyCommand=calc"}`, nil)
		}, http.StatusNotFound, "No machine of yours named laptop.example.ts.net -o ProxyCommand=calc is online on your tailnet.", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			launcher := &machineLauncher{}
			s := machineBoard(t, launcher)

			// Act
			code, body := tc.open(t, s)

			// Assert
			if code != tc.code || tc.message != "" && !strings.Contains(body, tc.message) {
				t.Errorf("POST /api/machine-terminals/open = %d %s, want %d with %q", code, body, tc.code, tc.message)
			}
			if strings.Join(launcher.opened, ", ") != strings.Join(tc.opened, ", ") {
				t.Errorf("the board opened %q, want %q", launcher.opened, tc.opened)
			}
		})
	}
}

// Ending a terminal on another machine is his alone too, and ending one that
// is not open, as one whose shell he left with exit, is done already.
func TestEndingATerminalOnAnotherMachine(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*http.Request)
		body    string
		code    int
		message string
	}{
		{"one that is not open", nil, `{"machine":"laptop"}`, http.StatusOK, ""},
		{"from a page through another proxy", func(r *http.Request) { r.Header.Set("X-Forwarded-For", "203.0.113.9") }, `{"machine":"laptop"}`, http.StatusForbidden, onlyHisBoards},
		{"by a name that is not a machine's", nil, `{"machine":"../laptop"}`, http.StatusNotFound, "No terminal is open on a machine named ../laptop."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := machineBoard(t, &machineLauncher{})

			// Act
			code, body := askThisPCsBoard(NewHTTP(s, "127.0.0.1:4310", nil), "POST", "/api/machine-terminals/close", tc.body, tc.change)

			// Assert
			if code != tc.code || tc.message != "" && !strings.Contains(body, tc.message) {
				t.Errorf("POST /api/machine-terminals/close = %d %s, want %d with %q", code, body, tc.code, tc.message)
			}
		})
	}
}

// A board without remote access's manager, as a test's or one whose
// Tailscale is not there, lists no machines and opens a terminal on none.
func TestABoardWithoutHisTailnetOpensNoTerminalElsewhere(t *testing.T) {
	// Arrange
	store, _ := testStore(t)
	launcher := &machineLauncher{}
	board := NewHTTP(&Service{Store: store, Instance: "test-instance", Options: Options{Machines: launcher}}, "127.0.0.1:4310", nil)

	// Act
	listed, list := askThisPCsBoard(board, "GET", "/api/machine-terminals", "", nil)
	opened, open := askThisPCsBoard(board, "POST", "/api/machine-terminals/open", `{"machine":"laptop"}`, nil)

	// Assert
	if listed != http.StatusOK || list != `{"machines":[]}` {
		t.Errorf("GET /api/machine-terminals = %d %s, want 200 and no machines", listed, list)
	}
	if opened != http.StatusNotFound || len(launcher.opened) != 0 {
		t.Errorf("POST /api/machine-terminals/open = %d %s and opened %q, want 404 and none opened", opened, open, launcher.opened)
	}
}
