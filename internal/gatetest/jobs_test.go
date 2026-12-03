package gatetest

import (
	"context"
	"encoding/json"
	"fmt"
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
// workflow's table of jobs and lists of what the Linux and macOS jobs leave
// out.
type repository struct {
	root, module, policy string
	packages             []Package
	tracked              []string
	table                JobTable
	ports                Ports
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
			Jobs        string `yaml:"JOBS"`
			LinuxExcept string `yaml:"LINUX_EXCEPT"`
			MacOSExcept string `yaml:"MACOS_EXCEPT"`
			LinuxSkips  string `yaml:"PORT_LAYER_SKIPS"`
		} `yaml:"env"`
	}
	if err := yaml.Unmarshal(source, &workflow); err != nil {
		return repository{}, err
	}
	repo.ports = ParsePorts(workflow.Env.LinuxExcept, workflow.Env.MacOSExcept, workflow.Env.LinuxSkips)
	if len(repo.ports.LinuxExcept) == 0 || len(repo.ports.MacOSExcept) == 0 || len(repo.ports.LinuxSkips) == 0 {
		return repository{}, fmt.Errorf("the workflow's env lists no LINUX_EXCEPT, MACOS_EXCEPT or PORT_LAYER_SKIPS: %+v", repo.ports)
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
	jobs := ChooseJobs(plan, r.table, r.ports, planner)
	return jobs, started(jobs)
}

// started are the jobs that start, by name.
func started(jobs Jobs) []string {
	var names []string
	if jobs.Frontend {
		names = append(names, "frontend")
	}
	if jobs.Browser {
		names = append(names, "browser")
	}
	for _, shard := range jobs.Go {
		names = append(names, "go ("+shard.Shard+")")
	}
	if jobs.Linux {
		names = append(names, "linux")
	}
	if jobs.MacOS {
		names = append(names, "macos")
	}
	return names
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
		"the Go renderer a browser spec builds":         {[]string{"internal/afk/page.go"}, []string{"browser", "linux"}, []string{"frontend", "go (conpty)"}},
		"the report page the Go renderer embeds":        {[]string{"internal/afk/page.html"}, []string{"browser", "linux"}, []string{"frontend", "go (conpty)"}},
		"a dependency of the Go renderer":               {[]string{"internal/disk/disk.go"}, []string{"browser", "go (rest)", "linux"}, []string{"frontend", "go (conpty)"}},
		"a Go change in a package of the rest job":      {[]string{"internal/train/engine.go"}, []string{"go (rest)", "linux"}, []string{"frontend", "browser", "go (conpty)", "go (cmd-goblins-1)", "macos"}},
		"a Go change in a package with jobs of its own": {[]string{"internal/conpty/conpty_windows.go"}, []string{"go (conpty)", "go (rest)"}, []string{"browser"}},
		"a Go file named for Linux":                     {[]string{"internal/host/launch_linux.go"}, []string{"go (rest)", "linux", "macos"}, []string{"frontend", "browser"}},
		"a Go file named for macOS":                     {[]string{"internal/host/launch_darwin.go"}, []string{"go (rest)", "linux", "macos"}, []string{"frontend", "browser"}},
		"a Go file whose build line leaves out Windows": {[]string{"internal/localsocket/folder.go"}, []string{"go (rest)", "linux"}, []string{"frontend", "browser", "macos"}},
		"a document nothing reads":                      {[]string{"CONTRIBUTING.md"}, nil, repo.every()},
		"the README the root and goblins tests read":    {[]string{"README.md"}, []string{"linux"}, []string{"frontend", "browser", "go (conpty)", "go (rest)", "go (cmd-goblins-1)"}},
		"a document the binary embeds":                  {[]string{"AGENTS.md"}, []string{"go (rest)", "linux"}, []string{"frontend", "browser", "go (cmd-goblins-1)"}},
		"a file a browser spec reads":                   {[]string{"cmd/goblins-window/notes.go"}, []string{"browser", "go (rest)"}, []string{"go (conpty)"}},
		"the page served where no board is built":       {[]string{"internal/boardweb/dist/index.html"}, []string{"browser", "frontend", "linux"}, []string{"go (rest)", "go (cmd-goblins-1)", "go (supervisor-1)"}},
		"the licence notices":                           {[]string{"THIRD_PARTY_NOTICES"}, []string{"frontend"}, append([]string{"browser"}, goJobs...)},
		"the licence check's own code":                  {[]string{"tools/notices/main.go"}, []string{"frontend", "linux"}, []string{"browser", "go (rest)"}},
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
					t.Errorf("a change to %v starts %s, which it has no need of; it starts %v", test.changed, job, started)
				}
			}
		})
	}
}

// Each system tests the reached packages only it can: Linux, the quickest,
// every one it builds outside its exceptions, Windows' rest job those Linux
// cannot stand in for, and macOS those it builds otherwise than Linux. A
// package the rule cannot read is tested everywhere, since what it cannot be
// sure of widens the run. Each change here names a file the rule cannot
// read, which counts as one every system builds otherwise.
func TestEachSystemTestsTheReachedPackagesOnlyItCanTest(t *testing.T) {
	// Arrange
	root := t.TempDir()
	for file, source := range map[string]string{
		"same/shared.go":              "package same\n",
		"same/shared_test.go":         "package same\n\nfunc TestShared(t *testing.T) {}\n",
		"win/proc_windows.go":         "package win\n",
		"win/proc_linux.go":           "package win\n",
		"win/proc_darwin.go":          "package win\n",
		"winonly/console_windows.go":  "package winonly\n",
		"asks/read.go":                "package asks\n\nvar isWindows = runtime.GOOS == \"windows\"\n",
		"skipped/shared.go":           "package skipped\n",
		"skipped/skip_test.go":        "package skipped\n\nfunc TestWaitsOnALaterLayer(t *testing.T) {}\n",
		"excepted/shared.go":          "package excepted\n",
		"cgo/shared.go":               "package cgo\n",
		"cgo/libproc.go":              "//go:build cgo\n\npackage cgo\n",
		"macexcepted/shared.go":       "package macexcepted\n",
		"macexcepted/proc_darwin.go":  "package macexcepted\n",
		"elsewhere/shared.go":         "package elsewhere\n",
		"elsewhere/plan9.go":          "//go:build !windows && !linux && !darwin\n\npackage elsewhere\n",
		"elsewhere/README.md":         "runtime.GOOS\n",
		"same/testdata/nested/run.go": "package nested\n\nvar isWindows = runtime.GOOS == \"windows\"\n",
	} {
		file = filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	table := JobTable{Go: []Shard{{Shard: "win", Packages: "./win"}, {Shard: "rest", Except: "./win"}}}
	ports := Ports{LinuxExcept: []string{"./excepted"}, MacOSExcept: []string{"./excepted", "./macexcepted"}, LinuxSkips: []string{"TestWaitsOnALaterLayer"}}
	for name, test := range map[string]struct {
		reached                []string
		want                   []string
		rest                   string
		linuxTests, macOSTests []string
	}{
		"nothing":                                   {nil, nil, "", []string{}, []string{}},
		"a package every system builds alike":       {[]string{"same"}, []string{"linux"}, "", []string{"./same"}, []string{}},
		"a package with jobs of its own":            {[]string{"win"}, []string{"go (win)", "linux", "macos"}, "", []string{"./win"}, []string{"./win"}},
		"a package only Windows builds":             {[]string{"winonly"}, []string{"go (rest)", "linux"}, "./winonly", []string{}, []string{}},
		"a package that asks which system it is on": {[]string{"asks"}, []string{"go (rest)", "linux"}, "./asks", []string{"./asks"}, []string{}},
		"a package holding a test Linux skips":      {[]string{"skipped"}, []string{"go (rest)", "linux"}, "./skipped", []string{"./skipped"}, []string{}},
		"a package Linux leaves out":                {[]string{"excepted"}, []string{"go (rest)", "linux"}, "./excepted", []string{}, []string{}},
		"a package only a cgo build reads part of":  {[]string{"cgo"}, []string{"linux", "macos"}, "", []string{"./cgo"}, []string{"./cgo"}},
		"a package macOS leaves out":                {[]string{"macexcepted"}, []string{"linux", "macos"}, "", []string{"./macexcepted"}, []string{}},
		"a package none of the systems reads apart": {[]string{"elsewhere"}, []string{"linux"}, "", []string{"./elsewhere"}, []string{}},
		"a package the rule cannot read":            {[]string{"gone"}, []string{"go (rest)", "linux", "macos"}, "./gone", []string{"./gone"}, []string{"./gone"}},
		"several packages":                          {[]string{"win", "same", "asks", "cgo"}, []string{"go (win)", "go (rest)", "linux", "macos"}, "./asks", []string{"./asks", "./cgo", "./same", "./win"}, []string{"./cgo", "./win"}},
	} {
		t.Run(name, func(t *testing.T) {
			plan := Plan{Root: root, Module: "example.com/m", Required: Affected}
			for _, dir := range test.reached {
				plan.Changed = append(plan.Changed, dir+"/changed.go")
				plan.Choices = append(plan.Choices, Choice{ImportPath: "example.com/m/" + dir})
			}

			// Act
			jobs := ChooseJobs(plan, table, ports, planner)

			// Assert
			rest := ""
			for _, shard := range jobs.Go {
				if shard.Shard == "rest" {
					if shard.Except != "" {
						t.Errorf("the rest job tests every package but %s, want only the reached ones", shard.Except)
					}
					rest = shard.Packages
				}
			}
			if got := started(jobs); !slices.Equal(got, test.want) || rest != test.rest {
				t.Errorf("reaching %v starts %v with the rest job testing %q, want %v testing %q", test.reached, got, rest, test.want, test.rest)
			}
			if !slices.Equal(jobs.LinuxPackages, test.linuxTests) || !slices.Equal(jobs.MacOSPackages, test.macOSTests) {
				t.Errorf("reaching %v tests %v on Linux and %v on macOS, want %v and %v", test.reached, jobs.LinuxPackages, jobs.MacOSPackages, test.linuxTests, test.macOSTests)
			}
		})
	}
}

// A change whose Go files Windows and macOS each build as Linux does, and
// which asks no runtime.GOOS, leaves those systems to Linux on every package
// Linux tests: a Windows job runs only for a reached package Linux does not
// build or leaves out, and macOS runs not at all. A changed file Windows or
// macOS builds otherwise, one that asks runtime.GOOS, and one the rule cannot
// read start that system's jobs for the packages that need them, and a
// reached package the rule cannot read is tested everywhere whatever the
// change.
func TestAChangeEverySystemBuildsAlikeIsLeftToLinux(t *testing.T) {
	// Arrange
	root := t.TempDir()
	for file, source := range map[string]string{
		"win/shared.go":              "package win\n",
		"win/shared_test.go":         "package win\n\nfunc TestShared(t *testing.T) {}\n",
		"win/proc_windows.go":        "package win\n",
		"win/proc_linux.go":          "package win\n",
		"win/proc_darwin.go":         "package win\n",
		"win/asks.go":                "package win\n\nvar isWindows = runtime.GOOS == \"windows\"\n",
		"winonly/console_windows.go": "package winonly\n",
		"excepted/shared.go":         "package excepted\n",
		"win/README.md":              "runtime.GOOS\n",
	} {
		file = filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	table := JobTable{Go: []Shard{{Shard: "win", Packages: "./win"}, {Shard: "rest", Except: "./win"}}}
	ports := Ports{LinuxExcept: []string{"./excepted"}}
	for name, test := range map[string]struct {
		changed, reached []string
		want             []string
		rest             string
	}{
		"code every system builds alike":           {[]string{"win/shared.go"}, []string{"win"}, []string{"linux"}, ""},
		"a test every system builds alike":         {[]string{"win/shared_test.go"}, []string{"win"}, []string{"linux"}, ""},
		"a file no system builds as Go":            {[]string{"win/README.md"}, []string{"win"}, []string{"linux"}, ""},
		"a file only Windows builds":               {[]string{"win/proc_windows.go"}, []string{"win"}, []string{"go (win)", "linux"}, ""},
		"a file that asks which system it is on":   {[]string{"win/asks.go"}, []string{"win"}, []string{"go (win)", "linux"}, ""},
		"a file Linux builds and Windows does not": {[]string{"win/proc_linux.go"}, []string{"win"}, []string{"go (win)", "linux", "macos"}, ""},
		"a file only macOS builds":                 {[]string{"win/proc_darwin.go"}, []string{"win"}, []string{"linux", "macos"}, ""},
		"a file the rule cannot read":              {[]string{"win/gone.go"}, []string{"win"}, []string{"go (win)", "linux", "macos"}, ""},
		"a package only Windows builds":            {[]string{"win/shared.go"}, []string{"win", "winonly"}, []string{"go (rest)", "linux"}, "./winonly"},
		"a package Linux leaves out":               {[]string{"win/shared.go"}, []string{"excepted", "win"}, []string{"go (rest)", "linux"}, "./excepted"},
		"a package the rule cannot read":           {[]string{"win/shared.go"}, []string{"gone", "win"}, []string{"go (rest)", "linux", "macos"}, "./gone"},
	} {
		t.Run(name, func(t *testing.T) {
			plan := Plan{Root: root, Module: "example.com/m", Required: Affected, Changed: test.changed}
			for _, dir := range test.reached {
				plan.Choices = append(plan.Choices, Choice{ImportPath: "example.com/m/" + dir})
			}

			// Act
			jobs := ChooseJobs(plan, table, ports, planner)

			// Assert
			rest := ""
			for _, shard := range jobs.Go {
				if shard.Shard == "rest" {
					rest = shard.Packages
				}
			}
			if got := started(jobs); !slices.Equal(got, test.want) || rest != test.rest {
				t.Errorf("a change to %v reaching %v starts %v with the rest job testing %q, want %v testing %q", test.changed, test.reached, got, rest, test.want, test.rest)
			}
			if !slices.Contains(jobs.LinuxPackages, "./win") {
				t.Errorf("a change to %v tests %v on Linux, want ./win among them", test.changed, jobs.LinuxPackages)
			}
		})
	}
}

// The workflow's lists read as the jobs read them: packages apart by spaces
// or lines, and one test name a line, where a line that starts with # says
// why.
func TestParsePortsReadsTheWorkflowsLists(t *testing.T) {
	// Act
	ports := ParsePorts("./a\n./b", "./a ./b ./c", "# Layer 6, why:\n# more why\nTestOne\n\n  TestTwo  \n# Layer 7\nTestThree\n")

	// Assert
	want := Ports{LinuxExcept: []string{"./a", "./b"}, MacOSExcept: []string{"./a", "./b", "./c"}, LinuxSkips: []string{"TestOne", "TestTwo", "TestThree"}}
	if !slices.Equal(ports.LinuxExcept, want.LinuxExcept) || !slices.Equal(ports.MacOSExcept, want.MacOSExcept) || !slices.Equal(ports.LinuxSkips, want.LinuxSkips) {
		t.Errorf("ParsePorts = %+v, want %+v", ports, want)
	}
}

// Recorded change sets on this repository: a document starts nothing, the
// board starts only its own jobs, a program nothing imports is tested on
// Linux alone, and a package many others import starts each Windows job of
// theirs while the rest job tests only the packages Linux cannot stand in
// for. In each, every package Windows or macOS tests is one that system
// builds otherwise than Linux, or one Linux cannot test, and every package
// Linux tests is one it builds outside its exceptions.
func TestAPullRequestsRunTestsWhatItsChangeReachesOnTheSystemsThatNeedIt(t *testing.T) {
	repo, err := readRepository()
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		changed string
		// starts are every job the change starts, when isAll says the case
		// names them all.
		starts []string
		isAll  bool
		// onLinux are packages Linux tests and the rest job leaves to it.
		onLinux []string
	}{
		"a document":                   {"CONTRIBUTING.md", nil, true, nil},
		"the board":                    {"frontend/src/App.tsx", []string{"frontend", "browser"}, true, nil},
		"a program nothing imports":    {"tools/pushreuse/main.go", []string{"linux"}, true, []string{"./tools/pushreuse"}},
		"a package many others import": {"internal/decide/chat.go", nil, false, []string{"./internal/decide"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			if !slices.Contains(repo.tracked, test.changed) {
				t.Fatalf("the repository tracks no %s, so the case proves nothing", test.changed)
			}

			// Act
			jobs, names := repo.jobsFor(test.changed)

			// Assert
			if jobs.Everything {
				t.Fatalf("a change to %s starts every job (%s), want the rule to narrow it", test.changed, jobs.Why)
			}
			if test.isAll && !slices.Equal(names, test.starts) {
				t.Errorf("a change to %s starts %v, want %v", test.changed, names, test.starts)
			}
			for _, shard := range jobs.Go {
				if shard.Except != "" {
					t.Errorf("a change to %s starts go (%s) testing every package but %s, want only the reached ones", test.changed, shard.Shard, shard.Except)
				}
				if shard.Shard != "rest" {
					continue
				}
				for _, dir := range test.onLinux {
					if slices.Contains(strings.Fields(shard.Packages), dir) {
						t.Errorf("a change to %s tests %s on Windows, which builds it as Linux does", test.changed, dir)
					}
				}
				for _, dir := range strings.Fields(shard.Packages) {
					if built := readSystems(repo.root, dir, repo.ports.LinuxSkips); !built.isWindowsApart && !slices.Contains(repo.ports.LinuxExcept, dir) {
						t.Errorf("a change to %s tests %s on Windows, which Linux could stand in for", test.changed, dir)
					}
				}
			}
			for _, dir := range test.onLinux {
				if !slices.Contains(jobs.LinuxPackages, dir) {
					t.Errorf("a change to %s does not test %s on Linux; Linux tests %v", test.changed, dir, jobs.LinuxPackages)
				}
			}
			for _, dir := range jobs.MacOSPackages {
				if built := readSystems(repo.root, dir, repo.ports.LinuxSkips); !built.isMacOSApart || slices.Contains(repo.ports.MacOSExcept, dir) {
					t.Errorf("a change to %s tests %s on macOS, which builds it as Linux does or leaves it out", test.changed, dir)
				}
			}
			for _, dir := range jobs.LinuxPackages {
				if built := readSystems(repo.root, dir, repo.ports.LinuxSkips); !built.isLinux || slices.Contains(repo.ports.LinuxExcept, dir) {
					t.Errorf("a change to %s tests %s on Linux, which does not build it or leaves it out", test.changed, dir)
				}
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
// that starts: a package with jobs of its own in all of them together, or on
// Linux when no changed file builds otherwise on Windows, and a package of
// the rest job there or on Linux. A table that named a package
// wrong, or a rule that dropped one, would leave a reached package untested
// on the pull request's own run.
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
		isWindowsChange, _ := readChange(repo.root, []string{repo.tracked[index]})

		// Assert
		if jobs.Everything {
			continue
		}
		if len(plan.Choices) == 0 {
			t.Errorf("a change to %s reaches no package", repo.tracked[index])
		}
		for _, choice := range plan.Choices {
			dir := "." + strings.TrimPrefix(choice.ImportPath, repo.module)
			if tests := own[dir]; tests != nil {
				if !isWindowsChange && slices.Contains(jobs.LinuxPackages, dir) {
					continue
				}
				for _, job := range tests {
					if !slices.Contains(started, job) {
						t.Errorf("a change to %s reaches %s, which %s tests, and starts only %v", repo.tracked[index], choice.ImportPath, job, started)
					}
				}
				continue
			}
			isOnWindows := slices.ContainsFunc(jobs.Go, func(shard Shard) bool {
				return "go ("+shard.Shard+")" == rest && slices.Contains(strings.Fields(shard.Packages), dir)
			})
			if !isOnWindows && !slices.Contains(jobs.LinuxPackages, dir) {
				t.Errorf("a change to %s reaches %s, which neither the rest job (%v) nor Linux (%v) tests", repo.tracked[index], choice.ImportPath, jobs.Go, jobs.LinuxPackages)
			}
		}
	}
	if rest == "" || checked < 10 {
		t.Fatalf("the check read %d packages and the rest job %q; it proves nothing unless the repository and its table were read", checked, rest)
	}
}

// The rule on a module small enough to read: a leaf package a and a package
// b that imports it, in jobs of their own, and beside them in the rest job a
// package c nothing imports, the planner and a package d it imports. The
// rule reads no file of them, so each counts as one Windows builds otherwise
// than Linux, and the rest job starts for a reached package of its own.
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
		"a leaf package starts its jobs and its importer's": {[]string{"a/a.go"}, false, []string{"go (a-1)", "go (a-2)", "go (b)"}},
		"a package nothing imports starts the rest":         {[]string{"c/c.go"}, false, []string{"frontend", "go (rest)"}},
		"the frontend starts the frontend and the browser":  {[]string{"frontend/src/main.ts"}, false, []string{"frontend", "browser"}},
		"a file only the frontend job reads":                {[]string{"NOTICES"}, false, []string{"frontend"}},
		"a file a spec and a Go test read":                  {[]string{"b/page.html"}, false, []string{"browser", "go (b)"}},
		"a document":                                        {[]string{"docs/guide.md"}, false, nil},
		"nothing":                                           {nil, false, nil},
		"the planner":                                       {[]string{"tools/ciplan/main.go"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a package the planner imports":                     {[]string{"d/d.go"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a workflow":                                        {[]string{".github/workflows/go.yml"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"the policy":                                        {[]string{PolicyPath}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a module file":                                     {[]string{"go.sum"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a file nothing accounts for":                       {[]string{"mystery.bin"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
		"a document beside a file nothing accounts for":     {[]string{"docs/guide.md", "mystery.bin"}, true, []string{"frontend", "browser", "go (a-1)", "go (a-2)", "go (b)", "go (rest)"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			found := branch(test.changed...)
			found.packages = append(found.packages, pkg("d"), pkg("tools/ciplan", "example.com/repo/d"))
			found.policy, found.hasPolicy = policy, true

			// Act
			jobs := ChooseJobs(build(found, Affected), table, Ports{}, planner)

			// Assert
			got := slices.DeleteFunc(started(jobs), func(name string) bool { return name == "linux" || name == "macos" })
			if jobs.Everything != test.everything || !slices.Equal(got, test.want) {
				t.Errorf("a change to %v starts %v (everything: %t, %s), want %v (everything: %t)", test.changed, got, jobs.Everything, jobs.Why, test.want, test.everything)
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
	jobs := ChooseJobs(build(found, Affected), table, Ports{}, planner)

	// Assert
	if !jobs.Everything || !jobs.Frontend || !jobs.Browser || len(jobs.Go) != 1 || !jobs.Linux || !jobs.MacOS {
		t.Errorf("under a policy of another version the rule starts %+v, want every job", jobs)
	}
}
