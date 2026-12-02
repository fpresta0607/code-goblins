package janitor

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/layout"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// retiredGrace is how long a retired task's folders keep everything they
// hold, so what a task left can still be read the day it finishes.
const retiredGrace = 24 * time.Hour

// DataLimit is the size over which the sweep reports the data folder: the
// fleet's records take far less, so anything past it is files that belong
// somewhere else.
const DataLimit = 200 << 20

// keptBackups is how many backups of each kind state\backups keeps.
const keptBackups = 2

// archivedTask is a retired task's folder in state\archive, its task
// temporary folder that cleanup moved there, named for the task and the time
// it was archived.
var archivedTask = regexp.MustCompile(`^(.+)\.(\d{8}T\d{6}Z)$`)

// backupName is a backup in state\backups: its kind, then the time it was
// taken, then any extension, as home-migrate-20260926T221124Z or
// skills-20261005.tar.
var backupName = regexp.MustCompile(`^(.+?)-(\d{8}(?:T\d{6}Z)?)((?:\.[A-Za-z0-9]+)*)$`)

// isTextRecord reports whether a file at the top of a retired task's folder
// is part of its text record: its brief, report, decisions, handoffs and
// instruction, all Markdown, its notes in plain text, and its status log.
func isTextRecord(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".status")
}

// trimRetiredTasks keeps only the text record of every retired task: the
// folder cleanup archived its task temporary folder into, and its data
// folder once filing moved it to data\archive\finished, or while filing
// keeps it in data because something still names it, whose deliverables also
// stay, and in data what names it by path. A task is retired when no live
// record of it is left; its folders keep everything for a day after that.
func (cfg Config) trimRetiredTasks(processes []commandLine, record *Record) {
	if len(cfg.Inventory.UnreadableTasks) > 0 {
		record.Notes = append(record.Notes, "a task record could not be read, so no retired task's folder was trimmed")
		return
	}
	live := map[string]bool{}
	for _, task := range cfg.Inventory.Tasks {
		live[fsx.PathKey(filepath.Join(cfg.Home.State, task.ID))] = true
	}
	archive := filepath.Join(cfg.Home.State, state.ArchiveDirName)
	for _, entry := range cfg.readFolder(archive, record) {
		match := archivedTask.FindStringSubmatch(entry.Name())
		if match == nil || !entry.IsDir() || live[fsx.PathKey(filepath.Join(cfg.Home.State, match[1]))] {
			continue
		}
		archived, err := time.Parse("20060102T150405Z", match[2])
		if err != nil || cfg.Now.Sub(archived) < retiredGrace {
			continue
		}
		cfg.keepTextRecord(filepath.Join(archive, entry.Name()), "a retired task's scratch, logs and build output", processes, record, nil)
	}
	finished := filepath.Join(cfg.Home.Data, "archive", "finished")
	for _, entry := range cfg.readFolder(finished, record) {
		if !entry.IsDir() || live[fsx.PathKey(filepath.Join(cfg.Home.State, entry.Name()))] {
			continue
		}
		cfg.keepTextRecord(filepath.Join(finished, entry.Name()), "a finished task's evidence", processes, record, nil)
	}
	filing, err := layout.ReadRecord(cfg.Home.State)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		record.Notes = append(record.Notes, "the filing record could not be read, so no finished folder kept in data was trimmed: "+err.Error())
	}
	for _, kept := range filing.Kept {
		folder := filepath.Join(cfg.Home.Data, kept.ID)
		if !kept.IsFinished || live[fsx.PathKey(filepath.Join(cfg.Home.State, kept.ID))] {
			continue
		}
		// A pass since the record may have filed it.
		if _, err := os.Stat(folder); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		cfg.keepTextRecord(folder, "a finished task's evidence; filing keeps the folder in data ("+kept.Reason+")", processes, record, kept.Named)
	}
}

// readFolder lists dir, noting a folder that is there but cannot be read.
func (cfg Config) readFolder(dir string, record *Record) []os.DirEntry {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		record.Notes = append(record.Notes, dir+" could not be read: "+err.Error())
	}
	return entries
}

// keepTextRecord removes everything at the top of folder but its text record,
// its deliverables and the entries keep names, all or nothing: it removes
// nothing while a running process names the folder, anything in what it
// would remove was written in the last day, cannot be read or is a link, or a
// git repository is among it, whose work nothing here can prove landed. The
// last two are reported.
func (cfg Config) keepTextRecord(folder, what string, processes []commandLine, record *Record, keep []string) {
	if anyNames(processes, folder) {
		return
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		record.Notes = append(record.Notes, "left "+folder+": it could not be read: "+err.Error())
		return
	}
	var doomed []string
	for _, entry := range entries {
		path := filepath.Join(folder, entry.Name())
		isKept := slices.ContainsFunc(keep, func(name string) bool { return fsx.EqualPath(path, filepath.Join(folder, name)) })
		if entry.Type().IsRegular() && isTextRecord(entry.Name()) || entry.IsDir() && fsx.EqualPath(path, filepath.Join(folder, "deliverables")) || isKept {
			continue
		}
		doomed = append(doomed, path)
	}
	if len(doomed) == 0 {
		return
	}
	var bytes int64
	for _, path := range doomed {
		repository, err := findRepository(path)
		if err == nil && repository != "" {
			record.Strays = append(record.Strays, Item{Kind: "retired", Path: folder, Detail: "holds a git repository at " + repository + ", whose work nothing proves landed; remove it by hand once it is"})
			return
		}
		newest, size, walkErr := newestWrite(path)
		if err = errors.Join(err, walkErr); err != nil {
			record.Strays = append(record.Strays, Item{Kind: "retired", Path: folder, Detail: "left as it is, because what it holds could not all be read: " + err.Error()})
			return
		}
		if cfg.Now.Sub(newest) < retiredGrace {
			return
		}
		bytes += size
	}
	for _, path := range doomed {
		if err := fsx.RemoveAll(path); err != nil {
			record.Kept = append(record.Kept, Item{Kind: "retired", Path: path, Detail: "something still holds it open: " + err.Error()})
		}
	}
	record.Removed = append(record.Removed, Item{Kind: "retired", Path: folder, Bytes: bytes, Detail: what + "; its text record stays"})
}

// findRepository is the first git repository, a .git folder or file, at or
// under path, leaving out a checkout linked to no repository
// (isUnregisteredCheckout). Links are not followed.
func findRepository(path string) (string, error) {
	found := ""
	err := filepath.WalkDir(path, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// The fold first spares the case rule's question for every other
		// entry of a large tree.
		if strings.EqualFold(entry.Name(), ".git") && fsx.EqualPath(current, filepath.Join(filepath.Dir(current), ".git")) {
			if !entry.IsDir() && isUnregisteredCheckout(current) {
				return nil
			}
			found = current
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}

// isUnregisteredCheckout reports whether the .git file at path links its
// checkout to no repository: its gitdir is a place under the checkout's own
// .git, which is this file, so it cannot exist. fallow audit marks the base
// checkouts it caches in a temporary folder so, hundreds of them in the gate's
// own (#3025). Such a checkout has no history, index or branch, so git keeps
// nothing of it that could be lost. The gitdir may name the checkout through a
// junction, so the folder it names is matched to the checkout as the folder it
// is, never by name: a worktree of a repository moved away names a folder of
// the checkout's name too.
func isUnregisteredCheckout(path string) bool {
	data, err := fsx.ReadFile(path)
	if err != nil {
		return false
	}
	gitdir, isLink := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	gitdir = filepath.Clean(strings.TrimSpace(gitdir))
	if !isLink || !filepath.IsAbs(gitdir) {
		return false
	}
	// A place under a file is not found on Windows and is not a directory
	// elsewhere.
	if _, err := os.Lstat(gitdir); !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return false
	}
	checkout, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return false
	}
	for parent := gitdir; filepath.Dir(parent) != parent; parent = filepath.Dir(parent) {
		if strings.EqualFold(filepath.Base(parent), ".git") {
			named, err := os.Stat(filepath.Dir(parent))
			return err == nil && os.SameFile(named, checkout)
		}
	}
	return false
}

// keepRecentBackups keeps the newest two backups of each kind in
// state\backups. A backup whose name carries no time is a kind of its own and
// stays.
func (cfg Config) keepRecentBackups(processes []commandLine, record *Record) {
	dir := filepath.Join(cfg.Home.State, "backups")
	kinds := map[string][]string{}
	for _, entry := range cfg.readFolder(dir, record) {
		if match := backupName.FindStringSubmatch(entry.Name()); match != nil {
			kind := fsx.PathKey(filepath.Join(dir, match[1]+match[3]))
			kinds[kind] = append(kinds[kind], entry.Name())
		}
	}
	for _, names := range kinds {
		sort.Slice(names, func(i, j int) bool {
			return backupName.FindStringSubmatch(names[i])[2] > backupName.FindStringSubmatch(names[j])[2]
		})
		for _, name := range names[min(keptBackups, len(names)):] {
			cfg.removeBackup(filepath.Join(dir, name), processes, record)
		}
	}
}

func (cfg Config) removeBackup(path string, processes []commandLine, record *Record) {
	if anyNames(processes, path) {
		return
	}
	_, bytes, err := newestWrite(path)
	if err != nil {
		record.Notes = append(record.Notes, "left "+path+": what it holds could not all be read")
		return
	}
	if err := fsx.RemoveAll(path); err != nil {
		record.Kept = append(record.Kept, Item{Kind: "backup", Path: path, Detail: "something still holds it open: " + err.Error()})
		return
	}
	record.Removed = append(record.Removed, Item{Kind: "backup", Path: path, Bytes: bytes, Detail: fmt.Sprintf("older than the newest %d backups of its kind", keptBackups)})
}

// largestDataShown is how many of the data folder's largest folders its
// report names.
const largestDataShown = 5

// reportDataSize reports a data folder over DataLimit, which holds files its
// records do not need, with its largest folders, largest first, and why
// filing leaves each where it is.
func (cfg Config) reportDataSize(record *Record) {
	if record.Buckets.Data <= DataLimit {
		return
	}
	detail := fmt.Sprintf("data holds %.0f MB, over the %d MB its records need: binaries, archives, logs and evidence belong in a task's scratch, which goes when the task does", float64(record.Buckets.Data)/(1<<20), DataLimit>>20)
	entries, _ := os.ReadDir(cfg.Home.Data)
	why := map[string]string{}
	if filing, err := layout.ReadRecord(cfg.Home.State); err == nil {
		for _, kept := range filing.Kept {
			why[fsx.PathKey(filepath.Join(cfg.Home.Data, kept.ID))] = kept.Reason
		}
	}
	type folder struct {
		name  string
		bytes int64
	}
	var folders []folder
	for _, entry := range entries {
		if entry.IsDir() {
			folders = append(folders, folder{entry.Name(), Size(filepath.Join(cfg.Home.Data, entry.Name()))})
		}
	}
	slices.SortStableFunc(folders, func(a, b folder) int { return cmp.Compare(b.bytes, a.bytes) })
	var largest []string
	for _, f := range folders[:min(len(folders), largestDataShown)] {
		line := fmt.Sprintf("data/%s %.1f MB", f.name, float64(f.bytes)/(1<<20))
		if reason := why[fsx.PathKey(filepath.Join(cfg.Home.Data, f.name))]; reason != "" {
			line += " (" + reason + ")"
		}
		largest = append(largest, line)
	}
	if len(largest) > 0 {
		detail += "; the largest: " + strings.Join(largest, ", ")
	}
	record.Strays = append(record.Strays, Item{Kind: "data", Path: cfg.Home.Data, Bytes: record.Buckets.Data, Detail: detail})
}
