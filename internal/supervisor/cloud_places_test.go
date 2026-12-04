package supervisor

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/cloudplace"
	"github.com/fpresta0607/code-goblins/internal/fleetlink"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
	"github.com/fpresta0607/code-goblins/internal/home"
)

const (
	cloudPullsPath  = "repos/owner/demo/pulls?state=all&sort=updated&direction=desc&per_page=100"
	cloudChecksPath = "repos/owner/demo/commits/head-one/check-runs?per_page=100"
	cloudStatusPath = "repos/owner/demo/commits/head-one/status"
)

var cloudNow = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

// cloudForge answers GitHub's paths from bodies, a path it has none for with
// a 500, and counts every request.
type cloudForge struct {
	mu       sync.Mutex
	bodies   map[string]string
	requests int
	isFailed bool
}

func (f *cloudForge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	f.mu.Lock()
	f.requests++
	body, isKnown := f.bodies[path]
	isFailed := f.isFailed
	f.mu.Unlock()
	if isFailed || !isKnown {
		githubtest.Refuse(w, http.StatusInternalServerError, "no answer for "+path)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func (f *cloudForge) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

func (f *cloudForge) set(path, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bodies[path] = body
}

// cloudPulls is the repository's pull request listing holding one pull
// request marked for task at head.
func cloudPulls(task, head string) string {
	return `[{"html_url":"https://github.com/owner/demo/pull/7","body":"<!-- goblins-task ` + task + ` -->","state":"open","merged_at":null,"head":{"repo":{"full_name":"owner/demo"},"ref":"claude/work","sha":"` + head + `"}}]`
}

// cloudProvider is a place's provider that says status and records each stop.
type cloudProvider struct {
	status     cloudplace.Status
	statusErr  error
	stopErr    error
	stopped    []string
	statusSeen int
}

func (p *cloudProvider) Status(_ context.Context, _ cloudplace.Record) (cloudplace.Status, error) {
	p.statusSeen++
	return p.status, p.statusErr
}

func (p *cloudProvider) Stop(_ context.Context, record cloudplace.Record) error {
	p.stopped = append(p.stopped, record.Task)
	return p.stopErr
}

func cloudRecord(task, place, recordState string, started time.Time) cloudplace.Record {
	return cloudplace.Record{Task: task, Place: place, Run: "run-1", Repository: "owner/demo", Started: started, Moved: started, LimitMinutes: 180, State: recordState}
}

// cloudService is a supervisor that watches cloud places through a fake
// GitHub with no pull requests, and the providers named by place.
func cloudService(t *testing.T, providers map[string]cloudplace.Provider, records ...cloudplace.Record) (*Service, home.Home, *cloudForge) {
	t.Helper()
	service, h := fleetService(t)
	forge := &cloudForge{bodies: map[string]string{cloudPullsPath: "[]"}}
	service.Options.CloudPlaces = &CloudPlaces{GitHub: githubtest.Client(forge), Providers: providers}
	for _, record := range records {
		if err := cloudplace.Save(h.State, record); err != nil {
			t.Fatal(err)
		}
	}
	return service, h, forge
}

func cloudWakes(t *testing.T, h home.Home) []string {
	t.Helper()
	var details []string
	for _, record := range fleetWakeRecords(t, h, "cloud-place") {
		details = append(details, record.Detail)
	}
	return details
}

func savedCloudRecord(t *testing.T, h home.Home, task string) cloudplace.Record {
	t.Helper()
	records, err := cloudplace.Records(h.State)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range records {
		if record.Task == task {
			return record
		}
	}
	t.Fatalf("no record of %s", task)
	return cloudplace.Record{}
}

func TestCloudPlaceMarkedPullRequestAtANewHeadWakesOnceAndMovesTheRecord(t *testing.T) {
	// Arrange
	service, h, forge := cloudService(t, nil, cloudRecord("cg-cloud-a", fleetlink.ClaudeCloud, cloudplace.StateWorking, cloudNow.Add(-10*time.Minute)))
	forge.set(cloudPullsPath, cloudPulls("cg-cloud-a", "head-one"))
	forge.set(cloudChecksPath, `{"check_runs":[]}`)
	forge.set(cloudStatusPath, `{"state":"success"}`)

	// Act
	firstErr := service.checkFleet(context.Background(), cloudNow)
	secondErr := service.checkFleet(context.Background(), cloudNow.Add(2*time.Minute))

	// Assert
	if firstErr != nil || secondErr != nil {
		t.Fatalf("passes failed: %v, %v", firstErr, secondErr)
	}
	wakes := cloudWakes(t, h)
	if len(wakes) != 1 || !strings.Contains(wakes[0], "https://github.com/owner/demo/pull/7") {
		t.Fatalf("wakes %q, want one naming the pull request", wakes)
	}
	if record := savedCloudRecord(t, h, "cg-cloud-a"); record.State != cloudplace.StatePullRequest || record.Head != "head-one" {
		t.Fatalf("record %+v, want pull-request at head-one", record)
	}
}

func TestCloudPlaceAPassWithinTwoMinutesOfTheLastReadsNothing(t *testing.T) {
	// Arrange
	service, _, forge := cloudService(t, nil, cloudRecord("cg-cloud-a", fleetlink.ClaudeCloud, cloudplace.StateWorking, cloudNow.Add(-10*time.Minute)))
	if err := service.checkFleet(context.Background(), cloudNow); err != nil {
		t.Fatal(err)
	}
	afterFirst := forge.count()

	// Act
	err := service.checkFleet(context.Background(), cloudNow.Add(cloudWatchEvery-time.Second))
	afterEarly := forge.count()
	laterErr := service.checkFleet(context.Background(), cloudNow.Add(cloudWatchEvery))

	// Assert
	if err != nil || laterErr != nil {
		t.Fatalf("passes failed: %v, %v", err, laterErr)
	}
	if afterFirst == 0 || afterEarly != afterFirst {
		t.Fatalf("requests %d after the first pass and %d after an early one, want some and no more", afterFirst, afterEarly)
	}
	if forge.count() <= afterEarly {
		t.Fatal("a pass 2 minutes after the last read nothing")
	}
}

func TestCloudPlaceNoRecordsReadNothing(t *testing.T) {
	// Arrange
	service, h, forge := cloudService(t, nil)

	// Act
	err := service.checkFleet(context.Background(), cloudNow)

	// Assert
	if err != nil || forge.count() != 0 || len(cloudWakes(t, h)) != 0 {
		t.Fatalf("err %v, %d requests, wakes %q, want none", err, forge.count(), cloudWakes(t, h))
	}
}

func TestCloudPlaceAQueuedRunnerPastTheStallWakesOnce(t *testing.T) {
	// Arrange
	provider := &cloudProvider{status: cloudplace.Status{State: cloudplace.StatusQueued}}
	providers := map[string]cloudplace.Provider{fleetlink.GitHubRunner: provider}
	service, h, _ := cloudService(t, providers, cloudRecord("cg-cloud-r", fleetlink.GitHubRunner, cloudplace.StateStarting, cloudNow.Add(-50*time.Minute)))

	// Act
	firstErr := service.checkFleet(context.Background(), cloudNow)
	secondErr := service.checkFleet(context.Background(), cloudNow.Add(2*time.Minute))

	// Assert
	if firstErr != nil || secondErr != nil {
		t.Fatalf("passes failed: %v, %v", firstErr, secondErr)
	}
	wakes := cloudWakes(t, h)
	if len(wakes) != 1 || !strings.Contains(wakes[0], "still queued") {
		t.Fatalf("wakes %q, want one stall", wakes)
	}
	if len(provider.stopped) != 0 {
		t.Fatalf("a stall stopped %q", provider.stopped)
	}
}

func TestCloudPlaceStallMinutesComeFromTheHomesFleetSettings(t *testing.T) {
	// Arrange
	provider := &cloudProvider{status: cloudplace.Status{State: cloudplace.StatusQueued}}
	service, h, _ := cloudService(t, map[string]cloudplace.Provider{fleetlink.GitHubRunner: provider}, cloudRecord("cg-cloud-r", fleetlink.GitHubRunner, cloudplace.StateStarting, cloudNow.Add(-15*time.Minute)))
	writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"cloud_places":{"stall_minutes":10}}`)

	// Act
	err := service.checkFleet(context.Background(), cloudNow)

	// Assert
	if wakes := cloudWakes(t, h); err != nil || len(wakes) != 1 {
		t.Fatalf("err %v, wakes %q, want one stall after 10 minutes", err, wakes)
	}
}

func TestCloudPlaceAnUnreadableFleetSettingsFileIsReportedAndTheDefaultStallHolds(t *testing.T) {
	// Arrange
	provider := &cloudProvider{status: cloudplace.Status{State: cloudplace.StatusQueued}}
	service, h, _ := cloudService(t, map[string]cloudplace.Provider{fleetlink.GitHubRunner: provider}, cloudRecord("cg-cloud-r", fleetlink.GitHubRunner, cloudplace.StateStarting, cloudNow.Add(-50*time.Minute)))
	writeFile(t, filepath.Join(h.Root, "config", "fleet.json"), `{"cloud_places":{"stall_minutes":0}}`)

	// Act
	err := service.checkFleet(context.Background(), cloudNow)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "cloud_places: stall_minutes") {
		t.Fatalf("err %v, want one naming cloud_places: stall_minutes", err)
	}
	if wakes := cloudWakes(t, h); len(wakes) != 1 {
		t.Fatalf("wakes %q, want one stall at the default 45 minutes", wakes)
	}
}

func TestCloudPlaceAWorkingTaskPastItsLimitIsStoppedOnceAndWakesOnce(t *testing.T) {
	// Arrange
	provider := &cloudProvider{status: cloudplace.Status{State: cloudplace.StatusRunning}}
	providers := map[string]cloudplace.Provider{fleetlink.GitHubRunner: provider}
	service, h, _ := cloudService(t, providers, cloudRecord("cg-cloud-r", fleetlink.GitHubRunner, cloudplace.StateWorking, cloudNow.Add(-181*time.Minute)))

	// Act
	firstErr := service.checkFleet(context.Background(), cloudNow)
	secondErr := service.checkFleet(context.Background(), cloudNow.Add(2*time.Minute))

	// Assert
	if firstErr != nil || secondErr != nil {
		t.Fatalf("passes failed: %v, %v", firstErr, secondErr)
	}
	if len(provider.stopped) != 1 || provider.stopped[0] != "cg-cloud-r" {
		t.Fatalf("stopped %q, want cg-cloud-r once", provider.stopped)
	}
	if record := savedCloudRecord(t, h, "cg-cloud-r"); record.State != cloudplace.StateStopped {
		t.Fatalf("record state %q, want stopped", record.State)
	}
	if wakes := cloudWakes(t, h); len(wakes) != 1 || !strings.Contains(wakes[0], "limit") {
		t.Fatalf("wakes %q, want one limit wake", wakes)
	}
}

func TestCloudPlaceAFailedStopStillStopsTheRecordAndSaysSoInTheWake(t *testing.T) {
	// Arrange
	provider := &cloudProvider{status: cloudplace.Status{State: cloudplace.StatusRunning}, stopErr: errors.New("gh run cancel refused")}
	providers := map[string]cloudplace.Provider{fleetlink.GitHubRunner: provider}
	service, h, _ := cloudService(t, providers, cloudRecord("cg-cloud-r", fleetlink.GitHubRunner, cloudplace.StateWorking, cloudNow.Add(-181*time.Minute)))

	// Act
	err := service.checkFleet(context.Background(), cloudNow)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "gh run cancel refused") {
		t.Fatalf("err %v, want the stop's failure", err)
	}
	if record := savedCloudRecord(t, h, "cg-cloud-r"); record.State != cloudplace.StateStopped {
		t.Fatalf("record state %q, want stopped", record.State)
	}
	if wakes := cloudWakes(t, h); len(wakes) != 1 || !strings.Contains(wakes[0], "; its stop failed: gh run cancel refused") {
		t.Fatalf("wakes %q, want one saying its stop failed", wakes)
	}
}

// A place with no provider yet cannot be told to stop, so a task there past
// its limit wakes the CEO once saying so and is still watched, its pull
// request and its end still seen, rather than recorded as stopped while it
// runs on.
func TestCloudPlaceAPlaceWithNoProviderIsWatchedOnPastItsLimitAndSaysItCannotStopIt(t *testing.T) {
	// Arrange
	service, h, forge := cloudService(t, nil,
		cloudRecord("cg-cloud-a", fleetlink.ClaudeCloud, cloudplace.StateWorking, cloudNow.Add(-10*time.Minute)),
		cloudRecord("cg-cloud-b", fleetlink.ClaudeCloud, cloudplace.StateWorking, cloudNow.Add(-181*time.Minute)))
	forge.set(cloudPullsPath, cloudPulls("cg-cloud-a", "head-one"))
	forge.set(cloudChecksPath, `{"check_runs":[]}`)
	forge.set(cloudStatusPath, `{"state":"success"}`)

	// Act
	err := service.checkFleet(context.Background(), cloudNow)
	again := service.checkFleet(context.Background(), cloudNow.Add(cloudWatchEvery))

	// Assert
	if err != nil || again != nil {
		t.Fatal(err, again)
	}
	if record := savedCloudRecord(t, h, "cg-cloud-a"); record.State != cloudplace.StatePullRequest {
		t.Fatalf("a's state %q, want pull-request", record.State)
	}
	if record := savedCloudRecord(t, h, "cg-cloud-b"); record.State != cloudplace.StateWorking {
		t.Fatalf("b's state %q, want still working and watched", record.State)
	}
	wakes := cloudWakes(t, h)
	if len(wakes) != 2 || !strings.Contains(strings.Join(wakes, " "), "cannot be stopped from this PC") {
		t.Fatalf("wakes %q, want a pull request wake and one limit wake saying b cannot be stopped", wakes)
	}
}

// A wake that cannot be raised leaves the task's record as it was, so the
// next pass sees the same change and raises it then, never losing it.
func TestCloudPlaceAWakeThatCannotBeRaisedIsRaisedOnTheNextPass(t *testing.T) {
	// Arrange
	service, h, forge := cloudService(t, nil,
		cloudRecord("cg-cloud-a", fleetlink.ClaudeCloud, cloudplace.StateWorking, cloudNow.Add(-10*time.Minute)))
	forge.set(cloudPullsPath, cloudPulls("cg-cloud-a", "head-one"))
	forge.set(cloudChecksPath, `{"check_runs":[]}`)
	forge.set(cloudStatusPath, `{"state":"success"}`)
	queue := filepath.Join(h.State, ".wake-queue")
	_ = os.Rename(queue, queue+".kept")
	if err := os.Mkdir(queue, 0o755); err != nil {
		t.Fatal(err)
	}

	// Act
	blocked := service.checkFleet(context.Background(), cloudNow)
	held := savedCloudRecord(t, h, "cg-cloud-a")
	if err := os.Remove(queue); err != nil {
		t.Fatal(err)
	}
	_ = os.Rename(queue+".kept", queue)
	err := service.checkFleet(context.Background(), cloudNow.Add(cloudWatchEvery))

	// Assert
	if blocked == nil || held.State != cloudplace.StateWorking {
		t.Fatalf("blocked pass: error %v, record %q; want an error and the record still working", blocked, held.State)
	}
	if err != nil {
		t.Fatal(err)
	}
	if record := savedCloudRecord(t, h, "cg-cloud-a"); record.State != cloudplace.StatePullRequest {
		t.Fatalf("a's state %q, want pull-request once its wake was raised", record.State)
	}
	if wakes := cloudWakes(t, h); len(wakes) != 1 {
		t.Fatalf("wakes %q, want the pull request wake raised once", wakes)
	}
}

func TestCloudPlaceAReadThatFailsRaisesNothingAndLeavesTheRecordAlone(t *testing.T) {
	for _, test := range []struct {
		name string
		fail func(*cloudForge, *cloudProvider)
	}{
		{"GitHub fails", func(forge *cloudForge, _ *cloudProvider) { forge.isFailed = true }},
		{"the provider fails", func(_ *cloudForge, provider *cloudProvider) { provider.statusErr = errors.New("status unreadable") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange: past its limit, so a failed read taken for no news would stop it
			provider := &cloudProvider{status: cloudplace.Status{State: cloudplace.StatusRunning}}
			record := cloudRecord("cg-cloud-r", fleetlink.GitHubRunner, cloudplace.StateWorking, cloudNow.Add(-181*time.Minute))
			service, h, forge := cloudService(t, map[string]cloudplace.Provider{fleetlink.GitHubRunner: provider}, record)
			test.fail(forge, provider)
			before := savedCloudRecord(t, h, "cg-cloud-r")

			// Act
			firstErr := service.checkFleet(context.Background(), cloudNow)
			secondErr := service.checkFleet(context.Background(), cloudNow.Add(2*time.Minute))
			thirdErr := service.checkFleet(context.Background(), cloudNow.Add(4*time.Minute))

			// Assert
			if firstErr != nil || secondErr != nil {
				t.Fatalf("a read failing under %d passes was reported: %v, %v", failingPasses, firstErr, secondErr)
			}
			if thirdErr == nil {
				t.Fatalf("a read failing %d passes in a row was not reported", failingPasses)
			}
			if after := savedCloudRecord(t, h, "cg-cloud-r"); after != before {
				t.Fatalf("record %+v, want it unchanged from %+v", after, before)
			}
			if wakes := cloudWakes(t, h); len(wakes) != 0 || len(provider.stopped) != 0 {
				t.Fatalf("wakes %q, stops %q, want none", wakes, provider.stopped)
			}
		})
	}
}

func TestCloudPlaceNothingIsWatchedWithoutCloudPlaces(t *testing.T) {
	// Arrange
	service, h := fleetService(t)
	if err := cloudplace.Save(h.State, cloudRecord("cg-cloud-a", fleetlink.ClaudeCloud, cloudplace.StateWorking, cloudNow.Add(-181*time.Minute))); err != nil {
		t.Fatal(err)
	}

	// Act
	err := service.checkFleet(context.Background(), cloudNow)

	// Assert
	if _, statErr := os.Stat(fleetWakesPath(h.State)); err != nil || !os.IsNotExist(statErr) {
		t.Fatalf("err %v, stat %v, want no pass and no fleet wakes file", err, statErr)
	}
}
