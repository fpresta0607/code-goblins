package wake

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/state"
)

func TestAppendAssignsSequence(t *testing.T) {
	dir := t.TempDir()
	for want := 1; want <= 3; want++ {
		rec, err := Append(dir, "signal", "signal", "goblin g1 finished")
		if err != nil {
			t.Fatalf("Append %d: %v", want, err)
		}
		if rec.Seq != want {
			t.Errorf("Seq = %d, want %d", rec.Seq, want)
		}
	}
}

func TestConcurrentAppendsKeepEveryEscalation(t *testing.T) {
	dir := t.TempDir()
	const WRITER_COUNT = 32
	start := make(chan struct{})
	results := make(chan error, WRITER_COUNT)
	for index := range WRITER_COUNT {
		go func() {
			<-start
			key := fmt.Sprintf("task-%d", index)
			_, err := Append(dir, "notify", key, "blocked: decision for "+key)
			results <- err
		}()
	}

	close(start)
	for range WRITER_COUNT {
		if err := <-results; err != nil {
			t.Errorf("concurrent append: %v", err)
		}
	}
	queued, err := Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != WRITER_COUNT {
		t.Fatalf("kept %d of %d escalations", len(queued), WRITER_COUNT)
	}
	seen := map[string]bool{}
	for index, record := range queued {
		if record.Seq != index+1 || seen[record.Key] || record.Detail != "blocked: decision for "+record.Key {
			t.Fatalf("lost or duplicated escalation: %+v", record)
		}
		seen[record.Key] = true
	}
	for index := range WRITER_COUNT {
		if key := fmt.Sprintf("task-%d", index); !seen[key] {
			t.Errorf("missing escalation for %s", key)
		}
	}
}

func TestPendingReturnsAllInOrder(t *testing.T) {
	dir := t.TempDir()
	kinds := []string{"signal", "stale", "check"}
	for _, k := range kinds {
		if _, err := Append(dir, k, k, "detail of "+k); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Pending(dir)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	for i, k := range kinds {
		if got[i].Kind != k || got[i].Seq != i+1 {
			t.Errorf("record %d = %+v, want kind %s seq %d", i, got[i], k, i+1)
		}
	}
}

func TestAckThroughDropsHandledKeepsRest(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		if _, err := Append(dir, "signal", "signal", "d"); err != nil {
			t.Fatal(err)
		}
	}
	if err := AckThrough(dir, 2); err != nil {
		t.Fatalf("AckThrough: %v", err)
	}
	got, err := Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Seq != 3 {
		t.Errorf("pending = %+v, want only seq 3", got)
	}
}

func TestSequenceNeverReusedAfterAck(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		if _, err := Append(dir, "signal", "signal", "d"); err != nil {
			t.Fatal(err)
		}
	}
	if err := AckThrough(dir, 3); err != nil {
		t.Fatal(err)
	}
	rec, err := Append(dir, "signal", "signal", "after ack")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Seq != 4 {
		t.Errorf("Seq = %d, want 4 (sequences are never reused)", rec.Seq)
	}
}

func TestAckThroughIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	if _, err := Append(dir, "signal", "signal", "d"); err != nil {
		t.Fatal(err)
	}
	if err := AckThrough(dir, 1); err != nil {
		t.Fatal(err)
	}
	if err := AckThrough(dir, 1); err != nil {
		t.Fatalf("second identical ack must succeed, got %v", err)
	}
	got, err := Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("pending = %+v, want empty", got)
	}
}

func TestPendingEmptyWhenNoQueueFile(t *testing.T) {
	got, err := Pending(t.TempDir())
	if err != nil {
		t.Fatalf("missing queue must mean empty, got %v", err)
	}
	if len(got) != 0 {
		t.Errorf("pending = %+v, want empty", got)
	}
}

// The supervisor's fleet wakes go through the queue as kinds of their own.
func TestAppendTakesTheFleetWakeKinds(t *testing.T) {
	dir := t.TempDir()
	for _, kind := range []string{"memory", "ci", "pr"} {
		if _, err := Append(dir, kind, kind, "detail of "+kind); err != nil {
			t.Errorf("Append(%q) = %v, want it queued", kind, err)
		}
	}
	pending, err := Pending(dir)
	if err != nil || len(pending) != 3 {
		t.Fatalf("pending = %+v (%v), want all three fleet wakes", pending, err)
	}
	var rendered bytes.Buffer
	if err := Render(&rendered, pending, Episode{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, record := range pending {
		if !strings.Contains(rendered.String(), record.Detail) {
			t.Errorf("render = %q, missing fleet wake %q", rendered.String(), record.Detail)
		}
	}
}

func TestAppendRejectsUnknownKind(t *testing.T) {
	dir := t.TempDir()
	_, err := Append(dir, "bogus", "k", "d")
	if err == nil {
		t.Fatal("Append with unknown kind must error")
	}
	for _, kind := range []string{"signal", "stale", "check", "heartbeat", "pr"} {
		if !strings.Contains(err.Error(), kind) {
			t.Errorf("error %q does not name legal kind %q", err.Error(), kind)
		}
	}
}

// The seq 502 loss, reproduced. A blocked escalation from a task was followed
// 71 seconds later by another notify from the SAME task; the listing showed
// only the second, while the ack line it printed covered both, so the
// escalation was retired unread and the goblin sat blocked believing it had
// asked. Two records from one task must both be listed, both counted, and the
// ack must reach no further than what was listed.
func TestRenderListsEveryRecordFromOneTask(t *testing.T) {
	dir := t.TempDir()
	first, err := Append(dir, "notify", "gb-pd-pr-review", "blocked: rule on PR #1140")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Append(dir, "notify", "gb-pd-pr-review", "done: PR https://example.test/pull/1")
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq == second.Seq {
		t.Fatalf("both notifies took seq %d, so this cannot test a fold", first.Seq)
	}

	pending, err := Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Render(&out, pending, Episode{}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got := out.String()

	if !strings.Contains(got, "WAKE QUEUE: 2 pending") {
		t.Errorf("render = %q, want both records counted", got)
	}
	if !strings.Contains(got, "question: rule on PR #1140") {
		t.Errorf("render = %q, want the blocked escalation listed, not folded behind the later notify", got)
	}
	if !strings.Contains(got, "done: PR https://example.test/pull/1") {
		t.Errorf("render = %q, want the later notify listed too", got)
	}
	if want := fmt.Sprintf("--ack-through %d", second.Seq); !strings.Contains(got, want) {
		t.Errorf("render = %q, want the ack line to name %s", got, want)
	}
}

// The ack sequence must come from what was shown. This drives the derivation
// directly with a narrowed listing, because Render passing its own rows makes
// the sets match by construction - and a guard that can only be observed when
// it is impossible to violate is not a guard.
func TestAckSequenceRefusesToOutrunTheListing(t *testing.T) {
	records := []Record{
		{Seq: 502, Kind: "notify", Key: "gb-pd-pr-review", Detail: "blocked: rule on PR #1140"},
		{Seq: 503, Kind: "notify", Key: "gb-pd-pr-review", Detail: "done: shipped"},
	}
	if seq, ok := ackSequence(records, records); !ok || seq != 503 {
		t.Errorf("ackSequence(all shown) = %d, %v, want 503, true", seq, ok)
	}

	narrowed := records[1:]
	if len(narrowed) == len(records) {
		t.Fatal("the narrowed listing is not narrower, so this asserts nothing")
	}
	if seq, ok := ackSequence(records, narrowed); ok {
		t.Errorf("ackSequence(record hidden) = %d, true, want a refusal: acking 503 here retires the unread 502", seq)
	}
}

// A hook's output reaches a session whole only up to a limit, so its listing
// is bounded. One with room for every record is Render's; one without prints
// the oldest records that fit, each whole, and no ack line: that line retires
// every record at or below its sequence, and the reader was not shown them
// all.
func TestRenderWithinListsWholeRecordsAndWithholdsAnAckItCannotBack(t *testing.T) {
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	records := []Record{
		{Seq: 11, Time: now, Kind: "stale", Key: "cg-one", Detail: "turn ended with nothing running"},
		{Seq: 12, Time: now.Add(-time.Hour), Kind: "notify", Key: "cg-two",
			Detail: "blocked: merge or hold? options: merge now | hold for review"},
		{Seq: 13, Time: now, Kind: "stale", Key: "cg-three", Detail: "turn ended with nothing running"},
	}
	var first, decision, bare bytes.Buffer
	if err := renderRecord(&first, records[0], now); err != nil {
		t.Fatal(err)
	}
	if err := renderRecord(&decision, records[1], now); err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(decision.String(), "\n"); lines < 3 {
		t.Fatalf("the fixture's decision is %d lines, so no room can end inside it", lines)
	}
	// With no room at all the listing is its count and its withheld line,
	// which is what any partial listing spends before its first record.
	if _, err := RenderWithin(&bare, records, Episode{}, now, 0); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name       string
		room       int
		isWhole    bool
		wantListed []string
		wantAbsent []string
		wantLine   string
	}{
		{"room for every record", 4096, true, []string{"  11  stale", decision.String(), "  13  stale"}, []string{"WAKE_ACK_WITHHELD"}, "WAKE_ACK_REQUIRED: goblins drain --ack-through 13\n"},
		{"room that ends inside the decision", bare.Len() + first.Len() + decision.Len()/2, false, []string{"  11  stale"}, []string{"DECISION", "question:", "  13  stale", "WAKE_ACK_REQUIRED"}, "WAKE_ACK_WITHHELD: 2 of the 3 records are not listed above"},
		{"no room for any record", 0, false, nil, []string{"  11  stale", "DECISION", "WAKE_ACK_REQUIRED"}, "WAKE_ACK_WITHHELD: 3 of the 3 records are not listed above"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer

			isWhole, err := RenderWithin(&out, records, Episode{}, now, test.room)

			if err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if isWhole != test.isWhole {
				t.Errorf("RenderWithin reported whole = %v, want %v:\n%s", isWhole, test.isWhole, got)
			}
			if !strings.HasPrefix(got, "WAKE QUEUE: 3 pending\n") {
				t.Errorf("the listing does not count every pending record:\n%s", got)
			}
			for _, want := range append(test.wantListed, test.wantLine) {
				if !strings.Contains(got, want) {
					t.Errorf("the listing is missing %q:\n%s", want, got)
				}
			}
			for _, absent := range test.wantAbsent {
				if strings.Contains(got, absent) {
					t.Errorf("the listing holds %q, which it had no room or no right to print:\n%s", absent, got)
				}
			}
			if !test.isWhole && !strings.Contains(got, "goblins drain") {
				t.Errorf("a partial listing does not say how to read the rest:\n%s", got)
			}
			if test.room > 0 && out.Len() > test.room {
				t.Errorf("the listing is %d bytes, over its room of %d", out.Len(), test.room)
			}
		})
	}
}

// The field that was missing. On 2026-09-18 two goblins waited 8h47m on a CEO
// decision and the Overlord noticed before the fleet did, because the question
// read as one more status line. An outstanding decision is rendered as a
// decision: which goblin, how long it has waited, what it asked, and the
// options it offered.
func TestRenderShowsAnOutstandingDecisionWithItsWaitAndOptions(t *testing.T) {
	now := time.Date(2026, 9, 18, 11, 27, 49, 0, time.UTC)
	records := []Record{
		{Seq: 1, Time: now.Add(-8*time.Hour - 47*time.Minute), Kind: "notify", Key: "siteplan-r2",
			Detail: "blocked: rebaseline or fix? options: rebaseline the snapshot | fix the renderer"},
		{Seq: 2, Time: now.Add(-4 * time.Minute), Kind: "notify", Key: "runtime-truth",
			Detail: "done: PR https://example.test/pull/24"},
	}

	var out bytes.Buffer
	if err := Render(&out, records, Episode{}, now); err != nil {
		t.Fatal(err)
	}
	got := out.String()

	for _, want := range []string{
		"DECISION  siteplan-r2  blocked, waiting 8h47m",
		"question: rebaseline or fix?",
		"1) rebaseline the snapshot",
		"2) fix the renderer",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("render = %q, want it to contain %q", got, want)
		}
	}
	if !strings.Contains(got, "  2  notify  runtime-truth: done: PR https://example.test/pull/24") {
		t.Errorf("render = %q, want an informational notify left as a plain line", got)
	}
	if !strings.Contains(got, "--ack-through 2") {
		t.Errorf("render = %q, want the ack line still derived from every row shown", got)
	}
}

// On 2026-10-01 a goblin's question quoted "the options: marker" in a detail
// line, so the first marker was read as the choices: option 1 was the rest of
// that sentence and goblins answer had no usable text. The choices follow the
// last marker, and whatever comes before it is the question.
func TestAQuestionThatNamesTheMarkerInItsWordsKeepsItsChoices(t *testing.T) {
	for name, c := range map[string]struct {
		detail   string
		question string
		options  []string
	}{
		"the marker quoted in a detail line": {
			"blocked: Should a second marker be refused?\n- Today the options: marker is matched once.\n- **Blocking:** the choice list. options: Refuse it (Recommended) | Take the last",
			"Should a second marker be refused?\n- Today the options: marker is matched once.\n- **Blocking:** the choice list.",
			[]string{"Refuse it (Recommended)", "Take the last"},
		},
		"one marker": {"blocked: which store? options: Postgres | SQLite", "which store?", []string{"Postgres", "SQLite"}},
		"no marker":  {"blocked: Should I merge this?", "Should I merge this?", nil},
	} {
		// Act
		question, options, asked := Question(Record{Kind: "notify", Detail: c.detail})

		// Assert
		if !asked || question != c.question || !slices.Equal(options, c.options) {
			t.Errorf("%s: Question = %q, %q, %v; want %q, %q", name, question, options, asked, c.question, c.options)
		}
	}
}

// ChoicesLast takes the choices off the marker's own line, wherever that line
// is, and records every other line before the marker, so the record reads
// the same whichever way round the goblin typed it.
func TestChoicesLastPutsEveryDetailBeforeTheChoices(t *testing.T) {
	for name, c := range map[string]struct{ typed, want string }{
		"no choices":                       {"Should I merge this?\n- CI is green.", "Should I merge this?\n- CI is green."},
		"choices already last":             {"Merge now?\n- CI is green. options: Merge it | Hold it", "Merge now?\n- CI is green. options: Merge it | Hold it"},
		"choices on a detail line":         {"Merge now?\n- CI is green. options: Merge it|Hold it\n- Main moved.", "Merge now?\n- CI is green.\n- Main moved. options: Merge it | Hold it"},
		"windows line breaks":              {"Merge now? options: Merge it | Hold it\r\n- CI is green.", "Merge now?\n- CI is green. options: Merge it | Hold it"},
		"a hyphen in a choice's own words": {"Merge now? options: Merge it - then deploy | Hold it", "Merge now? options: Merge it - then deploy | Hold it"},
	} {
		// Act
		got, err := ChoicesLast(c.typed)

		// Assert
		if err != nil || got != c.want {
			t.Errorf("%s: ChoicesLast = %q, %v; want %q", name, got, err, c.want)
		}
	}
}

// A goblin's page is put to the CEO as its question with the page's link at
// its end and the choices the page declares after it. A page that declares
// none ends the question with its link, so the goblin's own words before it,
// such as a title that names the options marker, offer no choice.
func TestAQuestionThatEndsWithItsPageOffersNoChoices(t *testing.T) {
	for name, c := range map[string]struct {
		detail   string
		question string
		options  []string
	}{
		"the marker in its words": {
			"blocked: Pick one of the layout options: on the page (page http://127.0.0.1:4387/session/f26e)",
			"Pick one of the layout options: on the page (page http://127.0.0.1:4387/session/f26e)",
			nil,
		},
		"the choices its page declares": {
			"blocked: Pick one of the layout options: on the page (page http://127.0.0.1:4387/session/f26e) options: Build it as shown (Recommended) | Change it",
			"Pick one of the layout options: on the page (page http://127.0.0.1:4387/session/f26e)",
			[]string{"Build it as shown (Recommended)", "Change it"},
		},
	} {
		// Act
		question, options, asked := Question(Record{Kind: "notify", Detail: c.detail})

		// Assert
		if !asked || question != c.question || !slices.Equal(options, c.options) {
			t.Errorf("%s: Question = %q, %q, %v; want %q, %q", name, question, options, asked, c.question, c.options)
		}
	}
}

// A goblin that offered no options still gets a decision block: the renderer
// says none were offered rather than inventing choices it never named.
func TestRenderSaysWhenADecisionOfferedNoOptions(t *testing.T) {
	now := time.Date(2026, 9, 18, 11, 27, 49, 0, time.UTC)
	records := []Record{
		{Seq: 7, Time: now.Add(-90 * time.Second), Kind: "notify", Key: "ocr-eval", Detail: "blocked: which tokenizer?"},
	}

	var out bytes.Buffer
	if err := Render(&out, records, Episode{}, now); err != nil {
		t.Fatal(err)
	}
	got := out.String()

	if !strings.Contains(got, "DECISION  ocr-eval  blocked, waiting 2m") {
		t.Errorf("render = %q, want the decision block with its wait", got)
	}
	if !strings.Contains(got, "options:  none offered") {
		t.Errorf("render = %q, want the absence of options stated out loud", got)
	}
}

// A goblin's page that declares no choices is a decision the CEO answers in
// its own words with goblins answer, which the walk-through after AFK mode asks
// the Overlord, so the renderer never sends it to goblins send.
func TestRenderSaysToAnswerAPageWithNoChoicesInWords(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 11, 4, 2, 0, 0, time.UTC)
	records := []Record{
		{Seq: 9, Time: now.Add(-time.Minute), Kind: "notify", Key: "cg-dot", Detail: "blocked: approve the mockups (page http://127.0.0.1:4387/session/f26e)"},
	}
	var out bytes.Buffer

	// Act
	err := Render(&out, records, Episode{}, now)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, `goblins answer 9 --option "<your answer>"`) || strings.Contains(got, "goblins send") {
		t.Errorf("render = %q, want the page answered in words with goblins answer", got)
	}
}

// Page is the Scrawl page a decision's question carries at its end, as goblins
// notify writes it, and nothing for a question that only mentions a page.
func TestPageIsThePageAQuestionCarriesAtItsEnd(t *testing.T) {
	for question, want := range map[string]string{
		"approve the mockups (page http://127.0.0.1:4387/session/f26e)":        "http://127.0.0.1:4387/session/f26e",
		"approve the mockups (page http://127.0.0.1:4387/session/f26e) first?": "",
		"which tokenizer?": "",
	} {
		if got := Page(question); got != want {
			t.Errorf("Page(%q) = %q, want %q", question, got, want)
		}
	}
}

func TestWaitedReadsToTheMinuteAndNeverNegative(t *testing.T) {
	for _, tc := range []struct {
		in   time.Duration
		want string
	}{
		{8*time.Hour + 47*time.Minute, "8h47m"},
		{time.Hour + 20*time.Second, "1h00m"},
		{time.Hour + 40*time.Second, "1h01m"},
		{45 * time.Minute, "45m"},
		{30 * time.Second, "under a minute"},
		{-2 * time.Hour, "under a minute"},
	} {
		if got := waited(tc.in); got != tc.want {
			t.Errorf("waited(%s) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// A question the supervisor answered in the CEO's place, with the goblin's
// own recommendation or with the ruling its question named, reads so in the
// drain, with the command that changes it, and the drain acks it like any
// answered question (#3172, #3173).
func TestAnAnswerTakenForTheCEOReadsSoWithTheCommandThatChangesIt(t *testing.T) {
	cases := []struct {
		name, by, want string
	}{
		{"by default", AnsweredByDefault, "taken by default, its own recommendation once it waited for you: SQLite"},
		{"by ruling", AnsweredByRuling, "taken by the ruling its question names: SQLite"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			question, err := Append(dir, "notify", "g1", "blocked: which store? options: SQLite (Recommended) | Postgres")
			if err != nil {
				t.Fatal(err)
			}
			if err := MarkAnswered(dir, question.Seq, tc.by, "SQLite"); err != nil {
				t.Fatal(err)
			}
			pending, err := Pending(dir)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			var out bytes.Buffer
			err = Render(&out, pending, Episode{}, time.Now())

			// Assert
			if err != nil {
				t.Fatal(err)
			}
			if len(pending) != 1 || pending[0].AnsweredBy != tc.by || !IsTakenForCEO(pending[0].AnsweredBy) {
				t.Fatalf("pending = %+v, want the question answered %s", pending, tc.name)
			}
			want := fmt.Sprintf("%s; the goblin has it, so ack it normally, or change it with `goblins answer notify-g1-%d --option", tc.want, question.Seq)
			if !strings.Contains(out.String(), want) {
				t.Fatalf("drain rendering:\n%s\nwant it to contain %q", out.String(), want)
			}
		})
	}
}

// A board answer rides along with its record until the CEO acks it, and the
// ack retires the answer with the record.
func TestMarkAnsweredRidesAlongUntilTheAck(t *testing.T) {
	dir := t.TempDir()
	question, err := Append(dir, "notify", "g1", "blocked: which store? options: Postgres | SQLite")
	if err != nil {
		t.Fatal(err)
	}
	later, err := Append(dir, "notify", "g2", "blocked: merge or hold? options: merge | hold")
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkAnswered(dir, question.Seq, AnsweredByOverlord, "SQLite"); err != nil {
		t.Fatal(err)
	}
	pending, err := Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 || pending[0].Answered != "SQLite" || pending[1].Answered != "" {
		t.Fatalf("pending = %+v, want only the answered record to carry its answer", pending)
	}
	var out bytes.Buffer
	if err := Render(&out, pending, Episode{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "answered on the board: SQLite") {
		t.Fatalf("drain rendering does not say the question was answered:\n%s", out.String())
	}
	if err := AckThrough(dir, question.Seq); err != nil {
		t.Fatal(err)
	}
	pending, err = Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Seq != later.Seq || pending[0].Answered != "" {
		t.Fatalf("pending after the ack = %+v, want only the later record, unanswered", pending)
	}
	entries, err := os.ReadDir(filepath.Join(dir, answeredDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("answer markers left after the ack: %d", len(entries))
	}
}

// Drain names who answered a question: the Overlord on the board or the CEO
// with goblins answer. A marker holding only the answer, as the previous build
// wrote it, is the Overlord's.
func TestAnsweredNotifyNamesWhoAnswered(t *testing.T) {
	for _, c := range []struct {
		name   string
		marker func(dir string, seq int) error
		wantBy string
		want   string
	}{
		{"the Overlord", func(dir string, seq int) error { return MarkAnswered(dir, seq, AnsweredByOverlord, "SQLite") }, AnsweredByOverlord, "answered: the Overlord answered on the board: SQLite;"},
		{"the CEO", func(dir string, seq int) error { return MarkAnswered(dir, seq, AnsweredByCEO, "SQLite") }, AnsweredByCEO, "answered: the CEO answered with goblins answer: SQLite;"},
		{"a marker from the previous build", func(dir string, seq int) error {
			if err := os.MkdirAll(filepath.Join(dir, answeredDir), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, answeredDir, strconv.Itoa(seq)), []byte("SQLite"), 0o600)
		}, AnsweredByOverlord, "answered: the Overlord answered on the board: SQLite;"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			question, err := Append(dir, "notify", "g1", "blocked: which store? options: Postgres | SQLite")
			if err != nil {
				t.Fatal(err)
			}
			if err := c.marker(dir, question.Seq); err != nil {
				t.Fatal(err)
			}
			pending, err := Pending(dir)
			if err != nil || len(pending) != 1 || pending[0].Answered != "SQLite" || pending[0].AnsweredBy != c.wantBy {
				t.Fatalf("pending = %+v (%v), want SQLite answered by %s", pending, err, c.wantBy)
			}
			var out bytes.Buffer
			if err := Render(&out, pending, Episode{}, time.Now()); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), c.want) {
				t.Fatalf("drain rendering does not say %q:\n%s", c.want, out.String())
			}
		})
	}
}

// A goblin that asked in prose filed no notify, but the monitor's record of its
// ask is a question owed all the same, and it carries the goblin's own words
// for the board.
func TestAProseAskIsAQuestionOwedWithItsWords(t *testing.T) {
	// Arrange
	asked := Record{Kind: "stale", Key: "g1", Detail: `goblin_asks: g1 ended its turn asking in prose instead of with goblins notify --blocked and waits at its prompt for the answer; next: answer it with goblins send g1 "<your answer>" (goblins answer takes only a notify's question). It asked: "Should I open the PR? It says "ready" now."`}
	idle := Record{Kind: "stale", Key: "g1", Detail: "goblin_idle: at its prompt for 3m"}

	// Act
	question, ok := ProseAsk(asked, "g1")
	_, otherGoblin := ProseAsk(asked, "g2")
	_, idleAsks := ProseAsk(idle, "g1")

	// Assert
	if !AwaitingAnswerStall(asked, "g1") {
		t.Error("a prose ask is not counted as an answer owed")
	}
	if !ok || question != `Should I open the PR? It says "ready" now.` {
		t.Errorf("question = %q (%t), want the goblin's words whole", question, ok)
	}
	if otherGoblin || idleAsks {
		t.Errorf("another goblin's ask or an idle wake read as this goblin's question: %t %t", otherGoblin, idleAsks)
	}
}

// A goblin's wakes name it as "Name (id)", read from its record when the
// queue is read, so the CEO can talk about it by name. The id stays the
// handle a goblins command takes.
func TestPendingAndRenderNameAGoblinByNameAndID(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	if err := state.WriteTaskMeta(dir, state.TaskMeta{ID: "cg-x", Harness: "claude", GoblinName: "Jerry", GoblinTitle: "Code Designer"}); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteOutcome(dir, state.Outcome{ID: "cg-done", GoblinName: "Mabel", GoblinTitle: "Bug Hunter", Phase: "stopped", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, rec := range [][2]string{{"cg-x", "blocked: which store?"}, {"cg-x", "working: running the tests"}, {"cg-done", "done: PR https://example.test/pull/24"}, {"cg-anon", "working: reading"}} {
		if _, err := Append(dir, "notify", rec[0], rec[1]); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	records, err := Pending(dir)
	var out bytes.Buffer
	renderErr := Render(&out, records, Episode{}, time.Now())

	// Assert
	if err != nil || renderErr != nil {
		t.Fatalf("pending %v, render %v", err, renderErr)
	}
	for _, want := range []string{
		"DECISION  Jerry (cg-x)  blocked",
		"answer with `goblins send cg-x",
		"notify  Jerry (cg-x): working: running the tests",
		"notify  Mabel (cg-done): done: PR https://example.test/pull/24",
		"notify  cg-anon: working: reading",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("render = %q, want it to contain %q", out.String(), want)
		}
	}
}
