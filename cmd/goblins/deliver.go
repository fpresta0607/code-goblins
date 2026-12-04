package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/afk"
	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/githubapi"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/lock"
	projectcfg "github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/shipped"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/supervisor"
	"github.com/fpresta0607/code-goblins/internal/train"
	"github.com/fpresta0607/code-goblins/internal/worktree"
)

// runBrief writes a task brief scaffold at data/<id>/brief.md and prints its
// absolute path. It refuses to overwrite an existing brief.
func runBrief(args []string, stdout, stderr io.Writer, runtime commandRuntime) (code int) {
	if len(args) > 0 && args[0] == "ready" {
		return runBriefReady(args[1:], stdout, stderr)
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "goblins brief: task ID is required")
		return 2
	}
	id := args[0]
	if strings.HasPrefix(id, "-") {
		fmt.Fprintf(stderr, "goblins brief: unknown flag %q\n", id)
		return 2
	}
	fs := flag.NewFlagSet("brief", flag.ContinueOnError)
	fs.SetOutput(stderr)
	project := fs.String("project", "", "project checkout path")
	mode := fs.String("mode", "", "no-mistakes, direct-PR, or local-only; otherwise project posture and change risk")
	surface := fs.String("surface", "unknown", "internal, product, mixed or unknown change surface")
	risk := fs.String("risk", "unknown", "low or the concrete high-risk surface")
	reason := fs.String("reason", "", "concrete reason for the change assessment")
	deliveryException := fs.String("delivery-exception", "", "explicit Overlord authority for a narrower delivery path")
	kind := fs.String("kind", "ship", "ship or scout")
	if !parseFlags(fs, args[1:]) {
		return 2
	}
	if *project == "" {
		fmt.Fprintln(stderr, "goblins brief: --project is required")
		return 2
	}
	if *kind != "ship" && *kind != "scout" {
		fmt.Fprintln(stderr, "goblins brief: --kind must be ship or scout")
		return 2
	}
	if *mode != "" && !validSpawnMode(*mode) {
		fmt.Fprintln(stderr, "goblins brief: --mode must be no-mistakes, direct-PR, or local-only")
		return 2
	}
	if err := state.ValidTaskID(id); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	checkout, err := runtime.resolveProject(*project)
	if err != nil {
		fmt.Fprintf(stderr, "goblins brief: %v\n", err)
		return 1
	}
	*project = checkout
	h, err := home.Resolve()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	dir := filepath.Join(h.Data, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	path := filepath.Join(dir, "brief.md")
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	queueLock := ".queued-" + id + ".lock"
	if _, err := lock.AcquireExclusiveNamed(h.State, queueLock); err != nil {
		fmt.Fprintf(stderr, "goblins brief: %v\n", err)
		return 1
	}
	defer func() {
		if err := lock.ReleaseExclusiveNamed(h.State, queueLock); err != nil {
			fmt.Fprintln(stderr, err)
			code = 1
		}
	}()
	if _, err := os.Stat(path); err == nil {
		fmt.Fprintf(stderr, "goblins brief: %s already exists; refusing to overwrite\n", path)
		return 1
	} else if !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stderr, err)
		return 1
	}
	assessment := fmt.Sprintf("## Delivery\nsurface: %s\nrisk: %s\nreason: %s\n", *surface, *risk, *reason)
	manifest, _, loadErr := projectcfg.LoadForCheckout(h.Data, checkout)
	if loadErr != nil {
		manifest = projectcfg.Manifest{}
	}
	approvedBy := ""
	if *deliveryException != "" {
		if approvedBy, err = primaryApproval(h.State); err != nil {
			fmt.Fprintf(stderr, "goblins brief: --delivery-exception is honoured only from the registered primary CEO: %v\n", err)
			return 1
		}
	}
	selected := projectcfg.SelectDelivery(manifest, assessment, *mode, *deliveryException)
	if *mode != "" && selected.Mode != *mode {
		fmt.Fprintf(stderr, "goblins brief: --mode %s was not selected: %s\n", *mode, selected.Reason)
	}
	// The exception that selected a narrower mode is kept beside the brief, so
	// the start that comes first, automatic or explicit, selects it too.
	if approvedBy != "" && selected.Mode == *mode && *mode != "no-mistakes" {
		err = projectcfg.RecordDeliveryException(h.Data, id, *mode, *deliveryException, approvedBy, manifest)
	} else {
		err = projectcfg.ClearDeliveryException(h.Data, id)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	*mode = selected.Mode
	body := fmt.Sprintf(`# Brief %s

## Project

%s

## Task

{TASK - what to build or learn, in one clear paragraph}

## Acceptance criteria

{ACCEPTANCE - concrete, verifiable outcomes}

## Constraints

{CONSTRAINTS - things not to touch, boundaries, non-goals}

%s

%s

## Verification

%s

## Authentication

%s

## Commits

Never name an AI product, company, model, agent, or assistant identity as a
commit co-author: not in a %s trailer, not anywhere else in a
commit message, and not in a pull request body. This is the Overlord's
standing rule, and the fleet's history must not credit an author that did not
exist.

## Delivery

Run goblins brief ready %s after requirements, credentials and launch settings are complete.
Keep ready: false while editing so the supervisor and explicit spawn wait.
Give the goblin its title on a line like goblin title: Estimate Elf, one to three words and at most 20 characters, or leave it out to fit the title to the task's own words.
Name on the skills line the skills the task loads, from the smart-routing skill's table by task type, separated by commas, or leave it none.
skills: none
kind: %s
mode: %s
surface: %s
risk: %s
reason: %s
ready: false
`, id, *project, fleet.BriefProcesses(), fleet.BriefRootIssues(), fleet.BriefVerification(id, *mode), briefAuthentication(h.Data, *project), "`Co-Authored-By`", id, *kind, *mode, *surface, *risk, *reason)
	if err := fsx.AtomicWriteFile(path, []byte(body)); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, path)
	return 0
}

// primaryApproval is the registration of the registered primary CEO this
// process runs under, which alone approves a delivery exception or accepts a
// task's delivery: a goblin, a gate agent or a helper descends from that
// process too, so its environment label is what keeps one from approving its
// own.
func primaryApproval(stateDir string) (string, error) {
	if os.Getenv(gateAgentVariable) != "" || os.Getenv(harness.RoleVariable) == harness.RoleGoblin {
		return "", errors.New("a gate agent, goblin or helper cannot act as the registered primary CEO")
	}
	ceo := supervisor.CEOConnection{State: stateDir}
	identity, release, err := ceo.CallerIdentity()
	if err != nil {
		return "", err
	}
	release()
	return identity, nil
}

// briefAuthentication is the Authentication section of a new brief. Its
// credentials line is what goblins spawn reads: the services whose credentials
// the task's terminal carries. It starts at none, so a task carries a service
// only once the brief's author names it, and the manifest's services are
// listed beside it to name from. Its mcp line names the MCP servers the task
// is given among those whose entry in the project's .mcp.json holds a value,
// which are listed the same way. It holds names, never a value.
func briefAuthentication(dataDir, project string) string {
	declared := "It declares no service yet."
	if manifest, err := auth.LoadManifest(dataDir, project); err == nil && len(manifest.Services) > 0 {
		names := make([]string, 0, len(manifest.Services))
		for _, service := range manifest.Services {
			names = append(names, service.Name)
		}
		declared = "It declares: " + strings.Join(names, ", ") + "."
	}
	held := "It has none now."
	if plan, err := worktree.PlanMCP(project, func(string) bool { return true }); err == nil && len(plan.Held) > 0 {
		held = "They are: " + strings.Join(plan.Held, ", ") + "."
	}
	return "credentials: " + auth.NoServices + "\n" +
		"mcp: " + auth.NoServices + "\n\n" +
		"On the credentials line, name the services whose credentials this task needs, separated by commas, by their names in " + auth.ManifestPath("data", project) + ". " + declared + "\n" +
		"The task's terminal carries those services' credentials and no other, and none while the line says " + auth.NoServices + ". A brief names a service, never a value.\n" +
		"Add a service the task needs that the manifest does not list yet, then run `goblins auth " + project + " --fix` before dispatch.\n" +
		"On the mcp line, name the MCP servers this task needs among those whose entry in the project's .mcp.json holds a value, separated by commas. " + held + "\n" +
		"A server whose entry holds no value reaches the task without being named.\n\n" +
		fleet.BriefStepCards()
}

// runPR handles "goblins pr check <id> <url>", "goblins pr merge <url>" and
// "goblins pr train <project>".
func runPR(sub string, args []string, stdout, stderr io.Writer, commands execx.Runner, runtime commandRuntime) int {
	switch sub {
	case "check":
		return runPRCheck(args, stdout, stderr)
	case "merge":
		away, err := afkAuthorityOf(runtime)
		if err != nil {
			fmt.Fprintln(stderr, "goblins pr merge: "+err.Error())
			return 1
		}
		data, stateDir, root := "", "", ""
		if runtime.resolveHome != nil {
			h, err := runtime.resolveHome()
			if err != nil {
				fmt.Fprintln(stderr, "goblins pr merge: "+err.Error())
				return 1
			}
			data, stateDir = h.Data, h.State
		}
		if runtime.projectsRoot != nil {
			if root, err = runtime.projectsRoot(); err != nil {
				fmt.Fprintln(stderr, "goblins pr merge: read the projects root: "+err.Error())
				return 1
			}
		}
		return runPRMerge(args, stdout, stderr, commands, runtime.githubAPI, away, data, stateDir, root)
	case "train":
		return runPRTrain(args, stdout, stderr, commands, runtime)
	default:
		fmt.Fprintf(stderr, "goblins pr: unknown subcommand %q (want check, merge or train)\n", sub)
		return 2
	}
}

// runPRCheck records pr= and pr_head= in state/<id>.meta for a goblin's opened PR.
func runPRCheck(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "goblins pr check: <id> and <url> are required")
		return 2
	}
	id, url := args[0], args[1]
	if err := state.ValidTaskID(id); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !strings.HasPrefix(url, "https://") {
		fmt.Fprintln(stderr, "goblins pr check: url must start with https://")
		return 2
	}
	h, err := home.Resolve()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := os.MkdirAll(h.State, 0o700); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := recordPR(h.State, id, url, prHead(url)); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "recorded pr=%s\n", url)
	return 0
}

func recordPR(stateDir, id, url, head string) (err error) {
	lockName := state.MetadataLockName(id)
	if _, err := lock.AcquireExclusiveNamed(stateDir, lockName); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.ReleaseExclusiveNamed(stateDir, lockName)) }()

	metaPath := filepath.Join(stateDir, id+".meta")
	kv, err := state.ReadMeta(metaPath)
	if err != nil {
		return err
	}
	kv["pr"] = url
	// Best-effort head resolution; a missing gh or a not-yet-created PR leaves pr_head unset.
	if head != "" {
		kv["pr_head"] = head
	}
	return state.WriteMeta(metaPath, kv)
}

// runPRMerge verifies the PR's exact head and fail-closed check rollup before
// asking gh to merge that same commit.
//
// --delete-branch is deliberately NOT forwarded to gh. gh's flag deletes the
// local and the remote branch as one step, and git refuses to delete a branch
// that is checked out in a worktree - which is every goblin branch, because
// every goblin works in one. Forwarding it therefore lets a local deletion
// that cannot succeed decide whether the remote ref survives. The cleanup is
// done here as two independent steps instead, remote first.
//
// Neither cleanup step can fail the command. The merge is the irreversible
// half and has already succeeded by the time they run, so exiting non-zero
// over a leftover ref would report a successful merge as a failure.
//
// While AFK mode is on (away is not nil) the merge is the CEO's own merge
// word: it says what verified the pull request, the pull request must meet
// what the Overlord's authority names, the word is logged with its evidence
// before anything merges, and deleting the branch stays his.
//
// GitHub's API, through github, reads the merge queue and what AFK mode
// checks of a pull request on github.com; gh reads them on another host.
//
// data is the home's data directory, whose project records say whether a
// project's pull requests land held, and stateDir and root the home's state
// directory and the machine's projects root, whose task checkouts and
// checkouts say by their origins which record is the pull request's; with no
// data, or neither of the others, no project declares it.
func runPRMerge(args []string, stdout, stderr io.Writer, commands execx.Runner, github *githubapi.Client, away *afkAuthority, data, stateDir, root string) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "goblins pr merge: <url> is required")
		return 2
	}
	url := args[0]
	fs := flag.NewFlagSet("pr merge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	method := fs.String("method", "merge", "merge, squash, or rebase")
	deleteBranch := fs.Bool("delete-branch", false, "delete the branch after merge")
	verified := fs.String("verified", "", "while AFK mode is on, what verified the pull request: the gate run or the local checks, and the output you read")
	if !parseFlags(fs, args[1:]) {
		return 2
	}
	if !strings.HasPrefix(url, "https://") {
		fmt.Fprintln(stderr, "goblins pr merge: url must start with https://")
		return 2
	}
	switch *method {
	case "merge", "squash", "rebase":
	default:
		fmt.Fprintln(stderr, "goblins pr merge: --method must be merge, squash, or rebase")
		return 2
	}
	if away != nil {
		switch {
		case strings.TrimSpace(*verified) == "":
			fmt.Fprintln(stderr, "goblins pr merge: AFK mode is on, so this merge word is yours and is logged with its evidence: say what verified the pull request with --verified \"<the gate run or the local checks, and the output you read>\"")
			return 2
		case *deleteBranch:
			fmt.Fprintln(stderr, "goblins pr merge: AFK mode is on, and deleting a branch through a merge stays the Overlord's alone: run it again without --delete-branch. If the branch must go, log it as a step only he can take with goblins afk log --kind his")
			return 2
		}
	}
	ctx := context.Background()
	landsHeld, err := pullRequestsLandHeld(ctx, commands, data, stateDir, root, url)
	if err != nil {
		fmt.Fprintln(stderr, "goblins pr merge: "+err.Error())
		return 1
	}
	github = apiFor(url, github)
	proof, err := verifyPRReady(ctx, url, commands, github)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(proof.RateLimited) > 0 {
		fmt.Fprintf(stdout, "goblins pr merge: the host rate limited the deploy of %s, which never built this head and counts as not run\n", strings.Join(proof.RateLimited, ", "))
	}
	queue, err := readMergeQueue(ctx, url, commands, github)
	if err != nil {
		fmt.Fprintln(stderr, "goblins pr merge: "+err.Error())
		return 1
	}
	if landsHeld && !queue.HasCarriedHold {
		fmt.Fprintf(stderr, "goblins pr merge: %s stays unmerged: %s\n", url, train.NeverHeld(url))
		return 1
	}
	base := emptyAs(proof.BaseRefName, "the base")
	if queue.IsRequired && *deleteBranch {
		fmt.Fprintf(stderr, "goblins pr merge: %s merges through its merge queue, which lands the pull request later: run it again without --delete-branch, and delete the branch once it has merged\n", base)
		return 2
	}
	if queue.IsQueued {
		fmt.Fprintf(stdout, "goblins pr merge: %s is already in %s's merge queue\n", url, base)
		return 0
	}
	merge := []string{"pr", "merge", url, "--" + *method, "--match-head-commit", proof.HeadRefOID}
	if queue.IsRequired {
		// The queue merges with the method its rule names, and gh adds a pull
		// request whose required checks passed to it. --admin, which would
		// merge around the queue, is never passed.
		merge = []string{"pr", "merge", url, "--match-head-commit", proof.HeadRefOID}
	}
	// outcome logs how a merge word given under AFK mode ended. The merge is
	// decided by then, so a log that does not take the line is reported and
	// changes nothing.
	outcome := func(how string) {
		if away == nil {
			return
		}
		if err := away.log(afk.Entry{Kind: afk.KindMerge, What: url, Link: url, Evidence: "gh " + strings.Join(merge, " "), Outcome: how}); err != nil {
			fmt.Fprintf(stderr, "goblins pr merge: AFK mode's log did not take how the merge went (%s): %v\n", how, err)
		}
	}
	if away != nil {
		evidence, err := afkMergeEvidence(ctx, url, strings.TrimSpace(*verified), proof, queue, commands, github)
		if err != nil {
			fmt.Fprintln(stderr, "goblins pr merge: AFK mode is on, and "+err.Error())
			return 1
		}
		if err := away.log(afk.Entry{Kind: afk.KindMerge, What: url, Link: url, Evidence: evidence}); err != nil {
			fmt.Fprintf(stderr, "goblins pr merge: AFK mode is on, and its log did not take the merge word (%v), so nothing was merged\n", err)
			return 1
		}
	}
	res, err := commands.Run(ctx, execx.Request{Name: "gh", Args: merge})
	if err != nil {
		outcome("not merged: " + err.Error())
		fmt.Fprintln(stderr, err)
		return 1
	}
	if res.ExitCode != 0 {
		outcome(fmt.Sprintf("not merged: gh exited %d: %s", res.ExitCode, strings.TrimSpace(string(res.Stderr))))
		fmt.Fprintf(stderr, "goblins pr merge: gh exited %d: %s", res.ExitCode, strings.TrimSpace(string(res.Stderr)))
		return 1
	}
	if queue.IsRequired {
		outcome("added to the merge queue")
		fmt.Fprintln(stdout, strings.TrimSpace(string(res.Stdout)))
		fmt.Fprintf(stdout, "goblins pr merge: added to %s's merge queue: GitHub tests it on %s's tip with the pull requests ahead of it, and merges it when that passes\n", base, base)
		return 0
	}
	outcome(afk.OutcomeMerged)
	fmt.Fprintln(stdout, strings.TrimSpace(string(res.Stdout)))
	fileLanding(stateDir, url, proof.Title, stderr)
	if *deleteBranch {
		deleteMergedBranch(ctx, url, stdout, stderr, commands)
	}
	return 0
}

// fileLanding files the pull request just merged on its own in stateDir's
// inbox, which the supervisor makes the Command Center's shipped card of. The
// merge is done by now, so a landing that cannot be filed is said and changes
// nothing.
func fileLanding(stateDir, url, title string, stderr io.Writer) {
	if stateDir == "" {
		return
	}
	landing, err := shipped.NewLanding(url, title)
	if err == nil {
		err = shipped.WriteLanding(stateDir, landing)
	}
	if err != nil {
		fmt.Fprintf(stderr, "goblins pr merge: the shipped card for %s was not filed (%v), so the Command Center will not show it\n", url, err)
	}
}

// pullRequestsLandHeld reads whether the project whose pull request url
// names declares that its pull requests land held. Its records, in data, are
// those of the checkouts whose origin is the pull request's repository, read
// as a merge train reads a checkout's: the checkout of every task the fleet
// records in stateDir, the ones the trains read, and every checkout under
// root, so a project kept outside the projects root, or a machine with none
// recorded, is read too. It lands held when any of them says so. A
// repository with no such checkout, or a checkout with no record, declares
// nothing; a record that cannot be read is an error, never a merge.
func pullRequestsLandHeld(ctx context.Context, commands execx.Runner, data, stateDir, root, url string) (bool, error) {
	if data == "" {
		return false, nil
	}
	repository, err := pullRequestRepository(url)
	if err != nil {
		return false, err
	}
	var checkouts []string
	if stateDir != "" {
		checkouts = supervisor.TaskCheckouts(stateDir)
	}
	if root != "" {
		underRoot, err := supervisor.ProjectCheckouts(root)
		if err != nil {
			return false, fmt.Errorf("read the projects root %s: %w", root, err)
		}
		for _, checkout := range underRoot {
			if !slices.ContainsFunc(checkouts, func(known string) bool { return fsx.SamePath(known, checkout) }) {
				checkouts = append(checkouts, checkout)
			}
		}
	}
	for _, checkout := range checkouts {
		result, err := commands.Run(ctx, execx.Request{Dir: checkout, Name: "git", Args: []string{"config", "--get", "remote.origin.url"}})
		if err != nil {
			return false, fmt.Errorf("read the origin of %s: %w", checkout, err)
		}
		slug, isGitHub := githubapi.RemoteRepository(strings.TrimSpace(string(result.Stdout)))
		if result.ExitCode != 0 || !isGitHub || !strings.EqualFold(slug, repository) {
			continue
		}
		manifest, _, err := projectcfg.LoadForCheckout(data, checkout)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if manifest.Delivery.PullRequestsLandHeld {
			return true, nil
		}
	}
	return false, nil
}

// deleteMergedBranch removes the head branch of a merged PR, remote ref first.
//
// It reports every failure as a warning rather than an error. The merge it
// follows has already landed, and a branch that outlives it is untidy rather
// than wrong - the operator can delete it later, which is not true of the
// merge.
func deleteMergedBranch(ctx context.Context, url string, stdout, stderr io.Writer, commands execx.Runner) {
	view, err := commands.Run(ctx, execx.Request{Name: "gh", Args: []string{
		"pr", "view", url, "--json", "headRefName,headRefOid,headRepository,headRepositoryOwner",
	}})
	if err != nil {
		fmt.Fprintf(stderr, "goblins pr merge: merged, but the branch was left in place: %v\n", err)
		return
	}
	if view.ExitCode != 0 {
		fmt.Fprintf(stderr, "goblins pr merge: merged, but the branch was left in place: gh exited %d: %s\n", view.ExitCode, strings.TrimSpace(string(view.Stderr)))
		return
	}
	var head struct {
		HeadRefName    string `json:"headRefName"`
		HeadRefOid     string `json:"headRefOid"`
		HeadRepository struct {
			Name string `json:"name"`
		} `json:"headRepository"`
		HeadRepositoryOwner struct {
			Login string `json:"login"`
		} `json:"headRepositoryOwner"`
	}
	if err := json.Unmarshal(view.Stdout, &head); err != nil {
		fmt.Fprintf(stderr, "goblins pr merge: merged, but the branch was left in place: decode pr head: %v\n", err)
		return
	}
	owner, repo, branch := head.HeadRepositoryOwner.Login, head.HeadRepository.Name, head.HeadRefName
	if owner == "" || repo == "" || branch == "" {
		fmt.Fprintln(stderr, "goblins pr merge: merged, but the branch was left in place: pr head is missing an owner, repository, or branch name")
		return
	}

	// The remote ref is deleted first and on its own. It is the half that
	// matters - a stale remote branch is what clutters the fork and what the
	// next goblin sees - and doing it first means a local deletion that cannot
	// succeed never prevents it.
	ref := fmt.Sprintf("repos/%s/%s/git/refs/heads/%s", owner, repo, branch)
	del, err := commands.Run(ctx, execx.Request{Name: "gh", Args: []string{"api", "--method", "DELETE", ref}})
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "goblins pr merge: merged, but the remote branch %s was left in place: %v\n", branch, err)
	// A repository with "Automatically delete head branches" enabled has
	// already removed the ref during the merge, and the DELETE says so. The
	// end state the flag asks for was reached, so warning that the branch was
	// left in place would be a warning about a branch that is not there.
	case del.ExitCode != 0 && refAlreadyGone(del.Stderr):
		fmt.Fprintf(stdout, "remote branch %s was already gone\n", branch)
	case del.ExitCode != 0:
		fmt.Fprintf(stderr, "goblins pr merge: merged, but the remote branch %s was left in place: gh exited %d: %s\n", branch, del.ExitCode, strings.TrimSpace(string(del.Stderr)))
	default:
		fmt.Fprintf(stdout, "deleted remote branch %s\n", branch)
	}

	// The local branch is identified by the commit GitHub merged, never by its
	// name alone. goblins is run from checkouts that never held the goblin's
	// branch as often as from the one that did, goblin branch names collide
	// across projects, and -D would force-delete an unrelated branch's unpushed
	// commits. The same test skips a local branch that is ahead of what was
	// pushed. Either way the branch here is not the merged one, so there is
	// nothing to clean up and nothing to report.
	localRef, err := commands.Run(ctx, execx.Request{Name: "git", Args: []string{"rev-parse", "--verify", "--quiet", "refs/heads/" + branch}})
	if err != nil || localRef.ExitCode != 0 || strings.TrimSpace(string(localRef.Stdout)) != head.HeadRefOid {
		return
	}
	// -D rather than -d: git's "is it merged" test asks whether the commits
	// are reachable from the current branch, which is false after a squash or
	// rebase merge even though GitHub merged the PR. GitHub has already
	// answered the question -d is trying to ask.
	local, err := commands.Run(ctx, execx.Request{Name: "git", Args: []string{"branch", "-D", branch}})
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "goblins pr merge: the local branch %s was left in place: %v\n", branch, err)
	case local.ExitCode != 0:
		fmt.Fprintf(stderr, "goblins pr merge: the local branch %s was left in place: %s\n", branch, strings.TrimSpace(string(local.Stderr)))
	default:
		fmt.Fprintf(stdout, "deleted local branch %s\n", branch)
	}
}

// refAlreadyGone reports whether a ref deletion failed because the ref was not
// there: GitHub answers a DELETE of a missing ref with HTTP 422 "Reference does
// not exist".
func refAlreadyGone(stderr []byte) bool {
	return strings.Contains(strings.ToLower(string(stderr)), "reference does not exist")
}

// runMergeLocal fast-forwards a project's main branch to a goblin's landed worktree
// head. It only ever fast-forwards: a divergent or dirty main refuses loudly.
func runMergeLocal(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "goblins merge-local: task ID is required")
		return 2
	}
	id := args[0]
	if err := state.ValidTaskID(id); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	h, err := home.Resolve()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	meta, err := state.ReadTaskMeta(h.State, id)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if meta.Worktree == "" || meta.Project == "" {
		fmt.Fprintln(stderr, "goblins merge-local: task metadata has no worktree or project")
		return 1
	}
	runner := execx.OSRunner{}
	head, err := gitOutput(runner, meta.Worktree, "rev-parse", "HEAD")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// Refuse a dirty primary checkout before touching it.
	if dirty, _ := gitOutput(runner, meta.Project, "status", "--porcelain"); dirty != "" {
		fmt.Fprintln(stderr, "goblins merge-local: primary checkout is dirty; refusing to merge")
		return 1
	}
	branch, err := gitOutput(runner, meta.Project, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if _, err := gitOutput(runner, meta.Project, "fetch", "--quiet", "origin"); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	// git merge --ff-only <sha> refuses (non-zero) on any divergence.
	res, err := runner.Run(context.Background(), execx.Request{
		Dir:  meta.Project,
		Name: "git",
		Args: []string{"merge", "--ff-only", strings.TrimSpace(head)},
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if res.ExitCode != 0 {
		fmt.Fprintf(stderr, "goblins merge-local: fast-forward refused: %s", strings.TrimSpace(string(res.Stderr)))
		return 1
	}
	fmt.Fprintf(stdout, "merged %s into %s (%s)\n", strings.TrimSpace(head)[:12], branch, id)
	return 0
}

func prHead(url string) string {
	head, _ := readPRHead(context.Background(), execx.OSRunner{}, url)
	return head
}

// readPRHead reads a pull request's own current head commit from GitHub: the
// commit a done report or a PR record is keyed by, never the task worktree's
// HEAD, which stays on whatever branch that worktree holds.
func readPRHead(ctx context.Context, commands execx.Runner, url string) (string, error) {
	res, err := commands.Run(ctx, execx.Request{
		Name: "gh",
		Args: []string{"pr", "view", url, "--json", "headRefOid", "--jq", ".headRefOid"},
	})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("gh pr view exited %d: %s", res.ExitCode, strings.TrimSpace(string(res.Stderr)))
	}
	head := strings.TrimSpace(string(res.Stdout))
	if head == "" {
		return "", errors.New("gh pr view reported no head commit")
	}
	return head, nil
}

func gitOutput(runner execx.Runner, dir string, args ...string) (string, error) {
	res, err := runner.Run(context.Background(), execx.Request{Dir: dir, Name: "git", Args: args})
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("git %s failed: %s", strings.Join(args, " "), strings.TrimSpace(string(res.Stderr)))
	}
	return strings.TrimSpace(string(res.Stdout)), nil
}
