package supervisor

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/monitor"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// keptReads remembers what each fleet file gave the last time the snapshot
// read it, for as long as the file's size and modification time stay what
// they were. A snapshot reads several hundred files, nearly all unchanged
// since the one before, and on 2026-10-02 opening a file cost the fleet's
// machine 20 to 80 ms in bursts, while asking for its size and time cost
// little: one build took 3 to 13 seconds. Every file kept this way is written
// whole and renamed into place, or appended to and closed, so a change shows
// in its size or its time, except a same-size rewrite within one tick of the
// file system's clock, which keeps both (#3000): a file written as late as
// keptTick before its read is read again by the next build.
type keptReads struct {
	mu    sync.Mutex
	reads map[string]keptRead
	// While a snapshot is being built, the disk is asked about each path
	// once, and about the files of the folders the build reads whole
	// together, in one listing of each folder: builds counts the builds in
	// progress, looks is what this build has asked so far, and lists holds
	// the listing of each folder in folders once it was read.
	builds     int
	generation uint64
	folders    []string
	looks      map[string]look
	lists      map[string]map[string]fs.FileInfo
}

// look is what the disk said of a path, as os.Stat gives it.
type look struct {
	info fs.FileInfo
	err  error
}

// fileSign is what tells one state of a file from another without opening it.
type fileSign struct {
	size int64
	mod  time.Time
	gone bool
}

type keptRead struct {
	signs []fileSign
	// readAt is when read was called, before it opened anything, and
	// generation the build it was called in, zero outside one.
	readAt     time.Time
	generation uint64
	value      any
	err        error
}

// isSettled reports whether every file of the read was last written at least
// keptTick before it, so any later write stamps the file with a later time.
// A file written as late as that may since have been rewritten at its size
// within the same tick, which leaves its size and time as they were.
func (read keptRead) isSettled() bool {
	return !slices.ContainsFunc(read.signs, func(sign fileSign) bool {
		return !sign.gone && !sign.mod.Before(read.readAt.Add(-keptTick))
	})
}

// keptTick is more than the longest a file system's clock lags the clock
// time.Now reads, the time a write stamps a file with. Linux stamps a file
// from a coarse kernel clock that ticks every 1 to 10 ms: in WSL Ubuntu, six
// same-size writes in a row got one time. Windows' clock ticks every 15.6 ms
// by default. A home on a file system with coarser times, such as FAT's two
// seconds, is not covered.
const keptTick = 100 * time.Millisecond

// keptLimit bounds what is remembered; past it everything is read again.
const keptLimit = 4096

// begin starts a build that reads folders whole, and the function it returns
// ends it. What an earlier build asked of the disk is asked again.
func (k *keptReads) begin(folders ...string) func() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.builds++
	k.generation++
	k.folders, k.looks, k.lists = folders, map[string]look{}, map[string]map[string]fs.FileInfo{}
	return func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		if k.builds--; k.builds == 0 {
			k.looks, k.lists = nil, nil
		}
	}
}

// look is what the disk says of path now, as os.Stat gives it. During a
// build it is asked once, whoever asks and whatever for, and for a file in a
// folder the build reads whole it is taken from that folder's listing. A
// folder is always asked itself: a listing shows a folder's time as it was
// before the last changes inside it.
func (k *keptReads) look(path string) (fs.FileInfo, error) {
	k.mu.Lock()
	if k.builds == 0 {
		k.mu.Unlock()
		return os.Stat(path)
	}
	if seen, ok := k.looks[path]; ok {
		k.mu.Unlock()
		return seen.info, seen.err
	}
	folder := filepath.Dir(path)
	isListed := slices.Contains(k.folders, folder)
	list := k.lists[folder]
	generation := k.generation
	k.mu.Unlock()
	info, list, err := ask(path, isListed, list)
	k.mu.Lock()
	if k.builds > 0 && k.generation == generation && (err == nil || errors.Is(err, fs.ErrNotExist)) {
		k.looks[path] = look{info, err}
		if list != nil {
			k.lists[folder] = list
		}
	}
	k.mu.Unlock()
	return info, err
}

// ask reads the disk without holding the cache's lock.
func ask(path string, isListed bool, list map[string]fs.FileInfo) (fs.FileInfo, map[string]fs.FileInfo, error) {
	folder := filepath.Dir(path)
	if !isListed {
		info, err := os.Stat(path)
		return info, nil, err
	}
	if list == nil {
		entries, err := os.ReadDir(folder)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, err
		}
		list = make(map[string]fs.FileInfo, len(entries))
		for _, entry := range entries {
			info, err := entry.Info()
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, nil, err
			}
			list[fsx.PathKey(filepath.Join(folder, entry.Name()))] = info
		}
	}
	info, ok := list[fsx.PathKey(filepath.Join(folder, filepath.Base(path)))]
	switch {
	case !ok:
		return nil, list, &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
	case info.IsDir():
		info, err := os.Stat(path)
		return info, list, err
	}
	return info, list, nil
}

// kept returns what read gave the last time for these paths, while each of
// them is as it was then, and otherwise calls read and remembers its result.
// kind tells apart two readings of the same file. A missing file is a state
// like any other; a result that failed for another reason is never kept.
// What it returns is shared with later callers, who must not change it.
func kept[T any](k *keptReads, kind string, paths []string, read func() (T, error)) (T, error) {
	return keptAsking(k, k.look, kind, paths, read)
}

// keptWritten is kept for files the caller has just written during a build,
// which the build last saw as they were before the write: it asks the disk
// itself, so the rest of the build finds them as they are now, and the next
// build reads them once more, since they were just written. A read earlier
// in the build is kept only once its files had settled, since the write may
// have kept their size and time.
func keptWritten[T any](k *keptReads, kind string, paths []string, read func() (T, error)) (T, error) {
	return keptLooking(k, os.Stat, false, kind, paths, read)
}

// keptAsking is kept, asking look what the disk says of each path. A read
// taken earlier in the same build is kept whenever its files look as they
// did, since the build asks the disk about each path once.
func keptAsking[T any](k *keptReads, look func(path string) (fs.FileInfo, error), kind string, paths []string, read func() (T, error)) (T, error) {
	return keptLooking(k, look, true, kind, paths, read)
}

// keptLooking is keptAsking, keeping a read taken earlier in the same build
// whatever its files' times only when isBuildsView.
func keptLooking[T any](k *keptReads, look func(path string) (fs.FileInfo, error), isBuildsView bool, kind string, paths []string, read func() (T, error)) (T, error) {
	signs := make([]fileSign, len(paths))
	for i, path := range paths {
		info, err := look(path)
		switch {
		case err == nil:
			signs[i] = fileSign{size: info.Size(), mod: info.ModTime()}
		case errors.Is(err, fs.ErrNotExist):
			signs[i] = fileSign{gone: true}
		default:
			return read()
		}
	}
	key := kind + "\x00" + strings.Join(paths, "\x00")
	k.mu.Lock()
	prior, found := k.reads[key]
	var generation uint64
	if k.builds > 0 {
		generation = k.generation
	}
	k.mu.Unlock()
	isThisBuild := isBuildsView && generation != 0 && prior.generation == generation
	if found && (isThisBuild || prior.isSettled()) && slices.EqualFunc(prior.signs, signs, func(a, b fileSign) bool { return a.gone == b.gone && a.size == b.size && a.mod.Equal(b.mod) }) {
		if value, ok := prior.value.(T); ok {
			return value, prior.err
		}
	}
	readAt := time.Now()
	value, err := read()
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		k.mu.Lock()
		if k.reads == nil || len(k.reads) >= keptLimit {
			k.reads = map[string]keptRead{}
		}
		k.reads[key] = keptRead{signs, readAt, generation, value, err}
		k.mu.Unlock()
	}
	return value, err
}

// forget drops what kind remembers of paths, for a reading nothing asks for
// again.
func (k *keptReads) forget(kind string, paths ...string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.reads, kind+"\x00"+strings.Join(paths, "\x00"))
}

// created is when the file at path was created, zero when it is not there.
func (s *Service) created(path string) time.Time {
	info, err := s.reads.look(path)
	if err != nil {
		return time.Time{}
	}
	return created(info)
}

// sessionStarted is when a goblin started: its worktree is made fresh by goblins
// spawn and kept across a switch, which writes a new spawn generation, so
// the generation's time dates the session only when the folder cannot.
func (s *Service) sessionStarted(meta state.TaskMeta) time.Time {
	if at := s.created(meta.Worktree); !at.IsZero() {
		return at
	}
	return spawnTime(meta.SpawnGen)
}

// The readers below are the snapshot's: each reads as the function it names
// does, once per state of its file.

func (s *Service) ceoConversationLeft() string {
	path := ceoConversationLeftPath(s.Store.Home.State)
	data, _ := kept(&s.reads, "ceo-conversation-left", []string{path}, func() ([]byte, error) { return fsx.ReadFile(path) })
	return ceoConversationLeftNotice(data)
}

// ceoEngine is the engine the CEO was selected to run, read once per state of
// its file: a snapshot that opened it every time spent one more open than the
// budget the board's own reads keep.
func (s *Service) ceoEngine() (CEOEngine, error) {
	directory := s.Store.Home.State
	return kept(&s.reads, "ceo-engine", []string{filepath.Join(directory, "ceo-engine.json")}, func() (CEOEngine, error) { return ReadCEOEngine(directory) })
}

func (s *Service) taskMeta(id string) (state.TaskMeta, error) {
	directory := s.Store.Home.State
	return kept(&s.reads, "meta", []string{state.TaskMetaPath(directory, id)}, func() (state.TaskMeta, error) { return state.ReadTaskMeta(directory, id) })
}

// keptConversation is the conversation the board kept for a task, read once
// per state of its file as every other file a snapshot reads is: a snapshot
// runs every few seconds, and opening one file for each goblin every time
// broke the read budget the board's own reads keep.
func (s *Service) keptConversation(id string) (state.Conversation, error) {
	directory := s.Store.Home.State
	return kept(&s.reads, "conversation", []string{state.ConversationPath(directory, id)}, func() (state.Conversation, error) {
		return state.ReadConversation(directory, id)
	})
}

// Lifecycle includes live teardown identities, so file signatures cannot cache it.
func (s *Service) lifecycle(id string) (state.Lifecycle, error) {
	if err := state.ValidTaskID(id); err != nil {
		return state.Lifecycle{}, err
	}
	directory := s.Store.Home.State
	path := state.LifecyclePath(directory, id)
	if _, err := s.reads.look(path); errors.Is(err, fs.ErrNotExist) {
		var record state.Lifecycle
		// The parent distinguishes a missing folder from a missing file.
		_, err := kept(&s.reads, "lifecycle-absence", []string{path, filepath.Dir(path)}, func() (struct{}, error) {
			var err error
			record, err = state.ReadLifecycle(directory, id)
			return struct{}{}, err
		})
		if err != nil {
			return record, err
		}
	}
	return state.ReadLifecycle(directory, id)
}

func (s *Service) observation(id string) (monitor.Observation, error) {
	directory := s.Store.Home.State
	return kept(&s.reads, "observation", []string{monitor.ObservationPath(directory, id)}, func() (monitor.Observation, error) { return monitor.ReadObservation(directory, id) })
}

// statusTail is the last 200 lines of a task's status log.
func (s *Service) statusTail(id string) ([]string, error) {
	directory := s.Store.Home.State
	return kept(&s.reads, "status", []string{state.StatusPath(directory, id)}, func() ([]string, error) { return state.TailStatus(directory, id, 200) })
}

func (s *Service) backlog() (fleet.BacklogRows, error) {
	h := s.Store.Home
	return kept(&s.reads, "backlog", []string{filepath.Join(h.Data, "backlog.md")}, func() (fleet.BacklogRows, error) { return fleet.ReadBacklog(h) })
}

// queuedTask reads a queued task from everything fleet.ReadQueuedTask
// consults: the backlog, the task's brief, its task record and status log,
// its outcome and accepted delivery, the archive's listing and the done
// archive. That a task is not queued is an answer like any other, and is
// kept.
func (s *Service) queuedTask(id string) (fleet.QueuedTask, error) {
	type answer struct {
		task      fleet.QueuedTask
		notQueued bool
	}
	h := s.Store.Home
	paths := []string{filepath.Join(h.Data, "backlog.md"), filepath.Join(h.Data, id, "brief.md"), state.TaskMetaPath(h.State, id), state.StatusPath(h.State, id), filepath.Join(h.State, state.ArchiveDirName), filepath.Join(h.State, "outcomes", id+".json"), state.AcceptedDeliveryPath(h.State, id), filepath.Join(h.Data, fleet.DoneArchiveName)}
	read, err := kept(&s.reads, "queued", paths, func() (answer, error) {
		backlog, err := s.backlog()
		if err != nil {
			return answer{}, err
		}
		task, err := backlog.ReadQueuedTask(h, id)
		if errors.Is(err, fleet.ErrNotQueued) {
			return answer{notQueued: true}, nil
		}
		return answer{task: task}, err
	})
	if read.notQueued {
		return fleet.QueuedTask{}, fleet.ErrNotQueued
	}
	return read.task, err
}

func (s *Service) briefProject(path string) string {
	project, _ := kept(&s.reads, "brief-project", []string{path}, func() (string, error) { return briefProject(path), nil })
	return project
}

// hasHandoff reports whether openTaskHandoff would open a handoff for task
// id, opening each place one may be only when that place changed.
func (s *Service) hasHandoff(id string, archived func() ([]os.DirEntry, error)) bool {
	h := s.Store.Home
	meta, metaErr := s.taskMeta(id)
	places, err := handoffPlaces(h, id, meta, metaErr, s.lifecycle, archived)
	if err != nil {
		return false
	}
	for _, place := range places {
		found, err := kept(&s.reads, "handoff", []string{filepath.Join(place.root, place.path)}, func() (bool, error) {
			file, err := openHandoff(place)
			if err != nil {
				return false, err
			}
			return true, file.Close()
		})
		if found || err != nil && !errors.Is(err, fs.ErrNotExist) {
			return found
		}
	}
	return false
}
