package supervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
)

const pairTestKeyEnv = "GOBLINS_PAIR_TEST_KEY"

// pairRunner reads the repository the pair tests build, project and its
// worktrees, with real git, and leaves every other command to the fake forge.
// mergeExit, when set, is what git merge-tree answers in place of git, and
// hasNoOrigin has git itself answer for the origin of project.
type pairRunner struct {
	*overlapForge
	project     string
	mergeExit   int
	hasNoOrigin bool
}

func (r *pairRunner) Run(ctx context.Context, request execx.Request) (execx.Result, error) {
	readsOrigin := slices.Contains(request.Args, "remote.origin.url") && strings.HasPrefix(request.Dir, r.project) || len(request.Args) > 1 && request.Args[0] == "-C" && strings.HasPrefix(request.Args[1], r.project)
	if r.hasNoOrigin && request.Name == "git" && readsOrigin {
		return execx.OSRunner{}.Run(ctx, request)
	}
	if request.Name == "git" && len(request.Args) > 0 && request.Args[len(request.Args)-1] != "--show-toplevel" && strings.HasPrefix(request.Dir, r.project) {
		switch request.Args[0] {
		case "rev-parse", "merge-base", "diff", "branch", "symbolic-ref":
			return execx.OSRunner{}.Run(ctx, request)
		case "merge-tree":
			if r.mergeExit != 0 {
				return execx.Result{ExitCode: r.mergeExit, Stderr: []byte("fatal: unknown option")}, nil
			}
			return execx.OSRunner{}.Run(ctx, request)
		}
	}
	return r.overlapForge.Run(ctx, request)
}

// pairModel answers every question with value at certainty, or with a
// server error while fails, and keeps what each question sent.
type pairModel struct {
	mu        sync.Mutex
	value     string
	certainty float64
	fails     bool
	sent      []string
}

func (m *pairModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

func (m *pairModel) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		Messages []struct{ Content string } `json:"messages"`
	}
	_ = json.NewDecoder(request.Body).Decode(&body)
	m.mu.Lock()
	m.sent = append(m.sent, body.Messages[len(body.Messages)-1].Content)
	value, certainty, fails := m.value, m.certainty, m.fails
	m.mu.Unlock()
	if fails {
		writer.WriteHeader(http.StatusInternalServerError)
		return
	}
	content, _ := json.Marshal(map[string]any{"value": value, "certainty": certainty})
	reply, _ := json.Marshal(map[string]any{
		"model":   "test/model-served",
		"choices": []map[string]any{{"message": map[string]string{"content": string(content)}}},
	})
	_, _ = io.WriteString(writer, string(reply))
}

// pairFixture is two live goblins in a real git repository: cg-overlap, on
// feat/retry, started first and cg-second, on feat/backoff, after it, each
// in a worktree of its own cut from main, and a fleet whose teammates have
// nothing open.
type pairFixture struct {
	service *Service
	h       home.Home
	runner  *pairRunner
	model   *pairModel
	notes   map[string][]string
	first   state.TaskMeta
	second  state.TaskMeta
	now     time.Time
	passes  int
}

const pairBase = "line 1\nline 2\nline 3\n"

func newPairFixture(t *testing.T, decideBlock string) *pairFixture {
	t.Helper()
	service, h, base, first, now := overlapFixture(t)
	base.activity = overlapActivity(t, now.Add(-time.Minute), "teammate", []string{"unrelated.go"}, "")
	project := first.Project
	boardGit(t, project, "init", "-q", "-b", "main")
	boardGit(t, project, "config", "user.name", "Test")
	boardGit(t, project, "config", "user.email", "test@example.invalid")
	for _, name := range []string{"app/retry.go", "app/backoff.go"} {
		writePairFile(t, project, name, pairBase)
	}
	boardGit(t, project, "add", "app")
	boardGit(t, project, "commit", "-qm", "base")
	boardGit(t, project, "update-ref", "refs/remotes/origin/main", "HEAD")
	boardGit(t, project, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	first.Title = "Retry the project reads"
	boardGit(t, project, "worktree", "add", "-q", "-b", "feat/retry", first.Worktree)
	boardGit(t, first.Worktree, "config", "user.name", "Test")
	boardGit(t, first.Worktree, "config", "user.email", "test@example.invalid")
	second := first
	second.ID, second.Title = "cg-second", "Back off the retries"
	second.SpawnGen = fmt.Sprintf("s%d", now.Add(-30*time.Minute).UnixNano())
	second.Worktree = filepath.Join(project, ".worktrees", "gb-cg-second")
	second.Brief = filepath.Join(h.Data, "cg-second", "brief.md")
	if err := os.MkdirAll(filepath.Dir(second.Brief), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second.Brief, []byte("## Task\nBack off the retries.\nSECRET BRIEF BODY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	boardGit(t, project, "worktree", "add", "-q", "-b", "feat/backoff", second.Worktree)
	for _, meta := range []state.TaskMeta{first, second} {
		if err := state.WriteTaskMeta(h.State, meta); err != nil {
			t.Fatal(err)
		}
		overlapLive(t, h, meta, now)
	}
	runner := &pairRunner{overlapForge: base, project: project}
	service.Options.CI = runner
	service.Options.CEO = &CEOConnection{State: h.State}
	f := &pairFixture{service: service, h: h, runner: runner, model: &pairModel{value: "same_feature", certainty: 0.9}, notes: map[string][]string{}, first: first, second: second, now: now}
	previous := typeIntoGoblin
	t.Cleanup(func() { typeIntoGoblin = previous })
	typeIntoGoblin = func(_ context.Context, _ string, meta state.TaskMeta, text string, _, _, _ bool) error {
		f.notes[meta.ID] = append(f.notes[meta.ID], text)
		return nil
	}
	if decideBlock != "" {
		server := httptest.NewServer(f.model)
		t.Cleanup(server.Close)
		t.Setenv(pairTestKeyEnv, "test-pair-key-not-a-real-one")
		block := `{"decide":{"model":"test/model","key_env":"` + pairTestKeyEnv + `","base_url":"` + server.URL + `",` + decideBlock + `}}`
		if err := os.WriteFile(filepath.Join(h.Data, "routing.json"), []byte(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

const overlapOn = `"uses":{"overlap":true}`

func writePairFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commit has the goblin's worktree commit content as name, and returns its head.
func commit(t *testing.T, meta state.TaskMeta, name, content string) string {
	t.Helper()
	writePairFile(t, meta.Worktree, name, content)
	boardGit(t, meta.Worktree, "add", name)
	boardGit(t, meta.Worktree, "commit", "-qm", "change "+name)
	return boardGit(t, meta.Worktree, "rev-parse", "HEAD")
}

// check runs one fleet pass, three minutes after the last, with both goblins live.
func (f *pairFixture) check(t *testing.T) {
	t.Helper()
	at := f.now.Add(time.Duration(f.passes) * 3 * time.Minute)
	f.passes++
	overlapLive(t, f.h, f.first, at)
	overlapLive(t, f.h, f.second, at)
	if err := f.service.checkFleet(context.Background(), at); err != nil {
		t.Fatal(err)
	}
}

func (f *pairFixture) wakes(t *testing.T) []string {
	t.Helper()
	var details []string
	for _, record := range fleetWakeRecords(t, f.h, "pr") {
		if strings.HasPrefix(record.Detail, "goblin_overlap:") {
			details = append(details, record.Detail)
		}
	}
	return details
}

func (f *pairFixture) status(t *testing.T, id string) string {
	t.Helper()
	text, err := os.ReadFile(state.StatusPath(f.h.State, id))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(text)
}

func (f *pairFixture) recorded(t *testing.T) []string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(f.h.State, "decide", "calls.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(text)) == "" {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(text)), "\n")
}

func (f *pairFixture) kept(t *testing.T) fleetWakes {
	t.Helper()
	w, err := readFleetWakes(f.h.State)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// conflict has both goblins change line 2 of app/retry.go, differently.
func (f *pairFixture) conflict(t *testing.T) (headFirst, headSecond string) {
	t.Helper()
	return commit(t, f.first, "app/retry.go", "line 1\nfirst's line 2\nline 3\n"), commit(t, f.second, "app/retry.go", "line 1\nsecond's line 2\nline 3\n")
}

// sharedClean has the goblins change the two ends of app/retry.go, which git merges.
func (f *pairFixture) sharedClean(t *testing.T) {
	t.Helper()
	commit(t, f.first, "app/retry.go", "first's line 1\nline 2\nline 3\n")
	commit(t, f.second, "app/retry.go", "line 1\nline 2\nsecond's line 3\n")
}

func TestGoblinPairWhoseBranchesConflictWakesOnceTellsBothTasksAndBothGoblinsAndNeverAsksAModel(t *testing.T) {
	// Arrange: decide is on, but its overlap use is not; git decides alone.
	f := newPairFixture(t, `"uses":{"kind":true}`)
	headFirst, headSecond := f.conflict(t)

	// Act
	f.check(t)
	f.check(t)

	// Assert
	wakes := f.wakes(t)
	want := fmt.Sprintf("goblin_overlap: cg-overlap (feat/retry at %s) and cg-second (feat/backoff at %s) conflict: git merge-tree finds conflicts in app/retry.go; next: CEO decide whether to continue, fold or narrow one", headFirst[:7], headSecond[:7])
	if len(wakes) != 1 || wakes[0] != want {
		t.Fatalf("wakes = %q, want exactly one: %q", wakes, want)
	}
	for _, task := range []struct{ id, other, branch string }{{"cg-overlap", "cg-second", "feat/backoff"}, {"cg-second", "cg-overlap", "feat/retry"}} {
		if status := f.status(t, task.id); strings.Count(status, "goblin-overlap: "+task.other+" (") != 1 || !strings.Contains(status, "conflicts in app/retry.go") {
			t.Errorf("status of %s = %q, want one line naming %s and the file", task.id, status, task.other)
		}
		notes := f.notes[task.id]
		if len(notes) != 1 {
			t.Fatalf("notes to %s = %q, want one", task.id, notes)
		}
		for _, wantText := range []string{"app/retry.go: " + task.other + " (" + task.branch + " at ", ") changes them too; git merge-tree finds conflicts. Tell the CEO if this changes your plan."} {
			if !strings.Contains(notes[0], wantText) {
				t.Errorf("note %q lacks %q", notes[0], wantText)
			}
		}
		if len(notes[0]) > maxNoteLength || strings.Contains(notes[0], "stop") || strings.Contains(notes[0], "wait") {
			t.Errorf("note %q is long or gives an order", notes[0])
		}
	}
	if f.model.calls() != 0 {
		t.Errorf("model asked %d times, want none for a conflict", f.model.calls())
	}
}

func TestGoblinPairNoteNamingManyLongFilesIsCutToSixHundredCharacters(t *testing.T) {
	// Arrange: both goblins add the same twelve long-named files, differently
	f := newPairFixture(t, "")
	for _, meta := range []state.TaskMeta{f.first, f.second} {
		for i := range 12 {
			writePairFile(t, meta.Worktree, fmt.Sprintf("internal/supervisor/a-rather-long-directory-name/file-%02d.go", i), meta.ID+"\n")
		}
		boardGit(t, meta.Worktree, "add", "internal")
		boardGit(t, meta.Worktree, "commit", "-qm", "add the files")
	}

	// Act
	f.check(t)

	// Assert: the limit is the one each note is promised, 600 characters,
	// past the "CEO: " every line typed into a goblin starts with
	for _, id := range []string{"cg-overlap", "cg-second"} {
		notes := f.notes[id]
		if len(notes) != 1 {
			t.Fatalf("notes to %s = %q, want one", id, notes)
		}
		if note, isStamped := strings.CutPrefix(notes[0], "CEO: "); !isStamped || len(note) > 600 || !strings.HasSuffix(note, "...") {
			t.Errorf("notes to %s = %q, want one cut to at most 600 characters", id, notes)
		}
	}
}

func TestGoblinPairsOfARepositoryWithNoOriginAreNotComparedAndRaiseNoError(t *testing.T) {
	// Arrange: a checkout kept on this machine has no origin and none of its refs
	f := newPairFixture(t, "")
	f.runner.hasNoOrigin = true
	boardGit(t, f.first.Project, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	boardGit(t, f.first.Project, "update-ref", "-d", "refs/remotes/origin/main")
	f.conflict(t)

	// Act: more passes than a failing read is quiet for; check fails the test on an error
	for range failingPasses + 1 {
		f.check(t)
	}

	// Assert
	if w := f.kept(t); len(w.GoblinPairs) != 0 || len(w.Footprints) != 0 || len(f.wakes(t)) != 0 || len(f.notes) != 0 {
		t.Errorf("pairs %v, footprints %v, wakes %q, notes %q; want nothing measured or said", w.GoblinPairs, w.Footprints, f.wakes(t), f.notes)
	}
}

func TestGoblinPairMeasuresAgainWhenAHeadMovesAndReportsAConflictThatAppears(t *testing.T) {
	// Arrange: two goblins that share a file and merge clean
	f := newPairFixture(t, "")
	f.sharedClean(t)
	f.check(t)
	quiet := len(f.wakes(t))

	// Act: the second one's next commit conflicts, then the first one's moves the head again
	commit(t, f.second, "app/retry.go", "first's line 1\nsecond's line 2\nsecond's line 3\n")
	commit(t, f.first, "app/retry.go", "first's line 1\nfirst's line 2\nline 3\n")
	f.check(t)
	afterConflict := len(f.wakes(t))
	f.check(t)
	unchanged := len(f.wakes(t))
	commit(t, f.first, "app/retry.go", "first's line 1\nfirst's other line 2\nline 3\n")
	f.check(t)

	// Assert
	if quiet != 0 || afterConflict != 1 || unchanged != 1 || len(f.wakes(t)) != 2 {
		t.Errorf("wakes: %d clean, %d after the conflict, %d unchanged, %d after a head moved; want 0, 1, 1, 2", quiet, afterConflict, unchanged, len(f.wakes(t)))
	}
	if len(f.notes["cg-overlap"]) != 2 || len(f.notes["cg-second"]) != 2 {
		t.Errorf("notes = %q, want two to each goblin", f.notes)
	}
}

func TestGoblinPairMergingCleanSaysNothingWhileDecideIsOff(t *testing.T) {
	// Arrange
	f := newPairFixture(t, "")
	f.sharedClean(t)

	// Act
	f.check(t)

	// Assert
	if wakes := f.wakes(t); len(wakes) != 0 || len(f.notes) != 0 || f.status(t, "cg-second") != "" || len(f.recorded(t)) != 0 {
		t.Errorf("wakes %q, notes %q, status %q, calls %q; want nothing", wakes, f.notes, f.status(t, "cg-second"), f.recorded(t))
	}
}

func TestGoblinPairMergingCleanIsToldWhenTheModelReadsItsTasksAsOverlappingAndAskedOncePerHeads(t *testing.T) {
	// Arrange
	f := newPairFixture(t, overlapOn)
	f.sharedClean(t)

	// Act
	f.check(t)
	f.check(t)

	// Assert
	wakes := f.wakes(t)
	if len(wakes) != 1 || !strings.Contains(wakes[0], "overlap: same_feature (test/model-served at 0.90): both change app/retry.go; their branches merge clean; next: CEO decide whether to continue, fold or narrow one") {
		t.Fatalf("wakes = %q, want one with the verdict and a clean merge", wakes)
	}
	for _, id := range []string{"cg-overlap", "cg-second"} {
		if !strings.Contains(f.status(t, id), "same_feature (test/model-served at 0.90)") || len(f.notes[id]) != 1 || !strings.Contains(f.notes[id][0], "their branches merge clean, but a reading of both tasks says same_feature") {
			t.Errorf("%s: status %q, notes %q; want the verdict told once", id, f.status(t, id), f.notes[id])
		}
	}
	recorded := f.recorded(t)
	if f.model.calls() != 1 || len(recorded) != 1 || !strings.Contains(recorded[0], `"use":"overlap"`) || !strings.Contains(recorded[0], `"item":"cg-overlap+cg-second"`) {
		t.Fatalf("asked %d times and recorded %q, want one overlap call for cg-overlap+cg-second", f.model.calls(), recorded)
	}
	sent := f.model.sent[0]
	if !strings.Contains(sent, "New task cg-second: Back off the retries") || !strings.Contains(sent, "Running task cg-overlap: Retry the project reads") || !strings.Contains(sent, "Files both change: app/retry.go") || strings.Contains(sent, "SECRET BRIEF BODY") {
		t.Errorf("sent %q, want the later goblin as new, the shared file and each title, and no brief body", sent)
	}
}

func TestGoblinPairMergingCleanSaysNothingWhenTheModelAnswersNoneAbstainsOrFails(t *testing.T) {
	for _, test := range []struct {
		name      string
		value     string
		certainty float64
		fails     bool
	}{
		{name: "none", value: "none", certainty: 0.95},
		{name: "just under the floor", value: "duplicate", certainty: 0.79},
		{name: "a failed call", fails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newPairFixture(t, overlapOn)
			f.model.value, f.model.certainty, f.model.fails = test.value, test.certainty, test.fails
			f.sharedClean(t)

			// Act
			f.check(t)
			f.check(t)

			// Assert
			if wakes := f.wakes(t); len(wakes) != 0 || len(f.notes) != 0 || f.status(t, "cg-second") != "" {
				t.Errorf("wakes %q, notes %q, status %q; want none", wakes, f.notes, f.status(t, "cg-second"))
			}
			if f.model.calls() != 1 || len(f.recorded(t)) != 1 {
				t.Errorf("asked %d times and recorded %d, want one of each: the same heads are not asked twice", f.model.calls(), len(f.recorded(t)))
			}
		})
	}
}

func TestGoblinPairMergingCleanIsNotAskedUnlessDecideNamesItsProject(t *testing.T) {
	for _, test := range []struct {
		name  string
		block string
	}{
		{name: "overlap not switched on", block: `"uses":{"kind":true}`},
		{name: "overlap switched off", block: `"uses":{"overlap":false}`},
		{name: "a project the block leaves out", block: `"uses":{"overlap":true},"projects":["some-other-project"]`},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			f := newPairFixture(t, test.block)
			f.sharedClean(t)

			// Act
			f.check(t)

			// Assert
			if f.model.calls() != 0 || len(f.wakes(t)) != 0 || len(f.notes) != 0 {
				t.Errorf("calls %d, wakes %q, notes %q; want nothing done", f.model.calls(), f.wakes(t), f.notes)
			}
		})
	}
}

func TestGoblinPairCutFromEachOtherSharesNothingFromItsOwnMergeBaseAndIsNotFlagged(t *testing.T) {
	// Arrange: cg-second is cut from cg-overlap's commit, so both change
	// app/retry.go against main, but cg-second changed nothing the other did not.
	f := newPairFixture(t, overlapOn)
	head := commit(t, f.first, "app/retry.go", "first's line 1\nline 2\nline 3\n")
	boardGit(t, f.second.Worktree, "reset", "-q", "--hard", head)
	commit(t, f.second, "app/backoff.go", "line 1\nline 2\nsecond's line 3\n")

	// Act
	f.check(t)

	// Assert
	pair := f.kept(t).GoblinPairs["cg-overlap:cg-second"]
	if len(pair.SharedPaths) != 0 || len(pair.Conflicted) != 0 || pair.MergeBase != head {
		t.Errorf("pair = %+v, want the merge base %s and nothing shared from it", pair, head)
	}
	if f.model.calls() != 0 || len(f.wakes(t)) != 0 || len(f.notes) != 0 {
		t.Errorf("calls %d, wakes %q, notes %q; want nothing for branches sharing names only against main", f.model.calls(), f.wakes(t), f.notes)
	}
}

func TestGoblinPairWhoseMergeCannotBeReadIsLeftUnreportedAndUnasked(t *testing.T) {
	// Arrange
	f := newPairFixture(t, overlapOn)
	f.conflict(t)
	f.runner.mergeExit = 129

	// Act
	f.check(t)
	w := f.kept(t)

	// Assert
	if len(w.GoblinPairs) != 0 || f.model.calls() != 0 || len(f.wakes(t)) != 0 || len(f.notes) != 0 {
		t.Errorf("pairs %v, calls %d, wakes %q, notes %q; want the pair unread and nothing said", w.GoblinPairs, f.model.calls(), f.wakes(t), f.notes)
	}
}

func TestGoblinPairForgetsItsFootprintsAndPairsOnceOneGoblinIsNoLongerLive(t *testing.T) {
	// Arrange
	f := newPairFixture(t, "")
	f.conflict(t)
	f.check(t)
	if w := f.kept(t); len(w.GoblinPairs) != 1 || len(w.Footprints) != 2 {
		t.Fatalf("kept %d pairs and %d footprints, want 1 and 2", len(w.GoblinPairs), len(w.Footprints))
	}

	// Act
	at := f.now.Add(time.Duration(f.passes) * 3 * time.Minute)
	overlapLive(t, f.h, f.first, at)
	overlapLive(t, f.h, f.second, at.Add(-time.Hour))
	if err := f.service.checkFleet(context.Background(), at); err != nil {
		t.Fatal(err)
	}
	w := f.kept(t)

	// Assert
	if _, isKept := w.Footprints["cg-second"]; isKept || len(w.GoblinPairs) != 0 {
		t.Errorf("kept pairs %v and footprints %v, want cg-second and its pair forgotten", w.GoblinPairs, w.Footprints)
	}
}
