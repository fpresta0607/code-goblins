package gatetest

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// JobTable says what can change the result of each job of the CI workflow:
// the go workflow keeps it, as JSON, beside the jobs it describes.
type JobTable struct {
	// Frontend is the job that checks, builds and licenses the board, and
	// Browser the jobs that run its browser tests.
	Frontend JobRule `json:"frontend"`
	Browser  JobRule `json:"browser"`
	// Go are the jobs that test the Go packages, one to an entry.
	Go []Shard `json:"go"`
}

// JobRule names what a job reads beside the Go packages it tests: the files
// Paths name, as a policy's patterns name them, and the packages in the
// directories Packages names, written ./dir from the repository root.
type JobRule struct {
	Paths    []string `json:"paths"`
	Packages []string `json:"packages,omitempty"`
}

// Shard is one job of the Go tests: the packages it tests, as directories
// written ./dir and separated by spaces, or for the job that tests every
// other package the directories it leaves to the others, and the pattern
// naming the tests it runs or skips when it shares a package.
type Shard struct {
	Shard    string `json:"shard"`
	Packages string `json:"packages,omitempty"`
	Except   string `json:"except,omitempty"`
	Run      string `json:"run,omitempty"`
	Skip     string `json:"skip,omitempty"`
}

// Jobs are the jobs a pull request's own CI run starts for its change, and
// why. A merge train's run and a run on the default branch start every job
// and ask no one.
type Jobs struct {
	// Everything says the change can alter any job, so all of them run, and
	// Why says what about the change decides the run's breadth.
	Everything bool
	Why        string
	Frontend   bool
	Browser    bool
	Go         []Shard
	// Linux and MacOS say whether the Linux and macOS jobs run, and
	// LinuxPackages and MacOSPackages the packages each tests, written ./dir:
	// nil when it tests every package outside its exceptions, as it does in a
	// run that starts every job.
	Linux, MacOS                 bool
	LinuxPackages, MacOSPackages []string
}

// Ports are what the Linux and macOS jobs leave out, as the workflow lists
// them: the packages each tests nowhere yet, written ./dir, and the tests the
// Linux job skips by name. A pull request's own run tests on Windows what
// the Linux job leaves out.
type Ports struct {
	LinuxExcept, MacOSExcept []string
	LinuxSkips               []string
}

// ParsePorts reads the workflow's lists: each exception list as packages
// apart by spaces or lines, and the skips one test name a line, where a line
// that starts with # says why.
func ParsePorts(linuxExcept, macOSExcept, linuxSkips string) Ports {
	ports := Ports{LinuxExcept: strings.Fields(linuxExcept), MacOSExcept: strings.Fields(macOSExcept)}
	for line := range strings.Lines(linuxSkips) {
		if name := strings.TrimSpace(line); name != "" && !strings.HasPrefix(name, "#") {
			ports.LinuxSkips = append(ports.LinuxSkips, name)
		}
	}
	return ports
}

// workflowFolder holds the workflows: one decides what every run does.
const workflowFolder = ".github/"

// ChooseJobs names the jobs of table that plan's change can alter, for a
// plan made at the affected level. planner is the directory, written ./dir,
// of the program that asks, whose own change is a change to the rule.
//
// Every job runs when the rule cannot be trusted to narrow the run: the
// change requires the full level (a module file changed, the policy cannot be
// read, or a changed file is one the policy does not account for), or it
// changes the rule itself, which is a workflow, the policy, or the planner or
// a package it imports. What the rule cannot be sure of widens the run.
//
// Otherwise the run tests the packages the change reaches, as the merge
// train tests every package before anything lands. The Linux job, the
// quickest, runs when the change reaches any package: it builds and vets
// every package and tests each reached one it builds, outside its
// exceptions. A Windows job of its own packages runs when the change reaches
// one of them, and the job that tests every other package tests only the
// reached ones Linux cannot stand in for: those whose Windows build differs
// from Linux's, those Linux leaves out, and those holding a test it skips.
// The macOS job runs when the change reaches a package whose macOS build
// differs from Linux's, and tests those outside its exceptions. The frontend
// and browser jobs run when a file their rule names changed or the change
// reaches a package their rule names.
//
// A change whose Go files Windows builds as Linux does, none asking
// runtime.GOOS, leaves Windows to Linux on every package Linux tests, the
// Windows-only tests in them included, which the merge train's run tests
// before anything lands: a Windows job then runs only for a reached package
// Linux builds no file of, or leaves out, and tests only those. Likewise the
// macOS job runs only for a change with a Go file macOS builds otherwise than
// Linux. A changed Go file the rule cannot read counts as built otherwise on
// both, and a reached package it cannot read is tested on both whatever the
// change.
func ChooseJobs(plan Plan, table JobTable, ports Ports, planner string) Jobs {
	reached := map[string]bool{}
	for _, choice := range plan.Choices {
		reached["."+strings.TrimPrefix(choice.ImportPath, plan.Module)] = true
	}
	everything := func(why string) Jobs {
		return Jobs{Everything: true, Why: why, Frontend: true, Browser: true, Go: slices.Clone(table.Go), Linux: true, MacOS: true}
	}
	switch {
	case plan.Required == Full:
		return everything(plan.Why)
	case slices.Contains(plan.Changed, PolicyPath):
		return everything(PolicyPath + " changed, which is the policy this rule reads")
	case slices.ContainsFunc(plan.Changed, func(file string) bool { return strings.HasPrefix(file, workflowFolder) }):
		return everything("a workflow changed, which decides what every run does")
	case reached[planner]:
		return everything("the change reaches " + planner + ", which is this rule's own code")
	}
	isFolded := fsx.FoldsCase(plan.Root)
	jobs := Jobs{
		Why:      fmt.Sprintf("the change reaches %d of the module's packages", len(reached)),
		Frontend: table.Frontend.reads(plan.Changed, reached, isFolded),
		Browser:  table.Browser.reads(plan.Changed, reached, isFolded),
	}
	dirs := slices.Sorted(maps.Keys(reached))
	builds := map[string]systems{}
	for _, dir := range dirs {
		builds[dir] = readSystems(plan.Root, dir, ports.LinuxSkips)
	}
	isWindowsChange, isMacOSChange := readChange(plan.Root, plan.Changed)
	isForWindows := func(dir string) bool {
		isLinuxTested := builds[dir].isLinux && !slices.Contains(ports.LinuxExcept, dir)
		return builds[dir].isWindowsApart && (isWindowsChange || builds[dir].isUnread || !isLinuxTested) || slices.Contains(ports.LinuxExcept, dir)
	}
	for _, shard := range table.Go {
		if shard.Except == "" {
			if slices.ContainsFunc(strings.Fields(shard.Packages), func(dir string) bool { return reached[dir] && (isWindowsChange || isForWindows(dir)) }) {
				jobs.Go = append(jobs.Go, shard)
			}
			continue
		}
		others := strings.Fields(shard.Except)
		var windows []string
		for _, dir := range dirs {
			if !slices.Contains(others, dir) && isForWindows(dir) {
				windows = append(windows, dir)
			}
		}
		if len(windows) > 0 {
			shard.Packages, shard.Except = strings.Join(windows, " "), ""
			jobs.Go = append(jobs.Go, shard)
		}
	}
	jobs.Linux, jobs.LinuxPackages = len(dirs) > 0, []string{}
	jobs.MacOSPackages = []string{}
	for _, dir := range dirs {
		if builds[dir].isLinux && !slices.Contains(ports.LinuxExcept, dir) {
			jobs.LinuxPackages = append(jobs.LinuxPackages, dir)
		}
		if (isMacOSChange || builds[dir].isUnread) && builds[dir].isMacOSApart {
			jobs.MacOS = true
			if builds[dir].isMacOS && !slices.Contains(ports.MacOSExcept, dir) {
				jobs.MacOSPackages = append(jobs.MacOSPackages, dir)
			}
		}
	}
	return jobs
}

// reads reports whether a change to changed that reaches the packages in
// reached can alter the job, its files named as matches names them.
func (r JobRule) reads(changed []string, reached map[string]bool, isFolded bool) bool {
	return slices.ContainsFunc(r.Packages, func(dir string) bool { return reached[dir] }) ||
		slices.ContainsFunc(changed, func(file string) bool {
			return slices.ContainsFunc(r.Paths, func(pattern string) bool { return matches(pattern, file, isFolded) })
		})
}
