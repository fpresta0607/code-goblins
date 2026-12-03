package codegoblins

import (
	"archive/zip"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/fpresta0607/code-goblins/internal/gatetest"
	"github.com/fpresta0607/code-goblins/internal/installtest"
	"github.com/fpresta0607/code-goblins/internal/train"
	"gopkg.in/yaml.v3"
)

// goWorkflowStep is one step of a job, as far as its tests read it.
type goWorkflowStep struct {
	Name           string `yaml:"name"`
	Run            string `yaml:"run"`
	If             string `yaml:"if"`
	TimeoutMinutes int    `yaml:"timeout-minutes"`
}

// goWorkflowSteps is the steps of job in the workflow at path.
func goWorkflowSteps(t *testing.T, path, job string) []goWorkflowStep {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []goWorkflowStep `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(source, &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow.Jobs[job].Steps
}

// workflowStep is the run script of the step named step in job of the
// workflow at path.
func workflowStep(t *testing.T, path, job, step string) string {
	t.Helper()
	for _, candidate := range goWorkflowSteps(t, path, job) {
		if candidate.Name == step {
			return candidate.Run
		}
	}
	t.Fatalf("%s has no step %q in job %s", path, step, job)
	return ""
}

// goWorkflowJobs is the jobs of the go workflow, as far as its tests read
// them.
func goWorkflowJobs(t *testing.T) map[string]goWorkflowJob {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(".github", "workflows", "go.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]goWorkflowJob `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(source, &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow.Jobs
}

type goWorkflowJob struct {
	If      string            `yaml:"if"`
	Needs   goWorkflowNeeds   `yaml:"needs"`
	Outputs map[string]string `yaml:"outputs"`
	// TimeoutMinutes is the job's own limit, which fails a job that hangs
	// rather than leaving it to GitHub's six hours.
	TimeoutMinutes int `yaml:"timeout-minutes"`
	Strategy       struct {
		Matrix struct {
			// Include is the go job's list, which the plan job hands it.
			Include string `yaml:"include"`
			// Shard is the browser job's list: which share of the browser
			// tests each of its jobs runs.
			Shard []int `yaml:"shard"`
		} `yaml:"matrix"`
	} `yaml:"strategy"`
}

// goWorkflowNeeds is the jobs a job waits for, which a workflow writes as
// one name or as a list.
type goWorkflowNeeds []string

func (n *goWorkflowNeeds) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		*n = goWorkflowNeeds{value.Value}
		return nil
	}
	return value.Decode((*[]string)(n))
}

// goWorkflowTable is the go workflow's table of jobs: what can change each
// job's result, and the go jobs with the packages each tests.
func goWorkflowTable(t *testing.T) gatetest.JobTable {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(".github", "workflows", "go.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Env struct {
			Jobs string `yaml:"JOBS"`
		} `yaml:"env"`
	}
	if err := yaml.Unmarshal(source, &workflow); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(workflow.Env.Jobs))
	decoder.DisallowUnknownFields()
	var table gatetest.JobTable
	if err := decoder.Decode(&table); err != nil {
		t.Fatalf("the go workflow's JOBS is not its table of jobs: %v", err)
	}
	return table
}

// The go workflow tests the slow packages in jobs of their own and every
// other package in the rest job, which runs whatever its except does not
// name. A package except names that no job of its own runs would be tested
// nowhere, and so would the tests of a package whose job runs only some of
// them, and the workflow would still pass. So except names exactly the
// packages the other jobs run, each a package with tests, and a job runs all
// of its package's tests unless the jobs that share the package split its
// tests in table order: each runs the tests its pattern matches and skips
// what the jobs before it run, and the last skips what all of them run. The
// package's own tests hold the split to that: each is run by exactly one of
// its jobs, and no job of the split runs none of them.
func TestGoWorkflowRunsEveryPackageOnce(t *testing.T) {
	// Arrange
	shards := goWorkflowTable(t).Go
	if len(shards) == 0 {
		t.Fatal("the go workflow's table names no go job")
	}

	// Act
	jobs := map[string][]gatetest.Shard{}
	var except []string
	rest := 0
	for _, shard := range shards {
		if (shard.Packages == "") == (shard.Except == "") {
			t.Errorf("job %q names packages %q and except %q, want exactly one of them", shard.Shard, shard.Packages, shard.Except)
		}
		if shard.Except != "" {
			rest++
			except = strings.Fields(shard.Except)
			if shard.Run != "" || shard.Skip != "" {
				t.Errorf("the rest job %q runs %q and skips %q, want it to run every test of its packages", shard.Shard, shard.Run, shard.Skip)
			}
		}
		for _, dir := range strings.Fields(shard.Packages) {
			jobs[dir] = append(jobs[dir], shard)
		}
	}

	// Assert
	if rest != 1 {
		t.Fatalf("%d jobs run the packages no other job names, want one", rest)
	}
	own := slices.Sorted(maps.Keys(jobs))
	slices.Sort(except)
	if !slices.Equal(own, except) {
		t.Errorf("the rest job leaves out %v, and the other jobs run %v: want the same packages", except, own)
	}
	for _, dir := range own {
		goPackage, err := build.ImportDir(filepath.FromSlash(dir), 0)
		if err != nil || len(goPackage.TestGoFiles)+len(goPackage.XTestGoFiles) == 0 {
			t.Errorf("%s has a job of its own and no tests (%v)", dir, err)
		}
		in := jobs[dir]
		var before []string
		for index, shard := range in {
			isLast := index == len(in)-1
			if want := strings.Join(before, "|"); shard.Skip != want || (shard.Run == "") != isLast {
				t.Errorf("job %q runs %q and skips %q of %s, want it to skip %q, what the jobs before it run, and to run a pattern of its own unless it is the package's last job", shard.Shard, shard.Run, shard.Skip, dir, want)
			}
			before = append(before, shard.Run)
		}
		if len(in) < 2 {
			continue
		}
		names := map[string]bool{}
		files := token.NewFileSet()
		for _, source := range slices.Concat(goPackage.TestGoFiles, goPackage.XTestGoFiles) {
			file, err := parser.ParseFile(files, filepath.Join(goPackage.Dir, source), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, declaration := range file.Decls {
				function, isFunction := declaration.(*ast.FuncDecl)
				if !isFunction || function.Recv != nil || !strings.HasPrefix(function.Name.Name, "Test") || len(function.Type.Params.List) != 1 {
					continue
				}
				if pointer, isPointer := function.Type.Params.List[0].Type.(*ast.StarExpr); isPointer {
					if selector, isSelector := pointer.X.(*ast.SelectorExpr); isSelector && selector.Sel.Name == "T" {
						names[function.Name.Name] = true
					}
				}
			}
		}
		// As go test reads them, an empty run runs every test and an empty
		// skip skips none.
		runs, skips := map[string]*regexp.Regexp{}, map[string]*regexp.Regexp{}
		for _, shard := range in {
			runs[shard.Shard] = regexp.MustCompile(shard.Run)
			skips[shard.Shard] = regexp.MustCompile(cmp.Or(shard.Skip, "^$"))
		}
		ran := map[string]int{}
		for name := range names {
			var by []string
			for _, shard := range in {
				if runs[shard.Shard].MatchString(name) && !skips[shard.Shard].MatchString(name) {
					by = append(by, shard.Shard)
					ran[shard.Shard]++
				}
			}
			if len(by) != 1 {
				t.Errorf("%s %s is run by jobs %v, want exactly one", dir, name, by)
			}
		}
		for _, shard := range in {
			if ran[shard.Shard] == 0 {
				t.Errorf("job %q runs none of the %d tests of %s", shard.Shard, len(names), dir)
			}
		}
	}
}

// A pull request's own run whose plan names browser specs runs those alone in
// one job, in every project each belongs to, with WebKit installed only for a
// named iPhone spec and every tool the sharded browser job sets up, such as Go
// for a spec that builds its fixture with go test.
// TestGoWorkflowJobsStartOnlyAsThePlanSays holds that the job starts in the
// sharded browser job's place.
func TestGoWorkflowRunsTheSpecsThePlanNamesInOneJob(t *testing.T) {
	// Arrange
	jobs := goWorkflowJobs(t)
	steps := goWorkflowSteps(t, filepath.Join(".github", "workflows", "go.yml"), "browser-named")

	// Act
	named := jobs["browser-named"]
	run := workflowStep(t, filepath.Join(".github", "workflows", "go.yml"), "browser-named", "Run the named browser specs")

	// Assert
	if jobs["plan"].Outputs["browser_specs"] != "${{ steps.plan.outputs.browser_specs }}" {
		t.Errorf("the plan job's browser_specs output is %q, want the plan step's", jobs["plan"].Outputs["browser_specs"])
	}
	if named.TimeoutMinutes < 30 || named.TimeoutMinutes > 60 {
		t.Errorf("browser-named's timeout-minutes is %d, want 30 to 60", named.TimeoutMinutes)
	}
	if strings.TrimSpace(run) != "npm run test:browser -- @($env:BROWSER_SPECS -split ' ')" || strings.Contains(run, "--project") {
		t.Errorf("browser-named runs %q, want each named spec in every project it belongs to", run)
	}
	var webkit []goWorkflowStep
	for _, step := range steps {
		if strings.Contains(step.Run, "playwright install webkit") {
			webkit = append(webkit, step)
		}
	}
	if len(webkit) != 1 || webkit[0].If != "contains(needs.plan.outputs.browser_specs, 'iphone-')" || webkit[0].TimeoutMinutes == 0 {
		t.Errorf("browser-named installs WebKit in %v, want one bounded step that runs only when the plan names an iPhone spec", webkit)
	}
	uses := func(job string) []string {
		var found []string
		for _, step := range recordSteps(t, job) {
			if step.Uses != "" && !slices.Contains(found, step.Uses) {
				found = append(found, step.Uses)
			}
		}
		return found
	}
	if sharded, own := uses("browser"), uses("browser-named"); !slices.Equal(own, sharded) {
		t.Errorf("browser-named uses %q, want the actions the browser job uses, %q", own, sharded)
	}
}

// The browser job runs the board's browser tests as shares of one suite, one
// share to a job: tests/browser-share.ts deals the spec files out among as
// many shares as the command names, and the job runs the share it is asked
// for. A list that skipped a number, or a command that named another count
// than the list's length, would leave a share run by no job, and the workflow
// would still pass. So the list is 1 up to its length, and the command asks
// for this job's number out of the number of jobs. Playwright's own --shard
// cut its list of tests in order, and that list puts the slowest specs last,
// so the last share took 19 of its 20 minutes (#2119): the job runs no share
// of its cutting.
func TestGoWorkflowRunsEveryBrowserTestOnce(t *testing.T) {
	// Arrange
	const deal = "node tests/browser-share.ts ${{ matrix.shard }}/${{ strategy.job-total }} \"$env:RUNNER_TEMP/browser-tests.json\" \"$env:RUNNER_TEMP/browser-share.txt\""
	const share = "npm run test:browser -- --test-list \"$env:RUNNER_TEMP/browser-share.txt\" --project=board --project=stepped-in"

	// Act
	shards := goWorkflowJobs(t)["browser"].Strategy.Matrix.Shard
	steps := goWorkflowSteps(t, filepath.Join(".github", "workflows", "go.yml"), "browser")

	// Assert
	if len(shards) == 0 {
		t.Fatal("the browser job has no list of shares")
	}
	for index, shard := range shards {
		if shard != index+1 {
			t.Errorf("the browser job's shares are %v, want 1 up to %d, each once and in order", shards, len(shards))
			break
		}
	}
	// The iPhone spec runs in WebKit, which shard 1 installs for alone, so it
	// is the one step beside the sharded one that runs browser tests.
	var runners []string
	for _, step := range steps {
		if strings.Contains(step.Run, "test:browser") {
			runners = append(runners, step.Run)
		}
	}
	if len(runners) != 2 {
		t.Fatalf("the browser job runs the browser tests in %d steps, want the sharded one and the iPhone one: %q", len(runners), runners)
	}
	if runs := strings.Count(runners[0], "test:browser"); runs != 1 || !strings.Contains(runners[0], share) {
		t.Errorf("the browser job's share runs the browser tests %d times as %q, want once, as %q", runs, runners[0], share)
	}
	if !strings.Contains(runners[0], deal) || strings.Contains(runners[0], "--shard") {
		t.Errorf("the browser job's share step runs %q, want its share dealt by %q, and no --shard", runners[0], deal)
	}
	iphone := runners[1]
	if !strings.Contains(iphone, "--project=iphone") || strings.Contains(iphone, "--shard") {
		t.Errorf("the iPhone step runs %q, want the iphone project once, in no shard", iphone)
	}
	for _, step := range steps {
		if strings.Contains(step.Run, "--project=iphone") && step.If != "matrix.shard == 1" {
			t.Errorf("the iPhone step runs when %q, want matrix.shard == 1, so exactly one job runs it", step.If)
		}
	}
}

// On 2026-10-22 shard 3 of a merge train's run took 81 minutes and failed,
// and while it ran the train waited with it. Its log showed a step that
// installed WebKit and the Media Foundation Windows Server leaves out, an
// install that waited 29 minutes on Windows Update in every shard, though
// only one shard runs the WebKit spec (#1406). So the job is bounded, and
// that install happens once, in a step with a limit of its own.
func TestGoWorkflowBoundsTheBrowserJobThatHangs(t *testing.T) {
	// Arrange
	job := goWorkflowJobs(t)["browser"]
	steps := goWorkflowSteps(t, filepath.Join(".github", "workflows", "go.yml"), "browser")

	// Act
	var webkit []goWorkflowStep
	for _, step := range steps {
		if strings.Contains(step.Run, "Install-WindowsFeature Server-Media-Foundation") || strings.Contains(step.Run, "playwright install webkit") {
			webkit = append(webkit, step)
		}
	}

	// Assert
	if job.TimeoutMinutes < 30 || job.TimeoutMinutes > 60 {
		t.Errorf("the browser job's timeout-minutes is %d, want 30 to 60, a few times a shard's normal run", job.TimeoutMinutes)
	}
	if len(webkit) != 1 {
		t.Fatalf("the browser job installs WebKit and Media Foundation in %d steps, want one that shard 1 alone runs: %v", len(webkit), webkit)
	}
	if webkit[0].If != "matrix.shard == 1" {
		t.Errorf("the WebKit install runs when %q, want matrix.shard == 1", webkit[0].If)
	}
	if webkit[0].TimeoutMinutes == 0 || webkit[0].TimeoutMinutes > 15 {
		t.Errorf("the WebKit install's timeout-minutes is %d, want its own limit of at most 15, so a stalled install fails the job", webkit[0].TimeoutMinutes)
	}
}

// internal/conpty times keystrokes through a real console against latency
// bounds. Beside the rest job's other packages every core is busy, and one
// key's echo waited 429 ms for one, so no other package shares its job.
func TestGoWorkflowTimesKeystrokesInAJobOfTheirOwn(t *testing.T) {
	// Arrange
	shards := goWorkflowTable(t).Go

	// Act
	var jobs []gatetest.Shard
	for _, shard := range shards {
		if slices.Contains(strings.Fields(shard.Packages), "./internal/conpty") {
			jobs = append(jobs, shard)
		}
	}

	// Assert
	if len(jobs) != 1 || jobs[0].Packages != "./internal/conpty" {
		t.Errorf("internal/conpty is tested by %v, want one job that tests nothing else", jobs)
	}
}

// cmd/goblins's tests wait on real processes, which no faster runner shortens.
// Split in three, its A to H job's tests took 16 to 20 minutes of go test's
// 20-minute limit, and slow runners took that job past it (#2910). Its tests
// take about 37 minutes in all, and eight jobs leave each well under the
// limit.
func TestGoWorkflowSplitsCmdGoblinsIntoEightJobs(t *testing.T) {
	// Arrange
	shards := goWorkflowTable(t).Go

	// Act
	var jobs []string
	for _, shard := range shards {
		if slices.Contains(strings.Fields(shard.Packages), "./cmd/goblins") {
			jobs = append(jobs, shard.Shard)
		}
	}

	// Assert
	if len(jobs) != 8 {
		t.Errorf("cmd/goblins is tested by jobs %v, want eight", jobs)
	}
}

// A newer commit on a pull request supersedes the run validating the older
// one, so that run is cancelled. A run whose event saw a draft is grouped
// apart from one whose event saw the pull request ready: marked ready within
// seconds of a push, a pull request has both on one head, the one that saw a
// draft may have read it ready and started its jobs, and a cancelled check
// on that head counts as failed. A run on main or started by hand is never
// cancelled or held: in a shared group it would wait behind another, and a
// waiting run is cancelled when a newer one joins, leaving its commit
// unvalidated. A release is never cancelled halfway. Every workflow says
// which it is, so a new one cannot join a group by accident.
//
// The group is read as GitHub Actions makes it for each kind of run, never
// compared as text: a mistake in the expression that the test also made
// would pass as text. A group is shared across the repository's workflows,
// so the runs of every workflow are read together, and no two workflows'
// runs may share one.
func TestWorkflowsCancelOnlyASupersededPullRequestRun(t *testing.T) {
	// Arrange
	type run struct {
		event, number string
		isDraft       bool
	}
	runs := map[string]run{
		"a ready run of #7":            {"pull_request", "7", false},
		"another ready run of #7":      {"pull_request", "7", false},
		"a draft-seen run of #7":       {"pull_request", "7", true},
		"another draft-seen run of #7": {"pull_request", "7", true},
		"a ready run of #8":            {"pull_request", "8", false},
		"a push to main":               {"push", "", false},
		"another push to main":         {"push", "", false},
		"a merge queue run":            {"merge_group", "", false},
		"a run started by hand":        {"workflow_dispatch", "", false},
	}
	shared := [][2]string{{"a ready run of #7", "another ready run of #7"}, {"a draft-seen run of #7", "another draft-seen run of #7"}}
	cancels := map[string]bool{"go.yml": true, "install.yml": true, "release.yml": false, "sandbox.yml": true, "windows.yml": true}
	files, err := filepath.Glob(filepath.Join(".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range files {
		names = append(names, filepath.Base(file))
	}
	if want := slices.Sorted(maps.Keys(cancels)); !slices.Equal(names, want) {
		t.Fatalf("workflows %v, want %v: say whether a new workflow's pull request runs are cancelled when superseded", names, want)
	}

	// Act
	groups := map[[2]string]string{}
	for _, name := range names {
		source, err := os.ReadFile(filepath.Join(".github", "workflows", name))
		if err != nil {
			t.Fatal(err)
		}
		var workflow struct {
			Name        string `yaml:"name"`
			Concurrency struct {
				Group            string `yaml:"group"`
				CancelInProgress bool   `yaml:"cancel-in-progress"`
			} `yaml:"concurrency"`
		}
		if err := yaml.Unmarshal(source, &workflow); err != nil {
			t.Fatal(err)
		}
		isCancelling := cancels[name]
		if workflow.Concurrency.CancelInProgress != isCancelling || (workflow.Concurrency.Group != "") != isCancelling {
			t.Errorf("%s has concurrency group %q, cancel-in-progress %t; want a group that cancels %t", name, workflow.Concurrency.Group, workflow.Concurrency.CancelInProgress, isCancelling)
			continue
		}
		if !isCancelling {
			continue
		}
		for which, kind := range runs {
			values := map[string]any{"github.workflow": workflow.Name, "github.event_name": kind.event, "github.run_id": fmt.Sprint(len(groups) + 1000)}
			if kind.event == "pull_request" {
				values["github.event.pull_request.number"] = kind.number
				values["github.event.pull_request.draft"] = kind.isDraft
			}
			groups[[2]string{name, which}] = render(t, workflow.Concurrency.Group, values, func(function string, args []any) any {
				if function != "format" || len(args) == 0 {
					t.Fatalf("%s's group %q calls %s(), which this reading does not follow", name, workflow.Concurrency.Group, function)
				}
				formatted := fmt.Sprint(args[0])
				for index, arg := range args[1:] {
					if arg == nil {
						arg = ""
					}
					formatted = strings.ReplaceAll(formatted, fmt.Sprintf("{%d}", index), fmt.Sprint(arg))
				}
				return formatted
			})
		}
	}

	// Assert
	for first, firstGroup := range groups {
		for second, secondGroup := range groups {
			isShared := first == second || first[0] == second[0] && (slices.Contains(shared, [2]string{first[1], second[1]}) || slices.Contains(shared, [2]string{second[1], first[1]}))
			if (firstGroup == secondGroup) != isShared {
				t.Errorf("%s's %s is in group %q and %s's %s in %q; want them to share one %t", first[0], first[1], firstGroup, second[0], second[1], secondGroup, isShared)
			}
		}
	}
}

// The merge queue tests each group of pull requests on the base's tip and
// merges it only when the required test check passes on that run, so the
// workflow behind that check, and the install workflow, run on merge_group.
// A queue run has no pull request of its own, so no job reads one: the only
// use left is the concurrency group's, which falls back to the run's id.
func TestWorkflowsRunInTheMergeQueue(t *testing.T) {
	for _, name := range []string{"go.yml", "install.yml"} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			source, err := os.ReadFile(filepath.Join(".github", "workflows", name))
			if err != nil {
				t.Fatal(err)
			}

			// Act
			var workflow struct {
				On struct {
					MergeGroup *struct {
						Types []string `yaml:"types"`
					} `yaml:"merge_group"`
				} `yaml:"on"`
				Jobs map[string]struct {
					If    string            `yaml:"if"`
					Env   map[string]string `yaml:"env"`
					Steps []struct {
						If   string            `yaml:"if"`
						Env  map[string]string `yaml:"env"`
						With map[string]string `yaml:"with"`
						Run  string            `yaml:"run"`
					} `yaml:"steps"`
				} `yaml:"jobs"`
			}
			if err := yaml.Unmarshal(source, &workflow); err != nil {
				t.Fatal(err)
			}

			// Assert
			if workflow.On.MergeGroup == nil || !slices.Equal(workflow.On.MergeGroup.Types, []string{"checks_requested"}) {
				t.Errorf("%s runs on merge_group %+v, want types [checks_requested]", name, workflow.On.MergeGroup)
			}
			// The draft job's condition reads one field too, which is empty
			// in a queue run, so it is skipped there and every other job
			// runs. Nothing else of any job reads one.
			for job, spec := range workflow.Jobs {
				reads := slices.Collect(maps.Values(spec.Env))
				if job != "draft" {
					reads = append(reads, spec.If)
				}
				for _, step := range spec.Steps {
					reads = append(append(append(reads, step.If, step.Run), slices.Collect(maps.Values(step.Env))...), slices.Collect(maps.Values(step.With))...)
				}
				if i := slices.IndexFunc(reads, func(read string) bool { return strings.Contains(read, "github.event.pull_request") }); i >= 0 {
					t.Errorf("%s job %s reads the pull request's fields in %q, want only the draft job's condition to", name, job, reads[i])
				}
			}
		})
	}
}

// Branch protection requires the one check named test, so test must wait
// for every other job and must run whatever became of them: a job test does
// not need could fail unseen, and a test that is skipped counts as a pass.
// It skips only a run of a pull request that is a draft, which cannot merge,
// and a run that was cancelled: a newer push cancels its pull request's
// older run, whose head no longer counts, and the newer run waits in their
// concurrency group until the older one ends, which a test job waiting for a
// runner held as long as the queue for runners. A run that saw a draft has a
// concurrency group of its own, so it never cancels a ready run
// (TestWorkflowsRunNothingOnADraftAndEverythingOnceItIsReady).
func TestGoWorkflowsRequiredCheckWaitsForEveryJob(t *testing.T) {
	// Arrange
	jobs := goWorkflowJobs(t)
	var others []string
	for name := range jobs {
		if name != "test" {
			others = append(others, name)
		}
	}
	slices.Sort(others)

	// Act
	check := jobs["test"]
	needs := slices.Sorted(slices.Values([]string(check.Needs)))

	// Assert
	if len(others) == 0 || !slices.Equal(needs, others) {
		t.Errorf("test needs %v, want every other job: %v", needs, others)
	}
	for name, run := range map[string]pullRequestRun{
		"every job failed in a run whose event saw no draft":              {draft: "skipped", others: "failure"},
		"every job failed once the draft job read the pull request ready": {isDraftSeen: true, draft: "success", read: "false", others: "failure"},
		"every job failed once the draft job could not read":              {isDraftSeen: true, draft: "failure", others: "failure"},
	} {
		if !jobStarts(t, readWorkflowJobs(t, "go.yml"), "test", run) {
			t.Errorf("test runs if %q, so it is skipped when %s, and a skipped check passes", check.If, name)
		}
	}
	for name, run := range map[string]pullRequestRun{
		"a newer push cancelled a run whose event saw no draft": {draft: "skipped", others: "cancelled", isCancelled: true},
		"a newer push cancelled a run whose event saw a draft":  {isDraftSeen: true, draft: "success", read: "false", others: "cancelled", isCancelled: true},
	} {
		if jobStarts(t, readWorkflowJobs(t, "go.yml"), "test", run) {
			t.Errorf("test runs if %q, so it waits for a runner when %s, and the newer run waits for it", check.If, name)
		}
	}
}

// draftCondition is a job's condition that it runs on anything but a pull
// request the draft job read as a draft. The draft job runs only when the
// event saw a draft, so in any other run it says nothing and the job runs,
// and so it does when the draft job could not read the pull request.
const draftCondition = "needs.draft.outputs.draft != 'true'"

// draftJobCondition is the draft job's condition: it runs only when the
// event saw a draft. Outside a pull request the field is empty.
const draftJobCondition = "github.event.pull_request.draft"

// A goblin's pull request is a draft until its head is the one it means to
// merge, and the fix rounds it pushes before that start no hosted job but
// the draft job, which reads whether the pull request is a draft now: every
// other job waits on it and runs unless it read a draft. Marking it ready is
// a pull_request event of its own, which runs every job on that head.
//
// An event can see the pull request as it was a moment before. On
// 2026-10-15 PR 961 was marked ready and pushed to within seconds: the
// ready event saw the head before the push, the push's event still saw a
// draft, and its run, which skipped every job on the event's word,
// cancelled the ready run as it joined the pull request's concurrency group,
// so no run tested the last head (#963). A job that skipped on what the
// event saw would skip that run again.
//
// A run whose event saw a draft starts nothing either once it is cancelled,
// as a draft's run starts nothing: such runs have a concurrency group of
// their own, so only a newer push whose event also saw a draft, or a person,
// cancels one, and a required check it started would fail on a head it never
// finished testing.
//
// A job that starts in another's place, as the browser-named job does in the
// browser job's, starts on a run whose plan names browser specs.
func TestWorkflowsRunNothingOnADraftAndEverythingOnceItIsReady(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(".github", "workflows", "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, file := range files {
		name := filepath.Base(file)
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(source), "pull_request:") {
			continue
		}
		checked++
		t.Run(name, func(t *testing.T) {

			// Act
			var workflow struct {
				On struct {
					PullRequest struct {
						Types []string `yaml:"types"`
					} `yaml:"pull_request"`
				} `yaml:"on"`
				Jobs map[string]struct {
					Name        string            `yaml:"name"`
					If          string            `yaml:"if"`
					Needs       goWorkflowNeeds   `yaml:"needs"`
					Permissions map[string]string `yaml:"permissions"`
					Outputs     map[string]string `yaml:"outputs"`
					Steps       []struct {
						ID  string `yaml:"id"`
						Run string `yaml:"run"`
					} `yaml:"steps"`
				} `yaml:"jobs"`
			}
			if err := yaml.Unmarshal(source, &workflow); err != nil {
				t.Fatal(err)
			}

			// Assert
			if want := []string{"opened", "synchronize", "reopened", "ready_for_review"}; !slices.Equal(workflow.On.PullRequest.Types, want) {
				t.Errorf("%s runs on pull_request types %v, want %v", name, workflow.On.PullRequest.Types, want)
			}
			draft, ok := workflow.Jobs["draft"]
			if !ok {
				t.Fatalf("%s has no draft job, so its jobs skip on what the event saw", name)
			}
			isRead := len(draft.Steps) == 1 && draft.Steps[0].ID == "read"
			if draft.If != draftJobCondition || len(draft.Needs) != 0 || !isRead || draft.Outputs["draft"] != "${{ steps.read.outputs.draft }}" || !maps.Equal(draft.Permissions, map[string]string{"pull-requests": "read"}) {
				t.Fatalf("%s draft job runs if %q, needs %v, has permissions %v and outputs %v; want it to run only when the event saw a draft, need nothing, and give its one step's draft output", name, draft.If, draft.Needs, draft.Permissions, draft.Outputs)
			}
			if draft.Name != train.DraftStateCheck {
				t.Errorf("%s draft job is named %q, want %q, the check every reader of a head's checks passes over as testing nothing", name, draft.Name, train.DraftStateCheck)
			}
			jobs := readWorkflowJobs(t, name)
			for job, spec := range jobs {
				isPushOnly := spec.If == "github.event_name == 'push'"
				if job == "draft" || isPushOnly {
					continue
				}
				for when, test := range map[string]struct {
					run         pullRequestRun
					shouldStart bool
				}{
					"the event saw no draft":                                        {pullRequestRun{draft: "skipped", others: "success"}, true},
					"the draft job read that the pull request is ready now":         {pullRequestRun{isDraftSeen: true, draft: "success", read: "false", others: "success"}, true},
					"the draft job could not read the pull request":                 {pullRequestRun{isDraftSeen: true, draft: "failure", others: "success"}, true},
					"the draft job read a draft":                                    {pullRequestRun{isDraftSeen: true, draft: "success", read: "true", others: "success"}, false},
					"the run that saw a draft was cancelled before it read":         {pullRequestRun{isDraftSeen: true, draft: "cancelled", others: "cancelled", isCancelled: true}, false},
					"the run that saw a draft was cancelled after it read it ready": {pullRequestRun{isDraftSeen: true, draft: "success", read: "false", others: "cancelled", isCancelled: true}, false},
				} {
					starts := false
					for _, specs := range []string{"", "tests/home.spec.ts"} {
						run := test.run
						run.specs = specs
						starts = starts || jobStarts(t, jobs, job, run)
					}
					if starts != test.shouldStart {
						t.Errorf("%s job %s runs if %q, so it starts %v when %s, want %v", name, job, spec.If, starts, when, test.shouldStart)
					}
				}
			}
			runDraftStep(t, draft.Steps[0].Run)
		})
	}
	if checked < 3 {
		t.Errorf("%d workflows run on pull requests, want go, install and windows at least: the glob or the trigger's spelling changed", checked)
	}
}

// gitBash is Git's own bash, which runs a workflow's bash step here, never
// the one Windows may have on its path for WSL. It skips the test without it.
func gitBash(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("the step runs in Git's bash, and git is not installed")
	}
	// git.exe is in Git's cmd, bin or mingw64\bin folder.
	for dir := filepath.Dir(git); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "bin", "bash.exe")); err == nil {
			return filepath.Join(dir, "bin", "bash.exe")
		}
	}
	t.Skipf("the step runs in Git's bash, which is not in a folder above %s", git)
	return ""
}

// The Linux and macOS jobs hand tools/citest the packages as go list prints
// them, which is how it reads each package's result: the ones a pull
// request's own plan names, written ./dir, or every package outside the
// job's exceptions when the plan names none. A plan that names an empty list
// tests nothing, and never the root package go list names when given no
// package at all.
func TestTheLinuxAndMacOSJobsHandCitestThePackagesAsGoListNamesThem(t *testing.T) {
	bash := gitBash(t)
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("the step reads the plan's list with jq, which is not installed")
	}
	stubs := t.TempDir()
	// The runners' jq writes LF, and the Windows one CRLF unless told not to.
	stubJq := "#!/bin/sh\nexec \"" + filepath.ToSlash(jq) + "\" --binary \"$@\"\n"
	// go list names each package below the module, and go build writes a
	// citest that records what it was handed.
	stubGo := `#!/bin/sh
echo "go $*" >> "$STUB_CALLS"
case "$1" in
list)
  shift
  [ $# -eq 0 ] && echo example.com/m
  for dir in "$@"; do
    case "$dir" in
    ./...) printf 'example.com/m\nexample.com/m/internal/a\nexample.com/m/internal/b\n' ;;
    *) echo "example.com/m/${dir#./}" ;;
    esac
  done ;;
build) printf '#!/bin/sh\necho "citest $*" >> "$STUB_CALLS"\n' > "$3" ;;
esac
`
	for name, stub := range map[string]string{"jq": stubJq, "go": stubGo} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, job := range []struct{ name, except string }{{"linux", "LINUX_EXCEPT"}, {"macos", "MACOS_EXCEPT"}} {
		step := workflowStep(t, filepath.Join(".github", "workflows", "go.yml"), job.name, "Run Go tests with isolated CEO state")
		for _, test := range []struct {
			name, tests string
			want        []string
		}{
			{"the plan names two packages", `["./internal/a","./tools/b"]`, []string{"example.com/m/internal/a", "example.com/m/tools/b"}},
			{"the plan names none", `[]`, nil},
			{"the run tests every package", ``, []string{"example.com/m", "example.com/m/internal/b"}},
		} {
			t.Run(job.name+"/"+test.name, func(t *testing.T) {
				// Arrange
				dir := t.TempDir()
				script, calls := filepath.Join(dir, "step.sh"), filepath.Join(dir, "calls")
				if err := os.WriteFile(script, []byte(step), 0o600); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(bash, "--noprofile", "--norc", "-eo", "pipefail", script)
				cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"), "STUB_CALLS="+filepath.ToSlash(calls),
					"RUNNER_TEMP="+filepath.ToSlash(dir), "TESTS="+test.tests, job.except+"=./internal/a", "PORT_LAYER_SKIPS=# why\nTestSkipped\n")

				// Act
				out, err := cmd.CombinedOutput()

				// Assert
				if err != nil {
					t.Fatalf("the step failed: %v\n%s", err, out)
				}
				recorded, _ := os.ReadFile(calls)
				var handed []string
				for line := range strings.Lines(string(recorded)) {
					if line == "go list\n" {
						t.Errorf("the step ran go list with no package, which names the root package\n%s", recorded)
					}
					// The packages follow the flags, which end with -timeout's.
					if fields := strings.Fields(line); fields[0] == "citest" {
						if timeout := slices.Index(fields, "-timeout"); timeout >= 0 {
							handed = fields[timeout+2:]
						}
					}
				}
				if !slices.Equal(handed, test.want) {
					t.Errorf("the step handed citest %q, want %q\n%s\n%s", handed, test.want, recorded, out)
				}
			})
		}
	}
}

// runDraftStep runs a draft job's step as GitHub Actions runs a bash step,
// with a stand-in gh that says the pull request is or is not a draft, or
// fails: the step gives the job its draft output from what gh read, and a
// read that fails fails the step, so its draft output is empty and every
// other job runs.
func runDraftStep(t *testing.T, script string) {
	t.Helper()
	bash := gitBash(t)
	stubs := t.TempDir()
	stub := "#!/bin/sh\necho \"$*\" >> \"$STUB_GH_CALLS\"\ncase \"$STUB_GH\" in\nfail) echo 'gh: HTTP 502' >&2; exit 1 ;;\n*) echo \"$STUB_GH\" ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(stubs, "gh"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		gh, want string
		isFailed bool
	}{
		{"true", "draft=true", false},
		{"false", "draft=false", false},
		{"fail", "", true},
	} {
		t.Run("gh says "+test.gh, func(t *testing.T) {
			// Arrange
			dir := t.TempDir()
			step := filepath.Join(dir, "step.sh")
			if err := os.WriteFile(step, []byte(script), 0o600); err != nil {
				t.Fatal(err)
			}
			output, calls := filepath.Join(dir, "output"), filepath.Join(dir, "calls")
			cmd := exec.Command(bash, "--noprofile", "--norc", "-eo", "pipefail", step)
			cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"), "GITHUB_OUTPUT="+output, "GH_TOKEN=token", "PULL_REQUEST=repos/o/r/pulls/7", "STUB_GH="+test.gh, "STUB_GH_CALLS="+calls)

			// Act
			out, err := cmd.CombinedOutput()

			// Assert
			said, _ := os.ReadFile(output)
			asked, _ := os.ReadFile(calls)
			if strings.TrimSpace(string(asked)) != "api repos/o/r/pulls/7 --jq .draft" {
				t.Errorf("the step asked gh %q, want the pull request's draft field", asked)
			}
			if test.isFailed {
				if err == nil || strings.Contains(string(said), "draft=") {
					t.Errorf("a read that failed: step err %v, output %q, want the step failed and no draft output\n%s", err, said, out)
				}
				return
			}
			if err != nil || strings.TrimSpace(string(said)) != test.want {
				t.Errorf("step err %v, output %q, want %q\n%s", err, said, test.want, out)
			}
		})
	}
}

// The required check passes only when the plan succeeded and every job it
// started succeeded: one that failed or was cancelled fails it, and so does
// one that was skipped, unless this is a pull request's own run and the plan
// said to leave that job out. A plan that failed, or that did not say true or
// false for each job, leaves nothing out, and neither does any plan in a
// merge train's run or a run on main. A check that needs nothing fails.
func TestGoWorkflowsRequiredCheckPassesOnlyWhenEveryJobSucceeded(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh.exe")
	if err != nil {
		t.Skip("the step runs in PowerShell 7, which is not installed")
	}
	step := workflowStep(t, filepath.Join(".github", "workflows", "go.yml"), "test", "Require every job to have passed")
	// needs is the needs context as GitHub hands it to the step: the plan
	// with what it said, and each other job's result.
	// The plan says the Linux and macOS jobs start when it starts go jobs,
	// and they end as the go jobs did, unless a case says otherwise
	// (withSaid, withBuild).
	needs := func(plan, frontend, browser, goJobs, saidFrontend, saidBrowser, saidGo string) string {
		saidBuilds := "true"
		switch saidGo {
		case "[]":
			saidBuilds = "false"
		case "":
			saidBuilds = ""
		}
		outputs, _ := json.Marshal(map[string]string{"frontend": saidFrontend, "browser": saidBrowser, "go": saidGo, "linux": saidBuilds, "macos": saidBuilds})
		return fmt.Sprintf(`{"plan":{"result":%q,"outputs":%s},"frontend":{"result":%q,"outputs":{}},"browser":{"result":%q,"outputs":{}},"go":{"result":%q,"outputs":{}},"linux":{"result":%q,"outputs":{}},"macos":{"result":%q,"outputs":{}}}`, plan, outputs, frontend, browser, goJobs, goJobs, goJobs)
	}
	// withSaid has the plan say value for output.
	withSaid := func(output, value, results string) string {
		var parsed map[string]map[string]any
		if err := json.Unmarshal([]byte(results), &parsed); err != nil {
			t.Fatal(err)
		}
		parsed["plan"]["outputs"].(map[string]any)[output] = value
		changed, err := json.Marshal(parsed)
		if err != nil {
			t.Fatal(err)
		}
		return string(changed)
	}
	// withBuild gives the build job of results its own result.
	withBuild := func(job, result, results string) string {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(results), &parsed); err != nil {
			t.Fatal(err)
		}
		parsed[job] = map[string]any{"result": result, "outputs": map[string]any{}}
		changed, err := json.Marshal(parsed)
		if err != nil {
			t.Fatal(err)
		}
		return string(changed)
	}
	// withDraft adds the draft job, with its result, to results.
	withDraft := func(result, results string) string {
		return fmt.Sprintf(`{"draft":{"result":%q,"outputs":{}},`, result) + strings.TrimPrefix(results, "{")
	}
	// withNamed has the plan name the browser specs specs and gives the job
	// that runs them result.
	withNamed := func(specs, result, results string) string {
		type job struct {
			Result  string            `json:"result"`
			Outputs map[string]string `json:"outputs"`
		}
		var parsed map[string]job
		if err := json.Unmarshal([]byte(results), &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed["plan"].Outputs == nil {
			t.Fatalf("the plan in %s has no outputs", results)
		}
		parsed["plan"].Outputs["browser_specs"] = specs
		parsed["browser-named"] = job{Result: result, Outputs: map[string]string{}}
		changed, err := json.Marshal(parsed)
		if err != nil {
			t.Fatal(err)
		}
		return string(changed)
	}
	const all = `[{"shard":"rest"}]`
	for name, test := range map[string]struct {
		results string
		// isOwnRun says the run is a pull request's own.
		isOwnRun bool
		wantOK   bool
	}{
		"every job succeeded":                                    {needs("success", "success", "success", "success", "true", "true", all), true, true},
		"every job succeeded in a train's run":                   {needs("success", "success", "success", "success", "true", "true", all), false, true},
		"a job failed":                                           {needs("success", "success", "success", "failure", "true", "true", all), true, false},
		"a job was cancelled":                                    {needs("success", "cancelled", "success", "success", "true", "true", all), true, false},
		"a job the plan started was skipped":                     {needs("success", "success", "skipped", "success", "true", "true", all), true, false},
		"the jobs the plan left out were skipped":                {needs("success", "skipped", "skipped", "success", "false", "false", all), true, true},
		"the go jobs the plan left out were skipped":             {needs("success", "success", "success", "skipped", "true", "true", "[]"), true, true},
		"every job was left out, as for a change to a document":  {needs("success", "skipped", "skipped", "skipped", "false", "false", "[]"), true, true},
		"a job the plan left out failed all the same":            {needs("success", "failure", "skipped", "success", "false", "false", all), true, false},
		"a job was left out of a train's run":                    {needs("success", "skipped", "skipped", "success", "false", "false", all), false, false},
		"the go jobs were left out of a train's run":             {needs("success", "success", "success", "skipped", "true", "true", "[]"), false, false},
		"the plan failed and every job was skipped":              {needs("failure", "skipped", "skipped", "skipped", "", "", ""), true, false},
		"the plan was skipped":                                   {needs("skipped", "skipped", "skipped", "skipped", "false", "false", "[]"), true, false},
		"the plan said nothing and every job was skipped":        {needs("success", "skipped", "skipped", "skipped", "", "", ""), true, false},
		"the plan said something that is neither true nor false": {needs("success", "skipped", "success", "success", "no", "true", all), true, false},
		"no job at all":                                          {`{}`, true, false},
		"the draft job read a pull request that is ready now":    {withDraft("success", needs("success", "success", "success", "success", "true", "true", all)), true, true},
		"the draft job could not read and every job passed":      {withDraft("failure", needs("success", "success", "success", "success", "true", "true", all)), true, true},
		"the draft job was skipped and every job passed":         {withDraft("skipped", needs("success", "success", "success", "success", "true", "true", all)), true, true},
		"the draft job could not read and a job failed":          {withDraft("failure", needs("success", "success", "success", "failure", "true", "true", all)), true, false},
		"the Linux build failed":                                 {withBuild("linux", "failure", needs("success", "success", "success", "success", "true", "true", all)), true, false},
		"the Linux build was skipped while the go jobs ran":      {withBuild("linux", "skipped", needs("success", "success", "success", "success", "true", "true", all)), true, false},
		"the Linux build was left out with the go jobs":          {withBuild("linux", "skipped", needs("success", "success", "success", "skipped", "true", "true", "[]")), true, true},
		"the Linux build was left out of a train's run":          {withBuild("linux", "skipped", needs("success", "success", "success", "success", "true", "true", all)), false, false},
		"the macOS build failed":                                 {withBuild("macos", "failure", needs("success", "success", "success", "success", "true", "true", all)), true, false},
		"the macOS build was skipped while the go jobs ran":      {withBuild("macos", "skipped", needs("success", "success", "success", "success", "true", "true", all)), true, false},
		"the macOS build was left out with the go jobs":          {withBuild("macos", "skipped", needs("success", "success", "success", "skipped", "true", "true", "[]")), true, true},
		"the macOS build was left out of a train's run":          {withBuild("macos", "skipped", needs("success", "success", "success", "success", "true", "true", all)), false, false},
		"the Linux job tested what no Windows go job had to":     {withBuild("macos", "skipped", withSaid("macos", "false", withBuild("linux", "success", withSaid("linux", "true", needs("success", "skipped", "skipped", "skipped", "false", "false", "[]"))))), true, true},
		"the plan left the Linux and macOS jobs out":             {withBuild("linux", "skipped", withSaid("linux", "false", withBuild("macos", "skipped", withSaid("macos", "false", needs("success", "success", "success", "success", "true", "true", all))))), true, true},
		"the macOS job the plan left out failed all the same":    {withBuild("macos", "failure", withSaid("macos", "false", needs("success", "success", "success", "success", "true", "true", all))), true, false},
		"the plan said nothing of the Linux job":                 {withBuild("linux", "skipped", withSaid("linux", "", needs("success", "success", "success", "success", "true", "true", all))), true, false},
		"the plan said nothing of the macOS job":                 {withSaid("macos", "", needs("success", "success", "success", "success", "true", "true", all)), true, false},
		"the specs the plan named passed in their own job":       {withNamed("tests/afk.spec.ts", "success", needs("success", "success", "skipped", "success", "true", "true", all)), true, true},
		"the specs the plan named failed":                        {withNamed("tests/afk.spec.ts", "failure", needs("success", "success", "skipped", "success", "true", "true", all)), true, false},
		"the named job was skipped though the plan named specs":  {withNamed("tests/afk.spec.ts", "skipped", needs("success", "success", "skipped", "success", "true", "true", all)), true, false},
		"the named job was skipped while every spec ran":         {withNamed("", "skipped", needs("success", "success", "success", "success", "true", "true", all)), true, true},
		"a train's run ran only the specs its plan named":        {withNamed("tests/afk.spec.ts", "success", needs("success", "success", "skipped", "success", "true", "true", all)), false, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange: as GitHub Actions runs a pwsh step, which stops on
			// an error.
			script := filepath.Join(t.TempDir(), "step.ps1")
			if err := os.WriteFile(script, []byte("$ErrorActionPreference = 'stop'\r\n"+step), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", script)
			cmd.Env = append(os.Environ(), "RESULTS="+test.results, fmt.Sprintf("OWN_RUN=%t", test.isOwnRun))

			// Act
			out, err := cmd.CombinedOutput()

			// Assert
			if test.wantOK && err != nil {
				t.Errorf("the check failed with every job passed: %v\n%s", err, out)
			}
			if !test.wantOK && err == nil {
				t.Errorf("the check passed:\n%s", out)
			}
		})
	}
}

// sqliteTools is a file standing in for the SQLite release: a zip holding a
// sqlite3 that says a version, or one holding nothing when it is not the
// release. It returns the file and its SHA-256 as the workflow pins one.
func sqliteTools(t *testing.T, isRelease bool) (file, sha256Hex string) {
	t.Helper()
	var packed bytes.Buffer
	archive := zip.NewWriter(&packed)
	name, content := "sqlite3.cmd", "@echo 3.54.0 standing in\r\n"
	if !isRelease {
		name, content = "readme.txt", "not the release\r\n"
	}
	entry, err := archive.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(t.TempDir(), "tools.zip")
	if err := os.WriteFile(file, packed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file, fmt.Sprintf("%x", sha256.Sum256(packed.Bytes()))
}

// The go workflow's jobs take SQLite from one pinned release, which the
// Actions cache hands over, so a run asks no outside service for it. The
// file is used only when its SHA-256 is the pinned one, whoever handed it
// over: any other is discarded and the release fetched from sqlite.org, and
// a fetch that fails is tried again after a wait, three attempts in all.
// Chocolatey's feed, which served it before, failed two jobs of run
// 38058158022 once its own three attempts ran out.
func TestGoWorkflowTakesSQLiteFromThePinnedRelease(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh.exe")
	if err != nil {
		t.Skip("the step runs in PowerShell 7, which is not installed")
	}
	step := workflowStep(t, filepath.Join(".github", "workflows", "go.yml"), "go", "Ensure SQLite integration tests can run")
	release, pinned := sqliteTools(t, true)
	other, _ := sqliteTools(t, false)
	for name, test := range map[string]struct {
		// cached is the file the cache handed over, if any, and fetches
		// what each fetch from sqlite.org brings: the release, another
		// file, or a failure.
		cached      string
		fetches     []string
		wantFetches int
		wantOK      bool
	}{
		"the cache holds the release":                   {release, nil, 0, true},
		"the cache holds nothing":                       {"", []string{"release"}, 1, true},
		"the cache holds another file":                  {other, []string{"release"}, 1, true},
		"two fetches fail, then the release":            {"", []string{"fail", "fail", "release"}, 3, true},
		"a fetch brings another file, then the release": {"", []string{"other", "release"}, 2, true},
		"sqlite.org stays down":                         {"", []string{"fail", "fail", "fail", "release"}, 3, false},
		"every fetch brings another file":               {"", []string{"other", "other", "other", "release"}, 3, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange: the runner's temp folder with what the cache
			// restored, and a fetch that brings what the case says, in
			// order. As GitHub Actions runs a pwsh step: stop on an error,
			// and end with the last native command's exit code. A wait is
			// said, not taken.
			temp := t.TempDir()
			if test.cached != "" {
				data, err := os.ReadFile(test.cached)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(temp, "sqlite-tools.zip"), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			script := filepath.Join(t.TempDir(), "step.ps1")
			body := "$ErrorActionPreference = 'stop'\r\n" +
				"function Start-Sleep { param([int]$Seconds) Write-Output \"wait $Seconds\" }\r\n" +
				"$script:fetches = @($env:FETCHES -split ',' | Where-Object { $_ })\r\n" +
				"function Invoke-WebRequest { param($Uri, $OutFile, $TimeoutSec)\r\n" +
				"  Write-Output \"asked $Uri for the release\"\r\n" +
				"  $brings, $script:fetches = $script:fetches\r\n" +
				"  if ($brings -eq 'release') { Copy-Item -LiteralPath $env:RELEASE -Destination $OutFile }\r\n" +
				"  elseif ($brings -eq 'other') { Copy-Item -LiteralPath $env:OTHER -Destination $OutFile }\r\n" +
				"  else { throw 'the server did not answer' }\r\n" +
				"}\r\n" +
				step + "\r\nif ((Test-Path -LiteralPath variable:\\LASTEXITCODE)) { exit $LASTEXITCODE }\r\n"
			if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			paths := filepath.Join(t.TempDir(), "github-path.txt")
			cmd, _, _ := installtest.StrippedCommand(t, "", nil, pwsh, "-NoProfile", "-NonInteractive", "-Command", ". '"+script+"'")
			cmd.Env = append(cmd.Env, "RUNNER_TEMP="+temp, "GITHUB_PATH="+paths, "SQLITE_URL=https://sqlite.example/tools.zip", "SQLITE_SHA256="+pinned,
				"FETCHES="+strings.Join(test.fetches, ","), "RELEASE="+release, "OTHER="+other)

			// Act
			out, err := cmd.CombinedOutput()

			// Assert
			output := string(out)
			fetches, waits := strings.Count(output, "asked https://sqlite.example/tools.zip for the release"), strings.Count(output, "wait ")
			if fetches != test.wantFetches {
				t.Errorf("the step fetched the release %d times, want %d:\n%s", fetches, test.wantFetches, output)
			}
			if wantWaits := max(fetches-1, 0); waits != wantWaits {
				t.Errorf("the step waited %d times between %d fetches, want once between each two:\n%s", waits, fetches, output)
			}
			added, _ := os.ReadFile(paths)
			tools := filepath.Join(temp, "sqlite-tools")
			if test.wantOK && (err != nil || !strings.Contains(output, "3.54.0 standing in") || !strings.Contains(string(added), tools)) {
				t.Errorf("step = %v, want the pinned sqlite3 run and %s added to the later steps' PATH (%q):\n%s", err, tools, added, output)
			}
			if !test.wantOK && (err == nil || len(added) != 0) {
				t.Errorf("step = %v with %q added to the later steps' PATH, want it to fail with no SQLite that is not the pinned release:\n%s", err, added, output)
			}
		})
	}
}

// The cache hands over the file the step reads, under a key that names the
// pin, so a new pin is a new entry and never the old release under the new
// hash's name.
func TestGoWorkflowKeepsThePinnedSQLiteReleaseInTheCache(t *testing.T) {
	// Arrange
	source, err := os.ReadFile(filepath.Join(".github", "workflows", "go.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct {
				Name string            `yaml:"name"`
				Uses string            `yaml:"uses"`
				Run  string            `yaml:"run"`
				With map[string]string `yaml:"with"`
				Env  map[string]string `yaml:"env"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(source, &workflow); err != nil {
		t.Fatal(err)
	}

	// Act
	restored, ensured := -1, -1
	key, pin, link := "", "", ""
	for index, step := range workflow.Jobs["go"].Steps {
		if strings.HasPrefix(step.Uses, "actions/cache@") && step.With["path"] == "${{ runner.temp }}/sqlite-tools.zip" {
			restored, key = index, step.With["key"]
		}
		if step.Name == "Ensure SQLite integration tests can run" {
			ensured, pin, link = index, step.Env["SQLITE_SHA256"], step.Env["SQLITE_URL"]
			if !strings.Contains(step.Run, "Join-Path $env:RUNNER_TEMP sqlite-tools.zip") || strings.Contains(step.Run, "choco") {
				t.Errorf("the step does not read the file the cache restores, or asks Chocolatey:\n%s", step.Run)
			}
		}
	}

	// Assert
	if restored < 0 || ensured < restored {
		t.Fatalf("the go job restores the release in step %d and uses it in step %d, want it restored first", restored, ensured)
	}
	version := strings.TrimSuffix(link[strings.LastIndex(link, "-")+1:], ".zip")
	if len(pin) != 64 || !strings.HasPrefix(link, "https://www.sqlite.org/") || version == "" || !strings.Contains(key, version) || !strings.HasSuffix(key, "-"+pin[:16]) {
		t.Errorf("the cache key %q, the release %q and its SHA-256 %q: want a release of sqlite.org, and a key that names its version and ends with the first 16 characters of its SHA-256", key, link, pin)
	}
}

// A push whose plan found a pull request run that passed its exact tree on
// the same main started no job, and its check passes naming that run. A plan
// that says so on any other event, or names no run, passes nothing: only a
// push reads the records, and only by a run's number.
func TestGoWorkflowsRequiredCheckPassesAPushWhoseTreeAPullRequestRunPassed(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh.exe")
	if err != nil {
		t.Skip("the step runs in PowerShell 7, which is not installed")
	}
	step := workflowStep(t, filepath.Join(".github", "workflows", "go.yml"), "test", "Require every job to have passed")
	reused := func(plan, run string) string {
		outputs, _ := json.Marshal(map[string]string{"frontend": "false", "browser": "false", "go": "[]", "linux": "false", "macos": "false", "everything": "false", "reused": run})
		return fmt.Sprintf(`{"plan":{"result":%q,"outputs":%s},"frontend":{"result":"skipped","outputs":{}},"browser":{"result":"skipped","outputs":{}},"go":{"result":"skipped","outputs":{}},"linux":{"result":"skipped","outputs":{}},"macos":{"result":"skipped","outputs":{}}}`, plan, outputs)
	}
	for name, test := range map[string]struct {
		results, event string
		wantOK         bool
	}{
		"a push whose tree a pull request run passed": {reused("success", "38578690102"), "push", true},
		"a push whose plan named no run":              {reused("success", ""), "push", false},
		"a push whose plan named something but a run": {reused("success", "run=7"), "push", false},
		"a push whose plan failed":                    {reused("failure", "38578690102"), "push", false},
		"a train's run that says it reused one":       {reused("success", "38578690102"), "pull_request", false},
		"a merge queue run that says it reused one":   {reused("success", "38578690102"), "merge_group", false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			script := filepath.Join(t.TempDir(), "step.ps1")
			if err := os.WriteFile(script, []byte("$ErrorActionPreference = 'stop'\r\n"+step), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", script)
			cmd.Env = append(os.Environ(), "RESULTS="+test.results, "OWN_RUN=false", "EVENT="+test.event)

			// Act
			out, err := cmd.CombinedOutput()

			// Assert
			if test.wantOK && (err != nil || !strings.Contains(string(out), "pull request run 38578690102 passed this tree")) {
				t.Errorf("the check failed or named no run: %v\n%s", err, out)
			}
			if !test.wantOK && err == nil {
				t.Errorf("the check passed:\n%s", out)
			}
		})
	}
}

// The install workflow's steps run scripts under tests/, and those run others
// beside them, such as Start-HiddenServer's. A pull request that changes only
// one of those runs no install job unless the workflow's paths name it, so its
// change reaches main untried. Every file under tests/ the workflow names
// outside a comment, or that a file it reaches names, is in the paths of its
// pull_request and push triggers. A name that starts at tests/ is the
// checkout's, as the steps run it, and any other is beside the file that
// names it, as a script names one by $PSScriptRoot.
func TestInstallWorkflowRunsWhenAScriptItsStepsReachChanges(t *testing.T) {
	// Arrange
	source, err := os.ReadFile(filepath.Join(".github", "workflows", "install.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On struct {
			PullRequest struct {
				Paths []string `yaml:"paths"`
			} `yaml:"pull_request"`
			Push struct {
				Paths []string `yaml:"paths"`
			} `yaml:"push"`
		} `yaml:"on"`
	}
	if err := yaml.Unmarshal(source, &workflow); err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{}
	if err := filepath.WalkDir("tests", func(file string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files[filepath.ToSlash(file)] = true
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`[\w.\\/-]+`)
	comment := regexp.MustCompile(`(?m)^\s*#.*$`)

	// Act
	reached := map[string]bool{}
	for queue := []string{".github/workflows/install.yml"}; len(queue) > 0; queue = queue[1:] {
		text, err := os.ReadFile(queue[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, found := range name.FindAllString(comment.ReplaceAllString(string(text), ""), -1) {
			file := strings.TrimPrefix(strings.ReplaceAll(found, `\`, "/"), "./")
			if !strings.HasPrefix(file, "tests/") {
				file = path.Join(path.Dir(queue[0]), file)
			}
			if file = path.Clean(file); files[file] && !reached[file] {
				reached[file] = true
				queue = append(queue, file)
			}
		}
	}

	// Assert
	// hidden_server.py is named only by hidden_server.ps1, which the
	// workflow and the scripts it runs name, so a walk that reached it
	// followed names through the files.
	if !reached["tests/hidden_server.py"] {
		t.Fatalf("the walk from install.yml reached no tests/hidden_server.py, only %v", slices.Sorted(maps.Keys(reached)))
	}
	for _, trigger := range []struct {
		name  string
		paths []string
	}{{"pull_request", workflow.On.PullRequest.Paths}, {"push", workflow.On.Push.Paths}} {
		for _, file := range slices.Sorted(maps.Keys(reached)) {
			// GitHub reads * within one folder and ** across folders.
			if !slices.ContainsFunc(trigger.paths, func(pattern string) bool {
				expression := strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*\*`, ".*")
				return regexp.MustCompile("^" + strings.ReplaceAll(expression, `\*`, "[^/]*") + "$").MatchString(file)
			}) {
				t.Errorf("a change to %s runs no install job on %s: none of its paths matches it", file, trigger.name)
			}
		}
	}
}

// The installs wait on reuse, which runs only on a push, and a skipped job
// skips every job after it unless the job's condition says otherwise: the
// first pull request run of this record left none, its passed job skipped
// though both installs passed. So passed reads the installs' and the
// update's own results and runs on a pull request only when each succeeded.
func TestInstallWorkflowRecordsARunOnlyWhenEveryInstallAndTheUpdatePassed(t *testing.T) {
	// Arrange
	source, err := os.ReadFile(filepath.Join(".github", "workflows", "install.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			If    string          `yaml:"if"`
			Needs goWorkflowNeeds `yaml:"needs"`
		} `yaml:"jobs"`
	}

	// Act
	if err := yaml.Unmarshal(source, &workflow); err != nil {
		t.Fatal(err)
	}
	passed := workflow.Jobs["passed"]

	// Assert
	if !slices.Equal(passed.Needs, goWorkflowNeeds{"one-line", "dev", "update"}) {
		t.Errorf("passed needs %v, want both installs and the update", passed.Needs)
	}
	for _, want := range []string{"!cancelled()", "github.event_name == 'pull_request'", "needs.one-line.result == 'success'", "needs.dev.result == 'success'", "needs.update.result == 'success'"} {
		if !strings.Contains(passed.If, want) {
			t.Errorf("passed runs if %q, which lacks %q", passed.If, want)
		}
	}
}
