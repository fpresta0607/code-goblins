// Package fleettree reads what each goblin has running under it: the
// sub-agents, background shells and monitors its harness records, the
// processes its harness started, grouped into jobs with their memory, and its
// gate run. It reads only what the harness and the machine already keep, and
// writes nothing to them. The board shows the tree, and the monitor's stale
// rules read their progress evidence from it, so one reader decides both.
package fleettree

import (
	"slices"
	"time"
)

// Kind is what a child of a goblin is.
type Kind string

const (
	// KindSubagent is an agent the goblin's harness started for it: a
	// Claude Code sub-agent or a Codex child agent.
	KindSubagent Kind = "subagent"
	// KindShell is a command the goblin left running in the background.
	KindShell Kind = "shell"
	// KindMonitor is a watch the goblin left running that reports events.
	KindMonitor Kind = "monitor"
	// KindProcess is a job of processes the goblin's harness started.
	KindProcess Kind = "process"
	// KindGate is the goblin's no-mistakes run.
	KindGate Kind = "gate"
	// KindHelper is a helper goblin the supervisor started for the goblin:
	// a goblin of its own, on a branch cut from this one's, that reports to
	// it.
	KindHelper Kind = "helper"
)

// State is where a child stands.
type State string

const (
	Working State = "working"
	// Waiting is a child alive but not moving: an idle dev server, or a gate
	// waiting on a decision.
	Waiting State = "waiting"
	Done    State = "done"
	Failed  State = "failed"
	// Silent is a working child whose last activity is older than
	// SilentAfter.
	Silent State = "silent"
)

// Group is what a job of processes is doing, read from its programs, its
// command lines and its listening ports.
type Group string

const (
	GroupDevServer Group = "dev-server"
	GroupTest      Group = "test"
	GroupBuild     Group = "build"
	GroupBrowser   Group = "browser"
	GroupOther     Group = "other"
)

// SilentAfter is how long a working child may go without activity before it
// shows as silent: the monitor's stall interval, the mark at which it stops
// reading a quiet goblin as moving.
const SilentAfter = 10 * time.Minute

// Node is one child of a goblin.
type Node struct {
	// ID is stable for the child's life: its harness's own id for it, or a
	// job's first process id and start.
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`
	// Group is what a process job, or the processes a background shell
	// runs, is doing.
	Group Group `json:"group,omitempty"`
	// Parent is the id of the child this one belongs to, for a child agent's
	// own child; empty for the goblin's own.
	Parent string `json:"parent,omitempty"`
	// Label is what the child is doing, short: its description, or what a
	// job runs.
	Label string `json:"label"`
	// Detail says more: an agent's type, a job's programs, a gate's step.
	Detail string `json:"detail,omitempty"`
	Model  string `json:"model,omitempty"`
	// Task is a named helper goblin's task, which its label leaves to its
	// tip.
	Task  string `json:"task,omitempty"`
	State State  `json:"state"`
	// Started is when the child started, LastActivity when it last showed
	// any (a transcript entry, output, an event, processor use), and
	// Finished when it ended.
	Started      time.Time `json:"started"`
	LastActivity time.Time `json:"last_activity"`
	Finished     time.Time `json:"finished,omitzero"`
	// LastLine is the child's last line of output or of its own record.
	LastLine string `json:"last_line,omitempty"`
	// Memory is the private memory of the child's processes, in bytes; zero
	// for a child whose processes are not its own.
	Memory uint64 `json:"memory,omitempty"`
	// Detached says the job's processes reach the goblin's harness through
	// no parent any more: a server, a watcher or a browser bridge left by a
	// command that has returned, or a run a script started in the
	// background. It is the goblin's by its terminal's mark or by the task's
	// folders one of its processes works in or runs from.
	Detached bool `json:"detached,omitempty"`
	// SourceUpdatedAt is when the record this node was read from last
	// changed, and FetchedAt when it was read.
	SourceUpdatedAt time.Time `json:"source_updated_at"`
	FetchedAt       time.Time `json:"fetched_at"`

	// cpu is the processor time a job's processes have used, which the
	// monitor judges progress by; process names it the way a wake does. Both
	// are empty, and outsideWork set, for a job whose processor use is no
	// work of the goblin's: a machine service, and a server or a browser
	// left detached.
	cpu         time.Duration
	process     string
	outsideWork bool
	// heavyRun says the job is a run in the machine's heavy line, goblins gate
	// turn's, which tells its goblin how it ended, and lineMovedAt is when
	// that line last moved while a run of the job waits in it.
	heavyRun    bool
	lineMovedAt time.Time
	// gate is a gate run's step at work or parked, which the supervisor
	// judges the goblin's wait on it by.
	gate GateStep
	// lines are the child's own output when the read itself holds it: what
	// a job's processes run, or a gate run's steps.
	lines  []string
	output string
	// isUnread says the command line of a job's first process could not be
	// read, so whose job it is cannot be told.
	isUnread bool
}

// Tree is one goblin with what runs under it.
type Tree struct {
	TaskID     string `json:"task_id"`
	Generation string `json:"generation"`
	Harness    string `json:"harness"`
	// Memory is the private memory of the goblin's harness, every process
	// under it and its detached jobs, and OwnMemory the harness's own.
	Memory    uint64 `json:"memory"`
	OwnMemory uint64 `json:"own_memory"`
	// ConversationAt is when the goblin's own conversation was last
	// written, zero when it was not found.
	ConversationAt time.Time `json:"conversation_at,omitzero"`
	// Session is the conversation the goblin's running harness proved it is
	// in at this read, as RunningSession names it, and empty while the
	// harness does not run. The board keeps it for the goblin's relaunch.
	Session string `json:"-"`
	// Engine is the model and effort the goblin's own conversation last
	// names, which the board writes into the task's record.
	Engine   Engine `json:"-"`
	Children []Node `json:"children"`
	// LinePlace is the place in the machine's heavy line of the goblin's
	// run that waits nearest its turn, a child's or one of its own
	// commands', 1 for the next to take one, and zero while none waits.
	LinePlace int `json:"line_place,omitempty"`
	// Verify is the goblin's newest tier of goblins verify, absent while it
	// ran none, or none that still runs or saved how it ended.
	Verify *VerifyRun `json:"verify,omitempty"`
	// Unread names evidence that could not be read, so a tree that shows
	// nothing is never mistaken for a goblin running nothing.
	Unread          []string  `json:"unread,omitempty"`
	SourceUpdatedAt time.Time `json:"source_updated_at"`
	FetchedAt       time.Time `json:"fetched_at"`

	// own are the jobs of the goblin's own commands, which count in the
	// goblin rather than as children: what a command it runs in the
	// foreground starts, and a helper such as a waiter a script left. The
	// monitor reads their processor use as the goblin's.
	own []Node
}

// withOwn is the goblin's children and the jobs of its own commands.
func (t Tree) withOwn() []Node {
	return append(slices.Clone(t.Children), t.own...)
}

// Working says a child of the goblin is working: the goblin counts as
// working while any child does. A job whose processor use is no work of the
// goblin's is no such child: a server or a browser it left detached, which
// must not hide a goblin that has stalled, and a machine service.
func (t Tree) Working() bool {
	for _, child := range t.withOwn() {
		if child.State == Working && child.isWork() {
			return true
		}
	}
	return false
}

// isWork says the child's activity is the goblin's work: everything its
// harness records, and every job of its processes whose processor use is.
func (n Node) isWork() bool {
	return !n.outsideWork
}

// Gate returns the current step, or just the run ID when the goblin names
// a pending or running gate that has no active step yet.
func (t Tree) Gate() (step GateStep, ok bool) {
	for _, child := range t.Children {
		if child.Kind == KindGate && child.gate.Run != "" {
			return child.gate, true
		}
	}
	return GateStep{}, false
}

// ActivityAt is the latest sign of work the goblin's own records show: its
// conversation written, any agent, shell or monitor under it active, its
// gate's step at work, or the heavy line moving while a run of its waits in
// it, though the run counts in the goblin (#1443). A process job's activity
// is its processor use, which Jobs carries instead, and a gate waiting on a
// decision is not at work.
func (t Tree) ActivityAt() time.Time {
	latest := t.ConversationAt
	for _, child := range t.withOwn() {
		if child.Kind != KindProcess && (child.Kind != KindGate || child.State == Working || child.State == Silent) && child.LastActivity.After(latest) {
			latest = child.LastActivity
		}
		latest = later(latest, child.lineMovedAt)
	}
	return latest
}

// Busy is the latest moment a job of the goblin's own processes started or
// used the processor, of the jobs whose processor use is its work.
func (t Tree) Busy() time.Time {
	var busy time.Time
	for _, child := range t.withOwn() {
		if child.Kind == KindProcess && child.isWork() && child.LastActivity.After(busy) {
			busy = child.LastActivity
		}
	}
	return busy
}

// Jobs names the goblin's running jobs of processes the way a wake names
// them, "name (pid N)", with the processor time they have used, and the
// agents, shells, monitors and gate step still at work under it, which hold
// the goblin's turn as its processes do.
func (t Tree) Jobs() ([]string, time.Duration) {
	var names []string
	var used time.Duration
	for _, child := range t.withOwn() {
		switch {
		case child.process != "":
			names = append(names, child.process)
			used += child.cpu
		case child.Kind != KindProcess && (child.State == Working || child.State == Silent):
			names = append(names, string(child.Kind)+" "+quote(child.Label))
		}
	}
	return names, used
}

// Waits names what the goblin waits on by design, which resumes it when it
// ends: the agents, shells and monitors its harness records still open,
// working or silent, whatever processes they run, and its runs in the
// machine's heavy line, each of which tells it how it ended, those that
// count in the goblin too (#1443).
func (t Tree) Waits() []string {
	var names []string
	for _, child := range t.withOwn() {
		switch {
		case child.heavyRun:
			names = append(names, "heavy run "+quote(child.Label))
		case child.Kind != KindProcess && child.Kind != KindGate && (child.State == Working || child.State == Silent):
			names = append(names, string(child.Kind)+" "+quote(child.Label))
		}
	}
	return names
}

func quote(label string) string {
	return "\"" + label + "\""
}

// settle applies the rules every working child shares at now: one quiet
// for SilentAfter is silent.
func settle(node *Node, now time.Time) {
	if node.LastActivity.IsZero() {
		node.LastActivity = node.Started
	}
	if node.State == Working && !node.LastActivity.IsZero() && now.Sub(node.LastActivity) >= SilentAfter {
		node.State = Silent
	}
}
