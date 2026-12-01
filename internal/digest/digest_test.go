package digest

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/reap"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

func TestPrimaryContextRoutesUserDecisionsThroughExplicitQuestions(t *testing.T) {
	var out bytes.Buffer
	writeSupervisionInstructions(`C:\home\data`, false, &werr{w: &out})
	for _, want := range []string{"goblins question --id", "--recommend", "Claude", "Codex", "Pi", "native prompt", "same CEO"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("primary context omitted %q", want)
		}
	}
}

// newDigestHome builds a bare home.Home over a fresh temp dir with empty
// state/ and data/ subdirectories: enough for Compose, which never requires
// AGENTS.md or a git checkout (that gate is the hook dispatcher's job, not
// Compose's).
func newDigestHome(t *testing.T) home.Home {
	t.Helper()
	root := t.TempDir()
	state := filepath.Join(root, "state")
	data := filepath.Join(root, "data")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	return home.Home{Root: root, State: state, Data: data}
}

// startLiveForeignProcess spawns a throwaway child that stays alive for the
// test's duration, for fixtures that need a live foreign PID to pre-hold the
// session lock. Mirrors the ping-child pattern cmd/goblins's own hook tests use.
func startLiveForeignProcess(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	return cmd
}

// assertHeaderOrder asserts every header in order appears in output, each
// strictly after the previous one, via successive strings.Index comparisons.
func assertHeaderOrder(t *testing.T, output string, headers []string) {
	t.Helper()
	prev := -1
	for _, h := range headers {
		idx := strings.Index(output, h)
		if idx == -1 {
			t.Fatalf("missing header %q in output:\n%s", h, output)
		}
		if idx <= prev {
			t.Fatalf("header %q at index %d, want it after index %d\noutput:\n%s", h, idx, prev, output)
		}
		prev = idx
	}
}

var sectionHeaders = []string{
	"== SESSION LOCK ==",
	"== WAKE QUEUE ==",
	"== WAITING ON THE CEO ==",
	"== SUPERVISION OPERATING INSTRUCTIONS ==",
	"== READ-ONCE CONTRACT ==",
	"== FLEET STATE ==",
	"== ORPHANS ==",
	"== CONTEXT ==",
	"== NEXT STEP ==",
}

func TestComposeSectionOrder(t *testing.T) {
	h := newDigestHome(t)

	backlog := "## Queued\n- [ ] q1 - queued task one\n- [ ] q2 - queued task two\n- [ ] q3 - queued task three\n\n## Done\n- [x] d1 - done task one\n"
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(backlog), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.State, "g1.meta"), []byte("goblin_id=g1\nstatus=running\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.State, "g2.meta"), []byte("goblin_id=g2\nstatus=running\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.State, "orphan.status"), []byte("orphan line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"projects.md", "overlord.md", "learnings.md"} {
		if err := os.WriteFile(filepath.Join(h.Data, name), []byte("content of "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := wake.Append(h.State, "signal", "g1.status", "goblin g1 finished"); err != nil {
		t.Fatal(err)
	}
	if _, err := wake.Append(h.State, "heartbeat", "heartbeat", "heartbeat"); err != nil {
		t.Fatal(err)
	}
	if _, err := wake.PublishEpisode(h.State); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}

	out := buf.String()
	assertHeaderOrder(t, out, sectionHeaders)

	if !strings.Contains(out, "WAKE_ACK_REQUIRED: goblins drain --ack-through 2 --recovery-generation 1") {
		t.Errorf("output missing the expected WAKE_ACK_REQUIRED line (seq 2, generation 1):\n%s", out)
	}
}

func TestComposeBacklogCompact(t *testing.T) {
	h := newDigestHome(t)

	var b strings.Builder
	b.WriteString("# Backlog\n\n## Queued\n")
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&b, "- [ ] q%d - queued row %d\n", i, i)
	}
	b.WriteString("\n## Done\n")
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(&b, "- [x] d%d - done row %d\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out := buf.String()

	for i := 1; i <= 5; i++ {
		want := fmt.Sprintf("queued row %d\n", i)
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
	for i := 6; i <= 25; i++ {
		unwanted := fmt.Sprintf("queued row %d\n", i)
		if strings.Contains(out, unwanted) {
			t.Errorf("output unexpectedly contains %q (past QueuedLimit)", unwanted)
		}
	}
	if !strings.Contains(out, "(+20 more queued)") {
		t.Errorf("output missing the exact overflow line \"(+20 more queued)\":\n%s", out)
	}
	for i := 1; i <= 3; i++ {
		unwanted := fmt.Sprintf("done row %d", i)
		if strings.Contains(out, unwanted) {
			t.Errorf("output unexpectedly contains done row text %q", unwanted)
		}
	}
}

// The digest lists what is queued, whatever form the row takes, and never
// work that is set aside or finished: a parked row read as queued is work
// the CEO would start that the Overlord deliberately stopped.
func TestComposeBacklogListsOnlyQueuedRows(t *testing.T) {
	h := newDigestHome(t)
	backlog := `# Backlog

Priority note the CEO wrote above the rows.
- [ ] q1 - A row outside any section (since 2026-09-26)
## Queued
- [ ] q2 - A tasks-axi row (since 2026-09-26)
- **q3** - A row in the CEO's own form (repo: code-goblins)
  detail: a continuation line under q3
- [ ] q4 - Parked in place (hold: stale) (hold-kind: parked)

## Parked
- [ ] p1 - Parked by the filing (hold-kind: parked)

## Done
- [x] d1 - Shipped (merged 2026-09-26)
`
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte(backlog), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out := buf.String()
	fleet := out[strings.Index(out, "== FLEET STATE =="):strings.Index(out, "== ORPHANS ==")]

	for _, want := range []string{"- [ ] q2 - A tasks-axi row", "- **q3** - A row in the CEO's own form"} {
		if !strings.Contains(fleet, want) {
			t.Errorf("FLEET STATE omits queued row %q:\n%s", want, fleet)
		}
	}
	for _, unwanted := range []string{"q1", "detail:", "q4", "p1", "d1"} {
		if strings.Contains(fleet, unwanted) {
			t.Errorf("FLEET STATE lists %q, which is not a queued row:\n%s", unwanted, fleet)
		}
	}
}

// Issue 2990: a queued row whose delivery cannot be read may already be
// delivered, so FLEET STATE does not count or list it as queued work. It names
// the row instead, with why.
func TestComposeNamesAQueuedRowWhoseDeliveryCannotBeReadWithoutCountingIt(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	if err := os.WriteFile(filepath.Join(h.Data, "backlog.md"), []byte("## Queued\n- [ ] broken - Broken delivery\n- [ ] healthy - Healthy row\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(state.AcceptedDeliveryPath(h.State, "broken")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state.AcceptedDeliveryPath(h.State, "broken"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Act
	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}

	// Assert
	out := buf.String()
	fleet := out[strings.Index(out, "== FLEET STATE =="):strings.Index(out, "== ORPHANS ==")]
	if !strings.Contains(fleet, "Queued: 1; parked: 0.") || !strings.Contains(fleet, "- [ ] healthy - Healthy row") {
		t.Errorf("FLEET STATE does not count and list only the healthy row:\n%s", fleet)
	}
	if !strings.Contains(fleet, "Not counted: The delivery of broken cannot be read: ") || strings.Contains(fleet, "- [ ] broken - Broken delivery") {
		t.Errorf("FLEET STATE does not name the unreadable row apart from the queue:\n%s", fleet)
	}
}

// The CEO's memory lives in the home, so a CEO in any harness sees the same
// facts: the digest prints the index in full and points at the folder, and a
// fact's own file loads only when its index line makes it relevant.
func TestComposePrintsTheHomeMemoryIndexAndPointsEveryHarnessAtIt(t *testing.T) {
	h := newDigestHome(t)
	memory := filepath.Join(h.Data, "memory")
	if err := os.MkdirAll(memory, 0o755); err != nil {
		t.Fatal(err)
	}
	index := "# Memory index\n\n- [Gate needs a scratch home](gate-needs-a-scratch-home.md) - unset GOBLINS_HOME for fixtures\n"
	if err := os.WriteFile(filepath.Join(memory, "MEMORY.md"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(memory, "gate-needs-a-scratch-home.md"), []byte("the body of one fact\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.Data, "overlord.md"), []byte("a standing directive\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out := buf.String()
	context := out[strings.Index(out, "== CONTEXT =="):strings.Index(out, "== NEXT STEP ==")]
	supervision := out[strings.Index(out, "== SUPERVISION OPERATING INSTRUCTIONS =="):strings.Index(out, "== READ-ONCE CONTRACT ==")]

	for _, want := range []string{"a standing directive", "- [Gate needs a scratch home](gate-needs-a-scratch-home.md) - unset GOBLINS_HOME for fixtures"} {
		if !strings.Contains(context, want) {
			t.Errorf("CONTEXT omits %q:\n%s", want, context)
		}
	}
	if strings.Contains(out, "the body of one fact") {
		t.Errorf("the digest printed a fact's own file; only the index loads every session:\n%s", context)
	}
	for _, want := range []string{memory, "MEMORY.md", "one file", "harness"} {
		if !strings.Contains(supervision, want) {
			t.Errorf("SUPERVISION does not point the CEO at its home memory (missing %q):\n%s", want, supervision)
		}
	}
	// The contract names what was printed: the index and overlord.md, and
	// not projects.md, which this home does not have.
	if got, want := printedInFull(t, out), []string{`data\overlord.md`, `data\memory\MEMORY.md`}; !slices.Equal(got, want) {
		t.Errorf("READ-ONCE CONTRACT names %q as printed in full, want %q:\n%s", got, want, out)
	}
}

func TestComposeAbsentContext(t *testing.T) {
	h := newDigestHome(t)

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if !strings.Contains(buf.String(), "overlord.md: ABSENT") {
		t.Errorf("output missing %q:\n%s", "overlord.md: ABSENT", buf.String())
	}
}

// Compose is called for the CEO's own session alone, whose lock it is: a live
// process that holds it is no CEO, so the digest takes it over and says so.
func TestComposeTakesTheLockOverFromALiveHolderAndSaysSo(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	foreign := startLiveForeignProcess(t)
	foreignPID := foreign.Process.Pid
	if _, err := lock.AcquireOwner(h.State, foreignPID, "other"); err != nil {
		t.Fatalf("pre-acquiring the foreign lock: %v", err)
	}
	var buf bytes.Buffer

	// Act
	err := Compose(h, os.Getpid(), "s1", &buf)

	// Assert
	out := buf.String()
	if err != nil || !lock.HeldBy(h.State, os.Getpid()) {
		t.Fatalf("Compose: %v, want this process holding the lock", err)
	}
	if strings.Contains(out, readOnlyBannerTitle) {
		t.Errorf("the digest is read-only though it took the lock over:\n%s", out)
	}
	for _, want := range []string{"SESSION LOCK: held by pid " + strconv.Itoa(os.Getpid()), "took the home's session lock over from pid " + strconv.Itoa(foreignPID), lock.AuditFile} {
		if !strings.Contains(out, want) {
			t.Errorf("the digest lacks %q:\n%s", want, out)
		}
	}
	if owner, ok := ReadCompleteMarker(h.State); !ok || owner != os.Getpid() {
		t.Errorf("completion marker = %d, %t, want this process's", owner, ok)
	}
}

// A session that is not the CEO's own reads the digest and takes nothing,
// whether another process holds the lock or nobody does.
func TestComposeReadOnlyTakesNoLockAndSaysWhy(t *testing.T) {
	for name, isHeld := range map[string]bool{"a lock nobody holds": false, "a lock a live process holds": true} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newDigestHome(t)
			if isHeld {
				if _, err := lock.AcquireOwner(h.State, startLiveForeignProcess(t).Process.Pid, "other"); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(filepath.Join(h.State, ".lock"))
			var buf bytes.Buffer

			// Act
			err := ComposeReadOnly(h, "this one runs in no native terminal", &buf)

			// Assert
			out := buf.String()
			if err != nil {
				t.Fatalf("ComposeReadOnly: %v", err)
			}
			assertHeaderOrder(t, out, sectionHeaders)
			if !strings.Contains(out, readOnlyBannerTitle) || !strings.Contains(out, "this one runs in no native terminal") {
				t.Errorf("the digest lacks the read-only banner or why:\n%s", out)
			}
			if after, _ := os.ReadFile(filepath.Join(h.State, ".lock")); !bytes.Equal(before, after) {
				t.Errorf("the session lock changed from %q to %q", before, after)
			}
			if _, ok := ReadCompleteMarker(h.State); ok {
				t.Error("a read-only digest wrote the completion marker")
			}
		})
	}
}

// A lock the digest cannot take, here because the takeover cannot be
// recorded, leaves the digest read-only with the holder named.
func TestComposeReadOnlyWhereTheLockCannotBeTaken(t *testing.T) {
	h := newDigestHome(t)

	foreign := startLiveForeignProcess(t)
	foreignPID := foreign.Process.Pid
	if _, err := lock.AcquireOwner(h.State, foreignPID, "other"); err != nil {
		t.Fatalf("pre-acquiring the foreign lock: %v", err)
	}
	if err := os.Mkdir(filepath.Join(h.State, lock.AuditFile), 0o700); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out := buf.String()

	if !strings.Contains(out, "●  READ-ONLY DIGEST - THIS SESSION DOES NOT HOLD THE HOME") {
		t.Errorf("output missing the read-only banner's second line:\n%s", out)
	}
	if !strings.Contains(out, strconv.Itoa(foreignPID)) {
		t.Errorf("output missing the foreign holder's pid %d:\n%s", foreignPID, out)
	}
	if _, err := os.Stat(filepath.Join(h.State, CompleteMarkerFile)); !os.IsNotExist(err) {
		t.Errorf("completion marker written despite a foreign-held lock: stat err = %v", err)
	}
}

func TestComposeWritesCompleteMarker(t *testing.T) {
	h := newDigestHome(t)
	pid := os.Getpid()

	var buf bytes.Buffer
	if err := Compose(h, pid, "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(h.State, CompleteMarkerFile))
	if err != nil {
		t.Fatalf("reading completion marker: %v", err)
	}
	got, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("marker content %q does not parse as a pid: %v", string(data), err)
	}
	if got != pid {
		t.Errorf("marker pid = %d, want %d", got, pid)
	}
}

func TestComposeStatusTailCap(t *testing.T) {
	h := newDigestHome(t)

	if err := os.WriteFile(filepath.Join(h.State, "g1.meta"), []byte("goblin_id=g1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var statusLines strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&statusLines, "status line %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(h.State, "g1.status"), []byte(statusLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out := buf.String()

	if !strings.Contains(out, "event: status line 12\n") {
		t.Errorf("output omitted the last status event:\n%s", out)
	}
	for i := 1; i < 12; i++ {
		if strings.Contains(out, fmt.Sprintf("status line %d\n", i)) {
			t.Errorf("output embedded event history beyond its last event:\n%s", out)
		}
	}

	// Second fixture: an orphan status file with no matching meta.
	h2 := newDigestHome(t)
	var orphanLines strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&orphanLines, "orphan content %d\n", i)
	}
	if err := os.WriteFile(filepath.Join(h2.State, "orphan.status"), []byte(orphanLines.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf2 bytes.Buffer
	if err := Compose(h2, os.Getpid(), "s1", &buf2); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out2 := buf2.String()
	if !strings.Contains(out2, "1 orphan status logs: goblins reap --json") {
		t.Errorf("output omitted the bounded orphan count and retrieval route:\n%s", out2)
	}
	for i := 1; i <= 12; i++ {
		unwanted := fmt.Sprintf("orphan content %d", i)
		if strings.Contains(out2, unwanted) {
			t.Errorf("output unexpectedly contains orphan status content %q (orphans get no tail):\n%s", unwanted, out2)
		}
	}
}

// TestComposeSectionBodies pins each fixed section's content, not just its
// header: with a header-only assertion, deleting any of the five
// SUPERVISION facts, the READ-ONCE sentence, or a NEXT STEP line leaves the
// suite green.
func TestComposeSectionBodies(t *testing.T) {
	h := newDigestHome(t)

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out := buf.String()

	supervisionFacts := []string{
		"hosts the watcher in-process across every turn",
		`Never run "goblins watch" from the agent shell`,
		"Wakes arrive as rewake turns",
		"Every drain presentation ends with a WAKE_ACK_REQUIRED command",
		"The refusal is the protection working",
		"it retires EVERY question at or below the sequence",
		"Supervision is needed whenever tasks are in flight or queued work could start",
		"a turn that ends with no goblin at work while work waits and memory is free is reopened",
	}
	// The commands quoted in this section are what the agent types verbatim.
	// An over-escaped Go literal renders them with literal backslashes, which
	// a substring pin on the surrounding prose cannot see - so assert the
	// rendered form. Premise: nothing in this section legitimately emits a
	// backslash before a quote, so any occurrence is an escaping bug.
	supervision := out[strings.Index(out, "== SUPERVISION OPERATING INSTRUCTIONS =="):]
	supervision = supervision[:strings.Index(supervision, "\n== ")]
	if !strings.Contains(supervision, `"goblins send <id> "...""`) {
		t.Errorf("SUPERVISION section does not render the goblins send command cleanly:\n%s", supervision)
	}
	if strings.Contains(supervision, "\\\"") {
		t.Errorf("SUPERVISION section emits a backslash before a quote (over-escaped Go literal):\n%s", supervision)
	}

	for _, fact := range supervisionFacts {
		if !strings.Contains(out, fact) {
			t.Errorf("SUPERVISION section missing fact %q:\n%s", fact, out)
		}
	}

	readOnceFacts := []string{
		"first 5 queued task records",
		"last status event, not full metadata, backlog or logs",
		"Do not re-read a file named on the PRINTED IN FULL line this turn",
	}
	for _, fact := range readOnceFacts {
		if !strings.Contains(out, fact) {
			t.Errorf("READ-ONCE CONTRACT missing %q:\n%s", fact, out)
		}
	}

	nextStepLines := []string{
		"Follow the SUPERVISION OPERATING INSTRUCTIONS above",
		"This digest never arms anything itself",
	}
	for _, line := range nextStepLines {
		if !strings.Contains(out, line) {
			t.Errorf("NEXT STEP missing %q:\n%s", line, out)
		}
	}
}

// TestComposeDegradesWakeReadErrorInline is Important 1's regression test: a
// corrupt .wake-queue line makes wake.Pending fail, and that failure must
// degrade the WAKE QUEUE section inline rather than truncating the rest of
// the digest. Composition must still succeed end to end (all seven headers,
// the completion marker written), matching every other per-file UNREADABLE
// case.
func TestComposeDegradesWakeReadErrorInline(t *testing.T) {
	h := newDigestHome(t)
	if err := os.WriteFile(filepath.Join(h.State, ".wake-queue"), []byte("not valid json\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	pid := os.Getpid()
	if err := Compose(h, pid, "s1", &buf); err != nil {
		t.Fatalf("Compose: %v, want nil (a wake-queue read error degrades one section inline, not the whole digest)", err)
	}
	out := buf.String()

	assertHeaderOrder(t, out, sectionHeaders)
	if !strings.Contains(out, "WAKE QUEUE: UNREADABLE") {
		t.Errorf("output missing the inline WAKE QUEUE degrade line:\n%s", out)
	}
	if strings.Contains(out, "SESSION START DEGRADED") {
		t.Errorf("output unexpectedly contains SESSION START DEGRADED for a section-scoped read error:\n%s", out)
	}

	data, err := os.ReadFile(filepath.Join(h.State, CompleteMarkerFile))
	if err != nil {
		t.Fatalf("completion marker missing despite composition succeeding: %v", err)
	}
	got, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || got != pid {
		t.Errorf("marker content = %q, want pid %d", string(data), pid)
	}
}

// errWriter is an io.Writer that always fails, standing in for a broken
// output stream (a genuine Compose-level failure, distinct from any
// per-file read failure).
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) {
	return 0, fmt.Errorf("errWriter: simulated write failure")
}

// TestComposeMarkerNotWrittenOnWriteFailure is Important 2's regression
// test: a write-stream failure must gate the completion marker even though
// the session lock is genuinely held (heldLock true). Writing the marker
// anyway would tell a later resume/reload/fork that this custody already
// saw a full digest when composition never actually reached the reader.
func TestComposeMarkerNotWrittenOnWriteFailure(t *testing.T) {
	h := newDigestHome(t)

	err := Compose(h, os.Getpid(), "s1", errWriter{})
	if err == nil {
		t.Fatal("Compose: want a write-stream error, got nil")
	}
	if _, statErr := os.Stat(filepath.Join(h.State, CompleteMarkerFile)); !os.IsNotExist(statErr) {
		t.Errorf("completion marker written despite a Compose-level write failure: stat err = %v", statErr)
	}
}

func TestComposeRendersUnreadableFilesInline(t *testing.T) {
	h := newDigestHome(t)

	if err := os.MkdirAll(filepath.Join(h.Data, "projects.md"), 0o755); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	err := Compose(h, os.Getpid(), "s1", &buf)
	if err != nil {
		t.Fatalf("Compose: %v, want nil (an unreadable file degrades one line, not the whole digest)", err)
	}
	out := buf.String()

	assertHeaderOrder(t, out, sectionHeaders)
	if !strings.Contains(out, "projects.md: UNREADABLE") {
		t.Errorf("output missing %q:\n%s", "projects.md: UNREADABLE", out)
	}
	if strings.Contains(out, "SESSION START DEGRADED") {
		t.Errorf("output unexpectedly contains SESSION START DEGRADED for a single bad file:\n%s", out)
	}
}

// TestComposeOrphansSection proves the digest reports the reaper's last sweep
// without taking one: composition never shells out, so a never-swept home says
// so rather than implying the fleet is clean.
func TestComposeOrphansSection(t *testing.T) {
	h := newDigestHome(t)

	var before bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &before); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if !strings.Contains(before.String(), "ORPHANS: no sweep recorded yet") {
		t.Fatalf("a home with no sweep did not say so:\n%s", before.String())
	}

	record := reap.Record{
		Time: time.Now().UTC(),
		Findings: []reap.Finding{{
			Class:  reap.OrphanProcess,
			PID:    31032,
			Detail: "claude.exe has no pane",
			Action: "kill the process tree",
		}},
	}
	if err := reap.WriteRecord(h.State, record); err != nil {
		t.Fatal(err)
	}

	var after bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &after); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	out := after.String()
	if !strings.Contains(out, "ORPHANS: 1 orphan_process") || !strings.Contains(out, "pid=31032") {
		t.Fatalf("the recorded orphan was not reported:\n%s", out)
	}
}

// TestComposeOrphansSectionReportsAFailedSweep: an unreadable fleet and a clean
// fleet must never render the same.
func TestComposeOrphansSectionReportsAFailedSweep(t *testing.T) {
	h := newDigestHome(t)
	if err := reap.WriteRecord(h.State, reap.Record{Time: time.Now().UTC(), Error: "herdr is down"}); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := Compose(h, os.Getpid(), "s1", &buf); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if !strings.Contains(buf.String(), "last sweep failed (herdr is down)") {
		t.Fatalf("a failed sweep was not reported:\n%s", buf.String())
	}
}

// While AFK mode is on the digest tells the CEO so before the wake queue:
// who turned it on, when and from where, what it decides itself under it, and
// what stays the Overlord's alone.
func TestComposeTellsTheCEOAFKModeIsOnBeforeTheWakeQueue(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	if _, _, err := afk.TurnOn(h.State, "his own terminal (powershell.exe pid 4242)", nil, time.Date(2026, 10, 2, 2, 10, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	// Act
	if err := Compose(h, os.Getpid(), "", &out); err != nil {
		t.Fatal(err)
	}

	// Assert
	assertHeaderOrder(t, out.String(), []string{"== SESSION LOCK ==", "== AFK MODE ==", "== WAKE QUEUE =="})
	for _, want := range []string{
		"AFK MODE IS ON: the Supreme Overlord turned it on 2026-10-02 02:10 UTC from his own terminal (powershell.exe pid 4242)",
		"goblins pr merge <url> --verified",
		"only what a tool refuses or needs his own sign-in stays his",
		"a migration or command that drops or deletes data",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the digest does not say %q:\n%s", want, out.String())
		}
	}
}

// While it is off the digest says nothing of it.
func TestComposeSaysNothingOfAFKModeWhileItIsOff(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	var out bytes.Buffer

	// Act
	if err := Compose(h, os.Getpid(), "", &out); err != nil {
		t.Fatal(err)
	}

	// Assert
	if strings.Contains(out.String(), "AFK MODE") {
		t.Errorf("the digest mentions AFK mode while it is off:\n%s", out.String())
	}
}

// A switch that cannot be read is said inline, like any file the digest
// cannot read, and the rest of the digest still composes.
func TestComposeSaysWhenTheAFKSwitchCannotBeRead(t *testing.T) {
	// Arrange
	h := newDigestHome(t)
	if err := os.WriteFile(filepath.Join(h.State, "afk.json"), []byte(`{"on": tr`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	// Act
	if err := Compose(h, os.Getpid(), "", &out); err != nil {
		t.Fatal(err)
	}

	// Assert
	if !strings.Contains(out.String(), "AFK MODE: UNREADABLE (") || !strings.Contains(out.String(), "== NEXT STEP ==") {
		t.Errorf("the digest = %q, want the unreadable switch said and every later section composed", out.String())
	}
}
