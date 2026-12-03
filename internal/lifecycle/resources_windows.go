package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/herdr"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/priority"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/state"
)

type Resources struct {
	StateDir    string
	Directories []string
	Hosts       []Identity
	// Marks are the proofs the task's terminals gave what was started in
	// them, which a process keeps wherever it works.
	Marks []Mark
	Gate  pipeline.InterruptedRun
	// GateBranch is the task branch Gate was found by, and "" for the run a
	// pause saved, found by its id since the task's worktree names no branch.
	GateBranch string
}

// TaskResources is the task-to-resources boundary. A task's helpers are its
// own, so their resources join its set without changing Pause or Stop's
// termination rules: stopping a parent ends whatever its helpers' own stops
// left. Every directory it names is a task's own by its identity: the
// worktree spawn made for it in the home, or where an older build put it,
// the extra worktrees it recorded in the home's worktrees, its task temporary directory
// and its scratch folder, so a record that names anything else stops
// nothing. Its marks are the proofs its own terminal was given, under every
// host that ran it since the machine started. Its gate run is the one saved
// names, as a pause saves it, while its worktree names no branch.
func TaskResources(ctx context.Context, h home.Home, meta state.TaskMeta, saved string, gate pipeline.Reader) (Resources, error) {
	resources, err := heldResources(ctx, h, meta, gate.Commands)
	if err != nil {
		return resources, err
	}
	return withGate(ctx, meta, saved, gate, resources)
}

// heldResources are what a task and its helpers hold themselves, without the
// task's gate run.
func heldResources(ctx context.Context, h home.Home, meta state.TaskMeta, commands execx.Runner) (Resources, error) {
	resources, err := ownResources(ctx, h, meta, commands)
	if err != nil {
		return resources, err
	}
	helpers, err := state.HelpersOf(h.State, meta.ID)
	if err != nil {
		return resources, err
	}
	for _, helper := range helpers {
		owned, err := ownResources(ctx, h, helper, commands)
		if err != nil {
			return resources, fmt.Errorf("helper %s: %w", helper.ID, err)
		}
		resources.Directories = append(resources.Directories, owned.Directories...)
		resources.Hosts = append(resources.Hosts, owned.Hosts...)
		resources.Marks = append(resources.Marks, owned.Marks...)
	}
	return resources, nil
}

// TaskDirectories are the folders that are one task's own by its identity:
// its worktree, its task temporary directory, the extra worktrees it recorded
// in a project folder of the home's worktrees, its own project's or another's,
// its scratch folder and its Claude Code scratchpad. A
// record that names anything else names nothing, so no process is the task's
// for working there.
func TaskDirectories(h home.Home, meta state.TaskMeta) ([]string, error) {
	if !filepath.IsAbs(meta.Project) || !slices.ContainsFunc(h.OwnWorktrees(meta.Project, meta.ID), func(own string) bool { return strings.EqualFold(filepath.Clean(meta.Worktree), own) }) {
		return nil, errors.New("task worktree is not its isolated project worktree")
	}
	if !strings.EqualFold(filepath.Clean(meta.TaskTmp), filepath.Join(h.State, "tasktmp", meta.ID)) {
		return nil, errors.New("task scratch directory does not match its task identity")
	}
	directories := []string{meta.Worktree, meta.TaskTmp}
	for _, extra := range meta.Extras {
		name := filepath.Base(filepath.Clean(extra))
		if !slices.ContainsFunc(h.WorktreeRoots(), func(root string) bool {
			return strings.EqualFold(filepath.Dir(filepath.Dir(filepath.Clean(extra))), filepath.Clean(root))
		}) || !strings.HasPrefix(strings.ToLower(name), strings.ToLower(meta.ID)+"-") {
			return nil, errors.New("task extra worktree is not one of the home's worktrees named for the task")
		}
		directories = append(directories, extra)
	}
	if meta.Scratch != "" {
		if !slices.ContainsFunc(h.ScratchRoots(), func(root string) bool {
			return strings.EqualFold(filepath.Clean(meta.Scratch), filepath.Join(root, meta.ID))
		}) {
			return nil, errors.New("task scratch folder does not match its task identity")
		}
		directories = append(directories, meta.Scratch)
	}
	slug := strings.Map(func(value rune) rune {
		if value >= 'a' && value <= 'z' || value >= '0' && value <= '9' {
			return value
		}
		return '-'
	}, strings.ToLower(filepath.Clean(meta.Worktree)))
	return append(directories, filepath.Join(os.TempDir(), "claude", slug)), nil
}

// ownResources are the directories and terminal one task holds itself.
func ownResources(ctx context.Context, h home.Home, meta state.TaskMeta, commands execx.Runner) (Resources, error) {
	resources := Resources{StateDir: h.State}
	stateDir := h.State
	directories, err := TaskDirectories(h, meta)
	if err != nil {
		return resources, err
	}
	resources.Directories = directories
	if meta.Backend == "native" {
		record, err := host.ReadRecord(stateDir, meta.ID)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return resources, err
		}
		if err == nil && host.Running(record) {
			started, exists := proc.StartTime(record.HostPID)
			if !exists {
				return resources, errors.New("task host ended before identifying its resources")
			}
			if err := host.Answer(record); err != nil {
				return resources, fmt.Errorf("prove native task host: %w", err)
			}
			current, exists := proc.StartTime(record.HostPID)
			if !exists || !current.Equal(started) {
				return resources, errors.New("task host changed while identifying its resources")
			}
			resources.Hosts = append(resources.Hosts, Identity{PID: record.HostPID, Started: started})
		}
		// Read last, so a stop that cannot read them still has the terminal
		// to end.
		proofs, err := host.Proofs(stateDir, meta.ID)
		if err != nil {
			return resources, fmt.Errorf("read the task terminal's proofs: %w", err)
		}
		for _, proof := range proofs {
			resources.Marks = append(resources.Marks, Mark{Terminal: meta.ID, ProofSum: proof})
		}
	} else if meta.Backend == "herdr" {
		client := &herdr.Client{Commands: commands, Session: meta.HerdrSession}
		target := herdr.Target{Session: meta.HerdrSession, Pane: meta.HerdrPaneID}
		info, err := client.PaneProcessInfo(ctx, target)
		if err != nil {
			status, statusErr := client.AgentStatus(ctx, target)
			if statusErr != nil || status != herdr.AgentMissing {
				return resources, fmt.Errorf("identify legacy task pane: %w", errors.Join(err, statusErr))
			}
		}
		started, exists := proc.StartTime(info.ShellPID)
		if exists {
			current, err := client.PaneProcessInfo(ctx, target)
			if err != nil || current.ShellPID != info.ShellPID {
				return resources, errors.New("legacy task pane changed while identifying its resources")
			}
			if currentStart, exists := proc.StartTime(info.ShellPID); !exists || !currentStart.Equal(started) {
				return resources, errors.New("legacy task shell changed while identifying its resources")
			}
			resources.Hosts = append(resources.Hosts, Identity{PID: info.ShellPID, Started: started})
		}
	}
	return resources, nil
}

// withGate adds the task's latest gate identity and, for a live run, its
// worktree to resources.
func withGate(ctx context.Context, meta state.TaskMeta, saved string, gate pipeline.Reader, resources Resources) (Resources, error) {
	var err error
	resources.Gate, resources.GateBranch, err = TaskGate(ctx, meta, saved, gate)
	if err != nil || resources.Gate.ID == "" || resources.Gate.IsTerminal() {
		return resources, err
	}
	if resources.Gate.Worktree != "" {
		expected := filepath.Join(gate.Root, "worktrees", resources.Gate.RepoID, resources.Gate.ID)
		if !strings.EqualFold(filepath.Clean(resources.Gate.Worktree), expected) {
			return resources, errors.New("gate worktree differs from its verified run directory")
		}
		resources.Directories = append(resources.Directories, resources.Gate.Worktree)
	}
	return resources, nil
}

// TaskGate is the task's latest gate run and the task branch it was found
// by. A task whose worktree is gone or no longer a Git worktree names no
// branch, so its run is SavedGate's, found with the branch "": a pause leaves
// its run running, and only a stop of the task ends it (#2246).
func TaskGate(ctx context.Context, meta state.TaskMeta, saved string, gate pipeline.Reader) (pipeline.InterruptedRun, string, error) {
	if _, err := os.Stat(filepath.Join(gate.Root, "state.sqlite")); errors.Is(err, os.ErrNotExist) {
		return pipeline.InterruptedRun{}, "", nil
	} else if err != nil {
		return pipeline.InterruptedRun{}, "", err
	}
	result, err := gate.Commands.Run(ctx, execx.Request{Dir: meta.Worktree, Name: "git", Args: []string{"symbolic-ref", "--quiet", "--short", "HEAD"}})
	if err == nil && result.ExitCode == 1 {
		return pipeline.InterruptedRun{}, "", nil
	}
	if err != nil || result.ExitCode != 0 {
		// A task whose project checkout is gone has no gate run left to stop:
		// the gate keeps its runs by the checkout's path and the task's
		// branch, and the branch went with the checkout's repository, which
		// the worktree's .git file still names. On 2026-10-27 a gate proof's
		// fixture checkout was removed, and every kill of its task refused
		// here (#1578).
		if _, statErr := os.Stat(meta.Project); errors.Is(statErr, os.ErrNotExist) {
			return pipeline.InterruptedRun{}, "", nil
		}
		isWorktree, checkErr := IsGitWorktree(ctx, gate.Commands, meta.Worktree)
		if checkErr != nil || isWorktree {
			return pipeline.InterruptedRun{}, "", errors.Join(errors.New("read the task branch before identifying its gate"), checkErr)
		}
		run, err := SavedGate(ctx, meta, saved, gate)
		return run, "", err
	}
	branch := strings.TrimSpace(string(result.Stdout))
	run, err := gate.Interruption(ctx, meta.Project, branch)
	if errors.Is(err, pipeline.ErrNoProgress) {
		return pipeline.InterruptedRun{}, "", nil
	}
	return run, branch, err
}

// SavedGate is the gate run of a task whose worktree names no branch: the
// newest run on the branch of the run saved names, as a pause or a resume
// saves it, so a run its goblin started after that one is found too. With
// nothing saved, or a saved run the gate no longer holds, it is none.
func SavedGate(ctx context.Context, meta state.TaskMeta, saved string, gate pipeline.Reader) (pipeline.InterruptedRun, error) {
	if saved == "" {
		return pipeline.InterruptedRun{}, nil
	}
	run, err := gate.SavedInterruption(ctx, meta.Project, saved)
	if err == nil {
		run, err = gate.Interruption(ctx, meta.Project, run.Branch)
	}
	if errors.Is(err, pipeline.ErrNoProgress) {
		return pipeline.InterruptedRun{}, nil
	}
	return run, err
}

// stopBound bounds identifying a task's resources and sweeping its
// processes; its terminals end on a wait of their own.
const stopBound = 10 * time.Second

// StopTask ends what a task holds, for a pause or a stop: its terminals
// first, which ends its goblin, then whatever the sweep finds in its
// directories and its terminals' jobs, or carrying its terminals' marks. Once its terminals have ended, a
// gate whose state could not be read in time, as while the no-mistakes
// daemon runs other sessions' gates, or a sweep that ran out of time, is an
// UnfinishedStop. Each process still finishing its Windows teardown is kept
// in record.
//
// A pause, whatever its reason, leaves the task's open gate run alone: the
// run is no part of what it ends, so nothing sweeps the run's worktree or
// aborts it, and the resumed goblin carries on from it. Its identity is still
// saved for the resume check. Only a stop ends the run. A run holds an hour or
// more of review and tests that an aborted run spends again from its first
// step: on 2026-10-09 Murray's memory pause could not abort his live run, and
// no resume could bring him back, and while only memory pauses kept their
// runs, pauses for every other reason ended 29 of 147 runs in three days
// (issue 2089).
func StopTask(ctx context.Context, h home.Home, meta state.TaskMeta, gate pipeline.Reader, record *state.Lifecycle) (Resources, []string, error) {
	bounded, cancel := context.WithTimeout(ctx, stopBound)
	defer cancel()
	var resources Resources
	var err error
	if record.Action == "pause" {
		resources, err = heldResources(bounded, h, meta, gate.Commands)
		if err == nil {
			resources.Gate, resources.GateBranch, err = TaskGate(bounded, meta, record.GateRun, gate)
		}
	} else {
		resources, err = TaskResources(bounded, h, meta, record.GateRun, gate)
	}
	if resources.Gate.ID != "" {
		record.GateRun, record.GateIntent, record.GateHead = resources.Gate.ID, resources.Gate.Intent, resources.Gate.Head
		if saveErr := state.WriteLifecycle(h.State, *record); saveErr != nil {
			return resources, nil, errors.Join(err, saveErr)
		}
	}
	stopped, teardown, stopErr := StopResources(bounded, resources)
	for _, process := range teardown {
		if !slices.ContainsFunc(record.Teardown, func(prior state.TeardownProcess) bool {
			return prior.PID == process.PID && prior.Started.Equal(process.Started)
		}) {
			record.Teardown = append(record.Teardown, process)
		}
	}
	var unfinished UnfinishedStop
	if err != nil && len(resources.Hosts) > 0 && (stopErr == nil || errors.As(stopErr, &unfinished)) {
		return resources, stopped, UnfinishedStop{Err: errors.Join(err, unfinished.Err)}
	}
	return resources, stopped, errors.Join(err, stopErr)
}

func StopResources(ctx context.Context, resources Resources) ([]string, []state.TeardownProcess, error) {
	return stopResources(ctx, resources, Terminate)
}

// hostStopWait bounds ending the task's terminals, which goes ahead whatever
// is left of the bound on the rest of the stop.
const hostStopWait = 10 * time.Second

func stopResources(ctx context.Context, resources Resources, stop func(context.Context, Identity) (bool, error)) ([]string, []state.TeardownProcess, error) {
	return endResources(ctx, resources, stop, func(ctx context.Context, job []Identity) ([]Process, error) {
		return Inventory(ctx, resources.Directories, job, resources.Marks, resources.StateDir)
	})
}

// endResources ends resources' terminals and then, sweep after sweep, what
// inventory reads as the task's own, given the members of the terminals'
// jobs.
func endResources(ctx context.Context, resources Resources, stop func(context.Context, Identity) (bool, error), inventory func(context.Context, []Identity) ([]Process, error)) ([]string, []state.TeardownProcess, error) {
	// A teardown has seconds to read every process on the machine and end
	// what is the task's, and at the priority of that work it waits its turn
	// behind it: a memory pause is taken when the machine is at its busiest.
	defer priority.AboveTheWork()()
	stopped := []string{}
	var teardown []state.TeardownProcess
	finished := map[Identity]bool{}
	// The terminals' jobs are held from here to the end of the stop, and the
	// services in them are kept first. A host's end closes its own handle to
	// its job, and nothing reaches a job through a host that has ended: read
	// through one still ending it was refused, which ended the sweep before
	// it began, and beside a kept service the job ended nothing by itself,
	// so what the goblin had started outside its folders outlived the stop.
	jobs, err := holdTerminalJobs(resources.Hosts)
	if err != nil {
		return stopped, teardown, err
	}
	defer jobs.Close()
	// The terminals end first, by their own identities, on a wait of their
	// own, and what their jobs hold ends with them: that is the goblin's
	// harness and what it started, which hold its memory, and the sweep below
	// reads every process on the machine, which on a machine short of memory
	// can run out of time before it ends anything. Once they have ended, what
	// the sweep meets is an UnfinishedStop.
	hosts, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostStopWait)
	defer cancel()
	for _, host := range resources.Hosts {
		label := fmt.Sprintf("terminal host pid %d", host.PID)
		isTeardown, err := stop(hosts, host)
		if err != nil {
			return stopped, teardown, fmt.Errorf("%s: %w", label, err)
		}
		stopped = append(stopped, label)
		finished[host] = true
		if isTeardown {
			teardown = append(teardown, state.TeardownProcess{PID: host.PID, Started: host.Started, Name: "terminal host"})
		}
	}
	unfinished := func(err error) error {
		if len(resources.Hosts) > 0 {
			return UnfinishedStop{Err: err}
		}
		return err
	}
	err = jobs.End(hosts, func(member proc.Entry) (bool, error) {
		identity := Identity{PID: member.PID, Started: member.Start}
		if finished[identity] {
			return false, nil
		}
		label := fmt.Sprintf("%s pid %d", member.ExeBase, member.PID)
		isTeardown, err := stop(hosts, identity)
		if err != nil {
			return true, fmt.Errorf("%s: %w", label, err)
		}
		stopped = append(stopped, label)
		finished[identity] = true
		if isTeardown {
			teardown = append(teardown, state.TeardownProcess{PID: member.PID, Started: member.Start, Name: member.ExeBase})
		}
		return true, nil
	})
	if err != nil {
		return stopped, teardown, unfinished(err)
	}
	for sweep := 0; sweep < 4; sweep++ {
		members, err := jobs.Members(resources.Hosts)
		if err != nil {
			return stopped, teardown, unfinished(err)
		}
		processes, err := inventory(ctx, members)
		if err != nil {
			return stopped, teardown, unfinished(err)
		}
		var pending []Process
		for _, process := range processes {
			if !finished[Identity{PID: process.PID, Started: process.Started}] {
				pending = append(pending, process)
			}
		}
		if len(pending) == 0 {
			return stopped, teardown, nil
		}
		type result struct {
			isTeardown bool
			err        error
		}
		results := make([]result, len(pending))
		var requests sync.WaitGroup
		for index, process := range pending {
			requests.Go(func() {
				results[index].isTeardown, results[index].err = stop(ctx, Identity{PID: process.PID, Started: process.Started})
			})
		}
		requests.Wait()
		var failures error
		for index, process := range pending {
			label := fmt.Sprintf("%s pid %d", process.Name, process.PID)
			if err := results[index].err; err != nil {
				failures = errors.Join(failures, fmt.Errorf("%s: %w", label, err))
			} else {
				stopped = append(stopped, label)
				finished[Identity{PID: process.PID, Started: process.Started}] = true
				if results[index].isTeardown {
					teardown = append(teardown, state.TeardownProcess{PID: process.PID, Started: process.Started, Name: process.Name})
				}
			}
		}
		if failures != nil {
			return stopped, teardown, unfinished(failures)
		}
		select {
		case <-ctx.Done():
			return stopped, teardown, unfinished(ctx.Err())
		case <-time.After(75 * time.Millisecond):
		}
	}
	members, err := jobs.Members(resources.Hosts)
	if err != nil {
		return stopped, teardown, unfinished(err)
	}
	remaining, err := inventory(ctx, members)
	if err != nil {
		return stopped, teardown, unfinished(err)
	}
	if len(remaining) > 0 {
		var names []string
		for _, process := range remaining {
			if !finished[Identity{PID: process.PID, Started: process.Started}] {
				names = append(names, fmt.Sprintf("%s pid %d", process.Name, process.PID))
			}
		}
		if len(names) > 0 {
			return stopped, teardown, unfinished(fmt.Errorf("task processes remain: %s", strings.Join(names, ", ")))
		}
	}
	return stopped, teardown, nil
}

// terminalJobs are the jobs the task's terminals run their goblins in, held
// by the stop itself (proc.HeldJobs), so they are read and ended through the
// stop's own handles whatever has become of the hosts that made them.
type terminalJobs []terminalJob

type terminalJob struct {
	held *proc.HeldJobs
	// keepsService says a machine service (proc.Service) runs in the job. The
	// job then no longer ends its processes when its last handle closes, and
	// the rest of them are ended one by one.
	keepsService bool
}

// holdTerminalJobs holds the job of each host that still runs, and stops a
// job with a machine service in it from ending the service when it closes.
// A service is judged among the job's own processes
// (proc.RunningServicesAmong), so one above the host keeps nothing of it.
func holdTerminalJobs(hosts []Identity) (terminalJobs, error) {
	if len(hosts) == 0 {
		return nil, nil
	}
	var jobs terminalJobs
	for _, host := range hosts {
		if started, exists := proc.StartTime(host.PID); !exists || !started.Equal(host.Started) {
			continue
		}
		held, err := proc.HoldJobs(host.PID)
		if err != nil {
			jobs.Close()
			return nil, fmt.Errorf("read task host %d job: %w", host.PID, err)
		}
		jobs = append(jobs, terminalJob{held: held})
		members, err := held.Processes()
		if err != nil {
			jobs.Close()
			return nil, fmt.Errorf("read task host %d job: %w", host.PID, err)
		}
		services, err := proc.RunningServicesAmong(members)
		if err != nil {
			jobs.Close()
			return nil, fmt.Errorf("identify the machine services running: %w", err)
		}
		if slices.ContainsFunc(members, func(member proc.Entry) bool { return services[member.PID] != proc.NoService }) {
			if err := held.KeepOnClose(); err != nil {
				jobs.Close()
				return nil, err
			}
			jobs[len(jobs)-1].keepsService = true
		}
	}
	return jobs, nil
}

// End ends what the jobs hold but the machine services and what runs under
// them. A job with no service ends at once, as it did when its host's end
// closed it. One that keeps a service has its other processes ended one by
// one through end, which says whether the process was still to end, until a
// pass over the job finds none or ctx is done.
func (jobs terminalJobs) End(ctx context.Context, end func(proc.Entry) (bool, error)) error {
	for _, job := range jobs {
		if !job.keepsService {
			if err := job.held.End(); err != nil {
				return err
			}
			continue
		}
		for {
			members, err := job.held.Processes()
			if err != nil {
				return err
			}
			services, err := proc.RunningServicesAmong(members)
			if err != nil {
				return fmt.Errorf("identify the machine services running: %w", err)
			}
			isLeft := false
			var failures error
			for _, member := range members {
				if services[member.PID] != proc.NoService {
					continue
				}
				wasLeft, err := end(member)
				isLeft = isLeft || wasLeft
				failures = errors.Join(failures, err)
			}
			if failures != nil {
				return failures
			}
			if !isLeft {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	return nil
}

// Members are the hosts and the processes still in their jobs.
func (jobs terminalJobs) Members(hosts []Identity) ([]Identity, error) {
	members := slices.Clone(hosts)
	for _, job := range jobs {
		processes, err := job.held.Processes()
		if err != nil {
			return nil, err
		}
		for _, process := range processes {
			members = append(members, Identity{PID: process.PID, Started: process.Start})
		}
	}
	return members, nil
}

// Close lets go of the jobs. One that keeps no service ends what is left in
// it as its last handle closes.
func (jobs terminalJobs) Close() {
	for _, job := range jobs {
		job.held.Close()
	}
}

// EndLeft ends what a task's terminal left running, once the terminal has
// ended and none runs for the task: the processes that are the task's own by
// its folders and by the proofs its terminal was given, less what somebody
// else runs in those folders (leftBehind), with no terminal left to end and
// no job left to read. A cleanup and a relaunch close a goblin's terminal
// themselves and stopped nothing else, so a server, a watcher or a browser
// bridge that had detached from the terminal outlived the goblin's
// retirement, or ran on beside the harness that replaced the one that
// started it, and one at work in the worktree kept a retired task's worktree
// from being removed. The task's helpers are no part of it: each has a
// terminal, and a cleanup, of its own.
func EndLeft(ctx context.Context, h home.Home, meta state.TaskMeta) ([]string, error) {
	bounded, cancel := context.WithTimeout(ctx, stopBound)
	defer cancel()
	stopped, _, err := endResources(bounded, Resources{}, Terminate, func(ctx context.Context, _ []Identity) ([]Process, error) {
		left, err := leftBy(ctx, h, meta, ReadProcesses)
		processes := make([]Process, len(left))
		for index, process := range left {
			processes[index] = process.Process
		}
		return processes, err
	})
	return stopped, err
}

// LeftProcess is a process EndLeft would end, with the evidence that makes
// it the task's own.
type LeftProcess struct {
	Process
	// By is "mark" for one that carries the terminal's mark, "place" for one
	// at work in the task's folders or run from them, and "parent" for one
	// started by another of the task's own.
	By string
}

// Left reads what EndLeft would end for a task now, and ends nothing. For a
// task whose terminal still runs it is what a cleanup or a relaunch of it
// would end beside the terminal itself: the harness and what it started are
// among it, since they carry the terminal's mark. The command that asks and
// its ancestors are read like any other process, since nothing is ended.
func Left(ctx context.Context, h home.Home, meta state.TaskMeta) ([]LeftProcess, error) {
	return leftBy(ctx, h, meta, ReadAllProcesses)
}

func leftBy(ctx context.Context, h home.Home, meta state.TaskMeta, read func(context.Context, bool) ([]Process, error)) ([]LeftProcess, error) {
	directories, err := TaskDirectories(h, meta)
	if err != nil {
		return nil, err
	}
	var marks []Mark
	if meta.Backend == "native" {
		proofs, err := host.Proofs(h.State, meta.ID)
		if err != nil {
			return nil, fmt.Errorf("read the task terminal's proofs: %w", err)
		}
		for _, proof := range proofs {
			marks = append(marks, Mark{Terminal: meta.ID, ProofSum: proof})
		}
	}
	// The running list is read first, so a parent that ends while the
	// evidence is read still counts as running, and its child is left for
	// the next sweep to judge.
	running, err := proc.Processes()
	if err != nil {
		return nil, err
	}
	started := make(map[int]time.Time, len(running))
	for _, entry := range running {
		started[entry.PID] = entry.Start
	}
	knownMarks, err := terminalMarks(h.State)
	if err != nil {
		return nil, err
	}
	processes, err := read(ctx, len(marks) > 0 || len(knownMarks) > 0)
	if err != nil {
		return nil, err
	}
	controllers, err := VerificationControllers(ctx)
	if err != nil {
		return nil, err
	}
	processes = WithExecutionCustody(processes, controllers)
	var left []LeftProcess
	for _, process := range leftBehind(OwnedProcesses(processes, directories, nil, marks, knownMarks), started, marks) {
		by := "parent"
		switch {
		case !process.IsGateAgent && slices.Contains(marks, process.Mark):
			by = "mark"
		case slices.ContainsFunc(directories, func(directory string) bool { return withinDirectory(process.Directory, directory) }):
			by = "place"
		}
		left = append(left, LeftProcess{Process: process, By: by})
	}
	return left, nil
}
