package watch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/disk"
	"github.com/fpresta0607/code-goblins/internal/fleetconfig"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/gatehome"
	"github.com/fpresta0607/code-goblins/internal/harnessmap"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/install"
	"github.com/fpresta0607/code-goblins/internal/janitor"
	"github.com/fpresta0607/code-goblins/internal/lifecycle"
	"github.com/fpresta0607/code-goblins/internal/reap"
	"github.com/fpresta0607/code-goblins/internal/services"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/verify"
	"github.com/fpresta0607/code-goblins/internal/wake"
)

// janitorBudget bounds one janitor pass: a tool's cache prune can take
// minutes, a worktree's removal seconds each.
const janitorBudget = 30 * time.Minute

// pruneTurnWait bounds a prune's wait for its turn in the heavy line, which
// it finds free just before, so a run that takes the line first defers the
// prune to the next sweep rather than queue it behind a build.
const pruneTurnWait = 30 * time.Second

// heavyLine is the machine's heavy line as the janitor sees it: the
// admission store this build's runs take their turns in, and this build's
// goblins gate turn, which takes one for a prune.
type heavyLine struct {
	// executable is this build, whose gate turn the prunes run in.
	executable string
}

// Free is nil while the line has one slot, which no run holds or waits for.
// A line of two slots is never free, since a turn in one leaves a build in
// the other beside the prune.
func (line heavyLine) Free() error {
	store, err := verify.AdmissionDir()
	if err != nil {
		return err
	}
	capacity, _, err := verify.AdmissionLimits(store)
	if err != nil {
		return err
	}
	if capacity != 1 {
		return fmt.Errorf("the line has %d slots, and a turn in one leaves a build beside it in another", capacity)
	}
	holding, waiting, err := verify.Line(store)
	switch {
	case err != nil:
		return err
	case len(holding) > 0:
		return fmt.Errorf("%s (pid %d) holds the machine's heavy line", holding[0].Who, holding[0].PID)
	case len(waiting) > 0:
		return fmt.Errorf("%s (pid %d) waits for the machine's heavy line", waiting[0].Who, waiting[0].PID)
	}
	return nil
}

// Wrap is command run by this build's goblins gate turn, which waits for its turn,
// runs the command as a measured execution, and gives the turn back as it
// ends. A gate turn that dies leaves its turn to the line's recovery of a
// dead holder, so the long-lived watcher never holds one itself. A run that
// took the turn after Free waits pruneTurnWait at most, and the prune then
// runs nothing.
func (line heavyLine) Wrap(who string, command []string) []string {
	return append([]string{line.executable, "gate", "turn", "--as", who, "--wait", pruneTurnWait.String(), "--"}, command...)
}

// janitorRunning keeps this process to one janitor pass at a time.
var janitorRunning sync.Mutex

// tidyHome starts the janitor's pass over the home, with the inventory the
// orphan sweep just collected, once JanitorEvery has passed since the last
// one, or at once when free disk fell under the clean mark since the last
// pass read it at or above. It runs beside the watcher's pass rather than
// inside it, because the pass keeps the watcher's heartbeat and a prune can
// outlast its budget.
func tidyHome(cfg Config, inv reap.Inventory) {
	if cfg.JanitorEvery <= 0 {
		return
	}
	if last, err := janitor.ReadRecord(cfg.Home.State); err == nil && time.Since(last.Time) < cfg.JanitorEvery && !isNewlyTight(cfg.Home, last) {
		return
	}
	if !janitorRunning.TryLock() {
		return
	}
	go func() {
		defer janitorRunning.Unlock()
		runJanitor(cfg, inv)
	}()
}

// isNewlyTight says free disk is under the clean mark and the last pass read
// it at or above, so the janitor frees what is safe at once rather than at its
// next hourly pass. A setting or a reading that cannot be read is no news.
func isNewlyTight(h home.Home, last janitor.Record) bool {
	settings, err := fleetconfig.Read(h.Root)
	if err != nil {
		return false
	}
	reading, err := disk.ReadLeast(h.Root, h.DevDrive)
	if err != nil {
		return false
	}
	mark := settings.CleanMark()
	return reading.Free < mark && last.Disk.Free >= mark
}

// runJanitor tidies the home once, keeps its record for the digest, the board
// and goblins runtime, and wakes the CEO when the strays it reports change.
func runJanitor(cfg Config, inv reap.Inventory) {
	previous, _ := janitor.ReadRecord(cfg.Home.State)
	settings, err := fleetconfig.Read(cfg.Home.Root)
	if err != nil {
		_ = janitor.WriteRecord(cfg.Home.State, janitor.Record{Time: time.Now().UTC(), Notes: []string{"config/fleet.json could not be read, so the janitor did nothing: " + err.Error()}})
		return
	}
	projects, err := install.MachineProjectsRoot()
	if err != nil {
		projects = ""
	}
	legacy := ""
	if goTmp, err := state.GoTmpDir(cfg.Home.State, "janitor"); err == nil {
		legacy = filepath.Dir(goTmp)
	}
	browserSessions := ""
	var harnesses []janitor.HarnessHome
	if profile, err := os.UserHomeDir(); err == nil {
		browserSessions = filepath.Join(profile, ".chrome-devtools-axi", "sessions")
		for _, root := range harnessmap.Find(os.Getenv, profile).Roots {
			harnesses = append(harnesses, janitor.HarnessHome{Harness: root.Harness, Path: root.Path})
		}
	}
	// A store whose folder cannot be named is measured as not named.
	verificationStore, _ := verify.StoreDir()
	// The gate's home is measured where the gate runs it and on the Dev
	// Drive, where a home moved there by hand keeps its repositories behind
	// junctions the measure does not follow.
	var gateHomes []string
	gateRoot, gateTemp := "", ""
	if gate, err := gatehome.Root(); err == nil {
		gateHomes = append(gateHomes, gate)
		if _, err := os.Stat(gate); err == nil {
			gateRoot = gate
		}
		gateTemp = filepath.Join(gate, "tmp")
	}
	if cfg.Home.DevDrive != "" {
		target := gatehome.Target(cfg.Home.DevDrive)
		if _, err := os.Stat(target); err == nil && !slices.ContainsFunc(gateHomes, func(gate string) bool { return fsx.EqualPath(gate, target) }) {
			gateHomes = append(gateHomes, target)
		}
	}
	var gateWorktrees []string
	for _, gate := range gateHomes {
		gateWorktrees = append(gateWorktrees, filepath.Join(gate, "worktrees"))
	}
	// Free disk that cannot be read is not taken as under the clean mark.
	isTight := false
	if reading, err := disk.ReadLeast(cfg.Home.Root, cfg.Home.DevDrive); err == nil {
		isTight = reading.Free < settings.CleanMark()
	}
	// A sweep that cannot name this build deletes no cache.
	var line janitor.HeavyLine
	if executable, err := os.Executable(); err == nil {
		line = heavyLine{executable: executable}
	}
	ctx, cancel := context.WithTimeout(context.Background(), janitorBudget)
	defer cancel()
	record := janitor.Sweep(ctx, janitor.Config{
		Home:         cfg.Home,
		Commands:     cfg.Reap.Commands,
		Settings:     settings,
		Inventory:    inv,
		TempDir:      os.TempDir(),
		GateTemp:     gateTemp,
		LegacyGoTmp:  legacy,
		ProjectsRoot: projects,
		SelfPID:      os.Getpid(),
		Now:          time.Now(),
		IsTight:      isTight,
		StopServices: services.Service{
			StateDir: cfg.Home.State,
			DataDir:  cfg.Home.Data,
			Docker:   services.CLI{Commands: cfg.Reap.Commands},
			IsLive:   services.LiveIn(cfg.Home.State),
			Now:      time.Now,
		}.Sweep,
		Processes:   janitor.ReadProcesses,
		Controllers: lifecycle.VerificationControllers,
		Owners:      func() ([]janitor.Owner, []string) { return janitor.ReadOwners(ctx, cfg.Home, cfg.Tree) },
		EndProcess:  janitor.EndProcess,
		Watched:     previous.Processes.Watched,

		BrowserSessions: browserSessions,
		Line:            line,

		VerificationStore: verificationStore,
		GateHomes:         gateHomes,
		GateRoot:          gateRoot,
		GateWorktrees:     gateWorktrees,
		Harnesses:         harnesses,
	})
	if err := janitor.WriteRecord(cfg.Home.State, record); err != nil {
		return
	}
	isWoken := false
	if detail := strayWake(previous, record); detail != "" {
		_, err := wake.Append(cfg.Home.State, "orphan", "strays", detail)
		isWoken = isWoken || err == nil
	}
	if detail := processWake(previous, record, time.Now()); detail != "" {
		_, err := wake.Append(cfg.Home.State, "orphan", "processes", detail)
		isWoken = isWoken || err == nil
	}
	if isWoken {
		_, _ = wake.PublishEpisode(cfg.Home.State)
	}
}

// processWake is the wake detail for a pass that left a process for the CEO
// that the last pass had not, and empty otherwise. It is one wake for all of
// them, each with its pid, its age, the memory of its tree and its command:
// the same processes again, or one of them gone, is nothing new.
func processWake(previous, record janitor.Record, now time.Time) string {
	told := make(map[string]bool, len(previous.Processes.Left))
	key := func(item janitor.ProcessItem) string {
		return fmt.Sprintf("%d %s", item.PID, item.Started.UTC().Format(time.RFC3339Nano))
	}
	for _, item := range previous.Processes.Left {
		told[key(item)] = true
	}
	isNew := false
	var lines []string
	for _, item := range record.Processes.Left {
		isNew = isNew || !told[key(item)]
		lines = append(lines, fmt.Sprintf("pid %d %s, %s old, %s, %s (%s)", item.PID, item.Name, now.Sub(item.Started).Round(time.Minute), memoryText(item.Memory), item.Command, item.Why))
	}
	if !isNew {
		return ""
	}
	return fmt.Sprintf("%d process(es) the janitor found and did not end, since nothing proves them the fleet's own: %s. End by pid what is the fleet's leftover and leave what is the Overlord's", len(lines), strings.Join(lines, ". "))
}

// memoryText is a count of bytes as a person reads memory.
func memoryText(bytes uint64) string {
	if bytes >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
	}
	return fmt.Sprintf("%d MB", bytes>>20)
}

// strayWake is the wake detail for a pass that reports a stray the last pass
// did not, and empty otherwise: the same strays again, or one of them gone,
// is nothing new for the CEO.
func strayWake(previous, record janitor.Record) string {
	reported := make(map[string]bool, len(previous.Strays))
	for _, stray := range previous.Strays {
		reported[fsx.PathKey(stray.Path)] = true
	}
	isNew := false
	for _, stray := range record.Strays {
		if !reported[fsx.PathKey(stray.Path)] {
			isNew = true
		}
	}
	if !isNew {
		return ""
	}
	var paths []string
	for _, stray := range record.Strays {
		paths = append(paths, stray.Path+" ("+stray.Detail+")")
	}
	return fmt.Sprintf("%d stray item(s) the janitor reports and does not remove: %s; remove what is the fleet's leftovers, record a goblin's extra worktree with goblins worktree add, and leave what is the Overlord's", len(paths), strings.Join(paths, "; "))
}
