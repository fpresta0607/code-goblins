package gatetest

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"gopkg.in/yaml.v3"
)

// planner is the directory of the program that asks the rule in CI.
const planner = "./tools/ciplan"

// repository is this repository as the rule reads it in CI: its packages as
// go list reports them for Windows, its policy, the files it tracks and its
// workflow's table of jobs.
type repository struct {
	root, module, policy string
	packages             []Package
	tracked              []string
	table                JobTable
}

// windowsGraph runs a program with GOOS=windows whatever system runs the
// test. The workflow's table of jobs and config/verify.json describe the
// Windows jobs, which test packages only Windows builds, so a test of them
// reads the package graph go list reports for Windows, not the one of the
// system it runs on.
type windowsGraph struct{}

func (windowsGraph) Run(ctx context.Context, req execx.Request) (execx.Result, error) {
	req.Env = append(os.Environ(), "GOOS=windows")
	return execx.OSRunner{}.Run(ctx, req)
}

var readRepository = sync.OnceValues(func() (repository, error) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return repository{}, err
	}
	repo := repository{root: fsx.LongPath(root)}
	policy, err := os.ReadFile(filepath.Join(repo.root, filepath.FromSlash(PolicyPath)))
	if err != nil {
		return repository{}, err
	}
	repo.policy = string(policy)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	listed, err := output(ctx, windowsGraph{}, repo.root, "go", "list", "-e", "-json="+listFields, "./...")
	if err != nil {
		return repository{}, err
	}
	if repo.packages, err = decodePackages(strings.NewReader(listed)); err != nil {
		return repository{}, err
	}
	module, err := output(ctx, execx.OSRunner{}, repo.root, "go", "list", "-m", "-f", "{{.Path}}")
	if err != nil {
		return repository{}, err
	}
	repo.module = strings.TrimSpace(module)
	tracked, err := output(ctx, execx.OSRunner{}, repo.root, "git", "ls-files", "-z")
	if err != nil {
		return repository{}, err
	}
	repo.tracked = names(tracked)
	source, err := os.ReadFile(filepath.Join(repo.root, ".github", "workflows", "go.yml"))
	if err != nil {
		return repository{}, err
	}
	var workflow struct {
		Env struct {
			Jobs string `yaml:"JOBS"`
		} `yaml:"env"`
	}
	if err := yaml.Unmarshal(source, &workflow); err != nil {
		return repository{}, err
	}
	decoder := json.NewDecoder(strings.NewReader(workflow.Env.Jobs))
	decoder.DisallowUnknownFields()
	return repo, decoder.Decode(&repo.table)
})

// jobsFor are the jobs a pull request that changed files starts, by name,
// with the plan they follow from.
func (r repository) jobsFor(changed ...string) (Jobs, []string) {
	plan := build(findings{
		base:      "1111111111111111111111111111111111111111",
		commit:    "2222222222222222222222222222222222222222",
		root:      r.root,
		module:    r.module,
		changed:   changed,
		packages:  r.packages,
		policy:    r.policy,
		hasPolicy: true,
	}, Affected)
	jobs := ChooseJobs(plan, r.table, planner)
	var started []string
	if jobs.Frontend {
		started = append(started, "frontend")
	}
	if jobs.Browser {
		started = append(started, "browser")
	}
	for _, shard := range jobs.Go {
		started = append(started, "go ("+shard.Shard+")")
	}
	if jobs.OtherSystems {
		started = append(started, "linux", "macos")
	}
	return jobs, started
}

// every are all the jobs of the table, by name, then the Linux and macOS
// jobs.
func (r repository) every() []string {
	started := []string{"frontend", "browser"}
	for _, shard := range r.table.Go {
		started = append(started, "go ("+shard.Shard+")")
	}
	return append(started, "linux", "macos")
}

// The rule a pull request's own run follows, on this repository as it is:
// for a change to the named files, the jobs that must start and the jobs
// that must not. Each file is one the repository tracks, so no case passes
// on a path that names nothing.
func TestAPullRequestsRunStartsTheJobsItsChangeCanAlter(t *testing.T) {
	repo, err := readRepository()
	if err != nil {
		t.Fatal(err)
	}
	goJobs := repo.every()[2:]
	for name, test := range map[string]struct {
		changed  []string
		starts   []string
		leaveOut []string
	}{
		"a board change":                                {[]string{"frontend/src/App.tsx"}, []string{"frontend", "browser"}, goJobs},
		"a browser spec":                                {[]string{"frontend/tests/afk.spec.ts"}, []string{"frontend", "browser"}, goJobs},
		"the Go renderer a browser spec builds":         {[]string{"internal/afk/page.go"}, []string{"browser", "go (rest)"}, []string{"frontend", "go (conpty)", "linux", "macos"}},
		"the report page the Go renderer embeds":        {[]string{"internal/afk/page.html"}, []string{"browser", "go (rest)"}, []string{"frontend", "go (conpty)"}},
		"a dependency of the Go renderer":               {[]string{"internal/disk/disk.go"}, []string{"browser", "go (rest)"}, []string{"frontend", "go (conpty)"}},
		"a Go change in a package of the rest job":      {[]string{"internal/train/engine.go"}, []string{"go (rest)", "go (cmd-goblins-1)", "go (cmd-goblins-2)"}, []string{"frontend", "browser", "linux", "macos"}},
		"a Go change in a package with jobs of its own": {[]string{"internal/conpty/conpty_windows.go"}, []string{"go (conpty)", "go (rest)"}, []string{"browser", "linux", "macos"}},
		"a Go file named for Linux":                     {[]string{"internal/host/launch_linux.go"}, []string{"go (rest)", "linux", "macos"}, []string{"frontend", "browser"}},
		"a Go file named for macOS":                     {[]string{"internal/host/launch_darwin.go"}, []string{"go (rest)", "linux", "macos"}, []string{"frontend", "browser"}},
		"a Go file whose build line leaves out Windows": {[]string{"internal/localsocket/folder.go"}, []string{"go (rest)", "linux", "macos"}, []string{"frontend", "browser"}},
		"a document nothing reads":                      {[]string{"CONTRIBUTING.md"}, nil, repo.every()},
		"the README the root and goblins tests read":    {[]string{"README.md"}, []string{"go (rest)", "go (cmd-goblins-1)", "go (cmd-goblins-2)", "go (cmd-goblins-3)"}, []string{"frontend", "browser", "go (conpty)"}},
		"a document the binary embeds":                  {[]string{"AGENTS.md"}, []string{"go (rest)", "go (cmd-goblins-1)", "go (cmd-goblins-2)"}, []string{"frontend", "browser"}},
		"a file a browser spec reads":                   {[]string{"cmd/goblins-window/notes.go"}, []string{"browser", "go (rest)"}, []string{"go (conpty)"}},
		"the page served where no board is built":       {[]string{"internal/boardweb/dist/index.html"}, []string{"browser", "frontend", "go (rest)"}, nil},
		"the licence notices":                           {[]string{"THIRD_PARTY_NOTICES"}, []string{"frontend"}, append([]string{"browser"}, goJobs...)},
		"the licence check's own code":                  {[]string{"tools/notices/main.go"}, []string{"frontend", "go (rest)"}, []string{"browser"}},
		"a board change and a Go change together":       {[]string{"frontend/src/App.tsx", "internal/train/engine.go"}, []string{"frontend", "browser", "go (rest)"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			for _, file := range test.changed {
				if !slices.Contains(repo.tracked, file) {
					t.Fatalf("the repository tracks no %s, so the case proves nothing", file)
				}
			}

			// Act
			jobs, started := repo.jobsFor(test.changed...)

			// Assert
			if jobs.Everything {
				t.Fatalf("a change to %v starts every job (%s), want the rule to narrow it", test.changed, jobs.Why)
			}
			for _, job := range test.starts {
				if !slices.Contains(started, job) {
					t.Errorf("a change to %v does not start %s; it starts %v", test.changed, job, started)
				}
			}
			for _, job := range test.leaveOut {
				if slices.Contains(started, job) {
					t.Errorf("a change to %v starts %s, which nothing in it reaches; it starts %v", test.changed, job, started)
				}
			}
		})
	}
}

// The Linux and macOS jobs start on a pull request's own run for a file
// their builds read and the Windows build leaves out, and for a Go file the
// rule cannot read, as a deleted one, since what it cannot be sure of widens
// the run. A file Windows builds too, or one none of the three builds, leaves
// them to the merge train.
func TestOnlyAFileTheWindowsBuildLeavesOutStartsTheOtherSystems(t *testing.T) {
	// Arrange
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]string{
		"proc_linux.go":      "package a\n",
		"proc_darwin.go":     "package a\n",
		"socket.go":          "//go:build !windows\n\npackage a\n",
		"libproc.go":         "//go:build cgo\n\npackage a\n",
		"elsewhere.go":       "//go:build !windows && !linux && !darwin\n\npackage a\n",
		"console_windows.go": "package a\n",
		"shared.go":          "package a\n",
		"shared_test.go":     "package a\n",
		"README.md":          "a\n",
	} {
		if err := os.WriteFile(filepath.Join(root, "a", name), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for file, want := range map[string]bool{
		"a/proc_linux.go":      true,
		"a/proc_darwin.go":     true,
		"a/socket.go":          true,
		"a/libproc.go":         true,
		"a/gone.go":            true,
		"a/elsewhere.go":       false,
		"a/console_windows.go": false,
		"a/shared.go":          false,
		"a/shared_test.go":     false,
		"a/README.md":          false,
	} {
		t.Run(file, func(t *testing.T) {
			// Act
			got := onlyOtherSystemsBuild(root, file)

			// Assert
			if got != want {
				t.Errorf("onlyOtherSystemsBuild(%s) = %t, want %t", file, got, want)
			}
		})
	}
}

// What the rule cannot be sure of widens the run: a change to the rule
// itself, to a module file, or to a file the policy does not account for
// starts every job.
func TestAChangeTheRuleCannotJudgeStartsEveryJob(t *testing.T) {
	repo, err := readRepository()
	if err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]string{
		"the workflow":                           ".github/workflows/go.yml",
		"another workflow":                       ".github/workflows/install.yml",
		"the policy the rule reads":              PolicyPath,
		"the program that asks the rule":         "tools/ciplan/main.go",
		"the rule":                               "internal/gatetest/jobs.go",
		"a package the rule's program imports":   "internal/execx/execx.go",
		"a module file":                          "go.mod",
		"a file the policy does not account for": "a-new-folder/a-new-file.xyz",
		"a workflow that does not exist yet":     ".github/workflows/new.yml",
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			if isNew := strings.Contains(file, "new"); !isNew && !slices.Contains(repo.tracked, file) {
				t.Fatalf("the repository tracks no %s, so the case proves nothing", file)
			}

			// Act
			jobs, started := repo.jobsFor(file)

			// Assert
			if want := repo.every(); !jobs.Everything || !slices.Equal(started, want) {
				t.Errorf("a change to %s starts %v (everything: %t, %s), want every job: %v", file, started, jobs.Everything, jobs.Why, want)
			}
		})
	}
}

// Whatever a change reaches, a job that tests it starts: for one Go file of
// every package in turn, each package the change reaches is tested by a job
// that starts, and all of a split package's jobs start together. A table
// that named a package wrong, or a rule that dropped one, would leave a
// reached package untested on the pull request's own run.
func TestEveryPackageAChangeReachesIsTestedByAJobThatStarts(t *testing.T) {
	// Arrange
	repo, err := readRepository()
	if err != nil {
		t.Fatal(err)
	}
	own := map[string][]string{}
	rest := ""
	for _, shard := range repo.table.Go {
		for _, dir := range strings.Fields(shard.Packages) {
			own[dir] = append(own[dir], "go ("+shard.Shard+")")
		}
		if shard.Except != "" {
			rest = "go (" + shard.Shard + ")"
		}
	}
	checked := 0
	for _, pkg := range repo.packages {
		dir, err := filepath.Rel(repo.root, pkg.Dir)
		if err != nil {
			t.Fatal(err)
		}
		dir = filepath.ToSlash(dir)
		index := slices.IndexFunc(repo.tracked, func(file string) bool { return path.Dir(file) == dir && path.Ext(file) == ".go" })
		if index < 0 {
			continue
		}
		checked++

		// Act
		jobs, started := repo.jobsFor(repo.tracked[index])
		plan := build(findings{root: repo.root, module: repo.module, changed: []string{repo.tracked[index]}, packages: repo.packages, policy: repo.policy, hasPolicy: true}, Affected)

		// Assert
		if jobs.Everything {
			continue
		}
		if len(plan.Choices) == 0 {
			t.Errorf("a change to %s reaches no package", repo.tracked[index])
		}
		for _, choice := range plan.Choices {
			tests := own["."+strings.TrimPrefix(choice.ImportPath, repo.module)]
			if tests == nil {
				tests = []string{rest}
			}
			for _, job := range tests {
				if !slices.Contains(started, job) {
					t.Errorf("a change to %s reaches %s, which %s tests, and starts only %v", repo.tracked[index], choice.ImportPath, job, started)
				}
			}
		}
	}
	if rest == "" || checked < 10 {
		t.Fatalf("the check read %d packages and the rest job %q; it proves nothing unless the repository and its table were read", checked, rest)
	}
}

// The rule on a module small enough to read: a leaf package a and a package
// b that imports it, in jobs of their own, and beside them in the rest job a
// package c nothing imports, the planner and a package d it imports.
func TestChooseJobsFollowsWhatTheChangeReaches(t *testing.T) {
	table := JobTable{
		Frontend: JobRule{Paths: []string{"frontend/**", "NOTICES"}, Packages: []string{"./c"}},
		Browser:  JobRule{Paths: []string{"frontend/**", "b/page.html"}},
		Go: []Shard{
			{Shard: "a-1", Packages: "./a", Run: "One"},
			{Shard: "a-2", Packages: "./a", Skip: "One"},
			{Shard: "b", Packages: "./b"},
			{Shard: "rest", Except: "./a ./b"},
		},
	}
	policy := `{"version":1,"contracts":[{"paths":["b/page.html"],"packages":["b"],"why":"a test reads it"}],"outside":[{"paths":["frontend/**","docs/**","NOTICES"],"why":"no Go check reads these"}]}`
	for name, test := range map[string]struct {
		changed    []string
		everything bool
		want       []string
	}{
		"a leaf package starts its jobs, its importer's and the rest": {[]string{"a/a.go"}, false, []string{"go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a package nothing imports starts the rest":                   {[]string{"c/c.go"}, false, []string{"frontend", "go (rest)"}},
		"the frontend starts the frontend and the browser":            {[]string{"frontend/src/main.ts"}, false, []string{"frontend", "browser"}},
		"a file only the frontend job reads":                          {[]string{"NOTICES"}, false, []string{"frontend"}},
		"a file a spec and a Go test read":                            {[]string{"b/page.html"}, false, []string{"browser", "go (b)", "go (rest)"}},
		"a document":                                                  {[]string{"docs/guide.md"}, false, nil},
		"nothing":                                                     {nil, false, nil},
		"the planner":                                                 {[]string{"tools/ciplan/main.go"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a package the planner imports":                               {[]string{"d/d.go"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a workflow":                                                  {[]string{".github/workflows/go.yml"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"the policy":                                                  {[]string{PolicyPath}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a module file":                                               {[]string{"go.sum"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a file nothing accounts for":                                 {[]string{"mystery.bin"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a document beside a file nothing accounts for":               {[]string{"docs/guide.md", "mystery.bin"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			found := branch(test.changed...)
			found.packages = append(found.packages, pkg("d"), pkg("tools/ciplan", "example.com/repo/d"))
			found.policy, found.hasPolicy = policy, true

			// Act
			jobs := ChooseJobs(build(found, Affected), table, planner)

			// Assert
			var started []string
			if jobs.Frontend {
				started = append(started, "frontend")
			}
			if jobs.Browser {
				started = append(started, "browser")
			}
			for _, shard := range jobs.Go {
				started = append(started, "go ("+shard.Shard+")")
			}
			if jobs.Everything != test.everything || !slices.Equal(started, test.want) {
				t.Errorf("a change to %v starts %v (everything: %t, %s), want %v (everything: %t)", test.changed, started, jobs.Everything, jobs.Why, test.want, test.everything)
			}
		})
	}
}

// A policy the rule cannot read narrows nothing.
func TestChooseJobsStartsEveryJobUnderAPolicyItCannotRead(t *testing.T) {
	// Arrange
	found := branch("docs/guide.md")
	found.policy, found.hasPolicy = `{"version":99}`, true
	table := JobTable{Frontend: JobRule{Paths: []string{"frontend/**"}}, Browser: JobRule{Paths: []string{"frontend/**"}}, Go: []Shard{{Shard: "rest", Except: "./a"}}}

	// Act
	jobs := ChooseJobs(build(found, Affected), table, planner)

	// Assert
	if !jobs.Everything || !jobs.Frontend || !jobs.Browser || len(jobs.Go) != 1 {
		t.Errorf("under a policy of another version the rule starts %+v, want every job", jobs)
	}
}
