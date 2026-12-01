package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/install"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/reap"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// The watcher's own sweep reads the machine's projects root, and the process
// value answers before the user scope is read, so pinning it to an empty
// directory keeps every test in this package off this machine's registry, and
// off whichever checkouts its operator happens to keep.
//
// The janitor's pass also sweeps the gate's home and each harness's data
// folder, found from the user's profile and NM_HOME, so they are pinned to an
// empty profile too: a pass a test runs never reads or removes this machine's
// gate runs or conversations (#3025).
func TestMain(m *testing.M) {
	if playStandIn() {
		return
	}
	root, err := os.MkdirTemp("", "goblins-watch-projects-root-")
	if err != nil {
		panic(err)
	}
	profile, err := os.MkdirTemp("", "goblins-watch-profile-")
	if err != nil {
		panic(err)
	}
	for variable, value := range map[string]string{
		install.ProjectsRootVariable: root,
		"USERPROFILE":                profile,
		"HOME":                       profile,
		"NM_HOME":                    filepath.Join(profile, ".no-mistakes"),
		"CLAUDE_CONFIG_DIR":          "",
		"CODEX_HOME":                 "",
		"PI_CODING_AGENT_DIR":        "",
	} {
		if err := os.Setenv(variable, value); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	os.Unsetenv(install.ProjectsRootVariable)
	os.RemoveAll(root)
	os.RemoveAll(profile)
	os.Exit(code)
}

func TestSanitize(t *testing.T) {
	tests := []struct{ in, want string }{
		{"g1.status", "g1_status"},
		{"w:1/2", "w_1_2"},
	}
	for _, tt := range tests {
		if got := Sanitize(tt.in); got != tt.want {
			t.Errorf("Sanitize(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func appendFile(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestScanSignalsDetectsNewAndChanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.status")
	if err := os.WriteFile(path, []byte("line1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	changes, err := ScanSignals(dir)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if len(changes) != 1 || changes[0].Name != "a.status" {
		t.Fatalf("first scan = %+v, want one change naming a.status", changes)
	}

	if err := CommitSignatures(dir, changes); err != nil {
		t.Fatalf("CommitSignatures: %v", err)
	}

	changes, err = ScanSignals(dir)
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if len(changes) != 0 {
		t.Fatalf("second scan = %+v, want none", changes)
	}

	appendFile(t, path, "line2\n")

	changes, err = ScanSignals(dir)
	if err != nil {
		t.Fatalf("third scan: %v", err)
	}
	if len(changes) != 1 || changes[0].Name != "a.status" {
		t.Fatalf("third scan = %+v, want one change naming a.status again", changes)
	}
}

func TestScanSignalsCommitIsTheOnlyCommitment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.status")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	seenPath := filepath.Join(dir, SeenName("a.status"))

	changes, err := ScanSignals(dir)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("first scan = %+v, want one change", changes)
	}
	if _, err := os.Stat(seenPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("seen file exists before any commit: stat err = %v", err)
	}

	changes2, err := ScanSignals(dir)
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if len(changes2) != 1 {
		t.Fatalf("second scan without commit = %+v, want one change again", changes2)
	}

	if err := CommitSignatures(dir, changes); err != nil {
		t.Fatalf("CommitSignatures: %v", err)
	}
	if _, err := os.Stat(seenPath); err != nil {
		t.Fatalf("seen file missing after commit: %v", err)
	}

	changes3, err := ScanSignals(dir)
	if err != nil {
		t.Fatalf("scan after commit: %v", err)
	}
	if len(changes3) != 0 {
		t.Fatalf("scan after commit = %+v, want none", changes3)
	}

	if err := os.Remove(seenPath); err != nil {
		t.Fatal(err)
	}
	changes4, err := ScanSignals(dir)
	if err != nil {
		t.Fatalf("scan after deleting seen file: %v", err)
	}
	if len(changes4) != 1 {
		t.Fatalf("scan after deleting seen file = %+v, want one change (on-disk signature is sole truth)", changes4)
	}
}

// TestScanSignalsDistinguishesSanitizeCollisions proves the FNV-1a hash
// suffix in SeenName does the job the doc comments on Sanitize and SeenName
// claim: two distinct, valid-on-NTFS filenames that sanitize to the same
// string must still get distinct signature files. Without the hash suffix
// (i.e. if SeenName reverted to seenPrefix+Sanitize(name)), both files would
// share one .seen-* file: CommitSignatures for whichever committed last
// would leave the other permanently stale, so the second scan below would
// keep reporting one of them changed forever instead of reading quiet. This
// test fails under that mutation.
func TestScanSignalsDistinguishesSanitizeCollisions(t *testing.T) {
	dir := t.TempDir()
	// Both are legal Windows filenames (":" is not, so the collision fixture
	// cannot use it); both sanitize to "a_b_status".
	nameA := "a.b.status"
	nameB := "a_b.status"
	if got := Sanitize(nameA); got != Sanitize(nameB) {
		t.Fatalf("fixture invalid: Sanitize(%q) = %q, Sanitize(%q) = %q, want them equal so this test proves something", nameA, got, nameB, Sanitize(nameB))
	}
	if SeenName(nameA) == SeenName(nameB) {
		t.Fatalf("SeenName(%q) and SeenName(%q) collide: %q", nameA, nameB, SeenName(nameA))
	}

	if err := os.WriteFile(filepath.Join(dir, nameA), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, nameB), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}

	changes, err := ScanSignals(dir)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if len(changes) != 2 {
		t.Fatalf("first scan = %+v, want both colliding files reported", changes)
	}
	if err := CommitSignatures(dir, changes); err != nil {
		t.Fatalf("CommitSignatures: %v", err)
	}

	// If the two files shared one signature file, whichever committed last
	// (alphabetically nameB, since ScanSignals/CommitSignatures process in
	// os.ReadDir order) would have overwritten the other's signature, and
	// this scan would report nameA changed again.
	changes2, err := ScanSignals(dir)
	if err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if len(changes2) != 0 {
		t.Fatalf("second scan after committing both = %+v, want none (signature files must not collide)", changes2)
	}
}

func baseConfig(dir string) Config {
	return Config{
		Home:         home.Home{State: dir},
		Poll:         time.Millisecond,
		SignalGrace:  time.Millisecond,
		Heartbeat:    time.Hour,
		HeartbeatMax: time.Hour,
		Sleep:        func(context.Context, time.Duration) {},
	}
}

type missingProbe struct{}

func (missingProbe) Inspect(context.Context, state.TaskMeta) (monitor.EndpointSample, error) {
	return monitor.EndpointSample{Verdict: monitor.ProbeMissing, Detail: "pane missing"}, nil
}

type countingMissingProbe struct{ calls int }

func (p *countingMissingProbe) Inspect(context.Context, state.TaskMeta) (monitor.EndpointSample, error) {
	p.calls++
	return monitor.EndpointSample{Verdict: monitor.ProbeMissing, Detail: "pane missing"}, nil
}

type erroringProbe struct{}

func (erroringProbe) Inspect(_ context.Context, meta state.TaskMeta) (monitor.EndpointSample, error) {
	return monitor.EndpointSample{
		Verdict: monitor.ProbePresent,
		Endpoint: herdr.Endpoint{
			Target:      herdr.Target{Session: meta.HerdrSession, Pane: meta.HerdrPaneID},
			WorkspaceID: meta.HerdrWorkspaceID,
			TabID:       meta.HerdrTabID,
			PaneID:      meta.HerdrPaneID,
		},
		TabLabel: "gb-" + meta.ID,
		Agent:    herdr.AgentAlive,
		Busy:     herdr.BusyWorking,
		Capture:  []byte("API error: 403 quota exceeded for this organization\n"),
	}, nil
}

func monitoringService(t *testing.T, dir, id string) *monitor.Service {
	t.Helper()
	if err := state.WriteTaskMeta(dir, state.TaskMeta{
		ID:               id,
		Worktree:         `C:\work\` + id,
		Backend:          "herdr",
		HerdrSession:     "fleet",
		HerdrWorkspaceID: "ws",
		HerdrTabID:       "tab-" + id,
		HerdrPaneID:      "pane-" + id,
	}); err != nil {
		t.Fatal(err)
	}
	return &monitor.Service{
		StateDir:            dir,
		Probe:               missingProbe{},
		Now:                 time.Now,
		StaleEscalateAfter:  time.Minute,
		BusyTurnMax:         time.Hour,
		PauseResurfaceAfter: time.Hour,
		Heartbeat:           time.Minute,
		HeartbeatMax:        time.Hour,
	}
}

func TestRunClosesOnSignal(t *testing.T) {
	dir := t.TempDir()
	aPath := filepath.Join(dir, "a.status")
	bPath := filepath.Join(dir, "b.status")
	if err := os.WriteFile(aPath, []byte("needs-decision: a1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bPath, []byte("needs-decision: b1"), 0o644); err != nil {
		t.Fatal(err)
	}
	sleepCalls := 0
	cfg := baseConfig(dir)
	cfg.Sleep = func(context.Context, time.Duration) {
		sleepCalls++
		if sleepCalls == 1 {
			appendFile(t, aPath, "needs-decision: a2")
		}
	}

	reason, err := Run(cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.HasPrefix(reason, "signal:") {
		t.Fatalf("reason = %q, want prefix signal:", reason)
	}
	if !strings.Contains(reason, "a.status") || !strings.Contains(reason, "b.status") {
		t.Errorf("reason = %q, want both files named", reason)
	}

	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %+v, want 2", records)
	}
	keys := map[string]bool{}
	for _, r := range records {
		if r.Kind != "signal" {
			t.Errorf("record kind = %q, want signal", r.Kind)
		}
		if r.Detail != reason {
			t.Errorf("record detail = %q, want %q", r.Detail, reason)
		}
		keys[r.Key] = true
	}
	if !keys["a.status"] || !keys["b.status"] {
		t.Errorf("keys = %+v, want distinct a.status and b.status", keys)
	}

	for _, name := range []string{"a.status", "b.status"} {
		if _, err := os.Stat(filepath.Join(dir, SeenName(name))); err != nil {
			t.Errorf("seen file missing for %s: %v", name, err)
		}
	}

	ep, err := wake.ReadEpisode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !ep.Pending || ep.Gen != 1 {
		t.Errorf("episode = %+v, want pending:1", ep)
	}

}

func TestRunPreservesControlFilenameInQueueButRendersItSafely(t *testing.T) {
	dir := t.TempDir()
	name := "state\u009b2J.status"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("needs-decision: changed"), 0o644); err != nil {
		t.Fatalf("create control-character state signal: %v", err)
	}
	cfg := baseConfig(dir)

	if _, err := Run(cfg); err != nil {
		t.Fatal(err)
	}
	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Key != name || records[0].Detail != "signal:"+name {
		t.Fatalf("durable wake record = %+v, want raw signal filename and detail", records)
	}

	var rendered bytes.Buffer
	if err := wake.Render(&rendered, records, wake.Episode{}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rendered.String(), "\u009b") {
		t.Error("terminal presentation contains the C1 control sequence")
	}
	if !strings.Contains(rendered.String(), `state\u009B2J.status`) {
		t.Errorf("terminal presentation = %q, want a visible escaped control sequence", rendered.String())
	}
}

func TestRunScansMonitorAfterCommittingRawSignal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "raw.status"), []byte("needs-decision: changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteTaskMeta(dir, state.TaskMeta{
		ID:               "g1",
		Worktree:         `C:\work\g1`,
		Backend:          "herdr",
		HerdrSession:     "fleet",
		HerdrWorkspaceID: "ws",
		HerdrTabID:       "tab-g1",
		HerdrPaneID:      "pane-g1",
	}); err != nil {
		t.Fatal(err)
	}
	probe := &countingMissingProbe{}
	cfg := baseConfig(dir)
	cfg.Monitor = &monitor.Service{
		StateDir:            dir,
		Probe:               probe,
		Now:                 time.Now,
		StaleEscalateAfter:  time.Minute,
		BusyTurnMax:         time.Hour,
		PauseResurfaceAfter: time.Hour,
		Heartbeat:           time.Minute,
		HeartbeatMax:        time.Hour,
	}

	reason, err := Run(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(reason, "signal:") {
		t.Fatalf("reason = %q, want raw signal to remain the selected close reason", reason)
	}
	if probe.calls != 1 {
		t.Fatalf("monitor probe calls = %d, want one scan after raw signal", probe.calls)
	}
	heartbeat, err := monitor.ReadHeartbeat(dir)
	if err != nil || heartbeat.LastCycle.IsZero() {
		t.Fatalf("typed heartbeat = %+v, %v; want monitor scan update", heartbeat, err)
	}
	observation, err := monitor.ReadObservation(dir, "g1")
	if err != nil {
		t.Fatal(err)
	}
	if observation.PendingEvent == nil || observation.Reason != monitor.EndpointMissing {
		t.Fatalf("monitor observation = %+v, want a persisted pending monitor event", observation)
	}
	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Kind != "signal" {
		t.Fatalf("wake records = %+v, want only the raw signal episode", records)
	}
}

func TestRunContinuesWhenPostGraceRescanIsEmpty(t *testing.T) {
	dir := t.TempDir()
	aPath := filepath.Join(dir, "a.status")
	if err := os.WriteFile(aPath, []byte("a1"), 0o644); err != nil {
		t.Fatal(err)
	}

	sleepCalls := 0
	cfg := baseConfig(dir)
	cfg.Monitor = monitoringService(t, dir, "g1")
	cfg.Sleep = func(context.Context, time.Duration) {
		sleepCalls++
		if sleepCalls == 1 {
			// The file that triggered this cycle is gone by the time the
			// post-grace rescan runs.
			if err := os.Remove(aPath); err != nil {
				t.Fatal(err)
			}
		}
	}

	reason, err := Run(cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.HasPrefix(reason, "stale:") {
		t.Fatalf("reason = %q, want the monitor event after the empty rescan", reason)
	}
	if sleepCalls < 1 {
		t.Fatalf("sleepCalls = %d, want at least 1", sleepCalls)
	}

	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Kind != "stale" {
		t.Fatalf("records = %+v, want exactly one monitor stale record", records)
	}

	ep, err := wake.ReadEpisode(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !ep.Pending || ep.Gen != 1 {
		t.Fatalf("episode = %+v, want pending:1 (the empty rescan must not publish its own episode)", ep)
	}
}

func TestRunClosesOnMonitorEvent(t *testing.T) {
	dir := t.TempDir()
	cfg := baseConfig(dir)
	cfg.Monitor = monitoringService(t, dir, "g1")

	reason, err := Run(cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.HasPrefix(reason, "stale:endpoint_missing") {
		t.Fatalf("reason = %q, want endpoint-missing monitor event", reason)
	}

	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Kind != "stale" {
		t.Fatalf("records = %+v, want one stale record", records)
	}
}

func TestRunSingletonExcludes(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("ping", "-n", "5", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()

	if _, err := lock.AcquireNamedOwner(dir, ".watch.lock", cmd.Process.Pid, "watch"); err != nil {
		t.Fatal(err)
	}

	_, err := Run(baseConfig(dir))
	if !errors.Is(err, lock.ErrHeld) {
		t.Fatalf("err = %v, want wrapping lock.ErrHeld", err)
	}
}

// liveForeignInfo probes AcquireNamedOwner on a throwaway directory for pid to
// obtain its verifiable creation time, then hands back an Info a test can
// write directly over a lock file to simulate a successor's takeover, without
// going through the real acquire/contention path (which would correctly
// refuse to steal from this test's own still-live process).
func liveForeignInfo(t *testing.T, pid int) lock.Info {
	t.Helper()
	probeDir := t.TempDir()
	if _, err := lock.AcquireNamedOwner(probeDir, ".probe.lock", pid, "probe"); err != nil {
		t.Fatalf("probe acquire: %v", err)
	}
	info, err := lock.ReadNamed(probeDir, ".probe.lock")
	if err != nil {
		t.Fatalf("probe read: %v", err)
	}
	return *info
}

func TestRunReturnsQuietlyWhenSingletonStolen(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("ping", "-n", "5", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()

	sleepCalls := 0
	cfg := baseConfig(dir)
	cfg.Sleep = func(context.Context, time.Duration) {
		sleepCalls++
		if sleepCalls == 1 {
			foreign := liveForeignInfo(t, cmd.Process.Pid)
			data, err := json.Marshal(foreign)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".watch.lock"), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	reason, err := Run(cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if reason != "" {
		t.Fatalf("reason = %q, want empty (lock lost to a successor)", reason)
	}
	if sleepCalls < 1 {
		t.Fatalf("sleepCalls = %d, want at least 1", sleepCalls)
	}

	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Errorf("records = %+v, want none", records)
	}
	if _, err := os.Stat(filepath.Join(dir, ".watcher-down")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".watcher-down exists after a lock-lost return: stat err = %v", err)
	}

	// The load-bearing half of this scenario: the deferred
	// lock.ReleaseNamed must refuse to remove a lock it no longer holds.
	// ReleaseNamed's own self-check is what makes that refusal happen (Run
	// defers it unconditionally), so assert directly on the lock file
	// rather than trusting that behavior implicitly via another package's
	// test suite.
	holder, err := lock.ReadNamed(dir, ".watch.lock")
	if err != nil {
		t.Fatalf("lock file gone after Run's deferred release: %v", err)
	}
	if holder.PID != cmd.Process.Pid {
		t.Errorf("lock holder PID = %d, want the successor's %d (Run's deferred release must not have torn down the successor's lock)", holder.PID, cmd.Process.Pid)
	}
}

func TestRunWritesTypedHeartbeat(t *testing.T) {
	dir := t.TempDir()
	cfg := baseConfig(dir)
	cfg.Monitor = monitoringService(t, dir, "g1")

	if _, err := Run(cfg); err != nil {
		t.Fatalf("Run: %v", err)
	}

	heartbeat, err := monitor.ReadHeartbeat(dir)
	if err != nil {
		t.Fatalf("ReadHeartbeat: %v", err)
	}
	if heartbeat.LastCycle.IsZero() {
		t.Error("typed heartbeat LastCycle is zero")
	}
}

func TestConfigFromEnvInstallsStructuralProber(t *testing.T) {
	dir := t.TempDir()
	cfg := ConfigFromEnv(home.Home{State: dir})
	if cfg.Monitor == nil {
		t.Fatal("ConfigFromEnv Monitor = nil, want the structural Herdr monitor for both watch entry paths")
	}
	backends, ok := cfg.Monitor.Probe.(monitor.BackendProber)
	if !ok {
		t.Fatalf("ConfigFromEnv Probe = %T, want monitor.BackendProber", cfg.Monitor.Probe)
	}
	prober, ok := backends.Herdr.(*monitor.HerdrProber)
	if !ok {
		t.Fatalf("ConfigFromEnv Herdr prober = %T, want *monitor.HerdrProber", backends.Herdr)
	}
	if native, ok := backends.Native.(monitor.NativeProber); !ok || native.StateDir != dir {
		t.Errorf("ConfigFromEnv native prober = %#v, want a monitor.NativeProber reading this home's hosts", backends.Native)
	}
	if progress, ok := cfg.Monitor.Progress.(*monitor.HostProgress); !ok || progress.StateDir != dir {
		t.Errorf("ConfigFromEnv Progress = %#v, want monitor.HostProgress reading this home's hosts", cfg.Monitor.Progress)
	}
	if cfg.Monitor.StateDir != dir {
		t.Errorf("ConfigFromEnv Monitor StateDir = %q, want %q", cfg.Monitor.StateDir, dir)
	}
	if prober.Client == nil || prober.Client.EffectiveSession() != "default" {
		t.Errorf("prober session = %+v, want the default Herdr session", prober.Client)
	}
	if cfg.Monitor.Heartbeat != cfg.Heartbeat || cfg.Monitor.HeartbeatMax != cfg.HeartbeatMax {
		t.Errorf("monitor cadence = %v/%v, want the watcher's %v/%v", cfg.Monitor.Heartbeat, cfg.Monitor.HeartbeatMax, cfg.Heartbeat, cfg.HeartbeatMax)
	}
	if _, ok := cfg.Monitor.Polls.(monitor.ProcessPolls); !ok {
		t.Errorf("ConfigFromEnv Polls = %T, want monitor.ProcessPolls so a goblin's private page poll reaches the CEO", cfg.Monitor.Polls)
	}
}

func TestConfigFromEnvProberFollowsSpawnSessionSource(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERDR_SESSION", "fleet-watch")
	cfg := ConfigFromEnv(home.Home{State: dir})
	backends, _ := cfg.Monitor.Probe.(monitor.BackendProber)
	prober, ok := backends.Herdr.(*monitor.HerdrProber)
	if !ok {
		t.Fatalf("ConfigFromEnv Herdr prober = %T, want *monitor.HerdrProber", backends.Herdr)
	}
	if prober.Client.EffectiveSession() != "fleet-watch" {
		t.Errorf("prober session = %q, want HERDR_SESSION so monitoring cannot drift to an implicit session", prober.Client.EffectiveSession())
	}
}

// A long single-line provider error can push its matching phrase past
// evidence()'s 200-char cutoff, so re-running Detect over the truncated detail
// would lose the recommendation. The fault is carried on the event instead.
func TestRouteHarnessErrorUsesTheCarriedFault(t *testing.T) {
	dir := t.TempDir()
	if err := state.WriteTaskMeta(dir, state.TaskMeta{
		ID:               "g1",
		Worktree:         `C:\work\g1`,
		Backend:          "herdr",
		Harness:          "kimi",
		HerdrSession:     "fleet",
		HerdrWorkspaceID: "ws",
		HerdrTabID:       "tab-g1",
		HerdrPaneID:      "pane-g1",
	}); err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(dir)
	cfg.Routing = routing.Policy{Rules: []routing.Rule{{
		Harness: "kimi",
		Fault:   routing.RateLimit,
		Switch:  routing.Switch{Harness: "claude", Model: "opus", Effort: "xhigh"},
		Auto:    true,
	}}}
	event := monitor.Event{
		Source: monitor.TaskEvent,
		TaskID: "g1",
		Kind:   "stale",
		Key:    "g1",
		Detail: "harness_error: rate-limit: " + strings.Repeat("a", 200),
		Fault:  routing.RateLimit,
	}

	got := routeHarnessError(cfg, event)
	for _, want := range []string{"STANDING POLICY", "goblins switch g1 --harness claude --model opus --effort xhigh"} {
		if !strings.Contains(got, want) {
			t.Errorf("routeHarnessError = %q, want it to contain %q", got, want)
		}
	}
}

func TestRunClearsPendingHarnessErrorAfterDecoratedPublish(t *testing.T) {
	dir := t.TempDir()
	if err := state.WriteTaskMeta(dir, state.TaskMeta{
		ID:               "g1",
		Worktree:         `C:\work\g1`,
		Backend:          "herdr",
		Harness:          "kimi",
		HerdrSession:     "fleet",
		HerdrWorkspaceID: "ws",
		HerdrTabID:       "tab-g1",
		HerdrPaneID:      "pane-g1",
	}); err != nil {
		t.Fatal(err)
	}
	cfg := baseConfig(dir)
	cfg.Routing = routing.Policy{Rules: []routing.Rule{{
		Harness: "kimi",
		Fault:   routing.RateLimit,
		Switch:  routing.Switch{Harness: "claude", Model: "opus", Effort: "xhigh"},
		Auto:    true,
	}}}
	cfg.Monitor = &monitor.Service{
		StateDir:            dir,
		Probe:               erroringProbe{},
		Now:                 time.Now,
		StaleEscalateAfter:  time.Minute,
		BusyTurnMax:         time.Hour,
		PauseResurfaceAfter: time.Hour,
		Heartbeat:           time.Minute,
		HeartbeatMax:        time.Hour,
	}

	reason, err := Run(cfg)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(reason, "goblins switch g1 --harness claude --model opus --effort xhigh") {
		t.Errorf("Run reason = %q, want the rule's switch command", reason)
	}

	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Kind != "stale" {
		t.Fatalf("wake queue = %+v, want one stale record", records)
	}
	if !strings.Contains(records[0].Detail, "goblins switch g1 --harness claude --model opus --effort xhigh") {
		t.Errorf("wake detail = %q, want the rule's switch command", records[0].Detail)
	}

	obs, err := monitor.ReadObservation(dir, "g1")
	if err != nil {
		t.Fatal(err)
	}
	if obs.PendingEvent != nil {
		t.Errorf("pending event after decorated publish = %+v, want cleared so the next cycle does not re-fire", obs.PendingEvent)
	}

	second, err := cfg.Monitor.Scan(context.Background())
	if err != nil {
		t.Fatalf("second Scan: %v", err)
	}
	if second.Event != nil {
		t.Errorf("second scan event = %+v, want none (one wake per episode)", second.Event)
	}
}

// signalIsDecision must not re-wake on outcomes that goblins notify (or a
// spawn/switch error) already delivered to the CEO; a second wake on those
// status lines would double-report one goblin report.
func TestSignalIsDecisionOwnsOnlyGateAndMergeVerbs(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		line string
		want bool
	}{
		{"needs-decision: merge this PR?", true},
		{"checks-passed: green gate awaiting merge", true},
		{"checks_passed: green gate awaiting merge", true},
		{"blocked: Should I merge this?", false},
		{"failed: the build broke", false},
		{"done: PR https://example/pr/1", false},
		{"working: running tests", false},
		{"switched: claude/default/default -> kimi/default/default", false},
	}
	for _, c := range cases {
		name := "g1.status"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(c.line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := signalIsDecision(dir, name); got != c.want {
			t.Errorf("signalIsDecision(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

func TestSignalIsDecisionScansBackPastATrailingNoiseLine(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "g1.status"), []byte("needs-decision: merge this PR?\nnot a status event"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !signalIsDecision(dir, "g1.status") {
		t.Fatal("signalIsDecision ignored a decision line followed by a trailing noise line")
	}
}

// stubInventory hands the sweep a fixed fleet so the watcher test never
// touches Herdr or the real process table.
type stubInventory struct{ inv reap.Inventory }

func (s stubInventory) Collect(context.Context) (reap.Inventory, []string, error) {
	return s.inv, nil, nil
}

func reapConfig(dir string, inv reap.Inventory) Config {
	cfg := baseConfig(dir)
	cfg.ReapEvery = time.Hour
	cfg.Reap = &reap.Service{
		Home:      home.Home{State: dir},
		Inventory: stubInventory{inv: inv},
	}
	return cfg
}

func orphanFleet() reap.Inventory {
	start := time.Date(2026, 9, 5, 7, 0, 0, 0, time.UTC)
	return reap.Inventory{
		FleetRootPIDs: []int{100},
		Processes: []reap.Process{
			{PID: 100, ParentPID: 1, Name: "herdr.exe", CommandLine: "herdr server", Start: start},
			{PID: 400, ParentPID: 100, Name: "powershell.exe", CommandLine: "powershell", Start: start.Add(time.Minute)},
			{PID: 31032, ParentPID: 400, Name: "claude.exe", CommandLine: "claude --dangerously-skip-permissions", Start: start.Add(2 * time.Minute)},
		},
	}
}

// TestRunWakesOnANewOrphan is the actual ask: an unsupervised harness reaches
// the CEO on the fleet's existing timer, without a human asking.
func TestRunWakesOnANewOrphan(t *testing.T) {
	dir := t.TempDir()
	reason, err := Run(reapConfig(dir, orphanFleet()))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.HasPrefix(reason, "orphan:") {
		t.Fatalf("reason = %q, want prefix orphan:", reason)
	}
	if !strings.Contains(reason, "1 orphan_process") {
		t.Errorf("reason = %q, want the orphan count", reason)
	}

	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Kind != "orphan" {
		t.Fatalf("records = %+v, want one orphan wake", records)
	}
	record, err := reap.ReadRecord(dir)
	if err != nil {
		t.Fatalf("the sweep was not persisted for the digest: %v", err)
	}
	if len(record.Findings) != 1 {
		t.Fatalf("persisted findings = %+v, want the one orphan", record.Findings)
	}
}

// TestSweepOrphansDoesNotRewakeOnTheSameOrphan: a leak the CEO already saw and
// left alone must not re-wake it every cycle, or supervision becomes noise.
func TestSweepOrphansDoesNotRewakeOnTheSameOrphan(t *testing.T) {
	dir := t.TempDir()
	cfg := reapConfig(dir, orphanFleet())
	if reason := sweepOrphans(context.Background(), cfg); !strings.HasPrefix(reason, "orphan:") {
		t.Fatalf("first sweep = %q, want an orphan wake", reason)
	}

	// Age the record past ReapEvery so the sweep genuinely runs again rather
	// than simply being skipped as not yet due.
	record, err := reap.ReadRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	record.Time = time.Now().UTC().Add(-2 * time.Hour)
	if err := reap.WriteRecord(dir, record); err != nil {
		t.Fatal(err)
	}

	if reason := sweepOrphans(context.Background(), cfg); reason != "" {
		t.Fatalf("second sweep = %q, want no rewake for an unchanged orphan set", reason)
	}
	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %+v, want the single original orphan wake", records)
	}

	// A new orphan appearing beside the old one wakes immediately.
	grown := orphanFleet()
	grown.Processes = append(grown.Processes, reap.Process{PID: 31033, ParentPID: 400, Name: "claude.exe", CommandLine: "claude --dangerously-skip-permissions", Start: time.Date(2026, 9, 5, 7, 3, 0, 0, time.UTC)})
	aged, err := reap.ReadRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	aged.Time = time.Now().UTC().Add(-2 * time.Hour)
	if err := reap.WriteRecord(dir, aged); err != nil {
		t.Fatal(err)
	}
	if reason := sweepOrphans(context.Background(), reapConfig(dir, grown)); !strings.Contains(reason, "2 orphan_process") {
		t.Fatalf("third sweep = %q, want a wake naming both orphans", reason)
	}
}

// TestSweepOrphansWakesOnlyForARunningFindingNotYetReported replays
// 2026-10-07: one held claude.exe the CEO had already been told about, while
// retired tasks' status logs came and went and a sweep failed in between,
// woke the CEO every few minutes with nothing new. Only a running finding it
// has not been told about may wake it.
func TestSweepOrphansWakesOnlyForARunningFindingNotYetReported(t *testing.T) {
	dir := t.TempDir()
	sweep := func(inv reap.Inventory) string {
		if record, err := reap.ReadRecord(dir); err == nil {
			record.Time = time.Now().UTC().Add(-2 * time.Hour)
			if err := reap.WriteRecord(dir, record); err != nil {
				t.Fatal(err)
			}
		}
		return sweepOrphans(context.Background(), reapConfig(dir, inv))
	}
	withStatus := func(ids ...string) reap.Inventory {
		inv := orphanFleet()
		inv.OrphanStatusIDs = ids
		return inv
	}
	second := orphanFleet()
	second.Processes = append(second.Processes, reap.Process{PID: 31033, ParentPID: 400, Name: "claude.exe", CommandLine: "claude --dangerously-skip-permissions", Start: time.Date(2026, 9, 5, 7, 3, 0, 0, time.UTC)})

	if reason := sweep(orphanFleet()); !strings.HasPrefix(reason, "orphan:") {
		t.Fatalf("first sweep = %q, want the held process reported once", reason)
	}
	quiet := []struct {
		name string
		inv  reap.Inventory
	}{
		{"a retired task's status log appears", withStatus("cg-retired")},
		{"another appears beside it", withStatus("cg-retired", "cg-retired-2")},
		{"both are archived", orphanFleet()},
		{"a new one appears", withStatus("cg-retired-3")},
	}
	for _, step := range quiet {
		if reason := sweep(step.inv); reason != "" {
			t.Errorf("%s: sweep = %q, want no wake while the only running finding was already reported", step.name, reason)
		}
	}
	cfg := baseConfig(dir)
	cfg.ReapEvery = time.Hour
	cfg.Reap = &reap.Service{Home: home.Home{State: dir}, Inventory: failingInventory{}}
	if record, err := reap.ReadRecord(dir); err == nil {
		record.Time = time.Now().UTC().Add(-2 * time.Hour)
		_ = reap.WriteRecord(dir, record)
	}
	if reason := sweepOrphans(context.Background(), cfg); reason != "" {
		t.Fatalf("failed sweep = %q, want no wake", reason)
	}
	if reason := sweep(orphanFleet()); reason != "" {
		t.Errorf("sweep after a failed one = %q, want no wake for the process reported before the failure", reason)
	}
	if reason := sweep(second); !strings.Contains(reason, "2 orphan_process") {
		t.Errorf("new process sweep = %q, want a wake naming both", reason)
	}
	if reason := sweep(orphanFleet()); reason != "" {
		t.Errorf("sweep after the new process ended = %q, want no wake for a finding that went away", reason)
	}

	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Errorf("orphan wakes = %d (%+v), want 2: the first report and the new process", len(records), records)
	}
}

// shortLivedCodex is a machine with one codex.exe nothing ties to the fleet,
// as the sweep saw them on 2026-10-09: the same program started by the same
// parent, each time as a new process.
func shortLivedCodex(run int) reap.Inventory {
	start := time.Date(2026, 10, 9, 14, 0, 0, 0, time.UTC)
	return reap.Inventory{Processes: []reap.Process{
		{PID: 700, ParentPID: 1, Name: "node.exe", CommandLine: "node.exe", Start: start},
		{PID: 5832 + run, ParentPID: 700, Name: "codex.exe", CommandLine: `C:\Users\op\AppData\Roaming\npm\node_modules\@openai\codex\vendor\codex.exe app-server`, Start: start.Add(time.Duration(run+1) * 20 * time.Minute)},
	}}
}

// passTime moves the audit record, and everything it remembers telling the
// CEO, back by a duration, as though that long had passed since.
func passTime(t *testing.T, dir string, by time.Duration) {
	t.Helper()
	data, err := os.ReadFile(reap.RecordPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	earlier := func(value any) string {
		at, err := time.Parse(time.RFC3339Nano, value.(string))
		if err != nil {
			t.Fatal(err)
		}
		return at.Add(-by).Format(time.RFC3339Nano)
	}
	record["time"] = earlier(record["time"])
	if told, ok := record["told"].(map[string]any); ok {
		for key, seen := range told {
			told[key] = earlier(seen)
		}
	}
	if data, err = json.Marshal(record); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reap.RecordPath(dir), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSweepOrphansWakesOnceForShortLivedHarnessesOfOneShape replays
// 2026-10-09: a codex.exe that was never the fleet's came and went all day,
// each one a new pid, and every sweep that caught one woke the CEO. Ten of
// them are one finding, raised once.
func TestSweepOrphansWakesOnceForShortLivedHarnessesOfOneShape(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	sweep := func(inv reap.Inventory) string {
		passTime(t, dir, 20*time.Minute)
		cfg := reapConfig(dir, inv)
		cfg.ReapEvery = 10 * time.Minute
		return sweepOrphans(context.Background(), cfg)
	}

	// Act
	for run := range 10 {
		reason := sweep(shortLivedCodex(run))
		if run == 0 && !strings.HasPrefix(reason, "orphan:") {
			t.Fatalf("first sweep = %q, want the harness reported once", reason)
		}
		if run > 0 && reason != "" {
			t.Errorf("sweep %d = %q, want no wake for another process of the shape already reported", run+1, reason)
		}
		if reason := sweep(reap.Inventory{}); reason != "" {
			t.Errorf("sweep after process %d ended = %q, want no wake", run+1, reason)
		}
	}

	// Assert
	records, err := wake.Pending(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Errorf("orphan wakes = %d (%+v), want 1 for ten processes of one shape", len(records), records)
	}
}

// TestSweepOrphansRemembersWhatItToldForADay: a finding the CEO was told about
// stays told while it is away, and is forgotten only when a day passes without
// a sweep seeing it.
func TestSweepOrphansRemembersWhatItToldForADay(t *testing.T) {
	// Arrange
	dir := t.TempDir()
	sweep := func(inv reap.Inventory, after time.Duration) string {
		passTime(t, dir, after)
		return sweepOrphans(context.Background(), reapConfig(dir, inv))
	}
	if reason := sweep(orphanFleet(), 0); !strings.HasPrefix(reason, "orphan:") {
		t.Fatalf("first sweep = %q, want the orphan reported", reason)
	}

	// Act and assert
	if reason := sweep(reap.Inventory{}, 2*time.Hour); reason != "" {
		t.Fatalf("sweep with the orphan away = %q, want no wake", reason)
	}
	if reason := sweep(orphanFleet(), 20*time.Hour); reason != "" {
		t.Errorf("sweep with the orphan back within a day = %q, want no wake for what was already told", reason)
	}
	if reason := sweep(reap.Inventory{}, 2*time.Hour); reason != "" {
		t.Fatalf("sweep with the orphan away again = %q, want no wake", reason)
	}
	if reason := sweep(orphanFleet(), 25*time.Hour); !strings.HasPrefix(reason, "orphan:") {
		t.Errorf("sweep with the orphan back after more than a day = %q, want it reported again", reason)
	}
}

// TestSweepOrphansRecordsAFailedSweep: an audit that could not read the fleet
// must be recorded as a failure, never as a clean fleet.
func TestSweepOrphansRecordsAFailedSweep(t *testing.T) {
	dir := t.TempDir()
	cfg := baseConfig(dir)
	cfg.ReapEvery = time.Hour
	cfg.Reap = &reap.Service{Home: home.Home{State: dir}, Inventory: failingInventory{}}

	if reason := sweepOrphans(context.Background(), cfg); reason != "" {
		t.Fatalf("a failed sweep returned %q, want no wake", reason)
	}
	record, err := reap.ReadRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	if record.Error == "" {
		t.Fatal("the failure was not recorded, so the digest would read the fleet as clean")
	}
}

type failingInventory struct{}

func (failingInventory) Collect(context.Context) (reap.Inventory, []string, error) {
	return reap.Inventory{}, nil, errors.New("herdr is down")
}
