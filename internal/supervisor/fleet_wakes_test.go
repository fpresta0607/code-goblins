package supervisor

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/githubtest"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/janitor"
	"github.com/fpresta0607/code-goblins/internal/nativehook"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/tickets"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// memoryReadings stands in for the memory meter: each reading is the next
// pair of available memory and available commit, in gigabytes.
type memoryReadings struct {
	readings [][2]float64
}

func (m *memoryReadings) read() (Memory, error) {
	next := m.readings[0]
	m.readings = m.readings[1:]
	return Memory{Available: uint64(next[0] * gigabyte), CommitAvailable: uint64(next[1] * gigabyte), Total: 32 * gigabyte}, nil
}

func fleetService(t *testing.T) (*Service, home.Home) {
	t.Helper()
	handler, h := orderBoard(t)
	return handler.Service, h
}

// fleetWakeRecords returns the queued wakes of kind.
func fleetWakeRecords(t *testing.T, h home.Home, kind string) []wake.Record {
	t.Helper()
	records, err := wake.Pending(h.State)
	if err != nil {
		t.Fatal(err)
	}
	var matching []wake.Record
	for _, record := range records {
		if record.Kind == kind {
			matching = append(matching, record)
		}
	}
	return matching
}

// readMemory takes one reading per value at a minute apart and returns the
// memory wakes raised meanwhile.
func readMemory(t *testing.T, s *Service, h home.Home, meter *memoryReadings, now *time.Time, pairs ...[2]float64) int {
	t.Helper()
	before := len(fleetWakeRecords(t, h, "memory"))
	meter.readings = append(meter.readings, pairs...)
	for range pairs {
		*now = now.Add(time.Minute)
		if err := s.checkFleet(context.Background(), *now); err != nil {
			t.Fatal(err)
		}
	}
	return len(fleetWakeRecords(t, h, "memory")) - before
}

// The disk wake names the largest bucket, the gate's home among them, so the
// CEO goes to what holds the most: on one machine the gate's home held 55 GB
// while the wake listed the home's buckets alone.
func TestDiskWakeNamesTheLargestBucketTheGatesHomeAmongThem(t *testing.T) {
	cases := []struct {
		name   string
		record janitor.Record
		want   []string
	}{
		{
			name: "the gate's home is largest",
			record: janitor.Record{
				Buckets: janitor.Buckets{Caches: map[string]int64{"go-build": 3 * gigabyte, "uv": gigabyte}, State: gigabyte},
				Gate:    &janitor.GateHome{Folders: []string{"G1", "G2"}, Bytes: 55 * gigabyte},
			},
			want: []string{"The gate's home at G1 and G2 holds 55.0 GB.", "The largest bucket is the gate's home, at 55.0 GB."},
		},
		{
			name:   "a cache is largest",
			record: janitor.Record{Buckets: janitor.Buckets{Caches: map[string]int64{"go-build": 52 * gigabyte, "uv": gigabyte}, Worktrees: map[string]int64{"g1": 2 * gigabyte}}},
			want:   []string{"The largest bucket is caches\\go-build, at 52.0 GB."},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			h := home.Home{State: t.TempDir()}
			now := time.Date(2026, 11, 12, 6, 0, 0, 0, time.UTC)
			c.record.Time = now.Add(-time.Hour)
			if err := janitor.WriteRecord(h.State, c.record); err != nil {
				t.Fatal(err)
			}

			// Act
			detail := diskLowDetail(h, diskWithFree(9*gigabyte), now)

			// Assert
			for _, want := range c.want {
				if !strings.Contains(detail, want) {
					t.Errorf("disk wake %q lacks %q", detail, want)
				}
			}
		})
	}
}

// disk_low wakes the CEO once when free disk falls under the mark, and again
// only after a reading back at or above the floor and a fall under the mark,
// never twice within the gap.
func TestDiskLowWakesOnceUnderTheMarkAndAgainOnlyAfterTheFloor(t *testing.T) {
	// Arrange
	s, h := fleetService(t)
	var free []float64
	s.Options.Dispatch = &Dispatch{
		Memory: func() (Memory, error) {
			return Memory{Available: 2 * gigabyte, CommitAvailable: 2 * gigabyte, Total: 32 * gigabyte}, nil
		},
		Disk: func() (Disk, error) {
			next := free[0]
			free = free[1:]
			return diskWithFree(uint64(next * gigabyte)), nil
		},
	}
	now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	read := func(readings ...float64) int {
		before := len(fleetWakeRecords(t, h, "disk"))
		free = append(free, readings...)
		for range readings {
			now = now.Add(time.Minute)
			if err := s.checkFleet(context.Background(), now); err != nil {
				t.Fatal(err)
			}
		}
		return len(fleetWakeRecords(t, h, "disk")) - before
	}

	// Act and Assert
	if woke := read(12); woke != 0 {
		t.Fatalf("free disk under the floor but over the mark woke %d times, want none", woke)
	}
	if woke := read(9); woke != 1 {
		t.Fatalf("free disk under the mark woke %d times, want one", woke)
	}
	detail := fleetWakeRecords(t, h, "disk")[0].Detail
	for _, want := range []string{"disk_low:", "9.0 GB, under the 10 GB mark", "under the 15 GB floor"} {
		if !strings.Contains(detail, want) {
			t.Errorf("disk wake %q lacks %q", detail, want)
		}
	}
	now = now.Add(diskWakeGap)
	if woke := read(8, 12, 9); woke != 0 {
		t.Fatalf("staying under the floor woke %d times, want none", woke)
	}
	now = now.Add(diskWakeGap)
	if woke := read(16, 9); woke != 1 {
		t.Fatalf("back at the floor and under the mark again woke %d times, want one", woke)
	}
}

// memory_ready wakes once memory and commit both read at or above the 5 GB
// mark on two readings in a row while a task waits in the queue, then not
// again until a reading falls under the 4 GB floor and crosses back.
func TestMemoryReadyWakesOnceAndAgainOnlyAfterFallingUnderTheFloor(t *testing.T) {
	s, h := fleetService(t)
	meter := &memoryReadings{}
	s.Options.Dispatch = &Dispatch{Memory: meter.read}
	queueBriefedTask(t, h, "- **next-task** - Ship it (repo: code-goblins)", plainBrief)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	over := [2]float64{6.25, 7.15}

	if woke := readMemory(t, s, h, meter, &now, over); woke != 0 {
		t.Fatalf("one reading over the mark woke %d times, want none", woke)
	}
	if woke := readMemory(t, s, h, meter, &now, over); woke != 1 {
		t.Fatalf("the second reading in a row over the mark woke %d times, want one", woke)
	}
	records := fleetWakeRecords(t, h, "memory")
	for _, want := range []string{"memory_ready:", "6.2 GB of memory and 7.1 GB of commit", "next: dispatch the next queued task, next-task"} {
		if !strings.Contains(records[0].Detail, want) {
			t.Errorf("memory wake %q lacks %q", records[0].Detail, want)
		}
	}
	if strings.Contains(records[0].Detail, "floor") {
		t.Errorf("memory wake %q names a floor though no heavy line was read", records[0].Detail)
	}
	if woke := readMemory(t, s, h, meter, &now, [2]float64{4.5, 7}, over, over, over, [2]float64{7, 4.2}, over, over); woke != 0 {
		t.Fatalf("crossing back without falling under the floor woke %d times, want none", woke)
	}
	now = now.Add(memoryWakeGap)
	if woke := readMemory(t, s, h, meter, &now, [2]float64{3.8, 7}, over, over); woke != 1 {
		t.Fatalf("falling under the floor and crossing back woke %d times, want one", woke)
	}
}

// Both readings must reach the mark: a machine with memory to spare and its
// commit nearly spent starts nothing, and nor does one short of memory.
func TestMemoryReadyNeedsMemoryAndCommitBoth(t *testing.T) {
	s, h := fleetService(t)
	meter := &memoryReadings{}
	s.Options.Dispatch = &Dispatch{Memory: meter.read}
	queueBriefedTask(t, h, "- **next-task** - Ship it (repo: code-goblins)", plainBrief)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	if woke := readMemory(t, s, h, meter, &now, [2]float64{16, 4.9}, [2]float64{16, 4.9}, [2]float64{4.9, 16}, [2]float64{4.9, 16}); woke != 0 {
		t.Fatalf("readings short of commit or of memory woke %d times, want none", woke)
	}
}

// Memory coming back matters only to work waiting on it: with nothing queued
// and nobody waiting it wakes nobody, and a goblin that reported waiting on
// memory is named in the wake.
func TestMemoryReadyWakesOnlyForWorkWaitingOnIt(t *testing.T) {
	s, h := fleetService(t)
	meter := &memoryReadings{}
	s.Options.Dispatch = &Dispatch{Memory: meter.read}
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	over := [2]float64{8, 8}

	if woke := readMemory(t, s, h, meter, &now, over, over, over); woke != 0 {
		t.Fatalf("memory ready with nothing waiting woke %d times, want none", woke)
	}
	meta := state.TaskMeta{ID: "cg-heavy", Project: `C:\dev\code-goblins`, Harness: "codex", Backend: "native", SpawnGen: "s1"}
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendStatus(h.State, "cg-heavy", "waiting on memory: the full test suite needs 5 GB"); err != nil {
		t.Fatal(err)
	}
	if woke := readMemory(t, s, h, meter, &now, over); woke != 1 {
		t.Fatalf("memory ready with a goblin waiting on it woke %d times, want one", woke)
	}
	if detail := fleetWakeRecords(t, h, "memory")[0].Detail; !strings.Contains(detail, "next: tell cg-heavy that the memory its heavy work waits on is free") {
		t.Fatalf("memory wake %q does not tell the CEO to release cg-heavy", detail)
	}
}

// A queued task the scheduler is starting could start no more, though goblins
// spawn writes its task record only once its worktree exists, so memory_ready
// names the work after it. On 2026-10-19 the wake named root-pocketpiggies-161
// as the next task to dispatch while the scheduler's start of it was under
// way, and the hold the CEO put on its row seconds later read as one the
// scheduler ignored (#1182).
func TestMemoryReadyLeavesOutTheTaskBeingStarted(t *testing.T) {
	// Arrange
	spawner := &spawnRecorder{release: make(chan struct{})}
	handler, h := startBoard(t, 8*gigabyte, spawner)
	s := handler.Service
	writeFile(t, filepath.Join(h.Data, "backlog.md"), "## Queued\n- **next-task** - Ship it (repo: code-goblins)\n- **second-task** - Ship that (repo: code-goblins)\n")
	writeFile(t, filepath.Join(h.Data, "next-task", "brief.md"), plainBrief)
	writeFile(t, filepath.Join(h.Data, "second-task", "brief.md"), strings.ReplaceAll(plainBrief, "next-task", "second-task"))
	defer func() {
		close(spawner.release)
		awaitDispatch(t, s, spawner, 1)
	}()
	now := time.Date(2026, 10, 19, 2, 0, 0, 0, time.UTC)

	// Act: the first reading over the mark starts next-task, whose spawn is
	// still under way at the second, which wakes the CEO.
	for range 2 {
		now = now.Add(time.Minute)
		if err := s.checkFleet(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}

	// Assert
	records := fleetWakeRecords(t, h, "memory")
	if len(records) != 1 || strings.Contains(records[0].Detail, "next-task") || !strings.HasSuffix(records[0].Detail, "next: dispatch the next queued task, second-task") {
		t.Fatalf("memory wakes=%+v, want one naming second-task and not next-task, which is starting", records)
	}
}

// fakeForge answers git the way a checkout would, and GitHub's API
// (ServeHTTP) the way GitHub would, for one repository, github.com/o/r, and
// the one goblin worktree in it, from canned output the test changes between
// polls, and counts that repository's pull request listings. Any other
// checkout's origin is a repository of its own, with no pull requests or
// runs, and any other worktree has no branch, as the fixture home's own task
// has. origin's HEAD names main unless noOriginHead says the repository has
// none, and then originBranches are the branches its origin has. runListDirs
// holds the checkouts whose push runs were listed. noOrigin says the
// repository has no origin remote, refusal is how GitHub refuses to read it,
// timesOut makes every read of it run out of time, and githubCalls counts
// what GitHub was asked of it. viewer is the account the token is of, o by
// default. runListTimeouts is how many more listings of the repository's
// push runs time out, as they did under the fleet's load, and
// refusesHeadRuns makes GitHub fail every listing of one head's runs.
type fakeForge struct {
	mu              sync.Mutex
	repo            string
	worktree        string
	pulls           string
	runs            string
	jobs            string
	branch          string
	noOrigin        bool
	noOriginHead    bool
	originBranches  []string
	refusal         forgeRefusal
	timesOut        bool
	githubCalls     int
	listCalls       int
	runListDirs     []string
	runListTimeouts int
	refusesHeadRuns bool
	viewer          string
	// checkouts are the other checkouts whose origin was read, by the
	// repository each names.
	checkouts map[string]string
	// reflog is what git reflog prints in the goblin's worktree: every branch
	// it had checked out, newest first.
	reflog string
	// once is GitHub's answer to the read of the tests that failed once,
	// onceFailure GitHub's message when it fails that read, and onceCalls how
	// often it was asked.
	once        string
	onceFailure string
	onceCalls   int
	// attemptJobs are the jobs of a run's attempts, by attempt, where they
	// differ from jobs, the jobs of its latest attempt.
	attemptJobs map[int]string
	// pullDetails are pull requests as GitHub's REST API gives one, by
	// number, where a test gives one, "refuse" for one GitHub fails to
	// read, and pullDetailReads how often each was read.
	pullDetails     map[string]string
	pullDetailReads map[string]int
}

// forgeRefusal is how the forge's GitHub refuses a read: with status and
// its message.
type forgeRefusal struct {
	status  int
	message string
}

func (f *fakeForge) Run(_ context.Context, req execx.Request) (execx.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	command := req.Name + " " + strings.Join(req.Args, " ")
	inRepo := strings.EqualFold(filepath.Clean(req.Dir), filepath.Clean(f.repo))
	switch {
	case strings.HasPrefix(command, "git config --get remote.origin.url"):
		if inRepo && f.noOrigin {
			return execx.Result{ExitCode: 1}, nil
		}
		return execx.Result{Stdout: []byte("https://github.com/" + f.repositoryOf(req.Dir) + ".git\n")}, nil
	case strings.HasPrefix(command, "git rev-parse --show-toplevel"):
		return execx.Result{Stdout: []byte(req.Dir + "\n")}, nil
	case strings.HasPrefix(command, "git branch --show-current"):
		if !strings.EqualFold(filepath.Clean(req.Dir), filepath.Clean(f.worktree)) {
			return execx.Result{Stdout: []byte("\n")}, nil
		}
		return execx.Result{Stdout: []byte(f.branch + "\n")}, nil
	case strings.HasPrefix(command, "git reflog"):
		if !strings.EqualFold(filepath.Clean(req.Dir), filepath.Clean(f.worktree)) {
			return execx.Result{}, nil
		}
		return execx.Result{Stdout: []byte(f.reflog)}, nil
	case strings.HasPrefix(command, "git symbolic-ref"):
		if inRepo && f.noOriginHead {
			return execx.Result{ExitCode: 1, Stderr: []byte("fatal: ref refs/remotes/origin/HEAD is not a symbolic ref")}, nil
		}
		return execx.Result{Stdout: []byte("origin/main\n")}, nil
	case strings.HasPrefix(command, "git rev-parse --verify --quiet refs/remotes/origin/"):
		if !slices.Contains(f.originBranches, strings.TrimPrefix(req.Args[len(req.Args)-1], "refs/remotes/origin/")) {
			return execx.Result{ExitCode: 1}, nil
		}
		return execx.Result{Stdout: []byte("4e8bd9e536\n")}, nil
	}
	return execx.Result{ExitCode: 1, Stderr: []byte("unexpected " + command)}, nil
}

// repositoryOf is the GitHub repository dir's origin names: o/r for the
// forge's repository and its worktrees, and one of its own for any other
// checkout.
func (f *fakeForge) repositoryOf(dir string) string {
	if within, err := filepath.Rel(f.repo, dir); err == nil && !filepath.IsAbs(within) && within != ".." && !strings.HasPrefix(within, ".."+string(filepath.Separator)) {
		return "o/r"
	}
	for repository, checkout := range f.checkouts {
		if fsx.SamePath(checkout, dir) {
			return repository
		}
	}
	if f.checkouts == nil {
		f.checkouts = map[string]string{}
	}
	repository := fmt.Sprintf("o/checkout-%d", len(f.checkouts)+1)
	f.checkouts[repository] = filepath.Clean(dir)
	return repository
}

// namedRepository matches the repository a GraphQL query names in itself.
var namedRepository = regexp.MustCompile(`repository\(owner:"([^"]+)",name:"([^"]+)"\)`)

// requestedRepository is the owner/name repository a request to GitHub's API
// reads, as its GraphQL variables, its GraphQL query or its REST path names
// it, and empty for one that names none, such as the account's.
func requestedRepository(path, query string, variables map[string]any) string {
	if owner, isNamed := variables["owner"].(string); isNamed {
		name, _ := variables["name"].(string)
		return owner + "/" + name
	}
	if found := namedRepository.FindStringSubmatch(query); found != nil {
		return found[1] + "/" + found[2]
	}
	if parts := strings.SplitN(path, "/", 4); len(parts) >= 3 && parts[0] == "repos" {
		return parts[1] + "/" + parts[2]
	}
	return ""
}

// actionsRun matches the path of one workflow run, and of its jobs.
var actionsRun = regexp.MustCompile(`^repos/[^/]+/[^/]+/actions/runs/[0-9]+(/jobs)?$`)

var pullRequestPath = regexp.MustCompile(`^repos/[^/]+/[^/]+/pulls/[0-9]+$`)

// attemptJobs matches the path of the jobs of one attempt of a workflow run.
var attemptJobs = regexp.MustCompile(`^repos/[^/]+/[^/]+/actions/runs/[0-9]+/attempts/([0-9]+)/jobs$`)

// ServeHTTP answers what the CI poll asks of GitHub's API the way GitHub
// would, from the forge's canned output: for o/r and for every repository no
// other checkout's origin named, such as the one of a run a paused goblin
// waits on. Another checkout's repository has no pull requests or runs.
func (f *fakeForge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/")
	var query string
	var variables map[string]any
	if path == "graphql" {
		var err error
		if query, variables, err = githubtest.Query(r); err != nil {
			githubtest.Refuse(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	elsewhere, isElsewhere := f.checkouts[requestedRepository(path, query, variables)]
	if !isElsewhere {
		f.githubCalls++
		if f.timesOut {
			githubtest.TimeOut(w)
			return
		}
		if f.refusal.status != 0 {
			githubtest.Refuse(w, f.refusal.status, f.refusal.message)
			return
		}
	}
	// answer writes canned, gh-shaped output as GitHub's API gives it, or
	// refuses the read as GitHub fails one when the output cannot be read.
	answer := func(convert func([]byte) (any, error), canned string) {
		converted, err := convert([]byte(canned))
		if err != nil {
			githubtest.Refuse(w, http.StatusInternalServerError, err.Error())
			return
		}
		githubtest.Write(w, http.StatusOK, converted)
	}
	switch {
	case strings.Contains(query, "annotations("):
		// The read of the tests that failed once: what a test gave the
		// forge, or one workflow check with no warning for the commit and
		// for each run the forge knows.
		f.onceCalls++
		if f.onceFailure != "" {
			githubtest.Refuse(w, http.StatusBadGateway, f.onceFailure)
			return
		}
		if f.once != "" {
			_, _ = w.Write([]byte(f.once))
			return
		}
		suites := []string{onceSuite(0)}
		for _, id := range regexp.MustCompile(`"databaseId":([0-9]+)`).FindAllStringSubmatch(f.runs+f.jobs, -1) {
			run, _ := strconv.ParseInt(id[1], 10, 64)
			suites = append(suites, onceSuite(run))
		}
		_, _ = w.Write([]byte(onceAnswer(suites...)))
	case strings.Contains(query, "pullRequests("):
		pulls := "[]"
		if !isElsewhere {
			f.listCalls++
			pulls = f.pulls
		}
		answer(func(pulls []byte) (any, error) {
			// A listing of null is an answer without the pull requests.
			if strings.TrimSpace(string(pulls)) == "null" {
				return map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequests": nil}}}, nil
			}
			nodes, err := githubtest.PullRequestNodes(pulls)
			return map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequests": map[string]any{"nodes": nodes}}}}, err
		}, pulls)
	case strings.Contains(query, "compare("):
		answer(func(pulls []byte) (any, error) {
			var listed []struct {
				Number     int    `json:"number"`
				HeadRefOid string `json:"headRefOid"`
			}
			if err := json.Unmarshal(pulls, &listed); err != nil {
				return nil, err
			}
			comparisons := map[string]prComparison{}
			for _, pull := range listed {
				comparison := prComparison{BehindBy: new(int)}
				comparison.HeadTarget.Oid, comparison.BaseTarget.Oid = pull.HeadRefOid, "base"
				comparisons[fmt.Sprintf("pr%d", pull.Number)] = comparison
			}
			return map[string]any{"data": map[string]any{"repository": map[string]any{"ref": comparisons}}}, nil
		}, f.pulls)
	case pullRequestPath.MatchString(path) && f.pullDetails[path[strings.LastIndex(path, "/")+1:]] != "":
		number := path[strings.LastIndex(path, "/")+1:]
		if f.pullDetailReads == nil {
			f.pullDetailReads = map[string]int{}
		}
		f.pullDetailReads[number]++
		if f.pullDetails[number] == "refuse" {
			githubtest.Refuse(w, http.StatusBadGateway, "Server Error")
			return
		}
		_, _ = w.Write([]byte(f.pullDetails[number]))
	case path == "user":
		// The account the token is of owns the repository the fixtures'
		// pull requests are in, github.com/o/r, unless a test names another.
		githubtest.Write(w, http.StatusOK, map[string]string{"login": cmp.Or(f.viewer, "o")})
	case actionsRun.MatchString(path) && strings.HasSuffix(path, "/jobs"):
		_, _ = w.Write([]byte(f.jobs))
	case attemptJobs.MatchString(path):
		attempt, _ := strconv.Atoi(attemptJobs.FindStringSubmatch(path)[1])
		_, _ = w.Write([]byte(cmp.Or(f.attemptJobs[attempt], f.jobs)))
	case actionsRun.MatchString(path):
		// A run a paused goblin waits on is the forge's jobs output, the run
		// as gh run view printed it.
		answer(func(run []byte) (any, error) {
			var viewed map[string]any
			err := json.Unmarshal(run, &viewed)
			return githubtest.WorkflowRun(viewed), err
		}, f.jobs)
	case strings.HasSuffix(path, "/actions/runs"):
		runs := "[]"
		if isElsewhere {
			f.runListDirs = append(f.runListDirs, elsewhere)
		} else {
			f.runListDirs = append(f.runListDirs, filepath.Clean(f.repo))
			if f.runListTimeouts > 0 {
				f.runListTimeouts--
				githubtest.TimeOut(w)
				return
			}
			if f.refusesHeadRuns && r.URL.Query().Has("head_sha") {
				githubtest.Refuse(w, http.StatusBadGateway, "Bad Gateway")
				return
			}
			runs = f.runs
		}
		answer(func(runs []byte) (any, error) { return githubtest.WorkflowRuns(runs) }, runs)
	default:
		githubtest.Refuse(w, http.StatusNotFound, "Not Found")
	}
}

// forgeFor is a fake forge for goblin id working in project.
func forgeFor(project, id string) *fakeForge {
	return &fakeForge{repo: project, worktree: filepath.Join(project, ".worktrees", "gb-"+id)}
}

// liveGoblin writes a live task record for id working in project.
func liveGoblin(t *testing.T, h home.Home, id, project string) {
	t.Helper()
	meta := state.TaskMeta{ID: id, Project: project, Worktree: filepath.Join(project, ".worktrees", "gb-"+id), Harness: "claude", Backend: "native", SpawnGen: "s1"}
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
}

const pendingChecks = `[{"number":209,"url":"https://github.com/o/r/pull/209","headRefName":"feat/wakes","headRefOid":"3d7072f8aa","statusCheckRollup":[
{"__typename":"CheckRun","name":"test","status":"IN_PROGRESS","conclusion":"","startedAt":"2026-09-30T12:00:00Z","completedAt":"0001-01-01T00:00:00Z"},
{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-09-30T12:03:00Z"}]}]`

const passedChecks = `[{"number":209,"url":"https://github.com/o/r/pull/209","headRefName":"feat/wakes","headRefOid":"3d7072f8aa","statusCheckRollup":[
{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-09-30T12:09:00Z"},
{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-09-30T12:03:00Z"},
{"__typename":"StatusContext","context":"GitGuardian Security Checks","state":"SUCCESS"}]}]`

const failedRerun = `[{"number":209,"url":"https://github.com/o/r/pull/209","headRefName":"feat/wakes","headRefOid":"3d7072f8aa","statusCheckRollup":[
{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"FAILURE","completedAt":"2026-09-30T12:30:00Z"},
{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-09-30T12:03:00Z"},
{"__typename":"StatusContext","context":"GitGuardian Security Checks","state":"SUCCESS"}]}]`

// pollForge runs one CI poll ciPollEvery after the last and returns the ci
// wakes raised by it.
func pollForge(t *testing.T, s *Service, h home.Home, now *time.Time) []wake.Record {
	t.Helper()
	before := len(fleetWakeRecords(t, h, "ci"))
	*now = now.Add(ciPollEvery)
	if err := s.checkFleet(context.Background(), *now); err != nil {
		t.Fatal(err)
	}
	return fleetWakeRecords(t, h, "ci")[before:]
}

// ci_finished wakes once when every check on a live goblin's open pull
// request has concluded: never while one still runs, never twice for the
// same result, and again when a rerun finishes with a new one, naming the
// checks that failed.
func TestCIFinishedWakesOncePerCompletionOfAGoblinsPullRequest(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", pendingChecks
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	if woke := pollForge(t, s, h, &now); len(woke) != 0 {
		t.Fatalf("a check still running woke the CEO: %+v", woke)
	}
	forge.pulls = passedChecks
	passed := pollForge(t, s, h, &now)
	if len(passed) != 1 || passed[0].Key != "cg-wakes" {
		t.Fatalf("checks all finished = %+v, want one wake keyed by the goblin", passed)
	}
	for _, want := range []string{"ci_finished:", "PR #209 (feat/wakes)", "all 3 passed", "next:", "merge"} {
		if !strings.Contains(passed[0].Detail, want) {
			t.Errorf("wake %q lacks %q", passed[0].Detail, want)
		}
	}
	if again := pollForge(t, s, h, &now); len(again) != 0 {
		t.Fatalf("the same result woke the CEO again: %+v", again)
	}
	forge.pulls = failedRerun
	if held := pollForge(t, s, h, &now); len(held) != 0 {
		t.Fatalf("a second completion within the gap woke the CEO at once: %+v", held)
	}
	failed := pollForge(t, s, h, &now)
	if len(failed) != 1 || !strings.Contains(failed[0].Detail, "1 of 3 failed (test)") || !strings.Contains(failed[0].Detail, "goblins send cg-wakes") {
		t.Fatalf("a rerun that failed, once the gap passed = %+v, want one wake naming the failed check", failed)
	}
}

func TestCIFinishedReportsIncompleteCheckRollupAndThenTheCompleteResult(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs = "feat/wakes", "[]"
	complete := rollupWith("3d7072f8aa", "MERGEABLE", testPassed)
	forge.pulls = strings.Replace(complete, `"number":209,`, `"number":209,"isCheckRollupIncomplete":true,`, 1)
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	unreadable := pollForge(t, s, h, &now)
	if len(unreadable) != 1 || !strings.Contains(unreadable[0].Detail, "PR #209") || !strings.Contains(unreadable[0].Detail, "check rollup is incomplete") || strings.Contains(unreadable[0].Detail, "all 1 passed") {
		t.Fatalf("incomplete checks = %+v, want one wake identifying the incomplete PR", unreadable)
	}
	if again := pollForge(t, s, h, &now); len(again) != 0 {
		t.Fatalf("the same incomplete rollup woke the CEO again: %+v", again)
	}
	forge.pulls = complete
	now = now.Add(ciWakeGap)
	finished := pollForge(t, s, h, &now)
	if len(finished) != 1 || !strings.Contains(finished[0].Detail, "all 1 passed") {
		t.Fatalf("complete checks = %+v, want a fresh completion wake", finished)
	}
}

// A draft's run is cancelled once the pull request is marked ready, and the
// ready run on the same head passes every job, but the cancelled jobs stay in
// the head's rollup: on 3 Dec 2026 ci_finished said #3268 had 7 of 34 failed,
// every one from cancelled draft run 47049064540, while run 47049071771
// passed them all. ci_finished judges each check by its newest pull_request
// run, as the merge gate does (#2228), and only while the head branch is this
// pull request's alone: a branch another pull request also has keeps every
// run judged.
func TestCIFinishedJudgesEachCheckByItsNewestRun(t *testing.T) {
	check := func(name string, run int, conclusion string) string {
		return fmt.Sprintf(`{"__typename":"CheckRun","name":%q,"workflowName":"go","workflowId":7,"workflowRunId":%d,"event":"pull_request","branch":"feat/wakes","status":"COMPLETED","conclusion":%q,"completedAt":"2026-12-03T05:0%d:00Z"}`, name, run, conclusion, run%10)
	}
	rollup := func(associated string) string {
		return strings.Replace(rollupWith("a881b89aaa", "MERGEABLE", check("test", 47049064540, "CANCELLED"), check("lint", 47049064540, "CANCELLED"), check("test", 47049071771, "SUCCESS"), check("lint", 47049071771, "SUCCESS")), `"number":209,`, `"number":209,"associatedPullRequests":`+associated+`,`, 1)
	}
	for _, test := range []struct {
		name, associated, want string
	}{
		{"the head branch is this pull request's alone", "[209]", "all 2 passed"},
		{"another pull request has the head branch too", "[209,301]", "2 of 4 failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, h := fleetService(t)
			project := t.TempDir()
			liveGoblin(t, h, "cg-wakes", project)
			forge := forgeFor(project, "cg-wakes")
			forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", rollup(test.associated)
			s.Options.CI = forge
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 12, 3, 5, 0, 0, 0, time.UTC)

			woke := pollForge(t, s, h, &now)

			if len(woke) != 1 || !strings.Contains(woke[0].Detail, test.want) {
				t.Fatalf("ci_finished = %+v, want one wake saying %q", woke, test.want)
			}
		})
	}
}

// A CI run that concluded failure while every job it created passed never
// created the rest, as no-mistakes run 42671310647 did in the GitHub Actions
// outage of 2026-11-09, when ci_finished said "all 12 passed; next: ... merge
// it" (#2229). ci_finished says the run did not create every job, with no
// merge suggestion, and the card shows it failed; a run that concluded
// success still reads all passed.
func TestCIFinishedSaysARunThatDidNotCreateEveryJobIsNotGreen(t *testing.T) {
	job := func(name, suite string) string {
		return fmt.Sprintf(`{"__typename":"CheckRun","name":%q,"workflowName":"CI","workflowId":5,"workflowRunId":42671310647,"event":"pull_request","branch":"feat/wakes","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-11-09T18:29:00Z","suiteStatus":"COMPLETED","suiteConclusion":%q,"workflowRunUrl":"https://github.com/o/r/actions/runs/42671310647"}`, name, suite)
	}
	for _, test := range []struct {
		suite, want, card string
	}{
		{"FAILURE", "CI run CI did not create every job: it concluded failure", "failed"},
		{"CANCELLED", "CI run CI did not create every job: it concluded cancelled", "failed"},
		{"SUCCESS", "all 2 passed", "passed"},
	} {
		t.Run(test.suite, func(t *testing.T) {
			s, h := fleetService(t)
			project := t.TempDir()
			liveGoblin(t, h, "cg-wakes", project)
			if err := state.AppendStatus(h.State, "cg-wakes", "done: PR https://github.com/o/r/pull/209"); err != nil {
				t.Fatal(err)
			}
			forge := forgeFor(project, "cg-wakes")
			forge.branch, forge.runs = "feat/wakes", "[]"
			forge.pulls = strings.Replace(rollupWith("d6e1d19caa", "MERGEABLE", job("lint", test.suite), job("test (ubuntu-latest)", test.suite)), `"number":209,`, `"number":209,"associatedPullRequests":[209],`, 1)
			s.Options.CI = forge
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 11, 9, 18, 29, 0, 0, time.UTC)

			woke := pollForge(t, s, h, &now)
			card := cardChecks(t, s, "cg-wakes", now.Add(ciPollEvery))

			if len(woke) != 1 || !strings.Contains(woke[0].Detail, test.want) || test.card == "failed" && strings.Contains(woke[0].Detail, "merge it") {
				t.Fatalf("ci_finished = %+v, want one wake saying %q", woke, test.want)
			}
			if card["state"] != test.card {
				t.Fatalf("card = %v, want %s", card, test.card)
			}
		})
	}
}

// rollupWith is pull request 209 at head with mergeable and checks.
func rollupWith(head, mergeable string, checks ...string) string {
	return `[{"number":209,"url":"https://github.com/o/r/pull/209","headRefName":"feat/wakes","headRefOid":"` + head + `","mergeable":"` + mergeable + `","statusCheckRollup":[` + strings.Join(checks, ",") + `]}]`
}

const (
	scanPassedRun   = `{"__typename":"CheckRun","name":"GitGuardian Security Checks","workflowName":"","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-10-07T03:47:00Z"}`
	goTestQueued    = `{"__typename":"CheckRun","name":"test","workflowName":"go","status":"QUEUED","conclusion":""}`
	goTestPassed    = `{"__typename":"CheckRun","name":"test","workflowName":"go","status":"COMPLETED","conclusion":"SUCCESS","completedAt":"2026-10-07T04:01:00Z"}`
	goTestFailed    = `{"__typename":"CheckRun","name":"test","workflowName":"go","status":"COMPLETED","conclusion":"FAILURE","completedAt":"2026-10-07T04:01:00Z"}`
	pullRequestFlow = "name: go\non:\n  push:\n    branches: [main]\n  pull_request:\n"
)

// runsWorkflows gives project a workflow GitHub runs on its pull requests.
func runsWorkflows(t *testing.T, project string) {
	t.Helper()
	dir := filepath.Join(project, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.yml"), []byte(pullRequestFlow), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Wake 5901 on 2026-10-07 said PR #416 "finished its checks: all 1 passed"
// when GitGuardian alone had reported and the repository's own workflows had
// not. ci_finished waits for the pull request's workflows.
func TestCIFinishedWaitsForThePullRequestsWorkflows(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	runsWorkflows(t, project)
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs = "feat/wakes", "[]"
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 10, 7, 3, 48, 0, 0, time.UTC)

	for _, step := range []struct {
		name   string
		checks []string
	}{
		{"GitGuardian alone has reported", []string{scanPassedRun}},
		{"the workflow is queued", []string{scanPassedRun, goTestQueued}},
	} {
		forge.pulls = rollupWith("ed99ac3f00", "MERGEABLE", step.checks...)
		if woke := pollForge(t, s, h, &now); len(woke) != 0 {
			t.Fatalf("%s: woke the CEO: %+v", step.name, woke)
		}
	}
	forge.pulls = rollupWith("ed99ac3f00", "MERGEABLE", scanPassedRun, goTestPassed)
	finished := pollForge(t, s, h, &now)
	if len(finished) != 1 || !strings.Contains(finished[0].Detail, "all 2 passed") {
		t.Fatalf("the workflow finished = %+v, want one wake counting both checks", finished)
	}
}

// A deploy the host rate limited never built the head (#1194), so
// ci_finished counts it as not run, never as failed, and names it rather than
// hiding it. Any other failed deploy still fails, and a head whose only check
// is a rate-limited deploy is never said to have passed.
func TestCIFinishedCountsARateLimitedDeployAsNotRun(t *testing.T) {
	const said = "the host rate limited the deploy of Vercel, which never built this head and counts as not run"
	for name, test := range map[string]struct {
		checks       []string
		want, refuse string
	}{
		"beside passing checks":       {[]string{scanPassedRun, goTestPassed, deployLimited}, "all 2 passed; " + said, "failed"},
		"beside a real failure":       {[]string{scanPassedRun, goTestFailed, deployLimited}, "1 of 3 failed (test); " + said, "Vercel)"},
		"a deploy failed for another": {[]string{scanPassedRun, goTestPassed, deployFailed}, "1 of 3 failed (Vercel)", "rate limited"},
		"alone":                       {[]string{deployLimited}, "no check ran on it; " + said, "passed"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s, h := fleetService(t)
			project := t.TempDir()
			liveGoblin(t, h, "cg-wakes", project)
			forge := forgeFor(project, "cg-wakes")
			forge.branch, forge.runs = "feat/wakes", "[]"
			forge.pulls = rollupWith("ed99ac3f00", "MERGEABLE", test.checks...)
			s.Options.CI = forge
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 10, 19, 5, 0, 0, 0, time.UTC)

			// Act
			finished := pollForge(t, s, h, &now)

			// Assert
			if len(finished) != 1 || !strings.Contains(finished[0].Detail, test.want) || strings.Contains(finished[0].Detail, test.refuse) {
				t.Fatalf("ci wakes = %+v, want one saying %q and not %q", finished, test.want, test.refuse)
			}
		})
	}
}

// A pull request that conflicts with its base runs none of its workflows, so
// nothing about it ever finishes: the conflict wake says so, once, and no
// ci_finished claims its checks passed.
func TestAConflictingPullRequestSaysItsWorkflowsCannotRun(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	runsWorkflows(t, project)
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs = "feat/wakes", "[]"
	forge.pulls = rollupWith("ed99ac3f00", "CONFLICTING", scanPassedRun)
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 10, 7, 3, 48, 0, 0, time.UTC)

	for poll := 0; poll < 10; poll++ {
		if woke := pollForge(t, s, h, &now); len(woke) != 0 {
			t.Fatalf("poll %d of a conflicting head raised ci wakes: %+v", poll, woke)
		}
	}
	conflicts := fleetWakeRecords(t, h, "pr")
	if len(conflicts) != 1 || !strings.Contains(conflicts[0].Detail, "conflicts with its base") || !strings.Contains(conflicts[0].Detail, "its workflows cannot run") {
		t.Fatalf("conflict wakes = %+v, want one saying its workflows cannot run", conflicts)
	}
}

// A workflow can skip a pull request, by a path filter or a condition, so a
// head no workflow reports for still finishes: after a bounded wait it says
// that no workflow ran, never that all of its checks passed. A run that waits
// for runners has no check runs yet either, so before it says so it looks up
// the head's runs: one that has not started raises no wake, and the card says
// it waits for runners (#3280). A run that finished, or one of another head,
// is no reason to wait, and neither is a waiting run beside a check that
// failed. A run list that cannot be read is read again on the next polls,
// and only after a second grace does the head wake, saying so.
func TestCIFinishedSaysWhenNoWorkflowRanForAHead(t *testing.T) {
	run := func(status, head string) string {
		return `[{"databaseId":47052159590,"workflowName":"go","status":"` + status + `","conclusion":"","headSha":"` + head + `","url":"https://github.com/o/r/actions/runs/47052159590"}]`
	}
	scanFailedRun := strings.Replace(scanPassedRun, `"SUCCESS"`, `"FAILURE"`, 1)
	for _, test := range []struct {
		name, runs, check string
		isUnreadable      bool
		isWaiting         bool
	}{
		{"no run", "[]", scanPassedRun, false, false},
		{"a run that finished", `[{"databaseId":47052159590,"workflowName":"go","status":"completed","conclusion":"cancelled","headSha":"ed99ac3f00","url":"https://github.com/o/r/actions/runs/47052159590"}]`, scanPassedRun, false, false},
		{"another head's queued run", run("queued", "0be1a2c3d4"), scanPassedRun, false, false},
		{"a queued run beside a check that failed", run("queued", "ed99ac3f00"), scanFailedRun, false, false},
		{"a run list that cannot be read", run("queued", "ed99ac3f00"), scanPassedRun, true, false},
		{"a queued run", run("queued", "ed99ac3f00"), scanPassedRun, false, true},
		{"a pending run", run("pending", "ed99ac3f00"), scanPassedRun, false, true},
		{"a waiting run", run("waiting", "ed99ac3f00"), scanPassedRun, false, true},
		{"a requested run", run("requested", "ed99ac3f00"), scanPassedRun, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, h := fleetService(t)
			project := t.TempDir()
			runsWorkflows(t, project)
			liveGoblin(t, h, "cg-wakes", project)
			forge := forgeFor(project, "cg-wakes")
			forge.branch, forge.runs = "feat/wakes", test.runs
			forge.pulls = rollupWith("ed99ac3f00", "MERGEABLE", test.check)
			forge.refusesHeadRuns = test.isUnreadable
			s.Options.CI = forge
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 10, 7, 3, 48, 0, 0, time.UTC)
			first := now.Add(ciPollEvery)

			var woke []wake.Record
			for poll := 0; poll < 20 && len(woke) == 0; poll++ {
				woke = pollForge(t, s, h, &now)
			}
			if test.isWaiting {
				if err := state.AppendStatus(h.State, "cg-wakes", "done: PR https://github.com/o/r/pull/209"); err != nil {
					t.Fatal(err)
				}
				card := cardChecks(t, s, "cg-wakes", now.Add(ciPollEvery))
				if len(woke) != 0 || card["state"] != "waiting" || card["link"] != "https://github.com/o/r/actions/runs/47052159590" {
					t.Fatalf("a head whose only run waits for runners woke %+v with card %v, want no wake and a card waiting on that run", woke, card)
				}
				return
			}
			if len(woke) != 1 || !strings.Contains(woke[0].Detail, "no workflow ran") || strings.Contains(woke[0].Detail, "all 1 passed") {
				t.Fatalf("a head no workflow ran for = %+v, want one wake saying no workflow ran", woke)
			}
			if test.isUnreadable && (!strings.Contains(woke[0].Detail, "workflow runs could not be read") || now.Sub(first) < 2*workflowStartGrace) {
				t.Fatalf("a head whose runs could not be read woke at %s after its first poll with %q, want a wake saying so only after %s", now.Sub(first), woke[0].Detail, 2*workflowStartGrace)
			}
			for poll := 0; poll < 3; poll++ {
				if again := pollForge(t, s, h, &now); len(again) != 0 {
					t.Fatalf("the same head woke again: %+v", again)
				}
			}
		})
	}
}

// A pull request of no live goblin, or on another branch, wakes nobody.
func TestCIFinishedIgnoresPullRequestsNoLiveGoblinOwns(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-other", project)
	forge := forgeFor(project, "cg-other")
	forge.branch, forge.runs, forge.pulls = "feat/something-else", "[]", passedChecks
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	if woke := pollForge(t, s, h, &now); len(woke) != 0 {
		t.Fatalf("another branch's pull request woke the CEO: %+v", woke)
	}
}

// main's push CI going red wakes once per red run, naming the workflow, the
// job that failed and the run; a cancelled run and a green one wake nobody.
func TestCIFinishedWakesWhenMainsPushCIGoesRed(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.pulls, forge.jobs = "feat/wakes", "[]", `{"jobs":[{"name":"test","conclusion":"failure"},{"name":"vet","conclusion":"success"}]}`
	forge.runs = `[{"databaseId":36740825611,"workflowName":"go","status":"completed","conclusion":"failure","headSha":"4e8bd9e536","url":"https://github.com/o/r/actions/runs/36740825611"},
{"databaseId":36716818409,"workflowName":"install","status":"completed","conclusion":"cancelled","headSha":"ef7ec0d57f","url":"https://github.com/o/r/actions/runs/36716818409"},
{"databaseId":36716818403,"workflowName":"go","status":"completed","conclusion":"failure","headSha":"ef7ec0d57f","url":"https://github.com/o/r/actions/runs/36716818403"}]`
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	red := pollForge(t, s, h, &now)
	if len(red) != 1 || red[0].Key != "main:"+filepath.Base(project) {
		t.Fatalf("main red = %+v, want one wake keyed by the repository's main", red)
	}
	for _, want := range []string{"ci_finished:", "main's push CI is red", "workflow go", "job test", "run 36740825611", "next:"} {
		if !strings.Contains(red[0].Detail, want) {
			t.Errorf("wake %q lacks %q", red[0].Detail, want)
		}
	}
	if again := pollForge(t, s, h, &now); len(again) != 0 {
		t.Fatalf("the same red run woke the CEO again: %+v", again)
	}
	forge.runs = `[{"databaseId":36750000000,"workflowName":"go","status":"completed","conclusion":"success","headSha":"5f00000000","url":"https://github.com/o/r/actions/runs/36750000000"}]`
	if green := pollForge(t, s, h, &now); len(green) != 0 {
		t.Fatalf("a green run woke the CEO: %+v", green)
	}
	forge.runs = `[{"databaseId":36760000000,"workflowName":"go","status":"completed","conclusion":"timed_out","headSha":"6f00000000","url":"https://github.com/o/r/actions/runs/36760000000"}]`
	if again := pollForge(t, s, h, &now); len(again) != 1 || !strings.Contains(again[0].Detail, "run 36760000000") {
		t.Fatalf("main red again = %+v, want one wake for the new run", again)
	}
}

// Wakes 5881 and 5882 on 2026-10-07 named the same red run of main,
// 37563097409, once for each of two checkouts of code-goblins that live
// goblins worked in. A red run wakes once, however many checkouts of its
// repository are watched.
func TestARedRunOfMainWakesOnceAcrossCheckoutsOfOneRepository(t *testing.T) {
	// Arrange
	_, h := fleetService(t)
	var watched fleetWakes
	now := time.Date(2026, 10, 7, 2, 55, 0, 0, time.UTC)
	runs := `[{"databaseId":37563097409,"workflowName":"go","status":"completed","conclusion":"failure","headSha":"7c94ef3aaa","url":"https://github.com/o/r/actions/runs/37563097409"}]`

	// Act
	for _, checkout := range []string{t.TempDir(), t.TempDir()} {
		forge := &fakeForge{repo: checkout, runs: runs, jobs: `{"jobs":[{"name":"test","conclusion":"failure"}]}`}
		if _, err := pollMain(context.Background(), forge, githubtest.Client(forge), "o/r", h.State, &watched, checkout, now, nil); err != nil {
			t.Fatal(err)
		}
	}

	// Assert
	if red := fleetWakeRecords(t, h, "ci"); len(red) != 1 {
		t.Fatalf("red run wakes = %+v, want one", red)
	}
}

// Issue 2057: on 2026-10-28 a managed project's deploy run ended its second
// attempt with build-and-push failed, its third attempt was queued, and the
// wake filed its red-main issue saying "no job marked failed", since it read
// the jobs of the run's latest attempt. The wake names the failed jobs of the
// attempt whose failure it read, and points at that attempt's log.
func TestARedRunOfMainNamesTheFailedJobsOfTheAttemptThatFailed(t *testing.T) {
	// Arrange
	_, h := fleetService(t)
	var watched fleetWakes
	checkout := t.TempDir()
	forge := &fakeForge{
		repo:        checkout,
		runs:        `[{"databaseId":38912345678,"workflowName":"deploy","status":"completed","conclusion":"failure","headSha":"9a1b2c3d4e","url":"https://github.com/o/r/actions/runs/38912345678","attempt":2}]`,
		jobs:        `{"jobs":[{"name":"build-and-push","status":"queued","conclusion":null},{"name":"release","status":"queued","conclusion":null}]}`,
		attemptJobs: map[int]string{2: `{"jobs":[{"name":"build-and-push","status":"completed","conclusion":"failure"},{"name":"release","status":"completed","conclusion":"skipped"}]}`},
	}
	var found []string
	record := func(_ string, root tickets.Root) { found = append(found, root.RootKey()) }

	// Act
	if _, err := pollMain(context.Background(), forge, githubtest.Client(forge), "o/r", h.State, &watched, checkout, time.Date(2026, 10, 28, 22, 14, 55, 0, time.UTC), record); err != nil {
		t.Fatal(err)
	}

	// Assert
	red := fleetWakeRecords(t, h, "ci")
	if len(red) != 1 {
		t.Fatalf("red run wakes = %+v, want one", red)
	}
	for _, want := range []string{"workflow deploy, job build-and-push", "gh run view 38912345678 --attempt 2 --log-failed"} {
		if !strings.Contains(red[0].Detail, want) {
			t.Errorf("wake %q lacks %q", red[0].Detail, want)
		}
	}
	if want := "ci:deploy: job build-and-push"; len(found) != 1 || found[0] != want {
		t.Errorf("found %v, want the root %q", found, want)
	}
}

// deployRun is one push run of main's Deploy to Production workflow, as gh
// run list reports it.
func deployRun(id int64, conclusion string) string {
	return fmt.Sprintf(`{"databaseId":%d,"workflowName":"Deploy to Production","status":"completed","conclusion":%q,"headSha":"def9371c45","url":"https://github.com/o/r/actions/runs/%d"}`, id, conclusion, id)
}

// GitHub sometimes answers the newest-first listing of main's push runs with
// an older page. On 2026-10-06 it gave PrecisionDocs-AI's deploy run of
// 2026-03-01 as the newest, and the CEO was told main was red while every
// deploy that day had passed. A listing older than one a poll already read
// says nothing of main as it is now; a newer red run still wakes.
func TestCIFinishedJudgesMainByItsNewestRunNeverAnOlderPage(t *testing.T) {
	// Arrange
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "pd-goblin", project)
	forge := forgeFor(project, "pd-goblin")
	forge.branch, forge.pulls, forge.jobs = "feat/x", "[]", `{"jobs":[{"name":"deploy","conclusion":"failure"}]}`
	forge.runs = "[" + deployRun(37469735276, "success") + "," + deployRun(37462939864, "success") + "]"
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 10, 6, 15, 0, 0, 0, time.UTC)
	if green := pollForge(t, s, h, &now); len(green) != 0 {
		t.Fatalf("a green deploy woke the CEO: %+v", green)
	}

	// Act: GitHub lists a page from March.
	forge.runs = "[" + deployRun(22548630531, "failure") + "," + deployRun(22548000000, "success") + "]"
	stale := pollForge(t, s, h, &now)
	forge.runs = "[" + deployRun(37470000000, "failure") + "," + deployRun(37469735276, "success") + "]"
	red := pollForge(t, s, h, &now)

	// Assert
	if len(stale) != 0 {
		t.Fatalf("a red run older than the newest one read woke the CEO: %+v", stale)
	}
	if len(red) != 1 || !strings.Contains(red[0].Detail, "run 37470000000") {
		t.Fatalf("main red on its newest run = %+v, want one wake for run 37470000000", red)
	}
}

// What a poll read of main outlives the repository's watch: once its last
// goblin is gone the repository leaves the watch, and when a goblin works
// there again a listing older than the newest run read before still wakes
// nobody.
func TestCIFinishedKnowsMainsNewestRunWhenItsRepositoryIsWatchedAgain(t *testing.T) {
	// Arrange
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "pd-goblin", project)
	forge := forgeFor(project, "pd-goblin")
	forge.branch, forge.pulls, forge.jobs = "feat/x", "[]", `{"jobs":[{"name":"deploy","conclusion":"failure"}]}`
	forge.runs = "[" + deployRun(37469735276, "success") + "]"
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 10, 6, 6, 0, 0, 0, time.UTC)
	if green := pollForge(t, s, h, &now); len(green) != 0 {
		t.Fatalf("a green deploy woke the CEO: %+v", green)
	}
	if err := os.Remove(filepath.Join(h.State, "pd-goblin.meta")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(repoWatchFor)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	listed := func() int {
		return len(slices.DeleteFunc(slices.Clone(forge.runListDirs), func(dir string) bool { return dir != filepath.Clean(project) }))
	}
	if listed() != 1 {
		t.Fatalf("main's runs were listed %d times by the time the repository left the watch, want once", listed())
	}
	liveGoblin(t, h, "pd-goblin", project)

	// Act
	forge.runs = "[" + deployRun(22548630531, "failure") + "]"
	stale := pollForge(t, s, h, &now)

	// Assert
	if listed() != 2 {
		t.Fatalf("main's runs were listed %d times, want twice: the repository is watched again", listed())
	}
	if len(stale) != 0 {
		t.Fatalf("an old red run newly seen after the repository was watched again woke the CEO: %+v", stale)
	}
}

// Each workflow is judged by its newest run, whatever order GitHub lists
// them in.
func TestCIFinishedJudgesEachWorkflowByItsNewestRunInAnyOrder(t *testing.T) {
	// Arrange
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "pd-goblin", project)
	forge := forgeFor(project, "pd-goblin")
	forge.branch, forge.pulls, forge.jobs = "feat/x", "[]", `{"jobs":[{"name":"deploy","conclusion":"failure"}]}`
	forge.runs = "[" + deployRun(37462939864, "failure") + "," + deployRun(37469735276, "success") + "]"
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 10, 6, 15, 0, 0, 0, time.UTC)

	// Act
	woke := pollForge(t, s, h, &now)

	// Assert
	if len(woke) != 0 {
		t.Fatalf("a red run listed before its workflow's newer green one woke the CEO: %+v", woke)
	}
}

// GitHub is asked at most every two minutes, however often the fleet is
// read, because its calls come out of the hourly allowance every goblin
// shares.
func TestCIIsPolledAtMostEveryTwoMinutes(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", pendingChecks
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	for range 5 {
		now = now.Add(fleetWatchEvery)
		if err := s.checkFleet(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}
	if forge.listCalls != 3 {
		t.Fatalf("five readings a minute apart listed pull requests %d times, want 3", forge.listCalls)
	}
}

// A reading that lands a moment short of two minutes after a poll still
// polls, so the ticker's jitter cannot stretch the cadence to three minutes,
// and one a minute after a poll never does.
func TestCIIsPolledAgainAMomentShortOfTwoMinutes(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", pendingChecks
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	polled := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	for _, reading := range []struct {
		after time.Duration
		want  int
	}{{0, 1}, {60 * time.Second, 1}, {119 * time.Second, 2}} {
		if err := s.checkFleet(context.Background(), polled.Add(reading.after)); err != nil {
			t.Fatal(err)
		}
		if forge.listCalls != reading.want {
			t.Fatalf("after the reading %s past a poll, pull requests were listed %d times, want %d", reading.after, forge.listCalls, reading.want)
		}
	}
}

const redGoRun = `[{"databaseId":36740825611,"workflowName":"go","status":"completed","conclusion":"failure","headSha":"4e8bd9e536","url":"https://github.com/o/r/actions/runs/36740825611"}]`

// Each red workflow is its own result: a push that turns two workflows red
// on main raises two wakes in one poll, each naming its own workflow and run.
func TestCIFinishedWakesOncePerRedWorkflowOfOnePush(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.pulls, forge.jobs = "feat/wakes", "[]", `{"jobs":[{"name":"test","conclusion":"failure"}]}`
	forge.runs = `[{"databaseId":36740825612,"workflowName":"install","status":"completed","conclusion":"failure","headSha":"4e8bd9e536","url":"https://github.com/o/r/actions/runs/36740825612"},
{"databaseId":36740825611,"workflowName":"go","status":"completed","conclusion":"failure","headSha":"4e8bd9e536","url":"https://github.com/o/r/actions/runs/36740825611"}]`
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	red := pollForge(t, s, h, &now)

	if len(red) != 2 {
		t.Fatalf("two workflows red on main = %+v, want two wakes", red)
	}
	for i, want := range []string{"workflow install, job test, run 36740825612", "workflow go, job test, run 36740825611"} {
		if !strings.Contains(red[i].Detail, want) {
			t.Errorf("wake %q lacks %q", red[i].Detail, want)
		}
	}
}

// A repository whose origin has no HEAD is read by the branch its origin
// does have: one whose default branch is master wakes for master's red run.
func TestCIFinishedFindsMasterWhenOriginHasNoHead(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.pulls, forge.runs, forge.jobs = "feat/wakes", "[]", redGoRun, `{"jobs":[{"name":"test","conclusion":"failure"}]}`
	forge.noOriginHead, forge.originBranches = true, []string{"master"}
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	red := pollForge(t, s, h, &now)

	if len(red) != 1 || !strings.Contains(red[0].Detail, "master's push CI is red") {
		t.Fatalf("master red = %+v, want one wake for master", red)
	}
}

// A repository whose default branch cannot be found is never read as main:
// the poll says so, naming it, asks GitHub nothing about its runs and still
// polls the other repositories.
func TestCIFinishedReportsARepositoryWithNoDefaultBranch(t *testing.T) {
	s, h := fleetService(t)
	project, other := t.TempDir(), t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	liveGoblin(t, h, "cg-other", other)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.pulls, forge.runs, forge.jobs = "feat/wakes", "[]", redGoRun, `{"jobs":[{"name":"test","conclusion":"failure"}]}`
	forge.noOriginHead = true
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	err := s.checkFleet(context.Background(), now)

	if err == nil || !strings.Contains(err.Error(), "the default branch of "+project+" cannot be found") {
		t.Fatalf("poll error = %v, want one naming %s and its missing default branch", err, project)
	}
	if woke := fleetWakeRecords(t, h, "ci"); len(woke) != 0 {
		t.Fatalf("a repository with no default branch woke the CEO: %+v", woke)
	}
	if slices.Contains(forge.runListDirs, filepath.Clean(project)) {
		t.Fatalf("push runs were listed for %s, whose default branch is unknown", project)
	}
	if !slices.Contains(forge.runListDirs, filepath.Clean(other)) {
		t.Fatalf("push runs were listed in %v, want %s polled too", forge.runListDirs, other)
	}
}

// A pull request a live goblin still owns keeps its reported checks however
// long it stays open, so its one result never wakes the CEO a second time.
func TestCIFinishedNeverRepeatsForAPullRequestOpenForWeeks(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", passedChecks
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	for range 16 {
		now = now.Add(24 * time.Hour)
		if err := s.checkFleet(context.Background(), now); err != nil {
			t.Fatal(err)
		}
	}

	if woke := fleetWakeRecords(t, h, "ci"); len(woke) != 1 {
		t.Fatalf("one result on a pull request open for sixteen days woke %d times, want one: %+v", len(woke), woke)
	}
}

// What state/fleet-wakes.json remembers of a pull request, its reported
// checks and when it last woke the CEO, is dropped once no live goblin has
// owned it open for ciRecordFor, so the record does not grow for ever.
func TestFleetWakesForgetAPullRequestNoLongerWatched(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.runs, forge.pulls = "feat/wakes", "[]", passedChecks
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	if woke := pollForge(t, s, h, &now); len(woke) != 1 {
		t.Fatalf("checks all finished = %+v, want one wake", woke)
	}
	forge.pulls = "[]"

	now = now.Add(ciRecordFor)
	if err := s.checkFleet(context.Background(), now); err != nil {
		t.Fatal(err)
	}

	remembered, err := readFleetWakes(h.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(remembered.Checks) != 0 || len(remembered.Woke) != 0 {
		t.Fatalf("a pull request closed for a week is still remembered: checks %v, woke %v", remembered.Checks, remembered.Woke)
	}
}

// unreadableForge is a service whose one goblin works in a repository gh
// cannot read, the forge that says why, and the repository.
func unreadableForge(t *testing.T) (*Service, home.Home, *fakeForge, string) {
	t.Helper()
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.pulls, forge.runs = "feat/wakes", "[]", "[]"
	forge.refusal = forgeRefusal{http.StatusUnauthorized, "Bad credentials"}
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	return s, h, forge, project
}

// A repository with no origin remote is a supported setup, not a fault:
// GitHub is asked nothing about it, and it raises no error and no wake.
func TestCIUnreadableIgnoresARepositoryWithNoOrigin(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.pulls, forge.runs, forge.jobs = "feat/wakes", passedChecks, redGoRun, `{"jobs":[{"name":"test","conclusion":"failure"}]}`
	forge.noOrigin = true
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)

	err := s.checkFleet(context.Background(), time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC))

	if err != nil {
		t.Fatalf("a repository with no origin returned %v, want no error", err)
	}
	if forge.githubCalls != 0 {
		t.Fatalf("GitHub was asked %d times of a repository with no origin, want none", forge.githubCalls)
	}
	if woke := fleetWakeRecords(t, h, "ci"); len(woke) != 0 {
		t.Fatalf("a repository with no origin woke the CEO: %+v", woke)
	}
}

// A repository gh cannot read keeps its named error at every reading,
// polling or not, and wakes the CEO once, when the same failure was met on
// three polls in a row, however long it then lasts.
func TestCIUnreadableWakesOnceForAFailureMetOnThreePolls(t *testing.T) {
	s, h, _, project := unreadableForge(t)
	polled := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)

	for _, reading := range []struct {
		after time.Duration
		woke  int
	}{{0, 0}, {time.Minute, 0}, {2 * time.Minute, 0}, {3 * time.Minute, 0}, {4 * time.Minute, 1}, {6 * time.Minute, 1}, {8 * time.Minute, 1}} {
		err := s.checkFleet(context.Background(), polled.Add(reading.after))
		if err == nil || !strings.Contains(err.Error(), "list the push runs of "+project) || !strings.Contains(err.Error(), "Bad credentials") {
			t.Fatalf("the reading at %s returned %v, want the named error of %s", reading.after, err, project)
		}
		woke := fleetWakeRecords(t, h, "ci")
		if len(woke) != reading.woke {
			t.Fatalf("by the reading at %s the CEO was woken %d times, want %d: %+v", reading.after, len(woke), reading.woke, woke)
		}
	}
	woke := fleetWakeRecords(t, h, "ci")[0]
	if woke.Key != "repo:"+filepath.Base(project) || !strings.HasPrefix(woke.Detail, "ci_unreadable: ") || !strings.Contains(woke.Detail, project) || !strings.Contains(woke.Detail, "next:") {
		t.Fatalf("wake = %+v, want one keyed by the repository, starting ci_unreadable and naming it and the next step", woke)
	}
}

// A different failure wakes again once it too was met on three polls, a
// failure that clears wakes nobody and leaves no record in
// state/fleet-wakes.json, and the same failure coming back wakes again.
func TestCIUnreadableWakesAgainForAChangedOrReturningFailure(t *testing.T) {
	s, h, forge, project := unreadableForge(t)
	signedOut, notFound := forge.refusal, forgeRefusal{http.StatusNotFound, "Not Found"}
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	poll := func() (int, error) {
		t.Helper()
		now = now.Add(3 * time.Minute)
		err := s.checkFleet(context.Background(), now)
		return len(fleetWakeRecords(t, h, "ci")), err
	}
	for _, step := range []struct {
		refusal forgeRefusal
		woke    int
	}{{signedOut, 0}, {signedOut, 0}, {signedOut, 1}, {notFound, 1}, {notFound, 1}, {notFound, 2}} {
		forge.refusal = step.refusal
		if woke, _ := poll(); woke != step.woke {
			t.Fatalf("after a poll GitHub refused with %+v the CEO was woken %d times, want %d", step.refusal, woke, step.woke)
		}
	}

	forge.refusal = forgeRefusal{}
	woke, err := poll()

	if err != nil || woke != 2 {
		t.Fatalf("the repository reading again returned %v and %d wakes, want no error and no new wake", err, woke)
	}
	data, err := fsx.ReadFile(fleetWakesPath(h.State))
	if err != nil {
		t.Fatal(err)
	}
	var remembered map[string]json.RawMessage
	if err := json.Unmarshal(data, &remembered); err != nil {
		t.Fatal(err)
	}
	if failure, kept := remembered["unreadable"]; kept {
		t.Fatalf("state/fleet-wakes.json still remembers a failure of %s: %s", project, failure)
	}
	forge.refusal = signedOut
	for range 2 {
		if woke, _ := poll(); woke != 2 {
			t.Fatalf("the failure met on fewer than three polls after it cleared woke the CEO %d times, want 2", woke)
		}
	}
	if woke, _ := poll(); woke != 3 {
		t.Fatalf("the failure back on three polls woke the CEO %d times, want 3", woke)
	}
}

// On 2026-10-08 the listing of code-goblins's push runs on main timed out
// under the fleet's load, woke the CEO as ci_unreadable, and took about
// 600 ms minutes later. A listing that times out on two polls and reads on
// the third wakes nobody.
func TestCIRunListThatTimesOutTwiceThenReadsNeverWakesTheCEO(t *testing.T) {
	// Arrange
	s, h := fleetService(t)
	project := t.TempDir()
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.branch, forge.pulls, forge.runs = "feat/wakes", "[]", "[]"
	forge.runListTimeouts = 2
	s.Options.CI = forge
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

	for poll := range 3 {
		// Act
		now = now.Add(ciPollEvery)
		_ = s.checkFleet(context.Background(), now)

		// Assert
		if woke := fleetWakeRecords(t, h, "ci"); len(woke) != 0 {
			t.Fatalf("poll %d woke the CEO for a listing that timed out on %d polls: %+v", poll+1, min(poll+1, 2), woke)
		}
	}
	listings := 0
	for _, dir := range forge.runListDirs {
		if dir == filepath.Clean(project) {
			listings++
		}
	}
	if forge.runListTimeouts != 0 || listings != 3 {
		t.Fatalf("push runs of %s were listed %d times with %d timeouts left, want three listings, two of them timed out", project, listings, forge.runListTimeouts)
	}
	if remembered, err := readFleetWakes(h.State); err != nil || len(remembered.Unreadable) != 0 {
		t.Fatalf("unreadable = %+v, %v, want nothing once the listing read again", remembered.Unreadable, err)
	}
}

// What state/fleet-wakes.json remembers of a failure outlives a restart: a
// new supervisor on the same state shows the line before it polls and does
// not wake the CEO for it again.
func TestCIUnreadableStandsAcrossARestartWithoutWakingAgain(t *testing.T) {
	s, h, _, project := unreadableForge(t)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	for range failingPasses {
		now = now.Add(ciPollEvery)
		_ = s.checkFleet(context.Background(), now)
	}
	if woke := fleetWakeRecords(t, h, "ci"); len(woke) != 1 {
		t.Fatalf("a failure met on three polls woke %d times, want one", len(woke))
	}
	restarted := &Service{Store: s.Store, Options: s.Options}

	unpolled := restarted.checkFleet(context.Background(), now.Add(time.Minute))
	polled := restarted.checkFleet(context.Background(), now.Add(ciPollEvery))

	for _, err := range []error{unpolled, polled} {
		if err == nil || !strings.Contains(err.Error(), "list the push runs of "+project) {
			t.Fatalf("after a restart a reading returned %v, want the named error of %s", err, project)
		}
	}
	if woke := fleetWakeRecords(t, h, "ci"); len(woke) != 1 {
		t.Fatalf("the restart woke the CEO again: %+v", woke)
	}
}

// The board keeps the line for as long as the failure lasts: two recovery
// cycles with no reading between them both show it.
func TestCIUnreadableShowsAtEveryRecoveryCycle(t *testing.T) {
	s, _, _, project := unreadableForge(t)
	s.work, s.subscribers = make(chan struct{}, 1), map[chan struct{}]struct{}{}
	_ = s.checkFleet(context.Background(), time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC))

	s.cycle(context.Background(), true)
	first := s.lastError
	s.cycle(context.Background(), true)

	for _, shown := range []string{first, s.lastError} {
		if !strings.Contains(shown, "list the push runs of "+project) {
			t.Fatalf("a recovery cycle showed %q, want the named error of %s", shown, project)
		}
	}
}

// The line stays up between recovery cycles too: a cycle an event started,
// which publishes because the fleet changed, still shows it.
func TestCIUnreadableStaysUpThroughAnEventCycle(t *testing.T) {
	// Arrange
	s, h, _, project := unreadableForge(t)
	s.work, s.subscribers = make(chan struct{}, 1), map[chan struct{}]struct{}{}
	_ = s.checkFleet(context.Background(), time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC))
	s.cycle(context.Background(), true)
	before := s.Store.Snapshot().Revision
	if err := nativehook.Spool(h.State, event(t, h, "SessionStart", "native-start", "", time.Now())); err != nil {
		t.Fatal(err)
	}

	// Act
	s.cycle(context.Background(), false)

	// Assert
	if s.Store.Snapshot().Revision == before {
		t.Fatal("the event cycle saw no change, so it published nothing and proves nothing")
	}
	if !strings.Contains(s.lastError, "list the push runs of "+project) {
		t.Fatalf("an event cycle showed %q, want the named error of %s", s.lastError, project)
	}
}

// The worker leaves the line up too: an action that succeeds has no error of
// its own to publish, and the board still names the repository.
func TestCIUnreadableStaysUpThroughASuccessfulAction(t *testing.T) {
	// Arrange
	s, h, _, project := unreadableForge(t)
	s.work, s.subscribers = make(chan struct{}, 1), map[chan struct{}]struct{}{}
	s.Options.Gate = fakeProgress{err: pipeline.ErrNoProgress}
	meta, err := state.ReadTaskMeta(h.State, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	gitFixture(t, meta.Worktree)
	_ = s.checkFleet(context.Background(), time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC))
	now := time.Now()
	// stall-accepted: the Stop event's timestamp, a moment after its session start's, which no wait compares with the clock.
	stop := event(t, h, "Stop", "native-stop", "turn", now.Add(time.Millisecond))
	for _, e := range []nativehook.Event{event(t, h, "SessionStart", "native-stop", "", now), stop} {
		if err := nativehook.Spool(h.State, e); err != nil {
			t.Fatal(err)
		}
	}
	s.cycle(context.Background(), false)
	select {
	case <-s.work:
	default:
		t.Fatal("the cycle that queued the Stop event's evaluation did not wake the worker")
	}

	// Act
	s.process(context.Background())

	// Assert
	actions := s.Store.Snapshot().Actions
	if !slices.ContainsFunc(actions, func(a Action) bool { return a.ID == "eval-"+stop.ID && a.Status == "succeeded" }) {
		t.Fatalf("the worker did not finish the Stop event's evaluation, so it published no success and proves nothing: %+v", actions)
	}
	if !strings.Contains(s.lastError, "list the push runs of "+project) {
		t.Fatalf("a successful action left the board showing %q, want the named error of %s", s.lastError, project)
	}
}

// The line leaves the board once a poll reads the repository again.
func TestCIUnreadableLeavesTheBoardOnceCIReadsAgain(t *testing.T) {
	// Arrange
	s, h, forge, project := unreadableForge(t)
	s.work, s.subscribers = make(chan struct{}, 1), map[chan struct{}]struct{}{}
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	_ = s.checkFleet(context.Background(), now)
	s.cycle(context.Background(), true)
	unread := s.lastError
	forge.refusal = forgeRefusal{}
	pollForge(t, s, h, &now)

	// Act
	s.cycle(context.Background(), true)

	// Assert
	if !strings.Contains(unread, "list the push runs of "+project) {
		t.Fatalf("while CI could not be read the board showed %q, so the line had nothing to clear", unread)
	}
	if strings.Contains(s.lastError, "list the push runs of "+project) {
		t.Fatalf("after a poll read %s again the board still showed %q", project, s.lastError)
	}
}

// cancellingForge is a forge whose supervisor is stopped mid-poll: the call
// at ends the context, and every call from then on fails with the context's
// error, as a real runner's does.
type cancellingForge struct {
	*fakeForge
	cancel context.CancelFunc
	at     func(execx.Request) bool
}

func (c *cancellingForge) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	if c.at(req) {
		c.cancel()
	}
	if err := ctx.Err(); err != nil {
		return execx.Result{}, err
	}
	return c.fakeForge.Run(ctx, req)
}

// A poll cut short by the supervisor stopping leaves what
// state/fleet-wakes.json remembers of unreadable repositories as it was: a
// repository the CEO was woken for keeps its record, a healthy one gains no
// line, and the same failure after the restart wakes nobody again.
func TestCIUnreadableRecordOutlivesAPollCutShort(t *testing.T) {
	for name, at := range map[string]func(other string) func(execx.Request) bool{
		"at the poll's first call": func(string) func(execx.Request) bool {
			return func(execx.Request) bool { return true }
		},
		"at a healthy repository's origin": func(other string) func(execx.Request) bool {
			return func(req execx.Request) bool {
				return slices.Equal(req.Args, []string{"config", "--get", "remote.origin.url"}) && strings.EqualFold(filepath.Clean(req.Dir), filepath.Clean(other))
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, h, forge, _ := unreadableForge(t)
			other := t.TempDir()
			liveGoblin(t, h, "cg-other", other)
			now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
			for range failingPasses {
				now = now.Add(ciPollEvery)
				_ = s.checkFleet(context.Background(), now)
			}
			if woke := fleetWakeRecords(t, h, "ci"); len(woke) != 1 {
				t.Fatalf("a failure met on three polls woke %d times, want one", len(woke))
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s.Options.CI = &cancellingForge{fakeForge: forge, cancel: cancel, at: at(other)}

			now = now.Add(ciPollEvery)
			err := s.checkFleet(ctx, now)

			if ctx.Err() == nil {
				t.Fatal("the poll was not cut short")
			}
			if err != nil && strings.Contains(err.Error(), "context canceled") {
				t.Fatalf("the poll cut short returned %v, want no line for the stop itself", err)
			}
			remembered, err := readFleetWakes(h.State)
			if err != nil {
				t.Fatal(err)
			}
			if len(remembered.Unreadable) != 1 {
				t.Fatalf("after the poll cut short the record holds %+v, want the one unreadable repository", remembered.Unreadable)
			}
			for repo, record := range remembered.Unreadable {
				if !record.Woke || !strings.Contains(record.Failure, "Bad credentials") {
					t.Fatalf("after the poll cut short %s is remembered as %+v, want its failure and that it woke", repo, record)
				}
			}
			restarted := &Service{Store: s.Store, Options: s.Options}
			restarted.Options.CI = forge
			restarted.Options.GitHub = githubtest.Client(forge)
			for range 2 {
				now = now.Add(ciPollEvery)
				_ = restarted.checkFleet(context.Background(), now)
			}
			if woke := fleetWakeRecords(t, h, "ci"); len(woke) != 1 {
				t.Fatalf("the same failure after the restart woke the CEO again: %+v", woke)
			}
		})
	}
}

// A goblin that opens a second pull request has its second branch checked
// out while the first one's checks finish. The first is still its own, so the
// CEO is woken for its checks as for the one on the branch the goblin has
// now, where on 2026-10-10 it was told nothing until the goblin reported the
// pull request done. One another account opened from a branch the goblin's
// worktree only had checked out before is not the goblin's.
func TestCIFinishedWakesForAGoblinsPullRequestOnABranchItsWorktreeHeldBefore(t *testing.T) {
	for _, test := range []struct {
		name, author string
		want         int
	}{
		{"opened by the account the fleet works as", "o", 1},
		{"opened by another account", "teammate", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Arrange
			s, h := fleetService(t)
			project := t.TempDir()
			liveGoblin(t, h, "cg-wakes", project)
			forge := forgeFor(project, "cg-wakes")
			forge.branch, forge.runs = "feat/next", "[]"
			forge.reflog = "checkout: moving from feat/wakes to feat/next\n"
			forge.pulls = strings.Replace(passedChecks, `"headRefOid"`, `"author":{"login":"`+test.author+`"},"headRefOid"`, 1)
			s.Options.CI = forge
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 10, 10, 13, 48, 0, 0, time.UTC)

			// Act
			woke := pollForge(t, s, h, &now)

			// Assert
			if len(woke) != test.want {
				t.Fatalf("ci wakes = %+v, want %d", woke, test.want)
			}
			if test.want == 1 && (woke[0].Key != "cg-wakes" || !strings.Contains(woke[0].Detail, "ci_finished: cg-wakes's PR #209 (feat/wakes)")) {
				t.Errorf("wake = %+v, want it the goblin's own", woke[0])
			}
		})
	}
}

// memoryQuietTask is a live goblin whose status log carries an older report of
// a memory wait, as the tasks named by the repeated memory_ready wakes of
// 2026-10-24 did, with the lifecycle record that has since replaced it.
func memoryQuietTask(t *testing.T, h home.Home, pausedAt time.Time, record *state.Lifecycle) state.TaskMeta {
	t.Helper()
	meta := state.TaskMeta{ID: "cg-quiet", Project: `C:\dev\code-goblins`, Harness: "codex", Backend: "native", SpawnGen: "s1"}
	if err := state.WriteTaskMeta(h.State, meta); err != nil {
		t.Fatal(err)
	}
	if err := state.AppendStatus(h.State, meta.ID, "waiting on memory: the full test suite needs 5 GB"); err != nil {
		t.Fatal(err)
	}
	if record != nil {
		if err := state.WriteLifecycle(h.State, *record); err != nil {
			t.Fatal(err)
		}
	}
	return meta
}

// On 2026-10-24 repeated memory_ready wakes told the CEO to release Bea, Jules,
// Marv and Lou, although the first three were paused until a weekly reset and
// Lou waited on another task. A task's own pause outranks an older report of a
// memory wait, because freeing memory cannot end a condition that is not
// memory. Issue recorded in the task brief from wake1011964.
func TestMemoryReadyLeavesOutWorkItsOwnPauseHolds(t *testing.T) {
	for _, c := range []struct {
		name   string
		record func(pausedAt time.Time) *state.Lifecycle
	}{
		{name: "an allowance pause until a weekly reset", record: func(pausedAt time.Time) *state.Lifecycle {
			return &state.Lifecycle{ID: "cg-quiet", Generation: "s1", Operation: "pause-2", Action: "pause", Phase: "paused", Reason: "paused", Pause: &state.PauseCondition{Reason: "allowance", Until: "2026-10-31T00:41:03Z", At: pausedAt}, Started: pausedAt, Updated: pausedAt}
		}},
		{name: "a dependency pause on another task", record: func(pausedAt time.Time) *state.Lifecycle {
			return &state.Lifecycle{ID: "cg-quiet", Generation: "s1", Operation: "pause-2", Action: "pause", Phase: "paused", Reason: "paused", Pause: &state.PauseCondition{Reason: "dependency", Until: "task:cg-other", At: pausedAt}, Started: pausedAt, Updated: pausedAt}
		}},
		{name: "a dependency pause until a date", record: func(pausedAt time.Time) *state.Lifecycle {
			return &state.Lifecycle{ID: "cg-quiet", Generation: "s1", Operation: "pause-2", Action: "pause", Phase: "paused", Reason: "paused", Pause: &state.PauseCondition{Reason: "dependency", Until: "date:2026-10-31T00:41:03Z", At: pausedAt}, Started: pausedAt, Updated: pausedAt}
		}},
		{name: "an Overlord pause, which he releases himself", record: func(pausedAt time.Time) *state.Lifecycle {
			return &state.Lifecycle{ID: "cg-quiet", Generation: "s1", Operation: "pause-2", Action: "pause", Phase: "paused", Reason: "paused", Pause: &state.PauseCondition{Reason: "overlord", At: pausedAt}, Started: pausedAt, Updated: pausedAt}
		}},
		{name: "a task already stopped", record: func(pausedAt time.Time) *state.Lifecycle {
			return &state.Lifecycle{ID: "cg-quiet", Generation: "s1", Operation: "stop-1", Action: "stop", Phase: "stopped", Reason: "Stopped from the board", Started: pausedAt, Updated: pausedAt}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			s, h := fleetService(t)
			meter := &memoryReadings{}
			s.Options.Dispatch = &Dispatch{Memory: meter.read}
			now := time.Date(2026, 10, 24, 11, 31, 41, 0, time.UTC)
			memoryQuietTask(t, h, now.Add(-3*time.Hour), c.record(now.Add(-3*time.Hour)))
			over := [2]float64{8, 8}

			// Act
			woke := readMemory(t, s, h, meter, &now, over, over)

			// Assert
			if woke != 0 {
				t.Fatalf("memory_ready woke %d times, want none while %s holds the task", woke, c.name)
			}
		})
	}
}

// The positive path is unchanged: a real memory wait still names the goblin, so
// the precedence above never hides work a free reading can actually release.
func TestMemoryReadyStillNamesARealMemoryWait(t *testing.T) {
	for _, c := range []struct {
		name   string
		record func(pausedAt time.Time) *state.Lifecycle
	}{
		{name: "a memory pause", record: func(pausedAt time.Time) *state.Lifecycle {
			return &state.Lifecycle{ID: "cg-quiet", Generation: "s1", Operation: "pause-1", Action: "pause", Phase: "paused", Reason: "paused", Pause: &state.PauseCondition{Reason: "memory", At: pausedAt}, Started: pausedAt, Updated: pausedAt}
		}},
		{name: "an older report with no lifecycle record at all", record: func(time.Time) *state.Lifecycle { return nil }},
		{name: "a record of another generation, which says nothing of this one", record: func(pausedAt time.Time) *state.Lifecycle {
			return &state.Lifecycle{ID: "cg-quiet", Generation: "s0", Operation: "pause-1", Action: "pause", Phase: "paused", Reason: "paused", Pause: &state.PauseCondition{Reason: "allowance", Until: "2026-10-31T00:41:03Z", At: pausedAt}, Started: pausedAt, Updated: pausedAt}
		}},
		{name: "a paused record that names no condition", record: func(pausedAt time.Time) *state.Lifecycle {
			return &state.Lifecycle{ID: "cg-quiet", Generation: "s1", Operation: "pause-1", Action: "pause", Phase: "paused", Reason: "Paused from the board", Started: pausedAt, Updated: pausedAt}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			s, h := fleetService(t)
			meter := &memoryReadings{}
			s.Options.Dispatch = &Dispatch{Memory: meter.read}
			now := time.Date(2026, 10, 24, 11, 31, 41, 0, time.UTC)
			memoryQuietTask(t, h, now.Add(-3*time.Hour), c.record(now.Add(-3*time.Hour)))
			over := [2]float64{8, 8}

			// Act
			woke := readMemory(t, s, h, meter, &now, over, over)

			// Assert
			if woke != 1 {
				t.Fatalf("memory_ready woke %d times, want one naming %s", woke, c.name)
			}
			if detail := fleetWakeRecords(t, h, "memory")[0].Detail; !strings.Contains(detail, "cg-quiet") {
				t.Fatalf("memory wake %q does not name cg-quiet", detail)
			}
		})
	}
}

// A lifecycle record that cannot be read is no evidence, so the older report
// stands and a real waiter is never silently dropped.
func TestMemoryReadyKeepsAReportWhoseLifecycleRecordIsUnreadable(t *testing.T) {
	// Arrange
	s, h := fleetService(t)
	meter := &memoryReadings{}
	s.Options.Dispatch = &Dispatch{Memory: meter.read}
	now := time.Date(2026, 10, 24, 11, 31, 41, 0, time.UTC)
	meta := memoryQuietTask(t, h, now.Add(-3*time.Hour), nil)
	path := state.LifecyclePath(h.State, meta.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	over := [2]float64{8, 8}

	// Act
	woke := readMemory(t, s, h, meter, &now, over, over)

	// Assert
	if woke != 1 {
		t.Fatalf("memory_ready woke %d times, want one, since unreadable lifecycle evidence must not drop the report", woke)
	}
}

// realOriginForge uses Git for the checkout probes and a fake for GitHub reads.
// A checkout probe is the origin's configuration and whether a repository is
// there at all; every other question is the fake's, which answers for GitHub.
type realOriginForge struct{ *fakeForge }

func (f realOriginForge) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	isCheckoutProbe := len(req.Args) > 1 && (req.Args[0] == "config" || req.Args[0] == "rev-parse" && req.Args[1] == "--show-toplevel")
	if req.Name == "git" && isCheckoutProbe && req.Dir == f.repo {
		return (execx.OSRunner{}).Run(ctx, req)
	}
	return f.fakeForge.Run(ctx, req)
}

// refusingCheckoutForge makes git refuse the checkout's root probe with its
// own stderr, as it does for a repository it will not read, and answers every
// other question as the fake forge does.
type refusingCheckoutForge struct {
	*fakeForge
	stderr string
}

func (f refusingCheckoutForge) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	if req.Name == "git" && slices.Equal(req.Args, []string{"rev-parse", "--show-toplevel"}) && strings.EqualFold(filepath.Clean(req.Dir), filepath.Clean(f.repo)) {
		return execx.Result{ExitCode: 128, Stderr: []byte(f.stderr)}, nil
	}
	return f.fakeForge.Run(ctx, req)
}

func TestCIMonitorSkipsNonGitHubOrigin(t *testing.T) {
	config := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", config)
	t.Setenv("GH_HOST", "")
	for _, remote := range []string{"https://gitlab.com/example/project.git", "git@gitlab.com:example/project.git", "gitlab.com:example/project.git", "https://gitlab.com", "../local-repository", "file:///C:/repos/project.git", "repos/github.com/o/r.git", "file:///C:/repos/github.com/o/r.git"} {
		t.Run(remote, func(t *testing.T) {
			s, h := fleetService(t)
			project := t.TempDir()
			git := execx.OSRunner{}
			for _, args := range [][]string{{"init"}, {"remote", "add", "origin", remote}} {
				result, err := git.Run(t.Context(), execx.Request{Dir: project, Name: "git", Args: args})
				if err != nil || result.ExitCode != 0 {
					t.Fatalf("git %v: %v %s", args, err, result.Stderr)
				}
			}
			liveGoblin(t, h, "cg-wakes", project)
			forge := forgeFor(project, "cg-wakes")
			forge.refusal = forgeRefusal{http.StatusNotFound, "no GitHub host"}
			s.Options.CI = realOriginForge{forge}
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
			for range 4 {
				_ = s.checkFleet(t.Context(), now)
				now = now.Add(ciPollEvery)
			}
			if forge.githubCalls != 0 || len(fleetWakeRecords(t, h, "ci")) != 0 {
				t.Fatalf("non-GitHub origin made %d GitHub calls and raised %d wakes", forge.githubCalls, len(fleetWakeRecords(t, h, "ci")))
			}
		})
	}
}

func TestCIMonitorReportsMissingCheckoutAndRecovers(t *testing.T) {
	s, h := fleetService(t)
	parent := t.TempDir()
	project := filepath.Join(parent, "project")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	git := execx.OSRunner{}
	for _, args := range [][]string{{"init"}, {"remote", "add", "origin", "https://github.com/o/r.git"}} {
		result, err := git.Run(t.Context(), execx.Request{Dir: project, Name: "git", Args: args})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("git %v: %v %s", args, err, result.Stderr)
		}
	}
	liveGoblin(t, h, "cg-wakes", project)
	pausedAt := time.Date(2026, 9, 30, 11, 0, 0, 0, time.UTC)
	pause := state.Lifecycle{ID: "cg-wakes", Generation: "s1", Operation: "pause-1", Action: "pause", Phase: "paused", Reason: "paused", Pause: &state.PauseCondition{Reason: "overlord", At: pausedAt}, Started: pausedAt, Updated: pausedAt}
	if err := state.WriteLifecycle(h.State, pause); err != nil {
		t.Fatal(err)
	}
	trackedPR := "https://github.com/o/r/pull/209"
	if err := writeFleetWakes(h.State, fleetWakes{Checks: map[string]reportedChecks{trackedPR: {Signature: "already reported", At: pausedAt}}}); err != nil {
		t.Fatal(err)
	}
	forge := forgeFor(project, "cg-wakes")
	forge.pulls, forge.runs = "[]", "[]"
	s.Options.CI = realOriginForge{forge}
	s.Options.GitHub = githubtest.Client(forge)
	moved := filepath.Join(parent, "moved")
	if err := os.Rename(project, moved); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	for range 5 {
		_ = s.checkFleet(t.Context(), now)
		now = now.Add(ciPollEvery)
	}
	wakes := fleetWakeRecords(t, h, "ci")
	if len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "checkout") || !strings.Contains(wakes[0].Detail, "restore") || strings.Contains(wakes[0].Detail, "gh auth login") {
		t.Fatalf("missing checkout wakes = %+v, want one identifying the checkout and how to restore it", wakes)
	}
	if err := os.Rename(moved, project); err != nil {
		t.Fatal(err)
	}
	if err := s.checkFleet(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	remembered, err := readFleetWakes(h.State)
	if err != nil || len(remembered.Unreadable) != 0 || forge.githubCalls == 0 {
		t.Fatalf("after restoration: unreadable=%+v GitHub calls=%d error=%v", remembered.Unreadable, forge.githubCalls, err)
	}
	if remembered.Checks[trackedPR].Signature != "already reported" {
		t.Fatalf("tracked PR lost: %+v", remembered.Checks)
	}
	lifecycle, err := state.ReadLifecycle(h.State, "cg-wakes")
	if err != nil || lifecycle.Phase != "paused" || lifecycle.Pause == nil || lifecycle.Pause.Reason != "overlord" {
		t.Fatalf("pause changed: %+v, %v", lifecycle, err)
	}
	if err := os.Rename(project, moved); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		now = now.Add(ciPollEvery)
		_ = s.checkFleet(t.Context(), now)
	}
	if wakes := fleetWakeRecords(t, h, "ci"); len(wakes) != 2 {
		t.Fatalf("a returning outage should raise one new wake: %+v", wakes)
	}
	if err := os.Rename(moved, project); err != nil {
		t.Fatal(err)
	}
	now = now.Add(ciPollEvery)
	if err := s.checkFleet(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	remembered, err = readFleetWakes(h.State)
	if err != nil || len(remembered.Unreadable) != 0 {
		t.Fatalf("second restoration: unreadable=%+v error=%v", remembered.Unreadable, err)
	}
}

func TestCIMonitorReportsDirectoryThatIsNotACheckout(t *testing.T) {
	project := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(project))
	s, h := fleetService(t)
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	s.Options.CI = realOriginForge{forge}
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	for range 4 {
		_ = s.checkFleet(t.Context(), now)
		now = now.Add(ciPollEvery)
	}
	wakes := fleetWakeRecords(t, h, "ci")
	if forge.githubCalls != 0 {
		t.Fatalf("a non-checkout made %d GitHub calls, want none", forge.githubCalls)
	}
	if len(wakes) != 1 || !strings.Contains(wakes[0].Detail, project) || !strings.Contains(wakes[0].Detail, "is not a Git checkout") || strings.Contains(wakes[0].Detail, "gh auth login") {
		t.Fatalf("non-checkout wakes = %+v, want one saying the directory is not a Git checkout", wakes)
	}
}

// Git refusing to read a checkout is not the same as there being no checkout:
// the refusal git gave is reported with the repair step, not a wrong diagnosis.
func TestCIMonitorReportsGitRefusalInsteadOfCallingTheCheckoutInvalid(t *testing.T) {
	s, h := fleetService(t)
	project := t.TempDir()
	// The folder holds its own .git, as a checkout does: git refusing to read
	// that checkout is a fault to report, never a folder that is no checkout.
	if err := os.Mkdir(filepath.Join(project, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.pulls, forge.runs = "[]", "[]"
	s.Options.CI = refusingCheckoutForge{fakeForge: forge, stderr: "fatal: detected dubious ownership in repository at 'https://user:fixture-password@example.invalid/repo'"}
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	for range 4 {
		_ = s.checkFleet(t.Context(), now)
		now = now.Add(ciPollEvery)
	}
	wakes := fleetWakeRecords(t, h, "ci")
	if forge.githubCalls != 0 {
		t.Fatalf("a checkout git refused made %d GitHub calls, want none", forge.githubCalls)
	}
	if len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "dubious ownership") || !strings.Contains(wakes[0].Detail, "next:") || strings.Contains(wakes[0].Detail, "is not a Git checkout") || strings.Contains(wakes[0].Detail, "fixture-password") {
		t.Fatalf("wakes = %+v, want one reporting git's refusal, its next step and no credential", wakes)
	}
}

// A checkout whose recorded path is now only a folder inside another checkout
// is not that repository's project: git answers with the enclosing repository's
// origin, which would poll another project in this one's place.
// Git names that repository by its resolved path, so one reached through a
// link, as every test folder is where the temporary folder is a junction as
// the gate's is (#2422), is named in another spelling than the recorded one.
func TestCIMonitorReportsACheckoutThatMovedInsideAnotherRepository(t *testing.T) {
	for _, spelling := range []struct {
		name   string
		folder func(t *testing.T) string
	}{
		{"in a folder as it is", func(t *testing.T) string { return t.TempDir() }},
		{"in a folder reached through a link", func(t *testing.T) string {
			link := filepath.Join(t.TempDir(), "linked")
			if runtime.GOOS != "windows" {
				if err := os.Symlink(t.TempDir(), link); err != nil {
					t.Fatal(err)
				}
				return link
			}
			if output, err := exec.Command("cmd", "/d", "/c", "mklink", "/J", link, t.TempDir()).CombinedOutput(); err != nil {
				t.Fatalf("mklink /J: %v %s", err, output)
			}
			return link
		}},
	} {
		t.Run(spelling.name, func(t *testing.T) {
			config := t.TempDir()
			t.Setenv("GH_CONFIG_DIR", config)
			t.Setenv("GH_HOST", "")
			s, h := fleetService(t)
			outer := filepath.Join(spelling.folder(t), "outer")
			if err := os.Mkdir(outer, 0700); err != nil {
				t.Fatal(err)
			}
			git := execx.OSRunner{}
			for _, args := range [][]string{{"init"}, {"remote", "add", "origin", "https://github.com/o/outer.git"}} {
				result, err := git.Run(t.Context(), execx.Request{Dir: outer, Name: "git", Args: args})
				if err != nil || result.ExitCode != 0 {
					t.Fatalf("git %v: %v %s", args, err, result.Stderr)
				}
			}
			moved := filepath.Join(outer, "moved-checkout")
			if err := os.Mkdir(moved, 0700); err != nil {
				t.Fatal(err)
			}
			liveGoblin(t, h, "cg-wakes", moved)
			forge := forgeFor(moved, "cg-wakes")
			forge.pulls, forge.runs = "[]", "[]"
			s.Options.CI = realOriginForge{forge}
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
			for range 4 {
				_ = s.checkFleet(t.Context(), now)
				now = now.Add(ciPollEvery)
			}
			wakes := fleetWakeRecords(t, h, "ci")
			if len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "not a checkout of its own") {
				t.Fatalf("wakes = %+v, want one saying the checkout is not one of its own", wakes)
			}
			_, named, _ := strings.Cut(wakes[0].Detail, "repository at ")
			named, _, _ = strings.Cut(named, "; next:")
			if !fsx.SamePath(named, outer) {
				t.Fatalf("the wake names the repository at %q, want the one at %s that encloses the checkout: %s", named, outer, wakes[0].Detail)
			}
			if forge.githubCalls != 0 {
				t.Fatalf("the enclosing repository was polled %d times, want none", forge.githubCalls)
			}
		})
	}
}

func TestCIMonitorReportsGitHubOriginWithoutRepository(t *testing.T) {
	config := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", config)
	t.Setenv("GH_HOST", "")
	s, h := fleetService(t)
	project := t.TempDir()
	git := execx.OSRunner{}
	for _, args := range [][]string{{"init"}, {"remote", "add", "origin", "https://github.com"}} {
		result, err := git.Run(t.Context(), execx.Request{Dir: project, Name: "git", Args: args})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("git %v: %v %s", args, err, result.Stderr)
		}
	}
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	s.Options.CI = realOriginForge{forge}
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	for range 4 {
		_ = s.checkFleet(t.Context(), now)
		now = now.Add(ciPollEvery)
	}
	wakes := fleetWakeRecords(t, h, "ci")
	if forge.githubCalls != 0 {
		t.Fatalf("a remote naming no repository made %d GitHub calls, want none", forge.githubCalls)
	}
	if len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "names no repository") || strings.Contains(wakes[0].Detail, "gh auth login") {
		t.Fatalf("wakes = %+v, want one saying the origin names no repository", wakes)
	}
}

// An origin that names GitHub but is spelled in none of the forms git reads is
// a broken origin of a repository this monitor reads, not a repository kept
// somewhere else, so it is reported and keeps its CI wake.
func TestCIMonitorReportsGitHubOriginSpelledInNoFormGitReads(t *testing.T) {
	config := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", config)
	t.Setenv("GH_HOST", "")
	for _, remote := range []string{"git@github.com/o/r.git", "github.com/o/r.git"} {
		t.Run(remote, func(t *testing.T) {
			s, h := fleetService(t)
			project := t.TempDir()
			git := execx.OSRunner{}
			for _, args := range [][]string{{"init"}, {"remote", "add", "origin", remote}} {
				result, err := git.Run(t.Context(), execx.Request{Dir: project, Name: "git", Args: args})
				if err != nil || result.ExitCode != 0 {
					t.Fatalf("git %v: %v %s", args, err, result.Stderr)
				}
			}
			liveGoblin(t, h, "cg-wakes", project)
			forge := forgeFor(project, "cg-wakes")
			s.Options.CI = realOriginForge{forge}
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
			for range 4 {
				_ = s.checkFleet(t.Context(), now)
				now = now.Add(ciPollEvery)
			}
			wakes := fleetWakeRecords(t, h, "ci")
			if forge.githubCalls != 0 {
				t.Fatalf("an origin git cannot read made %d GitHub calls, want none", forge.githubCalls)
			}
			if len(wakes) != 1 || !strings.Contains(wakes[0].Detail, "names no repository") || !strings.Contains(wakes[0].Detail, "set origin") || strings.Contains(wakes[0].Detail, "gh auth login") {
				t.Fatalf("wakes = %+v, want one naming the broken origin and its repair", wakes)
			}
		})
	}
}

// An origin kept in an included configuration file is the checkout's effective
// origin, so the monitor reads it. A probe of the local configuration alone
// silently turned such a repository into no repository at all.
func TestCIMonitorReadsOriginFromIncludedConfiguration(t *testing.T) {
	config := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", config)
	t.Setenv("GH_HOST", "")
	s, h := fleetService(t)
	project := t.TempDir()
	git := execx.OSRunner{}
	included := filepath.Join(project, "included.gitconfig")
	if err := os.WriteFile(included, []byte("[remote \"origin\"]\n\turl = https://github.com/o/r.git\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"config", "include.path", filepath.ToSlash(included)}} {
		result, err := git.Run(t.Context(), execx.Request{Dir: project, Name: "git", Args: args})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("git %v: %v %s", args, err, result.Stderr)
		}
	}
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	forge.pulls, forge.runs = "[]", "[]"
	s.Options.CI = realOriginForge{forge}
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	for range 4 {
		_ = s.checkFleet(t.Context(), now)
		now = now.Add(ciPollEvery)
	}
	if forge.githubCalls == 0 || len(fleetWakeRecords(t, h, "ci")) != 0 {
		t.Fatalf("calls=%d wakes=%+v, want the effective origin read and nothing to answer", forge.githubCalls, fleetWakeRecords(t, h, "ci"))
	}
}

// A checkout hosted where GitHub does not serve is none of this monitor's
// business, even when gh itself is signed in to that host, so it is asked of
// GitHub nothing and never answered with gh's sign-in advice.
func TestCIMonitorSkipsAHostGitHubDoesNotServe(t *testing.T) {
	config := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", config)
	t.Setenv("GH_HOST", "")
	if err := os.WriteFile(filepath.Join(config, "hosts.yml"), []byte("enterprise.example:\n  user: example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, h := fleetService(t)
	project := t.TempDir()
	git := execx.OSRunner{}
	for _, args := range [][]string{{"init"}, {"remote", "add", "origin", "https://enterprise.example/o/r.git"}} {
		result, err := git.Run(t.Context(), execx.Request{Dir: project, Name: "git", Args: args})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("git %v: %v %s", args, err, result.Stderr)
		}
	}
	liveGoblin(t, h, "cg-wakes", project)
	forge := forgeFor(project, "cg-wakes")
	s.Options.CI = realOriginForge{forge}
	s.Options.GitHub = githubtest.Client(forge)
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	for range 4 {
		_ = s.checkFleet(t.Context(), now)
		now = now.Add(ciPollEvery)
	}
	if forge.githubCalls != 0 || len(fleetWakeRecords(t, h, "ci")) != 0 {
		t.Fatalf("an enterprise host made %d GitHub calls and raised %+v, want neither", forge.githubCalls, fleetWakeRecords(t, h, "ci"))
	}
}

func TestCIMonitorKeepsGitHubAndMalformedOriginsVisible(t *testing.T) {
	for _, remote := range []string{"https://github.com/o/r.git", "git@github.com:o/r.git", "ssh://git@ssh.github.com:443/o/r.git", "git+ssh://git@github.com/o/r.git", "ssh+git://git@github.com/o/r.git", "https:/github.com/o/r.git", "https://github.com/%zz"} {
		t.Run(remote, func(t *testing.T) {
			s, h := fleetService(t)
			project := t.TempDir()
			git := execx.OSRunner{}
			for _, args := range [][]string{{"init"}, {"config", "--local", "remote.origin.url", remote}} {
				result, err := git.Run(t.Context(), execx.Request{Dir: project, Name: "git", Args: args})
				if err != nil || result.ExitCode != 0 {
					t.Fatalf("git %v: %v %s", args, err, result.Stderr)
				}
			}
			liveGoblin(t, h, "cg-wakes", project)
			forge := forgeFor(project, "cg-wakes")
			forge.refusal = forgeRefusal{http.StatusNotFound, "Not Found"}
			s.Options.CI = realOriginForge{forge}
			s.Options.GitHub = githubtest.Client(forge)
			now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
			for range 4 {
				_ = s.checkFleet(t.Context(), now)
				now = now.Add(ciPollEvery)
			}
			// An origin that names no repository is reported as one, with
			// nothing to ask GitHub; any other meets GitHub's refusal.
			isAsked := remote != "https://github.com/%zz"
			if (forge.githubCalls > 0) != isAsked || len(fleetWakeRecords(t, h, "ci")) != 1 {
				t.Fatalf("calls=%d wakes=%+v, want the failure visible, GitHub asked %t", forge.githubCalls, fleetWakeRecords(t, h, "ci"), isAsked)
			}
		})
	}
}

func TestCIMonitorRedactsCredentialsFromCommandErrors(t *testing.T) {
	s, h, forge, _ := unreadableForge(t)
	forge.refusal = forgeRefusal{http.StatusNotFound, "cannot read ssh://user:fixture-password@github.com/o/r and user:fixture-scp-password@github.com:o/r: token=fixture-token"}
	now := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	for range 4 {
		err := s.checkFleet(t.Context(), now)
		if err != nil && (strings.Contains(err.Error(), "fixture-password") || strings.Contains(err.Error(), "fixture-token") || strings.Contains(err.Error(), "fixture-scp-password")) {
			t.Fatalf("credentials in error: %v", err)
		}
		now = now.Add(ciPollEvery)
	}
	wakes := fleetWakeRecords(t, h, "ci")
	if len(wakes) != 1 || strings.Contains(wakes[0].Detail, "fixture-password") || strings.Contains(wakes[0].Detail, "fixture-token") || strings.Contains(wakes[0].Detail, "fixture-scp-password") {
		t.Fatalf("credentials in wake: %+v", wakes)
	}
}
