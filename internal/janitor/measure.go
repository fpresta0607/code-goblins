package janitor

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/state"
)

// Buckets is what the home holds, in bytes, by what holds it: each task's
// worktrees (its own and its extras) and scratch folder, each shared cache,
// the binaries, the fleet's state and the Overlord's data.
type Buckets struct {
	Worktrees map[string]int64 `json:"worktrees,omitempty"`
	Scratch   map[string]int64 `json:"scratch,omitempty"`
	Caches    map[string]int64 `json:"caches,omitempty"`
	Bin       int64            `json:"bin"`
	State     int64            `json:"state"`
	Data      int64            `json:"data"`
	// Verification is what the verification store at VerificationStore holds
	// outside the home: the execution records and their logs, the kept
	// passes and the reports, and the line's own store where the store is in
	// its usual place. Its own retention bounds what it keeps of executions
	// (verify.PruneExecutions), and Total, the home's, leaves it out. An
	// empty VerificationStore is a store whose folder could not be named,
	// which measures nothing.
	Verification      int64  `json:"verification"`
	VerificationStore string `json:"verification_store,omitempty"`
	// Harnesses is what each harness's data folder holds outside the home,
	// by harness, and the fleet's conversations among it; Total leaves it
	// out.
	Harnesses map[string]HarnessData `json:"harnesses,omitempty"`
	// Incomplete names, as goblins runtime's table does, the buckets that held an
	// entry the sweep could not read, whose bytes are then what it could
	// count, not all they hold: "task <id> worktrees", "task <id> scratch",
	// "caches\<tool>", "caches" when the folder could not be listed, "bin",
	// "state", "data" or "verification", which is also named when the
	// store's folder could not be named. Links are not followed and count as
	// nothing, and a path that is not there, as on a volume not mounted,
	// holds nothing.
	Incomplete []string `json:"incomplete,omitempty"`
}

// GateHome is what the gate's home holds: the folders the gate keeps its
// repositories, its runs' worktrees and its logs in. Its own daemon trims it,
// not the janitor, which measures it so goblins runtime and the disk wake show
// it beside the home.
type GateHome struct {
	Folders []string `json:"folders"`
	Bytes   int64    `json:"bytes"`
	// Parts are its bytes by what holds them: each folder of the gate's home,
	// by name, as repos, worktrees, tmp, logs, eval and evidence, and every
	// file beside them as "files". A name in both of its folders is counted
	// once for each.
	Parts map[string]int64 `json:"parts,omitempty"`
	// IsIncomplete is a folder holding an entry the sweep could not read,
	// whose bytes are then what it could count.
	IsIncomplete bool `json:"incomplete,omitempty"`
	// PastRetention is what the gate's home keeps past its own retention, nil
	// when the sweep could not read it or the gate keeps every checkout.
	PastRetention *GatePastRetention `json:"past_retention,omitempty"`
}

// MeasureGate measures the gate home's folders. Links are not followed, so a
// folder linked from one to the other counts once.
func MeasureGate(folders []string) *GateHome {
	gate := &GateHome{Folders: folders, Parts: map[string]int64{}}
	for _, folder := range folders {
		info, err := os.Lstat(folder)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			gate.IsIncomplete = true
		}
		if err != nil || info.Mode().Type() != fs.ModeDir {
			continue
		}
		entries, err := os.ReadDir(folder)
		if err != nil {
			gate.IsIncomplete = true
		}
		for _, entry := range entries {
			part := "files"
			if entry.IsDir() {
				part = entry.Name()
			}
			bytes, isWhole := sizeOf(filepath.Join(folder, entry.Name()))
			gate.Parts[part] += bytes
			gate.Bytes += bytes
			gate.IsIncomplete = gate.IsIncomplete || !isWhole
		}
	}
	return gate
}

// Total is the bytes every bucket holds together.
func (b Buckets) Total() int64 {
	total := b.Bin + b.State + b.Data
	for _, group := range []map[string]int64{b.Worktrees, b.Scratch, b.Caches} {
		for _, bytes := range group {
			total += bytes
		}
	}
	return total
}

// Sum is the bytes one group of buckets holds.
func Sum(group map[string]int64) int64 {
	var total int64
	for _, bytes := range group {
		total += bytes
	}
	return total
}

// Measure walks the home's buckets for the tasks given, and the
// verification store at verificationStore, which is empty when it was not
// found. A task's worktree outside the home, where an older build put it, is
// measured where it is.
func Measure(h home.Home, tasks []state.TaskMeta, verificationStore string) Buckets {
	buckets := Buckets{Worktrees: map[string]int64{}, Scratch: map[string]int64{}, Caches: map[string]int64{}}
	incomplete := func(bucket string) {
		if !slices.Contains(buckets.Incomplete, bucket) {
			buckets.Incomplete = append(buckets.Incomplete, bucket)
		}
	}
	measure := func(bucket, path string) int64 {
		bytes, isWhole := sizeOf(path)
		if !isWhole {
			incomplete(bucket)
		}
		return bytes
	}
	for _, meta := range tasks {
		var bytes int64
		for _, path := range append([]string{meta.Worktree}, meta.Extras...) {
			if path != "" {
				bytes += measure("task "+meta.ID+" worktrees", path)
			}
		}
		buckets.Worktrees[meta.ID] = bytes
		if scratch, err := state.TaskScratch(h.State, meta); err == nil {
			buckets.Scratch[meta.ID] = measure("task "+meta.ID+" scratch", scratch)
		} else {
			incomplete("task " + meta.ID + " scratch")
		}
	}
	entries, err := os.ReadDir(h.Caches())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		incomplete("caches")
	}
	for _, entry := range entries {
		if entry.IsDir() {
			buckets.Caches[entry.Name()] = measure(`caches\`+entry.Name(), filepath.Join(h.Caches(), entry.Name()))
		}
	}
	buckets.Bin = measure("bin", h.Bin())
	buckets.State = measure("state", h.State)
	buckets.Data = measure("data", h.Data)
	buckets.VerificationStore = verificationStore
	if verificationStore == "" {
		incomplete("verification")
	} else {
		buckets.Verification = measure("verification", verificationStore)
	}
	return buckets
}

// Size is the bytes of every file under path that can be read, links not
// followed.
func Size(path string) int64 {
	bytes, _ := sizeOf(path)
	return bytes
}

// sizeOf is Size and whether it read every entry under path. A path that is
// not there holds nothing, and an entry gone while it was walked is read.
func sizeOf(path string) (bytes int64, isWhole bool) {
	isWhole = true
	unread := func(err error) {
		if !errors.Is(err, fs.ErrNotExist) {
			isWhole = false
		}
	}
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			unread(err)
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			unread(err)
			return nil
		}
		bytes += info.Size()
		return nil
	})
	return bytes, isWhole
}
