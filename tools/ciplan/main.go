// Command ciplan says which jobs a pull request's own CI run starts: the ones
// its change can alter. A merge train's run and a run on the default branch
// start every job without asking, so nothing reaches the default branch that
// the full set did not test, and a pull request's run can leave a job out
// when nothing in its change reaches what that job tests.
//
// The rule is internal/gatetest's ChooseJobs over the plan the gate's own
// test step makes: the packages the change reaches under config/verify.json,
// as the base has it. The jobs and what each reads beside its Go packages
// come from JOBS in the environment, which the go workflow keeps beside its
// jobs.
//
// The Linux and macOS jobs' exceptions and skips come from LINUX_EXCEPT,
// MACOS_EXCEPT and PORT_LAYER_SKIPS beside it.
//
// It writes the workflow's outputs to standard output, go as the JSON list
// of the Go jobs, frontend, browser, linux and macos as true or false,
// everything as true when the run starts every job, which lets a run that
// passed record its tree for a push to reuse (tools/pushreuse),
// browser_specs as the browser specs the run names, and linux_packages and
// macos_packages as the JSON list of the packages the Linux and macOS jobs
// test, or nothing when they test every package, and what it decided and why
// to standard error. Run it from the repository, on the merge of a pull
// request into its base:
//
//	go run ./tools/ciplan -base HEAD^1 >> $GITHUB_OUTPUT
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/gatetest"
)

// planner is this program's own directory, as the rule names packages.
const planner = "./tools/ciplan"

func main() {
	base := flag.String("base", "HEAD^1", "the commit the change is measured from")
	flag.Parse()
	ports := gatetest.ParsePorts(os.Getenv("LINUX_EXCEPT"), os.Getenv("MACOS_EXCEPT"), os.Getenv("PORT_LAYER_SKIPS"))
	if err := run(*base, os.Getenv("JOBS"), ports, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "ciplan:", err)
		os.Exit(1)
	}
}

func run(base, table string, ports gatetest.Ports, stdout, stderr io.Writer) error {
	jobTable, err := parseTable(table)
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	plan, err := gatetest.ReadSince(ctx, execx.OSRunner{}, dir, base, gatetest.Affected)
	if err != nil {
		return err
	}
	jobs := gatetest.ChooseJobs(plan, jobTable, ports, planner)
	var specs []string
	var why string
	if jobs.Browser && !jobs.Everything {
		if specs, why, err = browserSpecs(dir, plan, jobTable); err != nil {
			return err
		}
	}
	return write(jobs, specs, why, plan, jobTable, stdout, stderr)
}

// criticalPath are the browser specs a pull request's own run names beside
// the specs that cover its change: the board opening on Home, and
// Orchestration and the Command Center arriving the first time each opens.
var criticalPath = []string{"tests/home.spec.ts (the critical path)", "tests/first-paint.spec.ts (the critical path)"}

// maxNamedSpecs is the most specs a pull request's own run names: about one
// browser job's share of the whole suite, which the run deals out to all its
// browser jobs instead when more specs cover the change.
const maxNamedSpecs = 40

// browserSpecs are the browser specs a pull request's own run names, each
// with why: the specs under dir that cover its change, by the rules the
// gate's push check picks them by, then the critical path. They are none, so
// the run runs them all, and why says so, when those rules cannot answer for
// plan's change: the browser jobs would run without its files under the
// board, which reach no Go package, or no spec covers a changed file of the
// board, such as its package.json, or more than maxNamedSpecs specs cover it.
func browserSpecs(dir string, plan gatetest.Plan, table gatetest.JobTable) (specs []string, why string, err error) {
	outside := plan
	outside.Changed = slices.DeleteFunc(slices.Clone(plan.Changed), func(file string) bool { return strings.HasPrefix(file, "frontend/") })
	if gatetest.ChooseJobs(outside, table, gatetest.Ports{}, planner).Browser {
		return nil, "the change reaches what the browser jobs read outside the board", nil
	}
	specs, _, uncovered, err := gatetest.BrowserSpecs(dir, plan.Changed)
	if err != nil {
		return nil, "", err
	}
	if len(uncovered) > 0 {
		return nil, "no spec covers frontend/" + strings.Join(uncovered, ", frontend/"), nil
	}
	for _, spec := range criticalPath {
		file, _, _ := strings.Cut(spec, " ")
		if !slices.ContainsFunc(specs, func(picked string) bool { return strings.HasPrefix(picked, file+" ") }) {
			specs = append(specs, spec)
		}
	}
	if len(specs) > maxNamedSpecs {
		return nil, fmt.Sprintf("%d specs cover the change, more than one browser job's share", len(specs)), nil
	}
	return specs, "", nil
}

// parseTable reads the workflow's table of jobs. A table with no Go job, or
// with a field this build does not know, is refused: a rule read wrong would
// leave jobs out.
func parseTable(table string) (gatetest.JobTable, error) {
	var jobTable gatetest.JobTable
	decoder := json.NewDecoder(strings.NewReader(table))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&jobTable); err != nil {
		return gatetest.JobTable{}, fmt.Errorf("JOBS in the environment is not the workflow's table of jobs: %w", err)
	}
	if len(jobTable.Go) == 0 || len(jobTable.Frontend.Paths) == 0 || len(jobTable.Browser.Paths) == 0 {
		return gatetest.JobTable{}, errors.New("JOBS in the environment names no Go job, or no path for the frontend or browser jobs")
	}
	return jobTable, nil
}

// write prints the outputs and the reasons, with specs as the browser specs
// the run names, or none when a browser job runs every spec, and why it runs
// every spec where the jobs' own reason does not say.
func write(jobs gatetest.Jobs, specs []string, why string, plan gatetest.Plan, table gatetest.JobTable, stdout, stderr io.Writer) error {
	shards, err := json.Marshal(append([]gatetest.Shard{}, jobs.Go...))
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "ci plan: %d changed files since %.8s, policy %s\n", len(plan.Changed), plan.Base, plan.Policy)
	if jobs.Everything {
		fmt.Fprintf(stderr, "ci plan: every job runs: %s\n", jobs.Why)
	} else {
		fmt.Fprintf(stderr, "ci plan: %s\n", jobs.Why)
		for _, choice := range plan.Choices {
			fmt.Fprintf(stderr, "  %s\n", choice)
		}
		for _, set := range plan.Outside {
			fmt.Fprintf(stderr, "  outside the Go checks: %s\n", set)
		}
	}
	running := map[string]bool{}
	for _, shard := range jobs.Go {
		running[shard.Shard] = true
	}
	for _, shard := range table.Go {
		fmt.Fprintf(stderr, "ci plan: go (%s): %s\n", shard.Shard, verdict(running[shard.Shard]))
	}
	fmt.Fprintf(stderr, "ci plan: frontend: %s\nci plan: browser: %s\n", verdict(jobs.Frontend), verdict(jobs.Browser))
	linuxPackages, err := packageList(jobs.LinuxPackages)
	if err != nil {
		return err
	}
	macOSPackages, err := packageList(jobs.MacOSPackages)
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "ci plan: linux: %s\nci plan: macos: %s\n", systemVerdict(jobs.Linux, jobs.LinuxPackages), systemVerdict(jobs.MacOS, jobs.MacOSPackages))
	files := make([]string, 0, len(specs))
	for _, spec := range specs {
		fmt.Fprintf(stderr, "  browser spec %s\n", spec)
		file, _, _ := strings.Cut(spec, " ")
		files = append(files, file)
	}
	switch {
	case jobs.Browser && len(specs) == 0 && why != "":
		fmt.Fprintf(stderr, "  every browser spec runs: %s\n", why)
	case jobs.Browser && len(specs) == 0:
		fmt.Fprintln(stderr, "  every browser spec runs")
	}
	_, err = fmt.Fprintf(stdout, "go=%s\nfrontend=%t\nbrowser=%t\neverything=%t\nbrowser_specs=%s\nlinux=%t\nlinux_packages=%s\nmacos=%t\nmacos_packages=%s\n", shards, jobs.Frontend, jobs.Browser, jobs.Everything, strings.Join(files, " "), jobs.Linux, linuxPackages, jobs.MacOS, macOSPackages)
	return err
}

// packageList writes the packages a Linux or macOS job tests as a JSON list,
// or nothing when it tests every package.
func packageList(packages []string) (string, error) {
	if packages == nil {
		return "", nil
	}
	list, err := json.Marshal(packages)
	return string(list), err
}

func systemVerdict(runs bool, packages []string) string {
	switch {
	case !runs:
		return "left out, the change reaches no package it builds otherwise than another job"
	case packages == nil:
		return "runs, testing every package"
	case len(packages) == 0:
		return "runs to build and vet, and tests none of the packages the change reaches"
	}
	return "runs, testing " + strings.Join(packages, " ")
}

func verdict(runs bool) string {
	if runs {
		return "runs"
	}
	return "left out, nothing in the change reaches it"
}
