package pipeline

import (
	"cmp"
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/fpresta0607/code-goblins/internal/execx"
)

// ReviewLineLimit is the most lines a branch may change for a gate run to
// start on it. In the week to 2026-10-27 reviews of changes over 2,000 lines
// read 85% of the gate's review tokens, about 41.6 million a pass, and a run
// that ends without landing reviews the whole branch again (#2002).
const ReviewLineLimit = 2000

// lockFiles are the dependency lock files a branch's size leaves out: a tool
// writes them, and no reviewer reads them line by line.
var lockFiles = []string{"go.sum", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "uv.lock", "Cargo.lock"}

// ChangedFile is a file a branch changes and how many lines it changes.
// OldPath is the path a renamed file had, and empty for any other.
type ChangedFile struct {
	Path    string
	Lines   int
	OldPath string
}

// BranchSize is how many lines a branch changes, and the files it counted,
// the largest first. Uncounted are the paths the branch changes that its size
// leaves out, binary files, lock files and files marked generated, with a
// renamed one's old path, which the risk rules still read.
type BranchSize struct {
	Lines     int
	Files     []ChangedFile
	Uncounted []string
}

// BranchSizeOf counts the lines the HEAD of worktree changes against its merge
// base with base: insertions plus deletions, leaving out binary files, files
// base's .gitattributes marks linguist-generated, and lock files. The
// attributes are read from base, never from the branch, so a branch cannot
// leave its own files out by marking them generated.
func BranchSizeOf(ctx context.Context, commands execx.Runner, worktree, base string) (BranchSize, error) {
	mergeBase, err := commands.Run(ctx, execx.Request{Dir: worktree, Name: "git", Args: []string{"merge-base", base, "HEAD"}})
	fields := strings.Fields(string(mergeBase.Stdout))
	if err != nil || mergeBase.ExitCode != 0 || len(fields) != 1 {
		return BranchSize{}, fmt.Errorf("pipeline: the merge base of HEAD and %s cannot be read, so the branch's size is unknown and no run started: %v %s", base, err, strings.TrimSpace(string(mergeBase.Stderr)))
	}
	// Both forms of the attribute are left out: a bare linguist-generated
	// sets it, and attr:linguist-generated matches only that, not =true.
	diff, err := commands.Run(ctx, execx.Request{Dir: worktree, Name: "git", Args: []string{"--attr-source=" + base, "diff", "--numstat", "-z", "-M", fields[0], "HEAD", "--", ".", ":(exclude,attr:linguist-generated)", ":(exclude,attr:linguist-generated=true)"}})
	if err != nil || diff.ExitCode != 0 {
		return BranchSize{}, fmt.Errorf("pipeline: the branch's changes since %s cannot be read, so its size is unknown and no run started: %v %s", fields[0], err, strings.TrimSpace(string(diff.Stderr)))
	}
	size, err := numstatSize(string(diff.Stdout))
	if err != nil {
		return BranchSize{}, err
	}
	every, err := commands.Run(ctx, execx.Request{Dir: worktree, Name: "git", Args: []string{"diff", "--numstat", "-z", "-M", fields[0], "HEAD"}})
	if err != nil || every.ExitCode != 0 {
		return BranchSize{}, fmt.Errorf("pipeline: every path the branch changes since %s cannot be read, so its risk is unknown and no run started: %v %s", fields[0], err, strings.TrimSpace(string(every.Stderr)))
	}
	changes, err := readNumstat(string(every.Stdout))
	if err != nil {
		return BranchSize{}, err
	}
	// A rename out of a generated path is no rename in the size's diff, which
	// left that path out, so its counted file has no old path to read.
	countedOldPath := make(map[string]string, len(size.Files))
	for _, file := range size.Files {
		countedOldPath[file.Path] = file.OldPath
	}
	for _, change := range changes {
		oldPath, isCounted := countedOldPath[change.path]
		if !isCounted {
			size.Uncounted = append(size.Uncounted, change.path)
		}
		if change.oldPath != "" && change.oldPath != oldPath {
			size.Uncounted = append(size.Uncounted, change.oldPath)
		}
	}
	return size, nil
}

// numstatChange is one file git diff --numstat -z wrote: its insertions and
// deletions as written, - for a binary file, its path, and the path a renamed
// file had.
type numstatChange struct {
	added, deleted, path, oldPath string
}

// readNumstat reads git diff --numstat -z: each file is its insertions, a
// tab, its deletions, a tab and its path, ended by a NUL, and a renamed file
// has an empty path followed by its old and new paths, each ended by a NUL.
func readNumstat(numstat string) ([]numstatChange, error) {
	var changes []numstatChange
	records := strings.Split(numstat, "\x00")
	for at := 0; at < len(records); at++ {
		if records[at] == "" {
			continue
		}
		counts := strings.SplitN(records[at], "\t", 3)
		if len(counts) != 3 {
			return nil, fmt.Errorf("pipeline: git diff --numstat wrote %q, which is no file's change", records[at])
		}
		change := numstatChange{added: counts[0], deleted: counts[1], path: counts[2]}
		if change.path == "" {
			if at+2 >= len(records) {
				return nil, fmt.Errorf("pipeline: git diff --numstat wrote a rename with no new path after %q", records[at])
			}
			change.oldPath, change.path = records[at+1], records[at+2]
			at += 2
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// numstatSize counts what git diff --numstat -z wrote, leaving out binary
// files, whose counts are - for both, and lock files.
func numstatSize(numstat string) (BranchSize, error) {
	var size BranchSize
	changes, err := readNumstat(numstat)
	if err != nil {
		return BranchSize{}, err
	}
	for _, change := range changes {
		if change.added == "-" && change.deleted == "-" {
			continue
		}
		if slices.Contains(lockFiles, path.Base(change.path)) {
			continue
		}
		added, addedErr := strconv.Atoi(change.added)
		deleted, deletedErr := strconv.Atoi(change.deleted)
		if addedErr != nil || deletedErr != nil {
			return BranchSize{}, fmt.Errorf("pipeline: git diff --numstat wrote %q for %s, whose counts are not numbers", change.added+"\t"+change.deleted, change.path)
		}
		size.Lines += added + deleted
		size.Files = append(size.Files, ChangedFile{Path: change.path, Lines: added + deleted, OldPath: change.oldPath})
	}
	slices.SortStableFunc(size.Files, func(a, b ChangedFile) int { return cmp.Compare(b.Lines, a.Lines) })
	return size, nil
}
