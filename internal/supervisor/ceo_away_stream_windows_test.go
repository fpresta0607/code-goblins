package supervisor

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
)

// ceoMessageEvents opens the CEO's messages as the board streams them, and
// answers a reader of each event the stream sends in turn: its name and its
// data.
func ceoMessageEvents(t *testing.T, service *Service) func() (string, string) {
	t.Helper()
	handler := NewHTTP(service, "127.0.0.1:50000", nil)
	handler.terminalTick = 100 * time.Millisecond
	server := httptest.NewUnstartedServer(handler)
	handler.Host = server.Listener.Addr().String()
	server.Start()
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	request, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/messages?ceo=ceo&token=board-token&stream=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(nil, 1<<20)
	return func() (string, string) {
		t.Helper()
		current := ""
		for scanner.Scan() {
			if name, isEvent := strings.CutPrefix(scanner.Text(), "event: "); isEvent {
				current = name
			}
			if data, isData := strings.CutPrefix(scanner.Text(), "data: "); isData {
				return current, data
			}
		}
		t.Fatalf("the CEO's stream ended: %v", scanner.Err())
		return "", ""
	}
}

// TestACEOsMessagesWaitWhileItsTerminalIsUpAndItHasNotRegistered is the
// comeback after #3188's restart: native terminal ceo is up again before the
// CEO's harness registers, so the CEO names no conversation yet. Its stream
// keeps waiting, rather than saying the CEO is back over an empty
// conversation, and once the CEO registers says it is back and sends the
// page of the conversation it names.
func TestACEOsMessagesWaitWhileItsTerminalIsUpAndItHasNotRegistered(t *testing.T) {
	// Arrange: the CEO's process ended with its terminal, and its chat's
	// stream waits for it.
	store, h := testStore(t)
	userHome := t.TempDir()
	registerNativeCEO(t, h.State, "claude", "live-session")
	writeFile(t, filepath.Join(runningCEOHarness(t, h.State, userHome, h.Root), "live-session.jsonl"), ceoLine("u1", "words from before"))
	// The terminal the comeback starts records its own host in place of the
	// one runningCEOHarness names, which no host serves.
	if err := os.Remove(filepath.Join(h.State, "hosts", "ceo.json")); err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}
	back := awayCEO(t, h.State)
	next := ceoMessageEvents(t, service)
	if name, data := next(); name != "away" || awayWhy(t, data) != ceoAway {
		t.Fatalf("the stream of the CEO away began with %s %s; want it away", name, data)
	}

	// Act: its terminal comes up, and its harness registers a moment later.
	hostTerminal(t, h.State, NativeCEOTerminal)
	if !readCEOState(h.State).starting {
		t.Fatal("the CEO whose terminal is up and who has not registered is not starting")
	}
	// stall-accepted: a wait for nothing to happen, the stream's checks of the CEO that has not registered, which a stall only makes fewer.
	time.Sleep(time.Second)
	back()
	var sent []string
	for len(sent) == 0 || !strings.HasPrefix(sent[len(sent)-1], "page ") {
		if name, data := next(); name != "alive" {
			sent = append(sent, name+" "+data)
		}
	}

	// Assert
	if len(sent) != 2 || sent[0] != `away ""` || !strings.Contains(sent[1], "words from before") {
		t.Fatalf("from its terminal coming up to its first page, the stream sent %q; want nothing until the CEO registered, then an empty away event and the page of its conversation", sent)
	}
}
