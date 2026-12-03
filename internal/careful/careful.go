// Package careful runs the one read-only review that a task the Overlord
// marks careful gets before its pull request, by a worker on another
// provider, and after the fixes its one reread of only what changed (#3269).
package careful

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// recordName is the file in a task's folder that keeps, by branch, the
// commit each pass read, so each pass runs once on a branch.
const recordName = "careful.json"

// readOnlyTools are the only Pi tools the reviewer gets, with no MCP server
// either: it reads and searches the worktree and changes nothing.
const readOnlyTools = "read,grep,find,ls"

// reviewPrompt and rereadPrompt are what Pi is asked beside the files it is
// given. They hold no quote, percent sign or other character that cmd, which
// starts Pi's npm shim on Windows, would read as its own.
const (
	reviewPrompt = "You review a change read-only for its author. The attached diff is the whole change of its branch. Read the code around it in this folder as you need. Report only real defects: a wrong result, a crash, a security hole, a broken rule of this repository's AGENTS.md or CONTRIBUTING.md, or new behavior with no test. For each give the file and line, what is wrong, and an input that shows it. Say nothing else, and when you find none say: no defects found."
	rereadPrompt = "You reviewed a change read-only and reported the findings in the first attached file. Its author has since changed what the attached diff shows. Read only that. For each earlier finding say whether the change fixes it, then report any new defect in what changed as before: the file and line, what is wrong, and an input that shows it. Say nothing else."
)

// Request is one pass: the task's worktree the reviewer reads, the task's
// folder that keeps the record, the diff and the findings, and the model and
// thinking level of the routing table's careful lane.
type Request struct {
	Worktree string
	Dir      string
	Model    string
	Effort   string
	IsReread bool
}

// pass is what one branch's passes read: where the branch left the default
// branch at its review, the commit of its review and the commit of its
// reread.
type pass struct {
	Base     string `json:"base,omitempty"`
	Reviewed string `json:"reviewed,omitempty"`
	Reread   string `json:"reread,omitempty"`
}

// Run runs one pass with Pi, read-only, and returns what it found. The review
// reads the branch's whole change since it left the default branch, and the
// reread only what changed since the review, beside the review's findings.
// Only committed work is read, so a worktree with changes of any other kind
// is refused. Each pass is recorded before Pi starts, so one that fails is
// spent too and a branch costs at most one review and one reread.
func Run(ctx context.Context, runner execx.Runner, request Request) (string, error) {
	branch, err := git(ctx, runner, request.Worktree, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	if branch == "HEAD" {
		return "", errors.New("careful: the worktree is on no branch, so there is no change to review")
	}
	head, err := git(ctx, runner, request.Worktree, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	status, err := git(ctx, runner, request.Worktree, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", errors.New("careful: the worktree has changes that are not committed, which a pass would not read: commit your whole change first")
	}
	base, err := defaultBranchBase(ctx, runner, request.Worktree)
	if err != nil {
		return "", err
	}
	recordPath := filepath.Join(request.Dir, recordName)
	record := map[string]pass{}
	data, err := fsx.ReadFile(recordPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("careful: read %s: %w", recordPath, err)
	}
	if err == nil {
		if err := json.Unmarshal(data, &record); err != nil {
			return "", fmt.Errorf("careful: read %s: %w", recordPath, err)
		}
	}
	done := record[branch]
	reviewFindings := filepath.Join(request.Dir, "careful-review.md")
	step, diffArgs := "review", []string{"diff", base, head}
	if request.IsReread {
		switch {
		case done.Reviewed == "":
			return "", fmt.Errorf("careful: branch %s has no review to reread: run goblins careful without --reread first", branch)
		case done.Reread != "":
			return "", fmt.Errorf("careful: branch %s was reread at %s already, and a branch gets one reread", branch, done.Reread)
		case done.Reviewed == head:
			return "", fmt.Errorf("careful: nothing changed on branch %s since its review at %s", branch, head)
		}
		if _, err := os.Stat(reviewFindings); err != nil {
			return "", fmt.Errorf("careful: the review of branch %s left no findings to reread against: %w", branch, err)
		}
		step, diffArgs, done.Reread = "reread", []string{"diff", done.Reviewed, head}, head
		// A branch that took in the default branch since its review compares
		// its own commits then and now, so the reread reads none of the
		// default branch's changes.
		if base != done.Base {
			diffArgs = []string{"range-diff", "--no-color", done.Base + ".." + done.Reviewed, base + ".." + head}
		}
	} else {
		if done.Reviewed != "" {
			return "", fmt.Errorf("careful: branch %s was reviewed at %s already, and a branch gets one review: after your fixes run goblins careful --reread", branch, done.Reviewed)
		}
		done.Base, done.Reviewed = base, head
	}
	diff, err := git(ctx, runner, request.Worktree, diffArgs...)
	if err != nil {
		return "", err
	}
	if diff == "" {
		return "", fmt.Errorf("careful: branch %s has no change to %s", branch, step)
	}
	diffPath := filepath.Join(request.Dir, "careful-"+step+".diff")
	if err := fsx.AtomicWriteFile(diffPath, []byte(diff+"\n")); err != nil {
		return "", fmt.Errorf("careful: %w", err)
	}
	record[branch] = done
	data, err = json.Marshal(record)
	if err != nil {
		return "", fmt.Errorf("careful: %w", err)
	}
	if err := fsx.AtomicWriteFile(recordPath, data); err != nil {
		return "", fmt.Errorf("careful: %w", err)
	}
	args := []string{"--print", "--no-session", "--no-approve", "--no-mcp", "--tools", readOnlyTools, "--model", request.Model}
	if request.Effort != "" {
		args = append(args, "--thinking", request.Effort)
	}
	prompt := reviewPrompt
	if request.IsReread {
		args, prompt = append(args, "@"+reviewFindings), rereadPrompt
	}
	result, err := runner.Run(ctx, execx.Request{Dir: request.Worktree, Name: "pi", Args: append(args, "@"+diffPath, prompt), KillTree: true})
	if err != nil {
		return "", fmt.Errorf("careful: run pi: %w", err)
	}
	findings := strings.TrimSpace(string(result.Stdout))
	if result.ExitCode != 0 || findings == "" {
		return "", fmt.Errorf("careful: pi exited %d with no findings: %s", result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	if err := fsx.AtomicWriteFile(filepath.Join(request.Dir, "careful-"+step+".md"), []byte(findings+"\n")); err != nil {
		return "", fmt.Errorf("careful: %w", err)
	}
	return findings, nil
}

// defaultBranchBase is where the branch checked out in dir left the default
// branch, as origin/HEAD or origin/main names it.
func defaultBranchBase(ctx context.Context, runner execx.Runner, dir string) (string, error) {
	for _, ref := range []string{"origin/HEAD", "origin/main"} {
		if base, err := git(ctx, runner, dir, "merge-base", "HEAD", ref); err == nil {
			return base, nil
		}
	}
	return "", errors.New("careful: no default branch, as origin/HEAD or origin/main, to measure the branch against")
}

// git runs one git command in dir and returns its output without the space
// around it.
func git(ctx context.Context, runner execx.Runner, dir string, args ...string) (string, error) {
	result, err := runner.Run(ctx, execx.Request{Dir: dir, Name: "git", Args: args})
	if err != nil {
		return "", fmt.Errorf("careful: git %s: %w", strings.Join(args, " "), err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("careful: git %s exited %d: %s", strings.Join(args, " "), result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}
