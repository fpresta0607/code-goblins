package supervisor

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
)

// ceoLine is one line of the CEO's conversation: a message he sent.
func ceoLine(id, text string) string {
	return `{"type":"user","uuid":"` + id + `","timestamp":"` + time.Now().UTC().Format(time.RFC3339Nano) + `","message":{"role":"user","content":"` + text + `"}}` + "\n"
}

// awayCEO ends the registered CEO's process as its harness ends one process
// before the next takes the same registration, and answers what brings it
// back.
func awayCEO(t *testing.T, stateDir string) func() {
	t.Helper()
	path := filepath.Join(stateDir, "primary.json")
	registered, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	gone := strings.Replace(string(registered), `"pid":`+strconv.Itoa(os.Getpid()), `"pid":999999`, 1)
	if gone == string(registered) {
		t.Fatalf("the registration names no process of this test: %s", registered)
	}
	rewriteRegistration(t, path, gone)
	return func() { rewriteRegistration(t, path, string(registered)) }
}

// rewriteRegistration writes the CEO's registration again. The board holds it
// against writes while it reads it (openPrimary), as an open stream's check of
// the CEO does every tenth of a second, so a write that meets a read writes
// again.
func rewriteRegistration(t *testing.T, path, registration string) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		err := os.WriteFile(path, []byte(registration), 0o600)
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// awayWhy reads what an away event says: why the CEO is away, or nothing
// once it is back.
func awayWhy(t *testing.T, data string) string {
	t.Helper()
	var why string
	if err := json.Unmarshal([]byte(data), &why); err != nil {
		t.Fatalf("an away event that is not a JSON string: %s: %v", data, err)
	}
	return why
}

// conversationNamed reads the conversation an event names.
func conversationNamed(t *testing.T, data string) string {
	t.Helper()
	var event struct{ Conversation string }
	if err := json.Unmarshal([]byte(data), &event); err != nil {
		t.Fatalf("an event that is not JSON: %s: %v", data, err)
	}
	return event.Conversation
}

// TestTheCEOsMessagesWaitForItThroughARestart is issue #3188: the CEO
// restarted under the same registration, its messages stream found it gone at
// one check and ended for good, and its chat drew nothing after the restart
// until a reload. The stream says the CEO is away while it is, and once it is
// back says so and goes on with what it writes, with no reload.
func TestTheCEOsMessagesWaitForItThroughARestart(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	userHome := t.TempDir()
	registerNativeCEO(t, h.State, "claude", "live-session")
	transcript := filepath.Join(runningCEOHarness(t, h.State, userHome, h.Root), "live-session.jsonl")
	writeFile(t, transcript, ceoLine("u1", "words before the restart"))
	service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}
	read := ceoMessageStream(t, service)
	page := read("page")
	if !strings.Contains(page, "words before the restart") {
		t.Fatalf("the CEO's page before the restart: %s", page)
	}

	// Act: its process ends, and the next one takes the same conversation.
	back := awayCEO(t, h.State)
	away := awayWhy(t, read("away"))
	back()
	returned := awayWhy(t, read("away"))
	file, err := os.OpenFile(transcript, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(ceoLine("u2", "words after the restart"))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	after := read("messages")

	// Assert
	if away != ceoAway {
		t.Fatalf("the away event while the CEO is away: %q; want %q", away, ceoAway)
	}
	if returned != "" {
		t.Fatalf("the away event once the CEO is back: %q; want it empty", returned)
	}
	if !strings.Contains(after, "words after the restart") || conversationNamed(t, after) != conversationNamed(t, page) {
		t.Fatalf("the messages after the restart: %s; want its words in conversation %s", after, conversationNamed(t, page))
	}
}

// TestACEOsMessagesOpenedWhileItIsAwayWaitForIt is the view that opens, or
// reconnects as each does every ten minutes, between two of the CEO's
// processes: its stream says the CEO is away, never refusing it for good, and
// sends the page once the CEO is back.
func TestACEOsMessagesOpenedWhileItIsAwayWaitForIt(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	userHome := t.TempDir()
	registerNativeCEO(t, h.State, "claude", "live-session")
	transcript := filepath.Join(runningCEOHarness(t, h.State, userHome, h.Root), "live-session.jsonl")
	writeFile(t, transcript, ceoLine("u1", "words from before"))
	service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}
	back := awayCEO(t, h.State)

	// Act
	read := ceoMessageStream(t, service)
	away := awayWhy(t, read("away"))
	back()
	page := read("page")

	// Assert
	if away != ceoAway {
		t.Fatalf("the first away event while the CEO is away: %q; want %q", away, ceoAway)
	}
	if !strings.Contains(page, "words from before") {
		t.Fatalf("the page once the CEO is back: %s", page)
	}
}

// Only a CEO's stream waits for it while it is away, since only a stream goes
// on once the CEO is back: its newest page, the page before a message and a
// picture asked for meanwhile are refused, as they were before #3188.
func TestACEOsPagesAndPicturesAskedForWhileItIsAwayAreRefused(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	userHome := t.TempDir()
	registerNativeCEO(t, h.State, "claude", "live-session")
	writeFile(t, filepath.Join(runningCEOHarness(t, h.State, userHome, h.Root), "live-session.jsonl"), ceoLine("u1", "words from before"))
	service := &Service{Store: store, Instance: "board-token", Options: Options{Tree: &fleettree.Reader{Home: userHome}}}
	handler := NewHTTP(service, "127.0.0.1:50000", nil)
	// No stream can open, so a request answered as a stream says so at once
	// rather than waiting for the CEO.
	handler.messageSlots = make(chan struct{})
	awayCEO(t, h.State)

	for _, test := range []struct{ name, query string }{
		{"its newest page", "ceo=ceo&token=board-token"},
		{"the page before a message", "ceo=ceo&token=board-token&before=1&conversation=c"},
		{"a picture", "ceo=ceo&token=board-token&picture=0.0&conversation=c"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Act
			response := httptest.NewRecorder()
			request := httptest.NewRequest("GET", "http://127.0.0.1:50000/api/messages?"+test.query, nil)
			request.RemoteAddr = "127.0.0.1:50001"
			handler.ServeHTTP(response, request)

			// Assert
			var refused struct{ Error string }
			if response.Code != 404 || json.Unmarshal(response.Body.Bytes(), &refused) != nil || refused.Error != "No CEO is running in a native terminal." {
				t.Errorf("GET %s while the CEO is away = %d %s; want 404, no CEO is running in a native terminal", test.query, response.Code, response.Body)
			}
		})
	}
}
