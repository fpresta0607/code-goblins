package fleettree

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// VerifyRun is the goblin's newest tier of goblins verify: which tier, and
// running, passed, failed or not_run. Started is when it began, zero for a
// tier that took an earlier pass again and ran no time of its own, and Ended
// when it saved how it ended, zero while it runs.
type VerifyRun struct {
	Tier    string    `json:"tier"`
	Status  string    `json:"status"`
	Started time.Time `json:"started,omitzero"`
	Ended   time.Time `json:"ended,omitzero"`
}

// readVerify reads the newest verification-<tier>.json goblins verify saved in
// a goblin's task folder. A tier saved as running runs only while the
// process that saved it still does, among processes: one that ended without
// saving how, or whose process id now names a program started after the
// tier, says nothing, and so does a folder with no tier in it.
func readVerify(folder string, processes []Process) (*VerifyRun, error) {
	paths, err := filepath.Glob(filepath.Join(folder, "verification-*.json"))
	if err != nil || len(paths) == 0 {
		return nil, err
	}
	var newest string
	var written time.Time
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if newest == "" || info.ModTime().After(written) {
			newest, written = path, info.ModTime()
		}
	}
	if newest == "" {
		return nil, nil
	}
	data, err := fsx.ReadFile(newest)
	if err != nil {
		return nil, err
	}
	var results []verify.Result
	if err := json.Unmarshal(data, &results); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(newest), err)
	}
	if len(results) == 0 {
		return nil, nil
	}
	tier := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(newest), "verification-"), ".json")
	first := results[0]
	if first.Status == "running" {
		isRunning := first.PID != 0 && slices.ContainsFunc(processes, func(process Process) bool {
			return process.PID == first.PID && !process.Started.After(first.Start)
		})
		if !isRunning {
			return nil, nil
		}
		return &VerifyRun{Tier: tier, Status: "running", Started: first.Start.UTC()}, nil
	}
	run := &VerifyRun{Tier: tier, Status: "passed", Ended: written.UTC()}
	if first.Reused == "" {
		run.Started = first.Start.UTC()
	}
	for _, result := range results {
		switch {
		case result.Status == "not_run" && run.Status == "passed":
			run.Status = "not_run"
		case result.Status != "passed" && result.Status != "not_run":
			run.Status = "failed"
		}
	}
	return run, nil
}
