package supervisor

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// applied is held with c applied, as the board applies a change.
func applied(held any, c boardChange) (any, error) {
	switch {
	case c.Value != nil:
		var value any
		err := json.Unmarshal(c.Value, &value)
		return value, err
	case c.Keys != nil || c.Gone != nil:
		before, isObject := held.(map[string]any)
		if !isObject {
			return nil, fmt.Errorf("a change of keys reached %v, which is no object", held)
		}
		after := maps.Clone(before)
		for _, key := range c.Gone {
			delete(after, key)
		}
		for key, each := range c.Keys {
			value, err := applied(before[key], each)
			if err != nil {
				return nil, err
			}
			after[key] = value
		}
		return after, nil
	default:
		before, isList := held.([]any)
		if !isList {
			return nil, fmt.Errorf("a change of items reached %v, which is no list", held)
		}
		byID := map[string]any{}
		order := []string{}
		for _, item := range before {
			fields, isObject := item.(map[string]any)
			id, isNamed := fields["id"].(string)
			if !isObject || !isNamed {
				return nil, fmt.Errorf("a change of items reached the item %v, which has no id", item)
			}
			byID[id] = item
			order = append(order, id)
		}
		if c.Order != nil {
			order = c.Order
		}
		order = append(slices.DeleteFunc(slices.Clone(order), func(id string) bool { return slices.Contains(c.Removed, id) }), c.Appended...)
		after := []any{}
		for _, id := range order {
			item, isHeld := byID[id]
			if each, isChanged := c.Items[id]; isChanged {
				value, err := applied(item, each)
				if err != nil {
					return nil, err
				}
				item = value
			} else if !isHeld {
				return nil, fmt.Errorf("the change names the item %s, which the board does not hold", id)
			}
			after = append(after, item)
		}
		return after, nil
	}
}

func decoded(t *testing.T, text string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestAChangeCarriesOnlyWhatChangedAndGivesTheNextValue(t *testing.T) {
	tests := []struct {
		name, held, next, want string
	}{
		{"a key that changed deep down is sent alone", `{"a":1,"b":{"c":2,"d":4}}`, `{"a":1,"b":{"c":3,"d":4}}`, `{"keys":{"b":{"keys":{"c":{"value":3}}}}}`},
		{"a key that came is sent whole", `{"a":1}`, `{"a":1,"b":[1]}`, `{"keys":{"b":{"value":[1]}}}`},
		{"a key that went is named", `{"a":1,"b":2,"c":3}`, `{"a":1}`, `{"gone":["b","c"]}`},
		{"an item that changed is sent alone by its id", `[{"id":"x","n":1},{"id":"y","n":1}]`, `[{"id":"x","n":1},{"id":"y","n":2}]`, `{"items":{"y":{"keys":{"n":{"value":2}}}}}`},
		{"an item that came is sent whole with every id in order", `[{"id":"x"}]`, `[{"id":"y","n":1},{"id":"x"}]`, `{"order":["y","x"],"items":{"y":{"value":{"id":"y","n":1}}}}`},
		{"an item that went leaves every id in order", `[{"id":"x"},{"id":"y"}]`, `[{"id":"y"}]`, `{"order":["y"]}`},
		{"an item that went from among more is named alone", `[{"id":"x"},{"id":"y"},{"id":"z"}]`, `[{"id":"x"},{"id":"z"}]`, `{"removed":["y"]}`},
		{"an item that came at the end is named alone", `[{"id":"x"},{"id":"y"}]`, `[{"id":"x"},{"id":"y"},{"id":"z","n":1}]`, `{"appended":["z"],"items":{"z":{"value":{"id":"z","n":1}}}}`},
		{"the oldest item that went and one that came at the end are named alone", `[{"id":"w"},{"id":"x"},{"id":"y"}]`, `[{"id":"x"},{"id":"y"},{"id":"z"}]`, `{"removed":["w"],"appended":["z"],"items":{"z":{"value":{"id":"z"}}}}`},
		{"an item that came at the end while others moved leaves every id in order", `[{"id":"x"},{"id":"y"}]`, `[{"id":"y"},{"id":"x"},{"id":"z"}]`, `{"order":["y","x","z"],"items":{"z":{"value":{"id":"z"}}}}`},
		{"items that moved are sent as their order", `[{"id":"x"},{"id":"y"}]`, `[{"id":"y"},{"id":"x"}]`, `{"order":["y","x"]}`},
		{"a list whose items have no ids is sent whole", `[1,2]`, `[1,3]`, `{"value":[1,3]}`},
		{"a list whose ids repeat is sent whole", `[{"id":"x","n":1},{"id":"x","n":2}]`, `[{"id":"x","n":1},{"id":"x","n":3}]`, `{"value":[{"id":"x","n":1},{"id":"x","n":3}]}`},
		{"a list that emptied is sent whole", `[{"id":"x"}]`, `[]`, `{"value":[]}`},
		{"a list that was empty is sent whole", `null`, `[{"id":"x"}]`, `{"value":[{"id":"x"}]}`},
		{"a value of another kind is sent whole", `{"a":{"b":1}}`, `{"a":null}`, `{"keys":{"a":{"value":null}}}`},
		{"values holding JSON's own marks are split where they end", `{"a":"x,}]\"{:","b":[1,{"c":"]"}],"d":-1.5e3,"e":true}`, `{"a":"x,}]\"{:","b":[1,{"c":"]"}],"d":-1.5e3,"e":false}`, `{"keys":{"e":{"value":false}}}`},
		{"a key and an id written with escapes are the text they name", `{"a\u0026b":[{"n":1,"id":"x\"y"}]}`, `{"a\u0026b":[{"n":2,"id":"x\"y"}]}`, `{"keys":{"a\u0026b":{"items":{"x\"y":{"keys":{"n":{"value":2}}}}}}}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Act
			got, isChanged := changeOf(json.RawMessage(test.held), json.RawMessage(test.next))

			// Assert
			data, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if !isChanged || string(data) != test.want {
				t.Fatalf("changeOf(%s, %s) = %s, %t, want %s", test.held, test.next, data, isChanged, test.want)
			}
			if after, err := applied(decoded(t, test.held), got); err != nil || !reflect.DeepEqual(after, decoded(t, test.next)) {
				t.Fatalf("the change turned %s into %v (%v), want %s", test.held, after, err, test.next)
			}
		})
	}
}

func TestTheSameValueIsNoChange(t *testing.T) {
	if got, isChanged := changeOf(json.RawMessage(`{"a":[{"id":"x"}]}`), json.RawMessage(`{"a":[{"id":"x"}]}`)); isChanged {
		t.Fatalf("changeOf of a value and itself = %+v, want no change", got)
	}
}

func TestASnapshotsReadingsAreTakenOutOfWhatItsChangesCarry(t *testing.T) {
	// Arrange
	keys := keysOf(json.RawMessage(`{"revision":3,"at":"1","memory":{"available":8},"tasks":[],"disk":{"free":4}}`))

	// Act
	readings := takeReadings(keys)

	// Assert
	if !slices.Equal(slices.Sorted(maps.Keys(keys)), []string{"tasks"}) || !slices.Equal(slices.Sorted(maps.Keys(readings)), []string{"at", "disk", "memory", "revision"}) {
		t.Fatalf("the snapshot kept %v and its readings were %v, want tasks kept and at, disk, memory and revision taken", slices.Sorted(maps.Keys(keys)), slices.Sorted(maps.Keys(readings)))
	}
}

// streamEvent is one event of a board's stream: its name, its size, the
// snapshot the board holds once it took it in, and the meters the beat's live
// events laid over its meter box.
type streamEvent struct {
	name string
	size int
	data Snapshot
	live liveMeters
}

// openBoard opens one board's event stream and reports each event on the
// channel it returns with what the board holds after it: the snapshot it
// opened with, each change and reading applied to what it held, and each live
// event applied to the meters it holds apart. An event of another name
// changes nothing it holds.
func openBoard(t *testing.T, ctx context.Context, url string) <-chan streamEvent {
	t.Helper()
	request, _ := http.NewRequestWithContext(ctx, "GET", url+"/api/events", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	events := make(chan streamEvent, 64)
	go func() {
		defer close(events)
		reader := bufio.NewReaderSize(response.Body, 4<<20)
		// The meters the live events change start empty, as a board's do.
		var held any
		var liveHeld any = map[string]any{}
		name := ""
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\n")
			if after, isName := strings.CutPrefix(line, "event: "); isName {
				name = after
				continue
			}
			data, isData := strings.CutPrefix(line, "data: ")
			if !isData {
				continue
			}
			var value any
			if json.Unmarshal([]byte(data), &value) != nil {
				return
			}
			switch name {
			case "snapshot":
				held = value
			case "change", "meters":
				var c boardChange
				if json.Unmarshal([]byte(data), &c) != nil {
					return
				}
				if held, err = applied(held, c); err != nil {
					t.Errorf("the board could not take the change %s: %v", data, err)
					return
				}
			case "live":
				var c boardChange
				if json.Unmarshal([]byte(data), &c) != nil {
					return
				}
				if liveHeld, err = applied(liveHeld, c); err != nil {
					t.Errorf("the board could not take the live change %s: %v", data, err)
					return
				}
			}
			var snapshot Snapshot
			whole, _ := json.Marshal(held)
			if json.Unmarshal(whole, &snapshot) != nil {
				return
			}
			var meters liveMeters
			whole, _ = json.Marshal(liveHeld)
			if json.Unmarshal(whole, &meters) != nil {
				return
			}
			events <- streamEvent{name, len(data), snapshot, meters}
		}
	}()
	return events
}

// nextEvent reads the stream's next event, or fails when none comes in time.
func nextEvent(t *testing.T, events <-chan streamEvent, what string) streamEvent {
	t.Helper()
	select {
	case event, isOpen := <-events:
		if !isOpen {
			t.Fatalf("the stream ended while the test waited for %s", what)
		}
		return event
	case <-time.After(time.Minute):
		t.Fatalf("the stream sent nothing while the test waited for %s", what)
		return streamEvent{}
	}
}

// nextReading reads the stream's events up to its next reading, which ends
// each build and each change of the items, since every one has a revision of
// its own: what the board holds once it took them whole.
func nextReading(t *testing.T, events <-chan streamEvent, what string) streamEvent {
	t.Helper()
	for {
		if event := nextEvent(t, events, what); event.name == "meters" {
			return event
		}
	}
}

// boardFixture is a supervisor serving one board, whose store holds count
// questions waiting. A board's stream builds its snapshots away from its
// handler, and a build of a store whose folder goes makes its state folder's
// native-inbox again (#3291), so before the folder goes the fixture waits out
// the build its test left running and lets none begin after it.
func boardFixture(t *testing.T, count int) (*Service, *Store, string) {
	t.Helper()
	store, _ := testStore(t)
	for i := range count {
		question := Question{ID: fmt.Sprintf("question-%03d", i), Identity: strings.Repeat("c", 64), Text: "Merge the train for the pull requests it holds?", Options: []string{"Yes", "No"}, CreatedAt: time.Now().UTC()}
		if err := store.acceptQuestion(question); err != nil {
			t.Fatal(err)
		}
	}
	s := &Service{Store: store, Instance: "test-instance", subscribers: map[chan struct{}]struct{}{}, done: make(chan struct{})}
	var builds sync.RWMutex
	isEnded := false
	s.buildSnapshot = func() (Snapshot, error) {
		builds.RLock()
		defer builds.RUnlock()
		if isEnded {
			return Snapshot{}, errors.New("the test ended")
		}
		return s.buildBoardSnapshot()
	}
	t.Cleanup(func() {
		builds.Lock()
		isEnded = true
		builds.Unlock()
	})
	handler := NewHTTP(s, "", nil)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	handler.Host = strings.TrimPrefix(server.URL, "http://")
	return s, store, server.URL
}

// A board's stream builds its snapshots away from its handler, so a build can
// still read the fleet once its test ended, and one made the state folder's
// native-inbox again while t.TempDir removed it (#3291). The fixture waits out
// a build its test left running before the folder goes.
func TestABoardFixtureWaitsOutTheSnapshotBuildItsTestLeftRunning(t *testing.T) {
	// Arrange: the build for a change holds its read of the machine's
	// processors a second, past its test's end. It reads them at every build,
	// where memory is read once a beat.
	var isChanged atomic.Bool
	began, held := make(chan struct{}), make(chan struct{})
	t.Run("a board", func(t *testing.T) {
		s, _, url := boardFixture(t, 1)
		s.Options.Dispatch = &Dispatch{
			Memory: func() (Memory, error) {
				return Memory{Available: 8 << 30, Total: 32 << 30, CommitAvailable: 64 << 30, CommitLimit: 96 << 30}, nil
			},
			Processors: func() (Processors, error) {
				if isChanged.CompareAndSwap(true, false) {
					close(began)
					time.Sleep(time.Second)
					close(held)
				}
				return Processors{PerformanceCores: 8, Free: 1}, nil
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		events := openBoard(t, ctx, url)
		nextEvent(t, events, "its first snapshot")

		// Act: the fleet changes, and the test ends while its build reads.
		isChanged.Store(true)
		s.publish(nil)
		select {
		case <-began:
		case <-time.After(time.Minute):
			t.Fatal("no snapshot was built for the change within a minute")
		}
	})

	// Assert
	select {
	case <-held:
	default:
		t.Error("the test's folder went while a build of its board's snapshot still read the fleet, want the build waited out first")
		<-held
	}
}

// #1611: every open board was sent the whole fleet on every change, a
// megabyte, though most changes moved a clock or a meter.
func TestABuildThatChangedNothingSendsTheBoardOnlyItsTime(t *testing.T) {
	// Arrange: a board open with its first snapshot.
	s, _, url := boardFixture(t, 100)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := openBoard(t, ctx, url)
	opened := nextEvent(t, events, "its first snapshot")

	// Act: the fleet is read again and nothing in it changed.
	s.publish(nil)

	// Assert: its time and revision alone, as a reading.
	built := nextEvent(t, events, "the next build")
	if built.name != "meters" || built.size > 100 {
		t.Fatalf("the stream sent a %s of %d bytes for a fleet that did not change, want its readings in 100 bytes at most (the snapshot was %d)", built.name, built.size, opened.size)
	}
	if !built.data.At.After(opened.data.At) || built.data.Revision <= opened.data.Revision || len(built.data.Questions) != 100 {
		t.Errorf("the board holds the time %s, the revision %d and %d questions, want a later time, a later revision and the 100 questions", built.data.At, built.data.Revision, len(built.data.Questions))
	}
}

// A meter reading changed the snapshot, so the board parsed the whole fleet
// it holds for it (#1611).
func TestAMeterReadingReachesTheBoardInAnEventOfItsOwn(t *testing.T) {
	// Arrange: a board open with its first snapshot, its machine's
	// processors read at half free. They are read at every build, where
	// memory is read once a beat.
	s, _, url := boardFixture(t, 100)
	var free atomic.Value
	free.Store(0.5)
	s.Options.Dispatch = &Dispatch{
		Memory: func() (Memory, error) {
			return Memory{Available: 8 << 30, Total: 32 << 30, CommitAvailable: 64 << 30, CommitLimit: 96 << 30}, nil
		},
		Processors: func() (Processors, error) {
			return Processors{PerformanceCores: 8, Free: free.Load().(float64)}, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := openBoard(t, ctx, url)
	opened := nextEvent(t, events, "its first snapshot")

	// Act: the next reading finds a quarter free.
	free.Store(0.25)
	s.publish(nil)

	// Assert
	read := nextEvent(t, events, "the next reading")
	if read.name != "meters" || read.size > 400 {
		t.Fatalf("the stream sent a %s of %d bytes for a new reading, want the readings in 400 bytes at most (the snapshot was %d)", read.name, read.size, opened.size)
	}
	if opened.data.Processors == nil || opened.data.Processors.Free != 0.5 || read.data.Processors == nil || read.data.Processors.Free != 0.25 || len(read.data.Questions) != 100 {
		t.Errorf("the board held %+v and then %+v with %d questions, want half the cores free, then a quarter with the 100 questions", opened.data.Processors, read.data.Processors, len(read.data.Questions))
	}
}

func TestAnAnsweredItemReachesTheBoardAsThatItemAlone(t *testing.T) {
	// Arrange: a board open with its first snapshot, a hundred questions
	// waiting.
	s, store, url := boardFixture(t, 100)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := openBoard(t, ctx, url)
	opened := nextEvent(t, events, "its first snapshot")

	// Act: one question is dismissed.
	if _, err := store.Queue(Action{ID: "dismiss-1", Kind: "question_clear", QuestionID: "question-042", Generation: strings.Repeat("c", 64)}); err != nil {
		t.Fatal(err)
	}
	s.publish(nil)

	// Assert
	answered := nextEvent(t, events, "the dismissed question")
	if answered.name != "change" || answered.size*20 > opened.size {
		t.Fatalf("the stream sent a %s of %d bytes for one dismissed question, want a change of a twentieth of the %d byte snapshot at most", answered.name, answered.size, opened.size)
	}
	statuses := map[string]string{}
	for _, question := range answered.data.Questions {
		statuses[question.ID] = question.Status
	}
	if len(statuses) != 100 || statuses["question-042"] != "cleared" || statuses["question-041"] != "pending" {
		t.Errorf("the board holds %d questions with question-042 %q and question-041 %q, want 100 with only question-042 cleared", len(statuses), statuses["question-042"], statuses["question-041"])
	}
	if !slices.ContainsFunc(answered.data.Actions, func(action Action) bool { return action.ID == "dismiss-1" }) {
		t.Errorf("the board holds the actions %+v, want the dismiss he sent", answered.data.Actions)
	}
}

// The snapshot listed its sessions oldest update first, so a session that
// reported moved to the end of the list, and the board was sent the id of
// every session again, 512 of them on the live fleet (#1611).
func TestASessionThatReportsReachesTheBoardWithoutEverySessionsID(t *testing.T) {
	// Arrange: a board open with its first snapshot, a hundred CEO sessions
	// reporting, the first by id the oldest.
	s, store, url := boardFixture(t, 0)
	started := time.Now().UTC().Add(-time.Hour)
	for i := range 100 {
		reportAsCEO(t, store, "SessionStart", fmt.Sprintf("session-%03d", i), "", started.Add(time.Duration(i)*time.Second))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := openBoard(t, ctx, url)
	opened := nextEvent(t, events, "its first snapshot")
	ids := 0
	for _, session := range opened.data.Sessions {
		ids += len(session.ID)
	}

	// Act: the oldest session reports.
	reportAsCEO(t, store, "UserPromptSubmit", "session-000", "turn-1", time.Now().UTC())
	s.publish(nil)

	// Assert
	reported := nextEvent(t, events, "the session's report")
	if reported.name != "change" || reported.size >= ids {
		t.Fatalf("the stream sent a %s of %d bytes for one session's report, want a change smaller than the %d bytes of the %d sessions' ids", reported.name, reported.size, ids, len(opened.data.Sessions))
	}
	newest := slices.MaxFunc(reported.data.Sessions, func(one, other Session) int { return one.UpdatedAt.Compare(other.UpdatedAt) })
	if len(reported.data.Sessions) != 100 || newest.NativeID != "session-000" || newest.TurnID != "turn-1" {
		t.Errorf("the board holds %d sessions, the newest %s on turn %q, want 100 with session-000 the newest on turn-1", len(reported.data.Sessions), newest.NativeID, newest.TurnID)
	}
}
