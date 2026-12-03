package janitor

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// HarnessHome is the folder one harness keeps its data in, conversations
// among it: Claude Code's CLAUDE_CONFIG_DIR or ~/.claude, Codex's CODEX_HOME
// or ~/.codex, pi's PI_CODING_AGENT_DIR or ~/.pi/agent (harnessmap.Find).
type HarnessHome struct {
	Harness string
	Path    string
}

// HarnessData is what one harness's data folder holds, outside the home: all
// of it, and the conversations held in the fleet's own working folders among
// it, which the sweep keeps to the settings' conversation_days.
type HarnessData struct {
	Folder        string `json:"folder"`
	Bytes         int64  `json:"bytes"`
	Conversations int64  `json:"conversations"`
	// IsIncomplete is a folder holding an entry the sweep could not read,
	// whose bytes, and the conversations' among them, are then what it could
	// count.
	IsIncomplete bool `json:"incomplete,omitempty"`
}

// codexMetaLimit bounds the first line of a Codex rollout the sweep reads for
// the working folder it was held in; a line longer is left unread, and its
// rollout kept.
const codexMetaLimit = 4 << 20

// conversationSweep is what one pass over the harnesses' conversations needs:
// the folders the fleet works in, which make a conversation the fleet's, the
// working folders and sessions of the tasks the home still records, live or
// paused, which keep theirs, and the age past which a finished task's goes.
type conversationSweep struct {
	roots    []string
	kept     []string
	sessions map[string]bool
	before   time.Time
	days     int
}

// sweepConversations keeps each harness's conversations of the fleet to the
// settings' conversation_days (#3025). A conversation is the fleet's when it
// was held in a working folder under the home's worktrees or scratch folders
// or the gate's worktrees: Claude Code keeps one folder of conversations for
// each working folder, pi likewise, and a Codex rollout names its own. It goes
// once nothing in it was written for conversation_days, while no task the
// home records, live or paused, works in that folder or one inside it, names
// its session as the one it resumes, and while the working folder itself is
// not there, as a worktree or a gate run's checkout that still is. A
// conversation held anywhere else, as the Overlord's own sessions in his
// checkouts and the CEO's in the home, is never looked at. When a task record
// or a folder that decides it cannot be read, none goes. It returns what each
// harness's folder holds once it is done.
func (cfg Config) sweepConversations(record *Record) map[string]HarnessData {
	if len(cfg.Harnesses) == 0 {
		return nil
	}
	sweep, err := cfg.conversationSweep()
	if err != nil {
		record.Notes = append(record.Notes, "no harness conversation was removed, as what keeps one could not all be read: "+err.Error())
	}
	data := map[string]HarnessData{}
	for _, harness := range cfg.Harnesses {
		var held int64
		isHeldWhole := true
		switch harness.Harness {
		case "claude":
			held, isHeldWhole = sweep.folders(filepath.Join(harness.Path, "projects"), "Claude Code", fleettree.ClaudeProjectFolder, err == nil, record)
		case "pi":
			held, isHeldWhole = sweep.folders(filepath.Join(harness.Path, "sessions"), "pi", piFolder, err == nil, record)
		case "codex":
			held, isHeldWhole = sweep.rollouts(harness.Path, err == nil, record)
		}
		bytes, isWhole := sizeOf(harness.Path)
		data[harness.Harness] = HarnessData{Folder: harness.Path, Bytes: bytes, Conversations: held, IsIncomplete: !isWhole || !isHeldWhole}
	}
	return data
}

// piFolder is the name of the folder pi keeps the sessions of dir in, without
// the two hyphens it closes the name with, so a working folder inside dir
// names one that goes on from it.
func piFolder(dir string) string {
	return strings.TrimSuffix(fleettree.PiSessionFolder(dir), "--")
}

// conversationSweep reads what keeps a conversation: the working folders and
// sessions of every task the home records, and every working folder under the
// fleet's folders that is still there.
func (cfg Config) conversationSweep() (conversationSweep, error) {
	sweep := conversationSweep{sessions: map[string]bool{}, days: cfg.Settings.ConversationDays}
	sweep.before = cfg.Now.Add(-time.Duration(sweep.days) * 24 * time.Hour)
	worktrees, scratch := cfg.Home.WorktreeRoots(), cfg.Home.ScratchRoots()
	for _, root := range append(append(append([]string{}, worktrees...), scratch...), cfg.GateWorktrees...) {
		if root != "" {
			sweep.roots = append(sweep.roots, filepath.Clean(root))
		}
	}
	if len(cfg.Inventory.UnreadableTasks) > 0 {
		return sweep, errors.New("a task record could not be read")
	}
	for _, task := range cfg.Inventory.Tasks {
		sweep.kept = append(sweep.kept, task.Meta.Extras...)
		sweep.kept = append(sweep.kept, task.Meta.Worktree)
		scratchFolder, err := state.TaskScratch(cfg.Home.State, task.Meta)
		if err != nil {
			return sweep, fmt.Errorf("task %s's scratch folder: %w", task.ID, err)
		}
		sweep.kept = append(sweep.kept, scratchFolder)
		conversation, err := state.ReadConversation(cfg.Home.State, task.ID)
		switch {
		case err == nil:
			sweep.sessions[strings.ToLower(conversation.Session)] = true
		case !errors.Is(err, fs.ErrNotExist):
			return sweep, err
		}
	}
	// A working folder is a project's task under the worktrees folders and a
	// gate repository's run under the gate's, and a task under scratch.
	depths := map[string]int{}
	for _, root := range worktrees {
		depths[root] = 2
	}
	for _, root := range cfg.GateWorktrees {
		depths[root] = 2
	}
	for _, root := range scratch {
		depths[root] = 1
	}
	for root, depth := range depths {
		folders, err := foldersAt(root, depth)
		if err != nil {
			return sweep, err
		}
		sweep.kept = append(sweep.kept, folders...)
	}
	return sweep, nil
}

// foldersAt are the folders depth levels under root; a root that is not
// there holds none.
func foldersAt(root string, depth int) ([]string, error) {
	if root == "" {
		return nil, nil
	}
	level := []string{root}
	for range depth {
		var next []string
		for _, folder := range level {
			entries, err := os.ReadDir(folder)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				if entry.IsDir() {
					next = append(next, filepath.Join(folder, entry.Name()))
				}
			}
		}
		level = next
	}
	return level, nil
}

// names reports whether name, a harness's folder for a working folder, is the
// one name gives folder or one inside it: the same, or the same going on with
// a hyphen, as a separator becomes. A sibling whose name goes on from it, as
// task-2 from task, matches too, which keeps more, never less.
func namesFolder(name, folder string, nameOf func(string) string) bool {
	own := strings.ToLower(nameOf(filepath.Clean(folder)))
	name = strings.ToLower(name)
	return name == own || strings.HasPrefix(name, own+"-")
}

// folders sweeps a harness that keeps one folder of conversations for each
// working folder, named by nameOf, in dir: Claude Code's projects and pi's
// sessions. It returns the bytes of the fleet's conversations it kept, and
// whether it could read them all.
func (sweep conversationSweep) folders(dir, harness string, nameOf func(string) string, isSweepable bool, record *Record) (int64, bool) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, true
	}
	if err != nil {
		record.Notes = append(record.Notes, harness+"'s conversations in "+dir+" could not be read: "+err.Error())
		return 0, false
	}
	var held int64
	isWhole := true
	for _, entry := range entries {
		if !entry.IsDir() || !sweep.isFleets(entry.Name(), nameOf) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		newest, bytes, err := newestWrite(path)
		isWhole = isWhole && err == nil
		if err != nil || !isSweepable || !newest.Before(sweep.before) || sweep.keeps(path, entry.Name(), nameOf) {
			held += bytes
			continue
		}
		if err := fsx.RemoveAll(path); err != nil {
			held += bytes
			record.Kept = append(record.Kept, Item{Kind: "conversation", Path: path, Bytes: bytes, Detail: "something still holds it open: " + err.Error()})
			continue
		}
		record.Removed = append(record.Removed, Item{Kind: "conversation", Path: path, Bytes: bytes, Detail: fmt.Sprintf("%s's conversations of a working folder of the fleet's that no live or paused task holds, nothing written in them for %d days", harness, sweep.days)})
	}
	return held, isWhole
}

// isFleets reports whether name is a harness's folder for a working folder
// inside one of the fleet's own.
func (sweep conversationSweep) isFleets(name string, nameOf func(string) string) bool {
	for _, root := range sweep.roots {
		if strings.HasPrefix(strings.ToLower(name), strings.ToLower(nameOf(root))+"-") {
			return true
		}
	}
	return false
}

// keeps reports whether the conversations in path, named name, belong to a
// working folder a task still records or that is still there, or hold a
// session a task resumes.
func (sweep conversationSweep) keeps(path, name string, nameOf func(string) string) bool {
	for _, folder := range sweep.kept {
		if folder != "" && namesFolder(name, folder, nameOf) {
			return true
		}
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return true
	}
	for _, entry := range entries {
		base := strings.ToLower(strings.TrimSuffix(entry.Name(), ".jsonl"))
		if _, id, found := strings.Cut(base, "_"); found {
			base = id
		}
		if sweep.sessions[base] {
			return true
		}
	}
	return false
}

// rollouts sweeps Codex, which keeps one rollout file for each session, by
// date, and names in its first line the working folder it was held in. It
// returns the bytes of the fleet's rollouts it kept, and whether it could
// read them all.
func (sweep conversationSweep) rollouts(home string, isSweepable bool, record *Record) (int64, bool) {
	var held int64
	isWhole := true
	for _, dir := range []string{filepath.Join(home, "sessions"), filepath.Join(home, "archived_sessions")} {
		_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					isWhole = false
					record.Notes = append(record.Notes, "Codex's conversations in "+dir+" could not all be read: "+err.Error())
				}
				return nil
			}
			name := entry.Name()
			if !entry.Type().IsRegular() || !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
				return nil
			}
			cwd, session, err := rolloutMeta(path)
			if err != nil || !sweep.isUnderRoot(cwd) {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				isWhole = false
				return nil
			}
			if !isSweepable || !info.ModTime().Before(sweep.before) || sweep.sessions[strings.ToLower(session)] || sweep.isKeptFolder(cwd) {
				held += info.Size()
				return nil
			}
			if err := fsx.Remove(path); err != nil {
				held += info.Size()
				record.Kept = append(record.Kept, Item{Kind: "conversation", Path: path, Bytes: info.Size(), Detail: "something still holds it open: " + err.Error()})
				return nil
			}
			record.Removed = append(record.Removed, Item{Kind: "conversation", Path: path, Bytes: info.Size(), Detail: fmt.Sprintf("a Codex rollout held in a working folder of the fleet's that no live or paused task holds, nothing written in it for %d days", sweep.days)})
			return nil
		})
	}
	return held, isWhole
}

// rolloutMeta reads the working folder and session a Codex rollout names in
// its first line.
func rolloutMeta(path string) (cwd, session string, err error) {
	file, err := fsx.Open(path)
	if err != nil {
		return "", "", err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 64<<10)
	var line []byte
	for {
		chunk, isPrefix, err := reader.ReadLine()
		if err != nil {
			return "", "", err
		}
		line = append(line, chunk...)
		if len(line) > codexMetaLimit {
			return "", "", errors.New("its first line is too long to read")
		}
		if !isPrefix {
			break
		}
	}
	var meta struct {
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(line, &meta); err != nil {
		return "", "", err
	}
	if meta.Payload.Cwd == "" {
		return "", "", errors.New("it names no working folder")
	}
	return filepath.Clean(meta.Payload.Cwd), meta.Payload.ID, nil
}

// isUnderRoot reports whether path is a folder inside one of the fleet's.
func (sweep conversationSweep) isUnderRoot(path string) bool {
	for _, root := range sweep.roots {
		if isInside(path, root) {
			return true
		}
	}
	return false
}

// isKeptFolder reports whether path is a working folder a task still records
// or that is still there, or a folder inside one.
func (sweep conversationSweep) isKeptFolder(path string) bool {
	for _, folder := range sweep.kept {
		if folder != "" && (fsx.EqualPath(path, filepath.Clean(folder)) || isInside(path, folder)) {
			return true
		}
	}
	return false
}

// isInside reports whether path is strictly inside folder.
func isInside(path, folder string) bool {
	folder = filepath.Clean(folder)
	return fsx.HasPathPrefix(path, folder+string(filepath.Separator)) && len(path) > len(folder)+1
}
