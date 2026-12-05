package fleettree

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/proc"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/verify"
)

// Reader reads goblins' trees. It keeps what it has read of each goblin's
// conversation and processes between reads, so one reader serves the board
// and the monitor alike, and is safe to share.
type Reader struct {
	// Home is the user's home, where every harness keeps its records.
	Home string
	// Recorded is the conversation the board recorded for the task's goblin
	// of its current generation, empty when it recorded none; nil records
	// none.
	Recorded func(state.TaskMeta) string
	// Gate reads a goblin's gate run; nil reads none.
	Gate GateProgress
	// Awaited is what the goblin's latest report says it waits on, which
	// may be a gate run's ID, empty when it reports no wait; nil reads none.
	Awaited func(state.TaskMeta) string
	// Processes, Listeners and CommandLine read the machine; nil reads it
	// through Windows.
	Processes   func() ([]Process, error)
	Listeners   func() (map[int][]int, error)
	CommandLine func(pid int) (string, error)
	// OutputFile reads an owned process's stdout capture, never its pipes.
	OutputFile func(pid int, started time.Time) (string, error)
	// Owner names the task whose terminal's mark a process carries, empty
	// when it carries none of this home's. Nil reads none, and no detached
	// job is shown. It is asked once for each process that reaches no
	// harness, since a mark never changes.
	Owner func(pid int) string
	// InTurn says a process runs inside a turn of the machine's heavy line,
	// which its environment names to everything the run starts, a process
	// left without its parent too. Nil reads none. It is asked once for each
	// process Placed places, since its environment's turn never changes.
	InTurn func(pid int) bool
	// Console reads the process id of the host of the console a process is
	// attached to; nil reads it through Windows.
	Console func(pid int) (int, error)
	// HeavyLine reads the machine's heavy line: the runs that hold a turn
	// and the runs that wait for one. Nil reads none.
	HeavyLine func() (holding, waiting []verify.Standing, err error)
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu           sync.Mutex
	owners       map[processKey]string
	turns        map[processKey]bool
	logs         map[string]*claudeLog
	engines      map[string]*engineLog
	records      map[string]childRecords
	rolloutMetas map[string]rolloutMeta
	commands     map[processKey]commandReading
	readings     map[processKey]cpuReading
	gates        map[string]gateReading
	agentOutputs map[string]agentOutput
	usual        map[string]time.Duration
	usualAt      time.Time

	// messagesMu guards the conversations read as messages, by path, apart
	// from mu, so a view's reads never wait on a tree's.
	messagesMu         sync.Mutex
	messageLogs        map[string]*messageLog
	piLogs             map[string]*piMessageLog
	codexLogs          map[string]*codexMessageLog
	messageCheckpoints map[string]messageCheckpoint
}

// Goblin is one goblin to read: its task record, the process its terminal
// runs (0 when none is known) and when that process started (zero when
// unknown), and the harness session its terminal names (empty when it names
// none).
type Goblin struct {
	Meta           state.TaskMeta
	HarnessPID     int
	HarnessStarted time.Time
	Session        string
}

// startSlack is how far a process's start may read from the start its
// terminal's host recorded for it.
const startSlack = time.Second

type processKey struct {
	pid     int
	created int64
}

// commandReading is a process's command line as read while it ran program.
type commandReading struct {
	program, line string
}

// cpuReading is a job's processor time when last judged, when it was last
// seen using the processor, and whether it was working then.
type cpuReading struct {
	at, busy  time.Time
	cpu       time.Duration
	isWorking bool
}

// busyShare is the share of one processor a job must use between readings
// to read as working: an idle dev server or a sleeping waiter stays far
// below it, a build or a test run far above. The monitor judges its own
// progress by the same share.
const busyShare = 0.05

// judgeEvery is the shortest span a job's processor use is judged over, the
// monitor's own: two reads can land a second apart, and a burst caught in
// that second would otherwise pass for work.
const judgeEvery = time.Minute

// shellStartWindow is how long after its call a background shell's process
// may start and still be matched to it.
const shellStartWindow = 2 * time.Minute

// Read reads one goblin's tree. Evidence that could not be read is named in
// the tree's Unread; err is set when the goblin's processes could not be
// read, which the monitor reports as unreadable progress.
func (r *Reader) Read(ctx context.Context, goblin Goblin) (Tree, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	if r.Now != nil {
		now = r.Now().UTC()
	}
	meta := goblin.Meta
	tree := Tree{TaskID: meta.ID, Generation: meta.SpawnGen, Harness: meta.Harness, Children: []Node{}, FetchedAt: now}

	processes, harness, isRunning, isReused, processErr := r.harnessOf(goblin)
	harness = r.withoutOthers(harness)
	switch {
	case processErr != nil:
		tree.Unread = append(tree.Unread, "processes: "+processErr.Error())
	case isReused:
		tree.Unread = append(tree.Unread, "processes: the goblin's harness has ended; its process id now names another program")
	case isRunning:
		for _, process := range harness.all {
			tree.Memory += process.Memory
		}
		tree.OwnMemory = harness.harness.Memory
	}

	path, metas := r.conversation(ctx, goblin, harness.harness, isRunning)
	if isRunning {
		tree.Session = r.provedSession(ctx, goblin, harness.harness, metas)
	}
	if path != "" {
		// A conversation that cannot be read names no engine, so the task's
		// record stays as it is; what could not be read of it is named
		// where its children are read.
		tree.Engine, _ = r.sessionEngine(meta.ID, meta.Harness, path)
	}
	var commands map[string]string
	records := childRecords{harness: strings.ToLower(meta.Harness), children: map[string]childRecord{}}
	switch strings.ToLower(meta.Harness) {
	case "claude":
		if path == "" {
			tree.Unread = append(tree.Unread, "conversation: Claude Code names no conversation of this goblin's own")
			break
		}
		log := r.claudeLog(meta.ID, path)
		if err := log.update(); err != nil {
			tree.Unread = append(tree.Unread, "conversation: "+err.Error())
		}
		tree.ConversationAt = log.writtenAt()
		tree.Children = append(tree.Children, log.nodes(now)...)
		commands = log.commands
		maps.Copy(records.children, log.records)
	case "codex":
		if path == "" {
			tree.Unread = append(tree.Unread, "conversation: no Codex rollout of this goblin's own")
			break
		}
		tree.ConversationAt = WrittenAt(path)
		if root := metas[path].id; root != "" {
			children, rollouts := codexChildren(metas, root)
			tree.Children = append(tree.Children, children...)
			for node, rollout := range rollouts {
				records.children[node] = childRecord{transcript: rollout}
			}
		}
	case "pi":
		// pi 0.85 records no sub-agents and no background jobs; only its
		// conversation's last write is read.
		tree.ConversationAt = WrittenAt(path)
	}
	if isRunning {
		// A child of an earlier run of the harness ended with it, however
		// its record left it.
		for i := range tree.Children {
			child := &tree.Children[i]
			if (child.State == Working || child.State == Silent) && child.Started.Before(harness.harness.Started) {
				child.State, child.Finished = Failed, harness.harness.Started
				child.LastLine = "ended with an earlier run of its harness"
			}
		}
		var line heavyLine
		if r.HeavyLine != nil {
			var err error
			if line.holding, line.waiting, err = r.HeavyLine(); err != nil {
				tree.Unread = append(tree.Unread, "heavy line: "+err.Error())
			}
		}
		jobs, err := r.jobNodes(harness, commands, tree.Children, line, now)
		if err != nil {
			tree.Unread = append(tree.Unread, "listening ports: "+err.Error())
		}
		// countsIn is the child each process of the harness's jobs counts in.
		countsIn := map[int]string{}
		for i, job := range harness.jobs {
			for _, member := range job.members {
				countsIn[member.PID] = cmp.Or(jobs[i].Parent, jobs[i].ID)
			}
		}
		// A detached job is the goblin's work. A run or a script at work in
		// one is, as a test suite a script started in the background is. A
		// server or a browser left detached serves or draws whatever the
		// goblin does, so its processor use says nothing of the goblin's
		// work, but a run in the heavy line was left by nothing: it runs its
		// command and tells the goblin how it ended, whatever server or
		// browser that command starts (#1443). Git Bash runs each program of
		// a pipeline or a loop by replacing its own process, which leaves the
		// program no parent, so a detached job counts in the child whose
		// processes host the console it is attached to.
		detached := r.withoutOthers(harnessProcesses{jobs: r.detachedJobs(meta.ID, processes, harness)})
		left, _ := r.jobNodes(detached, commands, tree.Children, line, now)
		for i := range left {
			node := &left[i]
			node.Detached = true
			if (node.Group == GroupDevServer || node.Group == GroupBrowser) && !node.heavyRun {
				node.cpu, node.process, node.outsideWork = 0, "", true
			}
			tree.Memory += node.Memory
			if node.Parent == "" {
				node.Parent = countsIn[r.console(detached.jobs[i].root.PID)]
			}
		}
		jobs = append(jobs, left...)
		tree.LinePlace = line.placeOf(append(slices.Clone(harness.jobs), detached.jobs...))
		runs := map[string]bool{}
		for _, job := range jobs {
			runs[job.Parent] = true
		}
		// A job whose command line could not be read may be any child's, so
		// no child is judged by its processes while one cannot be.
		isJudged := !slices.ContainsFunc(jobs, func(job Node) bool { return job.isUnread })
		tree.Children, tree.own = drawn(mergeShells(append(tree.Children, jobs...)))
		launched := harness.top.Started.Add(HarnessLaunch)
		for i := range tree.Children {
			if isJudged {
				endUnseen(&tree.Children[i], commands, runs, launched, now)
			}
		}
		r.forgetEnded(processes)
	} else if goblin.HarnessPID != 0 && processErr == nil {
		// Everything the harness ran ended with it, however its record left
		// it.
		for i := range tree.Children {
			child := &tree.Children[i]
			if child.Kind != KindGate && (child.State == Working || child.State == Silent) {
				finish(child, Failed, later(child.LastActivity, child.Started))
				child.LastLine = "ended with its harness"
			}
		}
	}
	if node, ok := r.gateNode(ctx, meta, processes, now); ok {
		tree.Children = append(tree.Children, node)
	} else if reading := r.gates[meta.ID]; reading.err != nil {
		tree.Unread = append(tree.Unread, "gate: "+reading.err.Error())
	}
	if meta.TaskTmp != "" {
		run, err := readVerify(meta.TaskTmp, processes)
		if err != nil {
			tree.Unread = append(tree.Unread, "verify: "+err.Error())
		}
		tree.Verify = run
	}

	tree.SourceUpdatedAt = tree.ConversationAt
	for i := range tree.Children {
		child := &tree.Children[i]
		settle(child, now)
		child.FetchedAt = now
		tree.SourceUpdatedAt = later(tree.SourceUpdatedAt, child.SourceUpdatedAt)
		record, isKept := records.children[child.ID]
		if !isKept && child.lines != nil {
			record, isKept = childRecord{lines: child.lines}, true
		}
		if isKept {
			if record.output == "" {
				record.output = child.output
			}
			if record.output == "" && (child.Kind == KindShell || child.Kind == KindProcess) {
				record.lines = append(slices.Clone(record.lines), "This process has no readable output capture. Open the goblin's terminal to follow it.")
			}
			records.children[child.ID] = record
		}
	}
	if r.records == nil {
		r.records = map[string]childRecords{}
	}
	r.records[meta.ID] = records
	if isRunning {
		tree.SourceUpdatedAt = now
	}
	sort.SliceStable(tree.Children, func(i, j int) bool {
		return kindOrder[tree.Children[i].Kind] < kindOrder[tree.Children[j].Kind]
	})
	return tree, processErr
}

var kindOrder = map[Kind]int{KindSubagent: 0, KindShell: 1, KindMonitor: 2, KindProcess: 3, KindGate: 4}

// harnessOf reads every running process and, among them, the goblin's
// harness and everything under it. isReused is set when the harness's id
// now names another program: the terminal's program ended and Windows gave
// its id to a process that is no part of this goblin.
func (r *Reader) harnessOf(goblin Goblin) (processes []Process, harness harnessProcesses, isRunning, isReused bool, err error) {
	if goblin.HarnessPID == 0 {
		return nil, harnessProcesses{}, false, false, nil
	}
	read := r.Processes
	if read == nil {
		read = Processes
	}
	if processes, err = read(); err != nil {
		return nil, harnessProcesses{}, false, false, err
	}
	harness, isRunning = readHarness(goblin.HarnessPID, processes, HarnessLaunch)
	if isRunning && !goblin.HarnessStarted.IsZero() && harness.top.Started.Sub(goblin.HarnessStarted).Abs() > startSlack {
		return processes, harnessProcesses{}, false, true, nil
	}
	return processes, harness, isRunning, false, nil
}

// conversation is the goblin's own conversation file: the session its
// terminal names, else the one the board recorded for its generation, else
// for Claude Code the one its running process records for itself, for Codex
// its worktree's rollout written last, and for pi its worktree's session
// written last, once written since its running pi started; for Claude Code
// never merely the newest in its folder. metas is every Codex rollout read,
// among which a Codex goblin's children are.
func (r *Reader) conversation(ctx context.Context, goblin Goblin, harness Process, isRunning bool) (string, map[string]rolloutMeta) {
	session := goblin.Session
	if session == "" && r.Recorded != nil {
		session = r.Recorded(goblin.Meta)
	}
	switch strings.ToLower(goblin.Meta.Harness) {
	case "claude":
		if session == "" && isRunning {
			session = claudeProcessSession(r.Home, harness)
		}
		return HeldTranscript(r.Home, "claude", goblin.Meta.Worktree, session), nil
	case "codex":
		metas := r.rollouts(ctx)
		return r.codexConversation(ctx, goblin.Meta.Worktree, session, metas), metas
	case "pi":
		if session == "" {
			return r.piSession(goblin.Meta.Worktree, harness), nil
		}
		return SessionTranscript(r.Home, "pi", session), nil
	}
	return "", nil
}

// Conversation is the goblin's own conversation file, chosen as Read chooses
// it, for a reader of what the goblin last said.
func (r *Reader) Conversation(ctx context.Context, goblin Goblin) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, harness, isRunning, _, _ := r.harnessOf(goblin)
	path, _ := r.conversation(ctx, goblin, harness.harness, isRunning)
	return path
}

// RunningSession is the id of the conversation the goblin's running harness
// is in, as the harness records it itself, for a switch that resumes it when
// the board recorded none: Claude Code's record of its own process, or the
// Codex rollout of the goblin's worktree written last, never a child
// agent's nor a codex exec's, or the pi session of the goblin's worktree
// written last, once written since pi started: pi writes a session only when
// its first reply ends, so until then the newest is an earlier pi's. It is
// empty while the harness does not run.
func (r *Reader) RunningSession(ctx context.Context, goblin Goblin) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, harness, isRunning, _, _ := r.harnessOf(goblin)
	if !isRunning {
		return ""
	}
	var metas map[string]rolloutMeta
	if strings.EqualFold(goblin.Meta.Harness, "codex") {
		metas = r.rollouts(ctx)
	}
	return r.provedSession(ctx, goblin, harness.harness, metas)
}

// provedSession is RunningSession for a harness that runs, with the Codex
// rollouts already read.
func (r *Reader) provedSession(ctx context.Context, goblin Goblin, harness Process, metas map[string]rolloutMeta) string {
	switch strings.ToLower(goblin.Meta.Harness) {
	case "claude":
		return claudeProcessSession(r.Home, harness)
	case "codex":
		return metas[r.codexConversation(ctx, goblin.Meta.Worktree, "", metas)].id
	case "pi":
		return piSessionID(r.piSession(goblin.Meta.Worktree, harness))
	}
	return ""
}

// piSession is the pi session of worktree written last, once written since
// harness started: pi writes a session only when its first reply ends, so
// until then the newest is an earlier pi's.
func (r *Reader) piSession(worktree string, harness Process) string {
	path := newestFile(PiSessions(r.Home, worktree))
	if WrittenAt(path).Before(harness.Started) {
		return ""
	}
	return path
}

// claudeLog keeps one log per goblin, read on from where it stopped while
// the goblin's conversation stays the same.
func (r *Reader) claudeLog(task, path string) *claudeLog {
	if r.logs == nil {
		r.logs = map[string]*claudeLog{}
	}
	log := r.logs[task]
	if log == nil || log.path != path {
		log = newClaudeLog(path)
		r.logs[task] = log
	}
	return log
}

// Forget drops what the reader keeps of tasks no longer live.
func (r *Reader) Forget(live map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for task := range r.logs {
		if !live[task] {
			delete(r.logs, task)
		}
	}
	for task := range r.engines {
		if !live[task] && task != CEOOwner {
			delete(r.engines, task)
		}
	}
	for task := range r.records {
		if !live[task] {
			delete(r.records, task)
		}
	}
	for task := range r.gates {
		if !live[task] {
			delete(r.gates, task)
		}
	}
	for task := range r.agentOutputs {
		if !live[task] {
			delete(r.agentOutputs, task)
		}
	}
	// A conversation no view reads any more goes too, though nothing asks
	// for another.
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	r.messagesMu.Lock()
	r.forgetIdleMessages(now)
	r.messagesMu.Unlock()
}

// claudeProcessSession is the conversation the running Claude Code process
// itself records it is in: Claude Code 2.1 writes ~/.claude/sessions/<pid>.json
// naming its session and its process's creation time, which must be this
// process's, or the record is an earlier process's that had the same id.
func claudeProcessSession(home string, harness Process) string {
	data, err := fsx.ReadFile(filepath.Join(home, ".claude", "sessions", strconv.Itoa(harness.PID)+".json"))
	if err != nil {
		return ""
	}
	var record struct {
		PID       int    `json:"pid"`
		SessionID string `json:"sessionId"`
		ProcStart string `json:"procStart"`
	}
	if json.Unmarshal(data, &record) != nil || record.PID != harness.PID || record.ProcStart != strconv.FormatInt(harness.Created, 10) || !sessionID.MatchString(record.SessionID) {
		return ""
	}
	return record.SessionID
}

// jobNodes are the jobs the harness started, each with what it is doing,
// its memory and whether it is using the processor. err says the listening
// ports could not be read, so no job reads as a dev server.
func (r *Reader) jobNodes(harness harnessProcesses, commands map[string]string, children []Node, line heavyLine, now time.Time) ([]Node, error) {
	if len(harness.jobs) == 0 {
		return nil, nil
	}
	listeners := r.Listeners
	if listeners == nil {
		listeners = Listeners
	}
	readOutput := r.OutputFile
	if readOutput == nil {
		readOutput = proc.OutputFile
	}
	facts := jobFacts{commands: map[int]string{}}
	listens, err := listeners()
	facts.listens = listens
	var nodes []Node
	for _, job := range harness.jobs {
		isRootRead := true
		for _, member := range job.members {
			command, isRead := r.command(member)
			facts.commands[member.PID] = command
			if member.PID == job.root.PID {
				isRootRead = isRead
			}
		}
		group, label, detail := classify(job, facts)
		key := processKey{job.root.PID, job.root.Created}
		cpu := job.cpu()
		// A job is judged when first read, over its life so far, and again
		// once judgeEvery has passed since; between, it keeps its judgment.
		reading, seen := r.readings[key]
		if elapsed := now.Sub(reading.at); !seen || elapsed >= judgeEvery {
			share := 0.0
			if seen {
				share = float64(cpu-reading.cpu) / float64(elapsed)
			} else if age := now.Sub(job.root.Started); age > 0 {
				share = float64(cpu) / float64(age)
			}
			if reading.busy.IsZero() {
				reading.busy = job.root.Started
			}
			reading.isWorking = share >= busyShare
			if reading.isWorking {
				reading.busy = now
			}
			reading.at, reading.cpu = now, cpu
			r.readings[key] = reading
		}
		state := Waiting
		if reading.isWorking {
			state = Working
		}
		node := Node{ID: fmt.Sprintf("process:%d:%d", job.root.PID, job.root.Created), Kind: KindProcess, Group: group, Label: label, Detail: detail, Task: commandTask(facts.commands[job.root.PID]), State: state, Started: job.root.Started, LastActivity: reading.busy, Memory: job.memory(), SourceUpdatedAt: now, cpu: cpu, process: job.name(), heavyRun: job.isHeavyRun(facts), lineMovedAt: line.movedFor(job)}
		// A machine service a goblin started works for every goblin, as the
		// no-mistakes daemon runs every gate's agents: it is shown at work,
		// and its processor use is no goblin's work.
		if job.isService(facts) {
			node.cpu, node.process, node.outsideWork = 0, "", true
		}
		if shell := shellOf(job, facts.commands[job.root.PID], commands, children); shell != "" {
			node.Parent = shell
		}
		for _, member := range job.members {
			if path, err := readOutput(member.PID, member.Started); err == nil && path != "" {
				node.output = path
				break
			}
		}
		node.lines = typed(node.Task)
		node.isUnread = !isRootRead
		nodes = append(nodes, node)
	}
	return nodes, err
}

// command is a process's command line, read once for each program it runs,
// and isRead is false while it cannot be read, which is tried again at the
// next read. A process keeps its pid and start through an exec, and on Linux
// one read between its fork and its exec shows the command line of the
// program it was forked from.
func (r *Reader) command(process Process) (command string, isRead bool) {
	if r.commands == nil {
		r.commands, r.readings = map[processKey]commandReading{}, map[processKey]cpuReading{}
	}
	key := processKey{process.PID, process.Created}
	if reading, isCached := r.commands[key]; isCached && reading.program == process.Exe {
		return reading.line, true
	}
	commandLine := r.CommandLine
	if commandLine == nil {
		commandLine = proc.CommandLine
	}
	command, err := commandLine(process.PID)
	if err != nil {
		return "", false
	}
	r.commands[key] = commandReading{program: process.Exe, line: command}
	return command, true
}

// ownerReads bounds how many processes of one detached tree are asked whose
// they are at one read; the tree's other processes are asked at the next.
const ownerReads = 8

// detachedJobs are the jobs of task that reach no harness: each a process
// whose parent has exited, that started after the harness, with everything
// under it, that is task's by one of its processes. A tree is the task's by the first answer its processes
// give, top down. A Git Bash tool carries no mark of its own, and a script
// can unset the mark for what it starts, so a tree whose processes have
// said nothing yet is asked again as processes join it, each process once
// in its life, since what makes it a task's never changes.
func (r *Reader) detachedJobs(task string, processes []Process, harness harnessProcesses) []job {
	if r.Owner == nil {
		return nil
	}
	if r.owners == nil {
		r.owners = map[processKey]string{}
	}
	under := make(map[int]bool, len(harness.all))
	for _, process := range harness.all {
		under[process.PID] = true
	}
	byPID := make(map[int]Process, len(processes))
	children := make(map[int][]Process)
	for _, process := range processes {
		byPID[process.PID] = process
		children[process.ParentPID] = append(children[process.ParentPID], process)
	}
	// The processes above the harness are its terminal: the host that runs
	// it works in the task's folders and has no parent once the spawn that
	// started it has returned, and it is never a job of the goblin's.
	for current := harness.top; current.PID != 0; {
		parent, isRunning := byPID[current.ParentPID]
		if !isRunning || parent.PID == current.PID || parent.Started.After(current.Started) {
			break
		}
		under[parent.PID] = true
		current = parent
	}
	var jobs []job
	for _, process := range processes {
		if process.PID == 0 || under[process.PID] {
			continue
		}
		if parent, isRunning := byPID[process.ParentPID]; isRunning && parent.PID != process.PID && !process.Started.Before(parent.Started) {
			continue
		}
		// A tree that began before the harness was not started by it,
		// whatever its newest processes do, so nothing of it is asked.
		if process.Started.Before(harness.top.Started) {
			continue
		}
		members := []Process{process}
		seen := map[int]bool{process.PID: true}
		for index := 0; index < len(members); index++ {
			for _, child := range children[members[index].PID] {
				if !seen[child.PID] && !under[child.PID] && !child.Started.Before(members[index].Started) {
					seen[child.PID] = true
					members = append(members, child)
				}
			}
		}
		owner, asks := "", 0
		for _, member := range members {
			key := processKey{member.PID, member.Created}
			answer, isAsked := r.owners[key]
			if !isAsked {
				if asks == ownerReads {
					break
				}
				asks++
				answer = r.Owner(member.PID)
				r.owners[key] = answer
			}
			if answer != "" {
				owner = answer
				break
			}
		}
		if owner == task {
			jobs = append(jobs, job{root: process, members: members})
		}
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].root.PID < jobs[j].root.PID })
	return jobs
}

// forgetEnded drops what the reader keeps of processes no longer running,
// whichever goblin they were under: processes is every process running now.
func (r *Reader) forgetEnded(processes []Process) {
	running := make(map[processKey]bool, len(processes))
	for _, process := range processes {
		running[processKey{process.PID, process.Created}] = true
	}
	for key := range r.owners {
		if !running[key] {
			delete(r.owners, key)
		}
	}
	for key := range r.turns {
		if !running[key] {
			delete(r.turns, key)
		}
	}
	for key := range r.commands {
		if !running[key] {
			delete(r.commands, key)
		}
	}
	for key := range r.readings {
		if !running[key] {
			delete(r.readings, key)
		}
	}
}

// shellOf is the background shell or monitor a job runs for: of those whose
// command the job's first process evaluates, or, as Claude Code runs a
// PowerShell command, whose output file it writes to, the one that started
// nearest it, between the call that asked for it and when it was said to
// run, since a call can wait to run, as on a permission prompt.
func shellOf(job job, commandLine string, commands map[string]string, children []Node) string {
	command := strings.TrimSpace(shellCommand(commandLine))
	nearest, apart := "", time.Duration(0)
	for _, child := range children {
		if child.Kind != KindShell && child.Kind != KindMonitor || child.State != Working && child.State != Silent {
			continue
		}
		if job.root.Started.Before(child.Started.Add(-shellStartWindow)) || job.root.Started.After(later(child.Started, child.LastActivity).Add(shellStartWindow)) {
			continue
		}
		_, taskID, _ := strings.Cut(child.ID, ":")
		if command != "" && strings.TrimSpace(commands[child.ID]) == command || strings.Contains(commandLine, string(filepath.Separator)+taskID+`.output" 2>&1`) {
			if distance := job.root.Started.Sub(child.Started).Abs(); nearest == "" || distance < apart {
				nearest, apart = child.ID, distance
			}
		}
	}
	return nearest
}

// console is the process id of the host of the console process pid is
// attached to, 0 when it has none or it cannot be read.
func (r *Reader) console(pid int) int {
	read := r.Console
	if read == nil {
		read = proc.ConsoleHost
	}
	host, err := read(pid)
	if err != nil {
		return 0
	}
	return host
}

// drawn splits children into those the board draws, and the jobs of the
// goblin's own commands, which count in the goblin: a job no shell or
// monitor runs that is no server, test run, build or browser, and no machine
// service, such as a command the goblin runs in the foreground or a waiter
// a script left.
func drawn(children []Node) (shown, own []Node) {
	shown = []Node{}
	for _, child := range children {
		if child.Kind == KindProcess && child.Group == GroupOther && !child.outsideWork {
			own = append(own, child)
		} else {
			shown = append(shown, child)
		}
	}
	return shown, own
}

// endUnseen ends a background shell or monitor whose processes have all
// ended once it has been quiet for SilentAfter: Claude Code records no end
// of one stopped from its own screen or ended with its conversation, and
// the mark leaves time for the record of one that did end. runs names the
// children a process still runs for. Only a child whose command is known,
// and that started after its harness launched, when its processes were read
// as jobs, is judged.
func endUnseen(child *Node, commands map[string]string, runs map[string]bool, launched, now time.Time) {
	if child.Kind != KindShell && child.Kind != KindMonitor || child.State != Working && child.State != Silent {
		return
	}
	quiet := later(child.LastActivity, child.Started)
	if strings.TrimSpace(commands[child.ID]) == "" || !child.Started.After(launched) || runs[child.ID] || now.Sub(quiet) < SilentAfter {
		return
	}
	finish(child, Done, quiet)
}

// mergeShells folds each job a background shell or monitor runs into that
// child: the child carries the job's memory, what it is doing and its
// processor use, is named by its first job, its own shell, and the job is
// not listed again.
func mergeShells(children []Node) []Node {
	jobs := map[string][]Node{}
	for _, child := range children {
		if child.Kind == KindProcess && child.Parent != "" {
			jobs[child.Parent] = append(jobs[child.Parent], child)
		}
	}
	kept := []Node{}
	for _, child := range children {
		if child.Kind == KindProcess && child.Parent != "" {
			continue
		}
		for _, job := range jobs[child.ID] {
			if child.output == "" {
				child.output = job.output
			}
			child.Memory += job.Memory
			child.cpu += job.cpu
			if child.process == "" {
				child.process = job.process
			}
			child.heavyRun = child.heavyRun || job.heavyRun
			child.lineMovedAt = later(child.lineMovedAt, job.lineMovedAt)
			if job.Group != GroupOther {
				child.Group = job.Group
			}
			if job.State == Working {
				child.LastActivity = later(child.LastActivity, job.LastActivity)
			}
		}
		kept = append(kept, child)
	}
	return kept
}

// gateNode reads the goblin's gate at most once per GateEvery, or again once
// it waits on something else: the run it names as its wait, or else its
// branch's newest run.
func (r *Reader) gateNode(ctx context.Context, meta state.TaskMeta, processes []Process, now time.Time) (Node, bool) {
	if r.Gate == nil {
		return Node{}, false
	}
	if r.gates == nil {
		r.gates = map[string]gateReading{}
	}
	awaited := ""
	if r.Awaited != nil {
		awaited = r.Awaited(meta)
	}
	reading, ok := r.gates[meta.ID]
	if !ok || now.Sub(reading.at) >= GateEvery || reading.awaited != awaited {
		reading = gateReading{at: now, awaited: awaited}
		// With no wait, or a wait on anything but a run, such as another
		// task, no run is named, and the goblin's gate is its branch's.
		err := pipeline.ErrNoProgress
		if awaited != "" {
			reading.progress, err = r.Gate.Run(ctx, awaited)
		}
		if branch := worktreeBranch(meta.Worktree); errors.Is(err, pipeline.ErrNoProgress) && branch != "" {
			reading.progress, err = r.Gate.Progress(ctx, meta.Project, branch)
		}
		switch {
		case errors.Is(err, pipeline.ErrNoProgress) || errors.Is(err, fs.ErrNotExist):
			// No run, or no no-mistakes state on this machine at all, is no
			// gate run rather than one that could not be read.
			reading.progress = pipeline.Progress{}
		case err != nil:
			reading.err = err
		default:
			reading.steps, reading.err = r.Gate.StepDetails(ctx, reading.progress.RunID)
		}
		r.gates[meta.ID] = reading
	}
	if reading.err != nil {
		return Node{}, false
	}
	node, ok := gateNode(reading, generationStart(meta.SpawnGen), processes)
	if node.gate.Step == "" {
		return node, ok
	}
	if !node.gate.Parked && !node.gate.Round.IsZero() && now.Sub(r.usualAt) >= UsualEvery {
		usual, err := r.Gate.UsualStepTimes(ctx)
		if err != nil {
			reading.err = err
			r.gates[meta.ID] = reading
			return Node{}, false
		}
		r.usual, r.usualAt = usual, now
	}
	if took, isKnown := r.usual[node.gate.Step]; isKnown {
		node.gate.Usual = took
	}
	return node, true
}

// generationStart is when a spawn generation began: goblins spawn names each
// "s" and its Unix time in nanoseconds.
func generationStart(generation string) time.Time {
	digits, ok := strings.CutPrefix(generation, "s")
	nanos, err := strconv.ParseInt(digits, 10, 64)
	if !ok || err != nil {
		return time.Time{}
	}
	return time.Unix(0, nanos).UTC()
}

// RecordedSession is the board's record of one harness session.
type RecordedSession struct {
	NativeID   string `json:"native_id"`
	Harness    string `json:"harness"`
	Role       string `json:"role"`
	TaskID     string `json:"task_id"`
	Generation string `json:"generation"`
}

// Owned is the conversation id the board recorded for the task's goblin of
// its current generation, in a harness that resumes one by its id, or empty
// when session proves no such thing, so nothing reads another task's
// conversation as this one's.
func Owned(meta state.TaskMeta, session RecordedSession) string {
	if meta.SpawnGen == "" || (meta.Harness != "codex" && meta.Harness != "claude" && meta.Harness != "pi") {
		return ""
	}
	if session.TaskID != meta.ID || session.Generation != meta.SpawnGen || session.Harness != meta.Harness || session.Role != "goblin" {
		return ""
	}
	return session.NativeID
}

// OwnedSession is Owned read from the board's record in stateDir or, where
// that names none, as where the native session hooks are not installed, the
// conversation the board kept as the one the goblin's own running harness
// proved, for the same generation and harness. A record that cannot be read
// is an error, never taken as none.
func OwnedSession(stateDir string, meta state.TaskMeta) (string, error) {
	if meta.SpawnGen == "" || (meta.Harness != "codex" && meta.Harness != "claude" && meta.Harness != "pi") {
		return "", nil
	}
	data, err := fsx.ReadFile(filepath.Join(stateDir, ".supervisor.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read session ownership: %w", err)
	}
	if err == nil {
		var database struct {
			Sessions     map[string]RecordedSession `json:"sessions"`
			TaskSessions map[string]string          `json:"task_sessions"`
		}
		if err := json.Unmarshal(data, &database); err != nil {
			return "", fmt.Errorf("read session ownership: %w", err)
		}
		if session := Owned(meta, database.Sessions[database.TaskSessions[meta.ID]]); session != "" {
			return session, nil
		}
	}
	return KeptSession(stateDir, meta)
}

// KeptSession is the conversation the board kept in stateDir as the one the
// goblin's own running harness proved, for meta's generation and harness, or
// empty when it kept none. A record that cannot be read is an error, never
// taken as none.
func KeptSession(stateDir string, meta state.TaskMeta) (string, error) {
	kept, err := state.ReadConversation(stateDir, meta.ID)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read session ownership: %w", err)
	}
	if kept.Generation != meta.SpawnGen || kept.Harness != meta.Harness {
		return "", nil
	}
	return kept.Session, nil
}
