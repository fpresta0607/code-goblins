package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

type InterruptedRun struct {
	ID         string `json:"id"`
	RepoID     string `json:"repo_id"`
	Branch     string `json:"branch"`
	Status     string `json:"status"`
	Head       string `json:"head"`
	PushedHead string `json:"pushed_head"`
	Intent     string `json:"intent"`
	Worktree   string `json:"worktree"`
	// WorktreeEdits is the commit the run worktree's unfinished changes were
	// preserved at, and empty when it held none. It is read beside the run's
	// database row, never from it.
	WorktreeEdits string `json:"worktree_edits"`
}

// IsTerminal reports whether the run has finished, so nothing is left to
// interrupt.
func (run InterruptedRun) IsTerminal() bool {
	return terminalRunStatus[run.Status]
}

var gateIdentity = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,127}$`)
var gateCommit = regexp.MustCompile(`^[a-f0-9]{40}$`)

// WorktreeRef names where a run's unfinished worktree changes are kept. It
// sits beside the refs recovery anchors its heads under, and it is bound to the
// run, so a goblin recovering custody finds them without the worktree.
func WorktreeRef(runID string) string {
	return "refs/no-mistakes/recovery/" + runID + "/worktree"
}

func (reader Reader) Interruption(ctx context.Context, project, branch string) (InterruptedRun, error) {
	return reader.interruption(ctx, project, `runs.branch=`+sqlString(branch), InterruptedRun{Branch: branch})
}

// SavedInterruption is the project's gate run with this id, as a pause saved
// it, for a task whose worktree no longer names the branch to find it by.
func (reader Reader) SavedInterruption(ctx context.Context, project, runID string) (InterruptedRun, error) {
	return reader.interruption(ctx, project, `runs.id=`+sqlString(runID), InterruptedRun{ID: runID})
}

// interruption is the project's newest gate run that where matches, verified
// to carry the id or branch want names.
func (reader Reader) interruption(ctx context.Context, project, where string, want InterruptedRun) (InterruptedRun, error) {
	var runs []InterruptedRun
	query := `SELECT runs.id, runs.repo_id, runs.branch, runs.status, runs.head_sha AS head, COALESCE(runs.last_pushed_sha,'') AS pushed_head, COALESCE(runs.intent,'') AS intent, COALESCE(runs.worktree_dir,'') AS worktree FROM runs JOIN repos ON repos.id=runs.repo_id WHERE lower(replace(repos.working_path,char(92),'/'))=lower(` + sqlString(filepath.ToSlash(project)) + `) AND ` + where + ` ORDER BY runs.created_at DESC,runs.id DESC LIMIT 1`
	if err := reader.query(ctx, query, &runs); err != nil {
		return InterruptedRun{}, err
	}
	if len(runs) == 0 {
		return InterruptedRun{}, ErrNoProgress
	}
	if len(runs) != 1 || !gateIdentity.MatchString(runs[0].ID) || !gateIdentity.MatchString(runs[0].RepoID) || !gateCommit.MatchString(runs[0].Head) || want.Branch != "" && runs[0].Branch != want.Branch || want.ID != "" && runs[0].ID != want.ID {
		return InterruptedRun{}, errors.New("gate identity could not be verified")
	}
	return runs[0], nil
}

// Interrupt is called after the task's writers have stopped. Every preserved
// gate head gets an immutable ref in both repositories before the scoped abort.
// A branch of "" is a task whose worktree names no branch, as one gone or no
// longer a Git worktree: its run is read by runID, and each head is pinned in
// the gate repository and fetched into the project checkout, with nothing
// merged anywhere (#2246).
func (reader Reader) Interrupt(ctx context.Context, project, worktree, branch, runID string) (InterruptedRun, error) {
	read := func() (InterruptedRun, error) {
		if branch == "" {
			return reader.SavedInterruption(ctx, project, runID)
		}
		return reader.Interruption(ctx, project, branch)
	}
	checkout := worktree
	if branch == "" {
		checkout = project
	}
	run, err := read()
	if err != nil {
		return run, err
	}
	if run.ID != runID {
		return run, errors.New("the gate run changed; no run was aborted")
	}
	for attempts := 0; attempts < 3; attempts++ {
		if err := reader.importInterruptedHead(ctx, checkout, branch, run); err != nil {
			return run, err
		}
		worktreeHead, edits, err := reader.preserveInterruptedWorktree(ctx, checkout, branch, run)
		if err != nil {
			return run, err
		}
		current, err := read()
		if err != nil {
			return run, err
		}
		if current.ID != run.ID {
			return run, errors.New("the gate run changed; no run was aborted")
		}
		if current.Head != run.Head {
			run = current
			continue
		}
		run = current
		if !terminalRunStatus[run.Status] {
			result, err := reader.Commands.Run(ctx, execx.Request{Dir: checkout, Env: NativeEnv(reader.Root), Name: "no-mistakes", Args: []string{"axi", "abort", "--run", run.ID}})
			if err != nil || result.ExitCode != 0 {
				return run, fmt.Errorf("abort gate %s failed: %w", run.ID, errors.Join(err, errors.New(strings.TrimSpace(string(result.Stderr)))))
			}
		}
		current, err = read()
		if err != nil {
			return run, err
		}
		if current.ID != run.ID || !terminalRunStatus[current.Status] {
			return run, errors.New("the requested validation run could not be confirmed stopped")
		}
		if current.Head != run.Head {
			if err := reader.importInterruptedHead(ctx, checkout, branch, current); err != nil {
				return current, err
			}
		} else if worktreeHead != "" {
			current.Head = worktreeHead
		}
		current.WorktreeEdits = edits
		return current, nil
	}
	return run, errors.New("gate kept advancing while stopping; its commits are pinned, but the run was not aborted")
}

// preserveInterruptedWorktree pins every commit and every unfinished change the
// gate run's worktree holds before the run is aborted, and returns its head and
// the commit its changes were preserved at.
func (reader Reader) preserveInterruptedWorktree(ctx context.Context, checkout, branch string, run InterruptedRun) (string, string, error) {
	gateWorktree, err := reader.gateRunWorktree(ctx, run.ID, run.RepoID)
	if err != nil {
		return "", "", fmt.Errorf("%w; no run was aborted", err)
	}
	if gateWorktree == "" {
		return "", "", nil
	}
	result, err := reader.runGit(ctx, gateWorktree, false, "rev-parse", "HEAD")
	head := strings.TrimSpace(string(result.Stdout))
	if err != nil || result.ExitCode != 0 || !gateCommit.MatchString(head) {
		return "", "", errors.New("gate worktree head could not be read; no run was aborted")
	}
	if head != run.Head {
		actual := run
		actual.Head = head
		if err := reader.importInterruptedHead(ctx, checkout, branch, actual); err != nil {
			return "", "", err
		}
	}
	edits, err := reader.preserveWorktreeEdits(ctx, run.ID, run.RepoID, gateWorktree, head)
	if err != nil {
		return "", "", fmt.Errorf("%w; no run was aborted", err)
	}
	return head, edits, nil
}

// gateRunWorktree is the verified worktree of a gate run, and "" when the run
// has none left.
func (reader Reader) gateRunWorktree(ctx context.Context, runID, repoID string) (string, error) {
	if !gateIdentity.MatchString(runID) || !gateIdentity.MatchString(repoID) {
		return "", errors.New("gate run identity could not be verified")
	}
	worktree := filepath.Join(reader.Root, "worktrees", repoID, runID)
	if _, err := os.Stat(worktree); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	for _, check := range []struct {
		args []string
		want string
	}{
		{[]string{"rev-parse", "--show-toplevel"}, worktree},
		{[]string{"rev-parse", "--path-format=absolute", "--git-common-dir"}, filepath.Join(reader.Root, "repos", repoID+".git")},
	} {
		result, err := reader.runGit(ctx, worktree, false, check.args...)
		got := strings.TrimSpace(string(result.Stdout))
		if err != nil || result.ExitCode != 0 || !sameFolder(got, check.want) {
			return "", fmt.Errorf("gate worktree repository could not be verified: git %s read %q, want %q", check.args[0], got, check.want)
		}
	}
	return worktree, nil
}

// sameFolder reports whether a path a program reported names the folder the
// fleet computed. git answers with the name the operating system gives the
// folder it runs in, which is another spelling of the same folder when it is
// reached through a symbolic link or, on Windows, through an 8.3 short name as
// a CI runner's temporary folder is.
func sameFolder(got, want string) bool {
	gotInfo, gotErr := os.Stat(got)
	wantInfo, wantErr := os.Stat(want)
	if gotErr == nil && wantErr == nil && os.SameFile(gotInfo, wantInfo) {
		return true
	}
	return fsx.EqualPath(filepath.Clean(got), filepath.Clean(want))
}

// preserveRunWorktreeEdits keeps whatever unfinished changes a failed or
// cancelled run's worktree still holds. Native recovery removes that worktree
// with force, so the fixer's tracked and untracked repairs are committed and
// pinned before anything named recovery runs.
func (reader Reader) preserveRunWorktreeEdits(ctx context.Context, run recoveryRecord) (string, error) {
	worktree, err := reader.gateRunWorktree(ctx, run.RunID, run.RepoID)
	if err != nil {
		return "", fmt.Errorf("pipeline: gate worktree of run %s could not be verified: %w", run.RunID, err)
	}
	if worktree == "" {
		kept, _, err := reader.recoveryHead(ctx, filepath.Join(reader.Root, "repos", run.RepoID+".git"), WorktreeRef(run.RunID), true)
		if err != nil {
			return "", fmt.Errorf("pipeline: kept gate worktree edits of run %s could not be read: %w", run.RunID, err)
		}
		return kept, nil
	}
	result, err := reader.runGit(ctx, worktree, false, "rev-parse", "HEAD")
	head := strings.TrimSpace(string(result.Stdout))
	if err == nil && (result.ExitCode != 0 || !gateCommit.MatchString(head)) {
		err = fmt.Errorf("git rev-parse HEAD exited %d with %q", result.ExitCode, head)
	}
	if err != nil {
		return "", fmt.Errorf("pipeline: gate worktree of run %s could not be read, so its unfinished changes are not safe: %w", run.RunID, err)
	}
	return reader.preserveWorktreeEdits(ctx, run.RunID, run.RepoID, worktree, head)
}

// preserveWorktreeEdits commits every tracked and untracked change the gate
// run's worktree holds - the fixer's unfinished repairs - and pins that commit
// under the run's own ref, so a teardown that removes the worktree with force
// loses nothing. It is idempotent: the first capture stands, since it is what a
// goblin may already be restoring. It returns the commit, and "" when the
// worktree holds no change.
func (reader Reader) preserveWorktreeEdits(ctx context.Context, runID, repoID, worktree, head string) (string, error) {
	if !gateIdentity.MatchString(runID) || !gateIdentity.MatchString(repoID) {
		return "", errors.New("gate run identity could not be verified")
	}
	bare := filepath.Join(reader.Root, "repos", repoID+".git")
	ref := WorktreeRef(runID)
	kept, found, err := reader.recoveryHead(ctx, bare, ref, true)
	if err != nil {
		return "", fmt.Errorf("gate worktree changes could not be checked: %w", err)
	}
	if found {
		return kept, nil
	}
	status, err := reader.runGit(ctx, worktree, false, "status", "--porcelain", "--untracked-files=all")
	if err != nil || status.ExitCode != 0 {
		return "", errors.New("gate worktree changes could not be read")
	}
	if len(bytes.TrimSpace(status.Stdout)) == 0 {
		return "", nil
	}
	index, err := os.CreateTemp("", "goblins-gate-worktree-")
	if err != nil {
		return "", err
	}
	indexPath := index.Name()
	if err := index.Close(); err != nil {
		return "", err
	}
	// git makes the index it is given, and refuses one that already exists.
	if err := os.Remove(indexPath); err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(indexPath) }()
	// The worktree's own index is never written: the changes are staged into an
	// index of this read's own, so the goblin's next command sees what it left.
	env := append(os.Environ(), "GIT_INDEX_FILE="+indexPath)
	var tree string
	for _, args := range [][]string{{"read-tree", head}, {"add", "--all", "--", "."}, {"write-tree"}} {
		result, err := reader.runGitEnv(ctx, worktree, env, args...)
		if err != nil || result.ExitCode != 0 {
			return "", fmt.Errorf("gate worktree changes could not be preserved: %s failed", args[0])
		}
		if args[0] == "write-tree" {
			tree = strings.TrimSpace(string(result.Stdout))
		}
	}
	headTree, err := reader.runGit(ctx, worktree, false, "rev-parse", head+"^{tree}")
	if err != nil || headTree.ExitCode != 0 {
		return "", errors.New("gate worktree changes could not be preserved: the run head has no tree")
	}
	if tree == strings.TrimSpace(string(headTree.Stdout)) {
		return "", nil
	}
	commit, err := reader.runGitEnv(ctx, worktree, env, "-c", "user.name=Code Goblins", "-c", "user.email=code-goblins@localhost", "-c", "commit.gpgsign=false", "commit-tree", tree, "-p", head, "-m", "goblins: preserve the gate worktree edits of run "+runID)
	kept = strings.TrimSpace(string(commit.Stdout))
	if err != nil || commit.ExitCode != 0 || !gateCommit.MatchString(kept) {
		return "", errors.New("gate worktree changes could not be preserved: the commit could not be written")
	}
	if err := reader.preserveRecoveryHead(ctx, bare, ref, kept); err != nil {
		return "", fmt.Errorf("gate worktree changes could not be pinned: %w", err)
	}
	return kept, nil
}

// importInterruptedHead pins run's head in the gate repository and fetches the
// pin into checkout, then merges it into the task branch checkout holds. With
// a branch of "", checkout is the project checkout of a task whose worktree
// names no branch, and nothing is merged.
func (reader Reader) importInterruptedHead(ctx context.Context, checkout, branch string, run InterruptedRun) error {
	bare := filepath.Join(reader.Root, "repos", run.RepoID+".git")
	if err := reader.requireCommit(ctx, bare, run.Head, true); err != nil {
		return fmt.Errorf("gate head is not available: %w", err)
	}
	ref := "refs/heads/archive/pause-" + run.ID + "-" + run.Head
	if err := reader.preserveRecoveryHead(ctx, bare, ref, run.Head); err != nil {
		return err
	}
	commands := [][]string{
		{"fetch", "--no-tags", bare, ref + ":" + ref},
		{"cat-file", "-e", run.Head + "^{commit}"},
	}
	if branch != "" {
		commands = append(commands, []string{"symbolic-ref", "--short", "HEAD"})
	}
	for _, args := range commands {
		result, err := reader.runGit(ctx, checkout, false, args...)
		if err != nil || result.ExitCode != 0 {
			return fmt.Errorf("preserve gate head: %s failed", args[0])
		}
		if args[0] == "symbolic-ref" && strings.TrimSpace(string(result.Stdout)) != run.Branch {
			return errors.New("task branch changed; gate commits remain pinned")
		}
	}
	if branch == "" {
		return nil
	}
	result, err := reader.runGit(ctx, checkout, false, "merge", "--no-edit", ref)
	if err != nil || result.ExitCode != 0 {
		return errors.New("gate commits are pinned locally but could not merge into the task branch; worktree and run are kept for conflict resolution")
	}
	result, err = reader.runGit(ctx, checkout, false, "merge-base", "--is-ancestor", run.Head, "HEAD")
	if err != nil || result.ExitCode != 0 {
		return errors.New("task branch does not contain the preserved gate commits; no run was aborted")
	}
	return nil
}

// ResumeInterrupted verifies the saved run without taking custody or starting
// validation. The contributor resumes with that run's existing history, or
// with the ended run a validation admission continued it with while the task
// was paused, which is the same validation (#2462). A failed or cancelled
// run's unfinished worktree edits are pinned and named in its WorktreeEdits.
func (reader Reader) ResumeInterrupted(ctx context.Context, project string, prior InterruptedRun) (InterruptedRun, error) {
	current, err := reader.Interruption(ctx, project, prior.Branch)
	if err != nil {
		return InterruptedRun{}, err
	}
	if current.ID != prior.ID {
		isSuccessor := false
		if current.IsTerminal() {
			if isSuccessor, err = reader.continues(ctx, current.ID, prior.ID); err != nil {
				return InterruptedRun{}, err
			}
		}
		if !isSuccessor {
			return InterruptedRun{}, errors.New("another validation run owns the branch; inspect it before resuming")
		}
	}
	if prior.Intent != "" && current.Intent != prior.Intent {
		return InterruptedRun{}, errors.New("the saved validation intent changed; inspect it before resuming")
	}
	// A pause leaves its run running, so a run the gate ended while the task
	// was paused, as a daemon or PC restart does, passed through no abort and
	// no recovery that kept its fixer's unfinished edits. They are pinned at
	// this first read of the ended run, while the gate still keeps its
	// worktree, and a pin made before it was removed is named (#2264).
	if current.Status != "failed" && current.Status != "cancelled" {
		return current, nil
	}
	// A gate repository that is gone holds no run worktree and no pin.
	if _, err := os.Stat(filepath.Join(reader.Root, "repos", current.RepoID+".git")); errors.Is(err, os.ErrNotExist) {
		return current, nil
	} else if err != nil {
		return InterruptedRun{}, err
	}
	if current.WorktreeEdits, err = reader.preserveRunWorktreeEdits(ctx, recoveryRecord{RunID: current.ID, RepoID: current.RepoID}); err != nil {
		return InterruptedRun{}, err
	}
	return current, nil
}

// continues reports whether run's chain of validation admissions reaches
// predecessor.
func (reader Reader) continues(ctx context.Context, run, predecessor string) (bool, error) {
	var chain []struct {
		Found int `json:"found"`
	}
	query := `WITH RECURSIVE chain(id) AS (SELECT ` + sqlString(run) + ` UNION SELECT a.predecessor_id FROM validation_admissions a JOIN chain ON a.child_id=chain.id) SELECT COUNT(*) AS found FROM chain WHERE id=` + sqlString(predecessor)
	if err := reader.query(ctx, query, &chain); err != nil {
		return false, err
	}
	if len(chain) != 1 {
		return false, errors.New("pipeline: the run's validation admissions cannot be read")
	}
	return chain[0].Found == 1, nil
}
