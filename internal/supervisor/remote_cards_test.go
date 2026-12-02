package supervisor

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/remoteaccess"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// pairedHomes is a board and a desk, each a home of its own with its own
// supervisor store, paired over a test tailnet: the board's side of the
// link, the desk's worker, whose own goblins spawn records the task it
// starts, and the desk's board, which reports and takes replies for it.
func pairedHomes(t *testing.T) (*Service, *fleetlink.Board, *Service, *fleetlink.Worker) {
	t.Helper()
	boardStore, boardHome := testStore(t)
	deskStore, deskHome := testStore(t)
	link := &fleetlink.Board{Dir: fleetlink.Dir(boardHome.State), Self: func(context.Context) (remoteaccess.Self, error) {
		return remoteaccess.Self{Host: "board.example.ts.net", Peers: []string{"desk.example.ts.net"}}, nil
	}}
	server := httptest.NewTLSServer(link)
	t.Cleanup(server.Close)
	transport := server.Client().Transport.(*http.Transport).Clone()
	address := server.Listener.Addr().String()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	transport.TLSClientConfig.ServerName = "example.com"
	caller := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	printed, err := link.NewLink("https://board.example.ts.net:4311")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fleetlink.Join(context.Background(), fleetlink.Dir(deskHome.State), printed, remoteaccess.Self{Host: "desk.example.ts.net", Peers: []string{"board.example.ts.net"}}, caller); err != nil {
		t.Fatal(err)
	}
	desk := &Service{Store: deskStore, Instance: "desk"}
	checkout := filepath.Join(deskHome.Root, "work")
	worker := &fleetlink.Worker{Dir: fleetlink.Dir(deskHome.State), DataDir: deskHome.Data, StateDir: deskHome.State, Caller: caller, Report: desk.RemoteReports, Reply: desk.TakeReply,
		Read:  func() fleetlink.Reading { return fleetlink.Reading{} },
		Admit: func() (string, error) { return "", nil },
		Spawn: func(_ context.Context, args []string) (string, error) {
			return "", state.WriteTaskMeta(deskHome.State, state.TaskMeta{ID: args[1], Project: checkout, Worktree: checkout, Harness: "codex", Mode: "no-mistakes", Kind: "ship", Backend: "herdr", SpawnGen: "g1", HerdrSession: "desk", HerdrWorkspaceID: "w1", HerdrTabID: "tab1", HerdrPaneID: "p1"})
		},
	}
	board := &Service{Store: boardStore, Instance: "instance-1", Options: Options{Link: link}}
	return board, link, desk, worker
}

// beatUntil beats worker, at most a hundred times, until isDone.
func beatUntil(t *testing.T, worker *fleetlink.Worker, isDone func() bool) {
	t.Helper()
	for range 100 {
		if err := worker.Beat(context.Background()); err != nil {
			t.Fatal(err)
		}
		if isDone() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the desk beat a hundred times and the board never heard what it waited for")
}

// The owner's word for #3031: the cards a goblin started from this board
// raises on the other machine show on this board, and his answer there
// reaches the goblin's own board on that machine, where its card then
// reads as that machine says. An answer that machine refuses closes his
// card here with why, as an answer that never arrived does, while the
// question still waits on that machine.
func TestACardTheOtherMachinesGoblinRaisedIsAnsweredOnThisBoard(t *testing.T) {
	// Arrange
	board, link, desk, worker := pairedHomes(t)
	if err := link.Place(fleetlink.Placement{ID: "remote-1", Machine: "desk", Project: "demo", Brief: "# Brief", Title: "Fix the total"}); err != nil {
		t.Fatal(err)
	}
	beatUntil(t, worker, func() bool {
		placed, _, _ := link.Placed("remote-1")
		return placed.State == fleetlink.Started
	})
	meta, err := state.ReadTaskMeta(desk.Store.Home.State, "remote-1")
	if err != nil {
		t.Fatal(err)
	}
	asked := Question{ID: "notify-remote-1-3", Identity: goblinIdentity(meta), Text: "Which database?", Options: []string{"SQLite", "Postgres"}, CreatedAt: time.Now().UTC(), Status: "pending", Task: "remote-1", Generation: "g1", Seq: 3}
	if err := desk.Store.acceptQuestion(asked); err != nil {
		t.Fatal(err)
	}
	handler := NewHTTP(board, "board.local", nil)
	press := func(id string, q Question, text string) int {
		body, err := json.Marshal(map[string]string{"id": id, "kind": "goblin_answer", "question_id": q.ID, "generation": q.Identity, "answer_kind": "option", "text": text})
		if err != nil {
			t.Fatal(err)
		}
		return boardRequest(handler, "POST", "/api/actions", string(body)).Code
	}
	shown := func(q Question) Question {
		t.Helper()
		if err := board.ingestRemoteCards(); err != nil {
			t.Fatal(err)
		}
		items, _ := board.Items()
		if at := slices.IndexFunc(items.Questions, func(shown Question) bool { return shown.ID == q.ID }); at >= 0 {
			return items.Questions[at]
		}
		return Question{}
	}
	replied := func(isDone func([]fleetlink.Reply) bool) func() bool {
		return func() bool {
			replies, err := link.Replies()
			return err == nil && isDone(replies)
		}
	}

	// Act
	beatUntil(t, worker, func() bool { return shown(asked).ID != "" })
	raised := shown(asked)
	earlierCode := press("answer-0", Question{ID: asked.ID, Identity: strings.Repeat("b", 64)}, "Postgres")
	refusedCode := press("answer-1", asked, "MySQL")
	beatUntil(t, worker, replied(func(replies []fleetlink.Reply) bool { return len(replies) == 1 && replies[0].Error != "" }))
	refused := shown(asked)
	stillWaiting := desk.Store.Snapshot().Questions[0]
	againCode := press("answer-1", asked, "MySQL")
	takenCode := press("answer-2", asked, "Postgres")
	sent := shown(asked)
	beatUntil(t, worker, replied(func(replies []fleetlink.Reply) bool { return len(replies) == 1 }))
	answered := shown(asked)

	// Assert
	if raised.Machine != "desk" || raised.Task != "remote-1" || raised.Status != "pending" || raised.Seq != 0 || raised.Generation != "" {
		t.Errorf("the board shows %+v, want the desk's goblin's question waiting on him", raised)
	}
	if refusedCode != http.StatusAccepted || refused.Status != "failed" || refused.Message != "desk did not take your answer: select one of the CEO's supplied choices" {
		t.Errorf("after an answer the desk refused (%d) the card is %q %q, want it closed as not delivered, with why", refusedCode, refused.Status, refused.Message)
	}
	if stillWaiting.Status != "pending" || stillWaiting.AnswerID != "" {
		t.Errorf("after the desk refused his answer its question is %q %q, want it still waiting on him there", stillWaiting.Status, stillWaiting.AnswerID)
	}
	if earlierCode != http.StatusConflict || againCode != http.StatusConflict {
		t.Errorf("a press from an earlier session answered %d and the refused answer again %d, want both refused", earlierCode, againCode)
	}
	if takenCode != http.StatusAccepted || sent.Status != "queued" || sent.Answer != "Postgres" || sent.Message != "Sent to desk." {
		t.Errorf("as his answer goes (%d) the card is %q %q %q, want it on its way to the desk", takenCode, sent.Status, sent.Answer, sent.Message)
	}
	own := desk.Store.Snapshot().Questions[0]
	if own.AnswerID != "answer-2" || own.Status != "queued" || own.Answer != "Postgres" {
		t.Errorf("the desk's own board holds %+v, want his answer queued for its goblin", own)
	}
	if answered.AnswerID != "answer-2" || answered.Status != own.Status || answered.Message != own.Message {
		t.Errorf("the board shows %+v, want the card as the desk says it stands", answered)
	}
	if actions := board.Store.Snapshot().Actions; len(actions) != 0 {
		t.Errorf("this board queued %+v, want nothing of its own", actions)
	}
}

// A machine sends the board it works for the cards its task raised there,
// without what names its own files, and a page only it opens unlinked. A
// card of a task the board did not ask about stays.
func TestAMachineSendsTheCardsItsTaskRaisedWithoutItsOwnFiles(t *testing.T) {
	// Arrange
	store, h := testStore(t)
	meta, err := state.ReadTaskMeta(h.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	identity, now := goblinIdentity(meta), time.Now().UTC()
	page := filepath.Join(h.Root, "pages", "chart.html")
	images := []string{filepath.Join(h.Root, "one.png"), filepath.Join(h.Root, "two.png")}
	for _, q := range []Question{
		{ID: "notify-task-1-3", Identity: identity, Text: "Which chart? It reads with token=not-a-real-one", Options: []string{"Bars", "Lines"}, CreatedAt: now, Task: "task-1", Generation: "g1", Seq: 3, Images: images, AsksPage: "http://127.0.0.1:4317/session/abc", AsksPageFile: page},
		{ID: "notify-other-1", Identity: identity, Text: "Ship it?", Options: []string{"Yes", "No"}, CreatedAt: now, Task: "other", Generation: "g1", Seq: 1},
	} {
		if err := store.acceptQuestion(q); err != nil {
			t.Fatal(err)
		}
	}
	store.mu.Lock()
	store.db.Reviews = append(store.db.Reviews,
		Review{ID: "review-page", Identity: identity, Task: "task-1", Title: "Look at the chart", Lavish: "http://127.0.0.1:4317/session/def", LavishPage: page, State: "open", CreatedAt: now, UpdatedAt: now},
		Review{ID: "review-link", Identity: identity, Task: "task-1", Title: "Approve the deploy", Link: "https://example.com/deploys/7", State: "open", CreatedAt: now.Add(-time.Minute), UpdatedAt: now},
	)
	err = store.save()
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	service := &Service{Store: store, Instance: "instance"}

	// Act
	reports, err := service.RemoteReports(map[string]time.Time{"task-1": now})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	said := reports["task-1"].Task
	var row remoteTask
	if err := json.Unmarshal(said, &row); err != nil {
		t.Fatal(err)
	}
	if len(row.Questions) != 1 || row.Questions[0].ID != "notify-task-1-3" || row.Questions[0].Text != "Which chart? It reads with token=[redacted]" {
		t.Fatalf("the report holds the questions %+v, want task-1's alone, its key redacted", row.Questions)
	}
	if q := row.Questions[0]; q.Seq != 0 || q.Generation != "" || q.AsksPage != "" || q.AsksPageFile != "" || q.ImageCount != 0 || len(q.Images) != 0 {
		t.Errorf("the question is sent as %+v, want nothing of this machine's own", q)
	}
	if len(row.Reviews) != 2 || row.Reviews[0].Lavish != "" || row.Reviews[0].LavishPage != "" || row.Reviews[1].Link != "https://example.com/deploys/7" {
		t.Errorf("the reviews are sent as %+v, want the page only this machine opens unlinked and the web link kept", row.Reviews)
	}
	root, err := json.Marshal(h.Root)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(said), strings.Trim(string(root), `"`)) {
		t.Errorf("the report names this machine's own folder: %s", said)
	}
}

// The board shows a card another machine sent only as a card may stand,
// for a task that runs there now, never one that takes the place of the
// board's own, and with no link the board would open as its own.
func TestTheBoardShowsOnlyTheCardsAMachineMaySend(t *testing.T) {
	identity, now := strings.Repeat("a", 64), time.Now().UTC().Format(time.RFC3339Nano)
	question := func(id, status string) string {
		return `{"id":"` + id + `","identity":"` + identity + `","text":"Which database?","options":["SQLite","Postgres"],"created_at":"` + now + `","status":"` + status + `"}`
	}
	for name, c := range map[string]struct {
		state     string
		said      string
		questions []string
		reviews   []string
	}{
		"a question waiting on him":                  {state: fleetlink.Started, said: `{"phase":"waiting","questions":[` + question("question-1", "pending") + `]}`, questions: []string{"question-1"}},
		"a question in a state the board lacks":      {state: fleetlink.Started, said: `{"phase":"waiting","questions":[` + question("question-1", "exploding") + `]}`},
		"a question of the board's own ID":           {state: fleetlink.Started, said: `{"phase":"waiting","questions":[` + question("board-own", "pending") + `]}`},
		"the same question twice":                    {state: fleetlink.Started, said: `{"phase":"waiting","questions":[` + question("question-1", "pending") + `,` + question("question-1", "pending") + `]}`, questions: []string{"question-1"}},
		"an open question of a task that finished":   {state: fleetlink.Finished, said: `{"phase":"done","questions":[` + question("question-1", "pending") + `]}`},
		"a closed question of a task that finished":  {state: fleetlink.Finished, said: `{"phase":"done","questions":[` + question("question-1", "succeeded") + `]}`, questions: []string{"question-1"}},
		"a review whose page only its machine opens": {state: fleetlink.Started, said: `{"phase":"waiting","reviews":[{"id":"review-1","identity":"` + identity + `","title":"Look at the chart","lavish":"http://127.0.0.1:4317/session/abc","state":"open","created_at":"` + now + `","updated_at":"` + now + `"}]}`, reviews: []string{"review-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store, _, link := placedOnDesk(t, fleetlink.Placement{State: c.state, PlacedAt: time.Now().UTC()}, c.said)
			if err := store.acceptQuestion(Question{ID: "board-own", Identity: identity, Text: "The board's own?", CreatedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
			service := &Service{Store: store, Instance: "instance", Options: Options{Link: link}}

			// Act
			err := service.ingestRemoteCards()
			items, _ := service.Items()

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			var shown []string
			for _, q := range items.Questions {
				if q.Machine != "" {
					shown = append(shown, q.ID)
				}
			}
			if !slices.Equal(shown, c.questions) {
				t.Errorf("the board shows the desk's questions %q, want %q", shown, c.questions)
			}
			var reviews []string
			for _, r := range items.Reviews {
				reviews = append(reviews, r.ID)
				if r.Machine != "desk" || r.Task != "task" || r.Lavish != "" {
					t.Errorf("the board shows the review %+v, want it the desk's task's, unlinked", r)
				}
			}
			if !slices.Equal(reviews, c.reviews) {
				t.Errorf("the board shows the desk's reviews %q, want %q", reviews, c.reviews)
			}
		})
	}
}

// A machine takes a reply from its board only as a press on a card that the
// task it names raised there.
func TestAMachineTakesAReplyOnlyForACardOfItsTask(t *testing.T) {
	for name, c := range map[string]struct {
		task, reply string
		refused     string
	}{
		"an answer to the task's question": {task: "task-1", reply: `{"id":"answer-1","kind":"goblin_answer","generation":"IDENTITY","question_id":"notify-task-1-3","answer_kind":"option","text":"Postgres"}`},
		"an answer naming another task":    {task: "other", reply: `{"id":"answer-1","kind":"goblin_answer","generation":"IDENTITY","question_id":"notify-task-1-3","answer_kind":"option","text":"Postgres"}`, refused: "it answers no card of other on this machine"},
		"a press the board never sends":    {task: "task-1", reply: `{"id":"answer-1","kind":"message","generation":"IDENTITY","question_id":"notify-task-1-3","text":"Postgres"}`, refused: "it answers no card of task-1 on this machine"},
		"a field the board never sends":    {task: "task-1", reply: `{"id":"answer-1","kind":"goblin_answer","generation":"IDENTITY","question_id":"notify-task-1-3","text":"Postgres","file":"secrets.txt"}`, refused: "the reply cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			store, h := testStore(t)
			meta, err := state.ReadTaskMeta(h.State, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			identity := goblinIdentity(meta)
			if err := store.acceptQuestion(Question{ID: "notify-task-1-3", Identity: identity, Text: "Which database?", Options: []string{"SQLite", "Postgres"}, CreatedAt: time.Now().UTC(), Task: "task-1", Generation: "g1", Seq: 3}); err != nil {
				t.Fatal(err)
			}
			service := &Service{Store: store, Instance: "instance"}

			// Act
			err = service.TakeReply(c.task, json.RawMessage(strings.ReplaceAll(c.reply, "IDENTITY", identity)))

			// Assert
			own := store.Snapshot().Questions[0]
			if c.refused == "" && (err != nil || own.AnswerID != "answer-1" || own.Status != "queued") {
				t.Errorf("TakeReply = %v and the question is %q %q, want his answer queued", err, own.Status, own.AnswerID)
			}
			if c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused) || own.AnswerID != "") {
				t.Errorf("TakeReply = %v and the question holds %q, want it refused as %q with nothing queued", err, own.AnswerID, c.refused)
			}
		})
	}
}

// A review that the other machine's goblin raised is answered on this board
// as one of its own is, and that machine's own board takes the answer, which
// reads here as on its way until that machine says its goblin has it.
func TestAReviewTheOtherMachinesGoblinRaisedIsAnsweredOnThisBoard(t *testing.T) {
	// Arrange
	board, link, desk, worker := pairedHomes(t)
	if err := link.Place(fleetlink.Placement{ID: "remote-1", Machine: "desk", Project: "demo", Brief: "# Brief", Title: "Fix the total"}); err != nil {
		t.Fatal(err)
	}
	beatUntil(t, worker, func() bool {
		placed, _, _ := link.Placed("remote-1")
		return placed.State == fleetlink.Started
	})
	meta, err := state.ReadTaskMeta(desk.Store.Home.State, "remote-1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	desk.Store.mu.Lock()
	desk.Store.db.Reviews = append(desk.Store.db.Reviews, Review{ID: "review-remote-1", Identity: goblinIdentity(meta), Task: "remote-1", Title: "Approve the deploy", Link: "https://example.com/deploys/7", State: "open", CreatedAt: now, UpdatedAt: now})
	err = desk.Store.save()
	desk.Store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	shown := func() Review {
		t.Helper()
		if err := board.ingestRemoteCards(); err != nil {
			t.Fatal(err)
		}
		items, _ := board.Items()
		if at := slices.IndexFunc(items.Reviews, func(r Review) bool { return r.ID == "review-remote-1" }); at >= 0 {
			return items.Reviews[at]
		}
		return Review{}
	}
	beatUntil(t, worker, func() bool { return shown().ID != "" })
	body, err := json.Marshal(map[string]string{"id": "answer-1", "kind": "review_answer", "review_id": "review-remote-1", "generation": goblinIdentity(meta), "text": "Ship it"})
	if err != nil {
		t.Fatal(err)
	}

	// Act
	code := boardRequest(NewHTTP(board, "board.local", nil), "POST", "/api/actions", string(body)).Code
	sent := shown()
	beatUntil(t, worker, func() bool {
		replies, err := link.Replies()
		return err == nil && len(replies) == 0
	})
	answered := shown()

	// Assert
	if code != http.StatusAccepted || sent.State != "answered" || sent.Answer != "Ship it" || sent.Reason != "Sent to desk." {
		t.Errorf("as his answer goes (%d) the review is %q %q %q, want it on its way to the desk", code, sent.State, sent.Answer, sent.Reason)
	}
	own := desk.Store.Snapshot().Reviews[0]
	if own.State != "answered" || own.Answer != "Ship it" || own.AnswerID != "answer-1" {
		t.Errorf("the desk's own board holds %+v, want his answer for its goblin", own)
	}
	if answered.State != "answered" || answered.AnswerID != "answer-1" || answered.Delivered || answered.Machine != "desk" {
		t.Errorf("the board shows %+v, want the review as the desk says it stands", answered)
	}
	if actions := board.Store.Snapshot().Actions; len(actions) != 0 {
		t.Errorf("this board queued %+v, want nothing of its own", actions)
	}
}
