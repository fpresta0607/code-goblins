package supervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
)

// messageEvents opens the messages query names as the board streams them,
// the CEO's or a goblin's, and answers a reader of each event the stream
// sends in turn: its name and its data.
func messageEvents(t *testing.T, service *Service, query string) func() (string, string) {
	t.Helper()
	handler := NewHTTP(service, "127.0.0.1:50000", nil)
	handler.terminalTick = 100 * time.Millisecond
	server := httptest.NewUnstartedServer(handler)
	handler.Host = server.Listener.Addr().String()
	server.Start()
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	request, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/messages?"+query+"&token=board-token&stream=1", nil)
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
		t.Fatalf("the stream of %s ended: %v", query, scanner.Err())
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
	next := messageEvents(t, service, "ceo=ceo")
	if name, data := next(); name != "away" || awayWhy(t, data) != ceoAway {
		t.Fatalf("the stream of the CEO away began with %s %s; want it away", name, data)
	}

	// Act: its terminal comes up, and its harness registers a moment later.
	hostTerminal(t, h.State, NativeCEOTerminal)
	if !readCEOState(h.State).starting {
		t.Fatal("the CEO whose terminal is up and who has not registered is not starting")
	}
	// A wait for nothing to happen: the stream's checks of the CEO that has
	// not registered, which a stall only makes fewer.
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

// A view that opens, or reconnects, while the CEO's terminal is up and its
// harness has not registered finds the CEO away as one that opens between
// its processes does: never an empty page in place of its conversation.
func TestACEOsMessagesOpenedWhileItsTerminalIsUpAndItHasNotRegisteredWaitForIt(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	userHome := t.TempDir()
	registerNativeCEO(t, h.State, "claude", "live-session")
	writeFile(t, filepath.Join(runningCEOHarness(t, h.State, userHome, h.Root), "live-session.jsonl"), ceoLine("u1", "words from before"))
	if err := os.Remove(filepath.Join(h.State, "hosts", "ceo.json")); err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}
	back := awayCEO(t, h.State)
	hostTerminal(t, h.State, NativeCEOTerminal)
	if !readCEOState(h.State).starting {
		t.Fatal("the CEO whose terminal is up and who has not registered is not starting")
	}

	// Act
	next := messageEvents(t, service, "ceo=ceo")
	first, data := next()
	back()
	var sent []string
	for len(sent) == 0 || !strings.HasPrefix(sent[len(sent)-1], "page ") {
		if name, data := next(); name != "alive" {
			sent = append(sent, name+" "+data)
		}
	}

	// Assert
	if first != "away" || awayWhy(t, data) != ceoAway {
		t.Fatalf("the stream opened before the CEO registered began with %s %s; want it away", first, data)
	}
	if len(sent) != 2 || sent[0] != `away ""` || !strings.Contains(sent[1], "words from before") {
		t.Fatalf("once the CEO registered, the stream sent %q; want an empty away event and the page of its conversation", sent)
	}
}

// A goblin whose harness has written no conversation yet names none, as a CEO
// that has not registered does, but is never away (isCEOAway): its stream
// sends its empty page at once and goes on with no away event.
func TestAGoblinsMessagesBeforeItsHarnessWritesAConversationAreNeverAway(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	userHome := t.TempDir()
	quiet := treeGoblin(t, h.State, userHome, "quiet", false)
	service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}

	// Act: its first event, then what it sends over a few alive events, each
	// half a second apart and so after several of the stream's checks.
	next := messageEvents(t, service, "task="+quiet.ID+"&generation="+quiet.SpawnGen)
	first, data := next()
	var sent []string
	for alive := 0; alive < 3; {
		if name, _ := next(); name == "alive" {
			alive++
		} else {
			sent = append(sent, name)
		}
	}

	// Assert
	var page fleettree.MessagePage
	if first != "page" || json.Unmarshal([]byte(data), &page) != nil || page.Conversation != (fleettree.MessageCursor{}).Conversation() || len(page.Messages) != 0 {
		t.Fatalf("the stream of a goblin that has written nothing yet began with %s %s; want its empty page", first, data)
	}
	if slices.Contains(sent, "away") {
		t.Fatalf("the stream of a goblin that has written nothing yet sent %q; want no away event", sent)
	}
}

// A CEO that is away runs no turn, so its stream says nothing of the session
// it left while it is away, not even what its process wrote last, and goes on
// with that once the CEO is back.
func TestACEOsStreamSaysNothingOfTheSessionItLeftWhileItIsAway(t *testing.T) {
	// Arrange: the CEO's chat is open on its conversation, and its process ends.
	store, h := testStore(t)
	userHome := t.TempDir()
	registerNativeCEO(t, h.State, "claude", "live-session")
	transcript := filepath.Join(runningCEOHarness(t, h.State, userHome, h.Root), "live-session.jsonl")
	writeFile(t, transcript, ceoLine("u1", "words from before"))
	service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}
	next := messageEvents(t, service, "ceo=ceo")
	if name, data := next(); name != "page" || !strings.Contains(data, "words from before") {
		t.Fatalf("the CEO's stream began with %s %s; want the page of its conversation", name, data)
	}
	back := awayCEO(t, h.State)
	for {
		if name, data := next(); name == "away" && awayWhy(t, data) == ceoAway {
			break
		}
	}

	// Act: what its process wrote last lands while it is away, and it comes
	// back.
	appendEntries(t, transcript, strings.TrimSuffix(ceoLine("u2", "words written as it went"), "\n"))
	// A wait for nothing to happen: the stream's reads while the CEO is away.
	time.Sleep(time.Second)
	back()
	var sent []string
	for len(sent) == 0 || !strings.HasPrefix(sent[len(sent)-1], "messages ") {
		if name, data := next(); name != "alive" && name != "session" && name != "usage" {
			sent = append(sent, name+" "+data)
		}
	}

	// Assert
	if len(sent) != 2 || sent[0] != `away ""` || !strings.Contains(sent[1], "words written as it went") {
		t.Fatalf("from the CEO going away to its next messages, the stream sent %q; want nothing until it was back, then an empty away event and what its process wrote last", sent)
	}
}
