package verify

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/fpresta0607/code-goblins/internal/fsx"
)

// RecentRuns is the newest count execution records of command run in the
// folder root, newest first: the line's own account of how long the command
// took there and how much memory it used. The folder compares as a path
// (fsx.EqualPath) and the command word for word. A record whose command never
// started is no run of the command and is left out: one refused before its
// command started, as at the end of its wait or on an interrupt, and one still
// pending in line or admitted, as a wait whose process was ended outright
// leaves it. So is a record that cannot be read or parsed, as one being
// written or removed cannot. A store with no executions has none.
func RecentRuns(root string, command []string, count int) ([]ExecutionRecord, error) {
	store, err := StoreDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(store, "executions")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root = filepath.Clean(root)
	var runs []ExecutionRecord
	for _, entry := range entries {
		match := executionFile.FindStringSubmatch(entry.Name())
		if match == nil || match[2] != "" || !entry.Type().IsRegular() {
			continue
		}
		data, err := fsx.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var record ExecutionRecord
		if json.Unmarshal(data, &record) != nil || record.Status == "not_started" || record.Status == "pending" && (record.Measurement.State == Queued || record.Measurement.State == Admitted) || !slices.Equal(record.Command, command) || !fsx.EqualPath(filepath.Clean(record.Root), root) {
			continue
		}
		runs = append(runs, record)
	}
	slices.SortFunc(runs, func(a, b ExecutionRecord) int { return b.Created.Compare(a.Created) })
	return runs[:min(count, len(runs))], nil
}
