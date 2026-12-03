package supervisor

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A board that connects is sent the newest snapshot already built at once,
// and the next build as a change. One that waited for a build newer than the
// fleet's latest change, which comes about once a second, waited for the
// build under way and the one after it, and on 2026-12-02 one build took 5
// to 55 seconds while the system drive was slow to open files, so the board
// stayed empty that long (#3217).
func TestAConnectingBoardIsSentTheNewestSnapshotBuiltWithoutWaitingForABuild(t *testing.T) {
	// Arrange: one snapshot was built, the fleet changed after it, and every
	// later build runs until the test lets it finish.
	store, _ := testStore(t)
	s := &Service{Store: store, Instance: "test-instance", subscribers: map[chan struct{}]struct{}{}, done: make(chan struct{})}
	handler := NewHTTP(s, "", nil)
	finish := make(chan struct{})
	var builds atomic.Int32
	s.buildSnapshot = func() (Snapshot, error) {
		snapshot, err := s.Snapshot()
		if builds.Add(1) > 1 {
			<-finish
		}
		return snapshot, err
	}
	if _, err := s.SnapshotSince(s.Revision()); err != nil {
		t.Fatal(err)
	}
	s.publish(nil)
	server := httptest.NewServer(handler)
	defer server.Close()
	release := sync.OnceFunc(func() { close(finish) })
	defer release()
	handler.Host = strings.TrimPrefix(server.URL, "http://")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Act: the build under way finishes after 30 seconds if the board is
	// still waiting for it, longer than a stall of the machine.
	late := time.AfterFunc(30*time.Second, release)
	events := openBoard(t, ctx, server.URL)
	opened := nextEvent(t, events, "the first snapshot")

	// Assert: the snapshot built before, and then the build the stream
	// began, since the fleet changed after the first one began.
	if !late.Stop() {
		t.Fatal("the board got its first snapshot only once the build under way finished")
	}
	if opened.name != "snapshot" {
		t.Fatalf("the stream opened with %s, want a snapshot", opened.name)
	}
	release()
	fresh := nextReading(t, events, "the build after it")
	if !fresh.data.At.After(opened.data.At) {
		t.Fatalf("the next reading was built at %s, want a build after the first one at %s", fresh.data.At, opened.data.At)
	}
}

// A board that connects while the snapshot's builds fail is sent no older
// snapshot to show as live: the stream ends before it sends one, so the
// board says it is reconnecting.
func TestAConnectingBoardIsSentNoSnapshotWhileBuildsFail(t *testing.T) {
	// Arrange: one snapshot was built, then the fleet changed and every
	// build after it fails.
	store, _ := testStore(t)
	s := &Service{Store: store, Instance: "test-instance", subscribers: map[chan struct{}]struct{}{}, done: make(chan struct{})}
	handler := NewHTTP(s, "", nil)
	var builds atomic.Int32
	s.buildSnapshot = func() (Snapshot, error) {
		if builds.Add(1) > 1 {
			return Snapshot{}, errors.New("the fleet could not be read")
		}
		return s.Snapshot()
	}
	if _, err := s.SnapshotSince(s.Revision()); err != nil {
		t.Fatal(err)
	}
	s.publish(nil)
	if _, err := s.SnapshotSince(s.Revision()); err == nil {
		t.Fatal("the build after the change did not fail")
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	handler.Host = strings.TrimPrefix(server.URL, "http://")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Act
	events := openBoard(t, ctx, server.URL)

	// Assert
	select {
	case event, isOpen := <-events:
		if isOpen {
			t.Fatalf("the stream sent %s while every build failed, want it to end", event.name)
		}
	case <-time.After(time.Minute):
		t.Fatal("the stream neither sent anything nor ended while every build failed")
	}
}

// The Overlord, 2026-10-02: an item the CEO answers "hangs around for a stale
// second or two". Measured that day: the live board took 3 to 13 seconds to
// build one snapshot, which reads the fleet from several hundred files, and
// the Command Center's items reached the board only inside it. They live in
// the store's memory, so the stream sends their change alone the moment one
// changes, and a snapshot built before the change carries them as they are
// when it is sent, never as they were when its build began.
func TestTheStreamSendsTheCommandCentersItemsAheadOfASnapshotStillBeingBuilt(t *testing.T) {
	// Arrange: a board with one question waiting, whose next snapshot takes
	// until the test lets it finish and was begun before the question closed.
	store, _ := testStore(t)
	identity := strings.Repeat("c", 64)
	if err := store.acceptQuestion(Question{ID: "merge-the-train", Identity: identity, Text: "Merge it?", Options: []string{"Yes", "No"}, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	s := &Service{Store: store, Instance: "test-instance", subscribers: map[chan struct{}]struct{}{}, done: make(chan struct{})}
	handler := NewHTTP(s, "", nil)
	begun, finish := make(chan struct{}, 8), make(chan struct{})
	first := true
	s.buildSnapshot = func() (Snapshot, error) {
		snapshot, err := s.Snapshot()
		if first {
			first = false
			return snapshot, err
		}
		begun <- struct{}{}
		<-finish
		return snapshot, err
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	// A build still held when the test ends is let go before the server
	// closes, which waits for its stream.
	release := sync.OnceFunc(func() { close(finish) })
	defer release()
	handler.Host = strings.TrimPrefix(server.URL, "http://")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := openBoard(t, ctx, server.URL)
	if opened := nextEvent(t, events, "its first snapshot"); opened.name != "snapshot" || opened.data.Questions[0].Status != "pending" {
		t.Fatalf("the stream opened with %s and the question %+v, want a snapshot with it pending", opened.name, opened.data.Questions)
	}

	// Act: a snapshot build begins, and only then is the question dismissed.
	s.publish(nil)
	<-begun
	if _, err := store.Queue(Action{ID: "dismiss-1", Kind: "question_clear", QuestionID: "merge-the-train", Generation: identity}); err != nil {
		t.Fatal(err)
	}
	s.publish(nil)

	// Assert: the items arrive while that build is still running, and then
	// their revision.
	items := nextEvent(t, events, "the Command Center's items")
	if items.name != "change" || items.data.Instance != "test-instance" || len(items.data.Questions) != 1 || items.data.Questions[0].Status != "cleared" {
		t.Fatalf("the stream sent %s with the questions %+v before the snapshot was built, want a change of the items with the question cleared", items.name, items.data.Questions)
	}
	if len(items.data.Actions) != 1 || items.data.Actions[0].ID != "dismiss-1" {
		t.Errorf("the items carry the actions %+v, want the dismiss he sent", items.data.Actions)
	}
	revised := nextReading(t, events, "the items' revision")

	// Act: the build that began before the dismiss finishes.
	release()

	// Assert: its snapshot shows the question as it is now.
	built := nextReading(t, events, "the snapshot")
	if built.data.Questions[0].Status != "cleared" {
		t.Fatalf("the board then holds the question %s, want it still cleared", built.data.Questions[0].Status)
	}
	if built.data.Revision < revised.data.Revision {
		t.Errorf("the snapshot's revision %d is older than the items' %d, so the board would go back to an older one", built.data.Revision, revised.data.Revision)
	}
}
