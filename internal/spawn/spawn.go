// Package spawn creates one local task in a native terminal of its own and
// publishes its durable identity as soon as its worktree exists, before the
// harness is confirmed working, so a failed launch stays addressable and
// cleanable.
package spawn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/claudestream"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/goblinname"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/home"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/pipeline"
	"github.com/fpresta0607/code-goblins/internal/project"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/services"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/worktree"
)

const (
	spawnLockName = ".spawn.lock"
	launchSettle  = 300 * time.Millisecond
)

// Request is the complete local task creation input. Ship delivery posture is
// explicit while scouts deliberately omit it.
type Request struct {
	ID        string
	Project   string
	BriefPath string
	// BriefHash binds CLI routing and delivery choices to the admitted brief.
	BriefHash   [sha256.Size]byte
	Kind        string
	Mode        string
	Delivery    *project.DeliverySelection
	Yolo        bool
	Harness     harness.Kind
	Model       string
	Effort      string
	Class       string
	RouteLane   string
	RouteReason string
	// Account is the Claude account a Claude goblin starts on, one the
	// home's config/fleet.json names, and empty for the sign-in its
	// environment names.
	Account string
	// Implement is the lane of the native worker the goblin hands bounded
	// implementation slices to, on the goblin's own harness, and the zero lane
	// when the goblin implements its own work.
	Implement routing.ExecutionLane
	// Review, Verify and Fix are the lanes, on the goblin's own harness, its
	// gate's reviewer, verifying agent and fixer launch on, each the zero lane
	// while that role runs on the goblin's own model.
	Review routing.ExecutionLane
	Verify routing.ExecutionLane
	Fix    routing.ExecutionLane
	// Title is the task's short title, given with --title or taken from its
	// backlog row, kept on the task so the board names it once the row leaves
	// the queue.
	Title string
	// Parent, for a helper goblin, is the task that asked for it: the helper
	// works on a branch cut from the parent's last commit and reports to it.
	Parent string
	// Capsule, when set, writes the task capsule into the task temporary
	// directory and returns the brief the goblin reads instead of BriefPath.
	// It runs only once the id is proven free, because the alias check
	// refuses any existing directory of the id, this spawn's own included.
	Capsule func(taskTmp string) (briefPath string, err error)
	// BeforeLaunch, when set, is the last word before the goblin's terminal
	// launches: a check its caller began at once and answers only now, such
	// as who else works in the task's area, so its seconds of reading run
	// beside the start rather than before it. Its error refuses the start,
	// which is taken down leaving no trace of a task.
	BeforeLaunch func() error
}

// Result contains the exact published task identity and user-facing outcome.
type Result struct {
	Meta   state.TaskMeta
	Output string
}

// AuthPreflight resolves one project's credentials before a harness starts,
// so a goblin inherits working CLIs and environment variables instead of
// discovering an unauthenticated service mid-task.
type AuthPreflight interface {
	// Preflight returns the environment to inject, a single-line warning
	// naming anything that is not usable, and the refusal that must stop the
	// dispatch when a blocking service is red. A project with no manifest is
	// not an error: most projects need nothing.
	Preflight(ctx context.Context, project string, need auth.Need) (auth.Result, error)
}

// Service owns one local spawn. Its collaborators are injected through
// their established package seams so operation ordering remains deterministic.
type Service struct {
	Worktrees worktree.Service
	Harness   harness.Registry
	Auth      AuthPreflight
	Commands  execx.Runner
	// HomeRoot and StateDir are the home this spawn runs in. A native
	// goblin's terminal names both, as GOBLINS_HOME and GOBLINS_STATE_OVERRIDE, so
	// every goblins command the goblin runs acts on this home, whatever home the
	// user's environment names.
	HomeRoot string
	StateDir string
	// DataDir is the home's private data folder, whose memory each task's
	// context pack is drawn from. Empty writes no pack.
	DataDir string
	// Board is the address of the home's board, which a Claude Code
	// goblin's hooks that run at every tool call post to
	// (install.GoblinHooks).
	Board string
	// ProjectsRoot is the projects root the spawning process names, which a
	// native goblin's terminal names in place of the user's, as the CEO's
	// terminal does; empty leaves the user's.
	ProjectsRoot string
	// ScratchRoot is the home's scratch folder. A task's scratch folder,
	// which its pane's TEMP, TMPDIR and GOTMPDIR name, is <ScratchRoot>\<id>,
	// and its pane's TMP names the folder every goblin shares beside it.
	ScratchRoot string
	Project     string
	Sleep       func(context.Context, time.Duration) error
	ReleaseLock func(string, string) error
	PolicyPath  string
	Admit       func() error
	// Progress, when set, is told what a start waits on while it waits for
	// its turn: goblins spawn's standard error.
	Progress io.Writer
	// UserEnvironment is the environment a native task starts from: the
	// variables Windows gives a new process of this user, never this
	// process's own. Nil reads them from the user's and the machine's
	// configuration.
	UserEnvironment func() ([]string, error)
	// HostCommand runs a native terminal's host: goblins.exe and "host" in
	// production.
	HostCommand []string
	// ReadScreen reads a native terminal's screen. Nil reads it through its
	// host.
	ReadScreen func(host.Record) ([]string, error)
	// ReadStreamState reads what a stream session's lines say of it. Nil
	// reads it through its host.
	ReadStreamState func(host.Record) (claudestream.Session, error)
	// PromptSince reports whether a native task's harness, in a spawn
	// generation, reported through its native hooks taking a prompt at or
	// after a time: supervisor.NativePromptSince in production. Nil proves a
	// delivery by the screen alone.
	PromptSince func(taskID, generation string, since time.Time) (bool, error)
	// Took reports whether a native task's harness handed text to its model
	// at or after a time, as the harness's own record of its conversation
	// shows: a monitor.HostProgress reading it in production. It is the one
	// proof that a harness in a turn has text typed into it, since a harness
	// queues such text and hands it over at its next tool call. Nil proves
	// nothing. Session names the exact saved conversation on a resume.
	Took func(ctx context.Context, meta state.TaskMeta, session, text string, since time.Time) bool
	// ShouldRefuseTurn types nothing into a native harness whose screen shows
	// it in a turn as its text is about to be typed, and says so with
	// ErrInTurn: the supervisor's wake line, which is never typed mid-turn,
	// and a board message held until its session's turn ends. SendNative
	// still types a command its harness runs at once beside a turn.
	ShouldRefuseTurn bool
	// ShouldSendNow has a native harness that queued the text, typed during a
	// turn, take it at once with its own send-now key (harness.Screens
	// SendNow) once its composer shows it gone into that queue: a board
	// message he asked for now. A command ShouldRefuseTurn would hold for the
	// turn's end is run at once with that key instead, where it can be
	// (SendNative).
	ShouldSendNow bool
	// His says the text this delivery types is the Overlord's own, so a screen
	// his harness draws from it is his to answer: a board message, not a
	// spawn's briefing or a wake line.
	His bool
	// SubmittedIntoTurn is told once the submit key of a delivery into a
	// turn under way went: from then the text waits in its harness's queue,
	// while the delivery still waits to see it taken. Nil is told nothing.
	SubmittedIntoTurn func()
	// EndLeft ends the processes a task's ended terminal left running, for a
	// relaunch, once no terminal runs for the task and before its next
	// harness starts, and names them: lifecycle.EndLeft in production. Nil
	// ends nothing.
	EndLeft func(ctx context.Context, meta state.TaskMeta) ([]string, error)
	// CEOSession is the registered CEO's session and its harness, which a
	// goblin started from no session of its own records as its parent:
	// supervisor.RegisteredCEOSession in production. Nil gives such a goblin
	// no parent.
	CEOSession func() (session, harness string)
}

// Spawn creates and launches exactly one local ship or scout task.
func (s Service) Spawn(ctx context.Context, req Request) (result Result, err error) {
	if err := state.ValidTaskID(req.ID); err != nil {
		return Result{}, err
	}
	if err := validateRequestLineValues(req); err != nil {
		return Result{}, err
	}
	if req.Model == "" {
		req.Model = harness.DefaultModel(req.Harness)
	}
	project, err := s.project(req)
	if err != nil {
		return Result{}, err
	}
	if err := validateRequest(req); err != nil {
		return Result{}, err
	}
	if err := requireBrief(req); err != nil {
		return Result{}, err
	}
	admittedBrief, err := fsx.ReadFile(req.BriefPath)
	if err != nil {
		return Result{}, fmt.Errorf("spawn: read brief: %w", err)
	}
	validateBrief := fleet.ValidateBriefReadiness
	if req.Parent != "" {
		validateBrief = fleet.ValidateHelperBrief
	}
	if err := validateBrief(admittedBrief); err != nil {
		return Result{}, err
	}
	skills, err := fleet.BriefSkills(string(admittedBrief))
	if err != nil {
		return Result{}, fmt.Errorf("spawn: %w", err)
	}
	// Careful work delivered direct-PR has no gate run, so it starts only
	// where the routing table names the lane of the review that replaces it
	// (#3269).
	if req.Delivery != nil && req.Delivery.Careful && req.Delivery.Mode == "direct-PR" {
		policy, err := routing.Load(s.DataDir)
		if err != nil {
			return Result{}, fmt.Errorf("spawn: %w", err)
		}
		if policy.CarefulLane == "" {
			return Result{}, fmt.Errorf("spawn: %s is careful work, whose review on another provider replaces the gate run, but %s names no careful_lane to run it: name one, or write careful: no", req.ID, policy.Path)
		}
	}
	if req.BriefHash != ([sha256.Size]byte{}) && req.BriefHash != sha256.Sum256(admittedBrief) {
		return Result{}, fmt.Errorf("%w: the brief changed after routing; retry with its final choices", fleet.ErrBriefNotReady)
	}
	if err := validateDeliveryContract(req, admittedBrief); err != nil {
		return Result{}, err
	}
	if err := validateHelperRequest(req); err != nil {
		return Result{}, err
	}
	deliveryText, deliveryHash := "", ""
	if req.Delivery != nil {
		if req.Delivery.Mode != req.Mode {
			return Result{}, errors.New("spawn: delivery selection differs from requested mode")
		}
		if deliveryText, deliveryHash, err = req.Delivery.Encode(); err != nil {
			return Result{}, err
		}
	}
	isServicesNeeded, err := s.briefNeedsServices(admittedBrief, project)
	if err != nil {
		return Result{}, err
	}
	isEveryTestInCI, err := s.isEveryTestInCI(project)
	if err != nil {
		return Result{}, err
	}
	var selection *pipeline.Selection
	if req.Class == "" {
		req.Class = "ordinary"
	}
	if !pipeline.ValidClass(req.Class) {
		return Result{}, errors.New("spawn: class must be ordinary, high-risk, or mechanical")
	}
	if req.Mode == "no-mistakes" && s.PolicyPath != "" {
		policy, err := pipeline.Load(s.PolicyPath)
		if err != nil {
			return Result{}, err
		}
		chosen, err := policy.Select(req.Class)
		if err != nil {
			return Result{}, err
		}
		// From version 6 a gate runs on its task's own harness, so a harness
		// no gate can run on is refused here, before anything is built.
		if policy.Version > 5 {
			if err := pipeline.GateHarness(string(req.Harness)); err != nil {
				return Result{}, fmt.Errorf("spawn: %w. Spawn it on another harness, or select a mode that needs no gate through a low-risk delivery assessment under a direct-PR or local-only project posture or a CEO-authorized --delivery-exception", err)
			}
		}
		selection = &chosen
	}
	adapter, err := s.Harness.Get(req.Harness)
	if err != nil {
		return Result{}, err
	}
	// A spawn never types into a screen it cannot read.
	if _, ok := harness.NativeScreens(req.Harness); !ok {
		return Result{}, fmt.Errorf("spawn: %s cannot run in a native terminal yet", req.Harness)
	}
	taskTmp := filepath.Join(s.StateDir, "tasktmp", req.ID)
	if err := validateLineValues("project", project, "tasktmp", taskTmp); err != nil {
		return Result{}, err
	}

	// What a start only reads runs before its turn, since the turn holds up
	// every other start and resume: the harness check runs a process, and the
	// credential probes can reach the network for seconds each.
	if err := adapter.Validate(ctx, s.commands()); err != nil {
		return Result{}, fmt.Errorf("spawn: validate harness %s: %w", req.Harness, err)
	}
	subagents, err := s.subagentRoutes(req.Harness, req.Model)
	if err != nil {
		return Result{}, fmt.Errorf("spawn: %w", err)
	}
	// The preflight runs before anything is built, so a goblin that would
	// start without a credential it needs costs no terminal and no worktree.
	// Dispatching anyway is what let a stale DATABASE_URL reach a goblin, so
	// a red blocking service stops here; --yolo is the existing override.
	need, err := s.spawnNeed(req, admittedBrief)
	if err != nil {
		return Result{}, err
	}
	isCrawlerLeftOut, err := s.crawlerLeftOut(req, admittedBrief)
	if err != nil {
		return Result{}, err
	}
	isSandboxed, err := s.sandboxNeeded(req, admittedBrief)
	if err != nil {
		return Result{}, err
	}
	preflight, err := s.preflightCredentials(ctx, project, need)
	if err != nil {
		return Result{}, err
	}
	// A brief that names a service the manifest does not declare is a
	// mistake in the brief, which no override clears: the task would start
	// without what its brief says it needs. A helper's brief selects from
	// what its parent carries, which spawnNeed has checked, and a name the
	// manifest dropped since is only left out.
	if req.Parent == "" && len(preflight.Grant.Unknown) > 0 {
		return Result{}, fmt.Errorf("spawn: the brief's Authentication section names a service the task cannot be given: %s. Name its services as the manifest does, or write credentials: %s", auth.UnknownLine(project, preflight.Grant), auth.NoServices)
	}
	// An MCP server the project's .mcp.json does not define is the same
	// mistake, and is refused the same way.
	if req.Parent == "" && len(need.MCPServers) > 0 {
		undefined, err := undefinedServersLine(project, need.MCPServers)
		if err != nil {
			return Result{}, fmt.Errorf("spawn: %w", err)
		}
		if undefined != "" {
			return Result{}, fmt.Errorf("spawn: the brief's Authentication section names an MCP server the task cannot be given: %s. Name its servers as the project's .mcp.json does, or write mcp: %s", undefined, auth.NoServices)
		}
	}
	if preflight.Refusal != "" && !req.Yolo {
		return Result{}, fmt.Errorf("spawn: %s", preflight.Refusal)
	}
	// A goblin starts from the user's environment, never this process's own.
	userEnv, err := s.userEnvironment()
	if err != nil {
		return Result{}, fmt.Errorf("spawn: read the user's environment for a native task: %w", err)
	}
	scratch, err := s.scratch(req.ID)
	if err != nil {
		return Result{}, err
	}

	if err := os.MkdirAll(s.StateDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("spawn: create state directory: %w", err)
	}
	// The turn covers what must be serial: the id's alias check, the
	// admission that counts running terminals, the worktree and branch, the
	// task record and the terminal's host launch. It ends once the host runs,
	// so the harness's startup, the brief's delivery and the goblin's
	// dependency install hold up no other start.
	endTurn, err := s.takeLaunchTurn(ctx, "the start of "+req.ID)
	if err != nil {
		return Result{}, err
	}
	defer func() {
		if turnErr := endTurn(); turnErr != nil {
			err = errors.Join(err, turnErr)
		}
	}()
	if err := rejectTaskIDAlias(s.StateDir, req.ID); err != nil {
		return Result{}, err
	}
	if s.Admit != nil {
		if err := s.Admit(); err != nil {
			return Result{}, err
		}
	}
	currentBrief, err := fsx.ReadFile(req.BriefPath)
	if err != nil {
		return Result{}, fmt.Errorf("spawn: read brief at admission: %w", err)
	}
	if !bytes.Equal(currentBrief, admittedBrief) {
		return Result{}, fmt.Errorf("%w: the brief changed during admission; retry with its final choices", fleet.ErrBriefNotReady)
	}
	var helper helperBase
	if req.Parent != "" {
		if helper, err = s.helperStart(ctx, req, project); err != nil {
			return Result{}, err
		}
	}
	var launchKept bool
	if req.Capsule != nil {
		// A spawn that fails before the task is published has no teardown, so
		// the capsule goes with it rather than claiming the id for a retry. A
		// launch kept with its terminal still running keeps it instead: its
		// brief.md, task-capsule.json and runtime-capsule.md are what the kept
		// session and its resume read.
		defer func() {
			if err == nil || launchKept {
				return
			}
			if removeErr := fsx.RemoveAll(taskTmp); removeErr != nil {
				err = errors.Join(err, fmt.Errorf("spawn: remove task temporary directory: %w", removeErr))
			}
		}()
		if req.BriefPath, err = req.Capsule(taskTmp); err != nil {
			return Result{}, err
		}
	}
	// The name is picked in the turn, so two goblins starting at once never
	// share one. A helper takes its named parent's name with its number,
	// which no other goblin can hold.
	brief, err := fsx.ReadFile(req.BriefPath)
	if err != nil {
		return Result{}, fmt.Errorf("spawn: read brief: %w", err)
	}
	work := goblinname.WorkOf(req.ID, req.Title, string(brief))
	var goblin goblinname.Pair
	if n, isNumbered := state.HelperNumber(req.ID, req.Parent); isNumbered && helper.parent.GoblinName != "" {
		goblin = goblinname.Helper(helper.parent.GoblinName, n, work)
	} else if goblin, err = goblinname.Assign(s.StateDir, work); err != nil {
		return Result{}, fmt.Errorf("spawn: %w", err)
	}
	if err := s.ensureProjectSeeded(ctx, project); err != nil {
		return Result{}, err
	}

	wt, err := s.Worktrees.Acquire(ctx, project, req.ID, helper.head)
	if err != nil {
		return Result{}, fmt.Errorf("spawn: acquire task worktree: %w", err)
	}
	result = partialResult(req, project, taskTmp, wt.Path, scratch)
	result.Meta.GoblinName, result.Meta.GoblinTitle = goblin.Name, goblin.Title
	result.Meta.Credentials, result.Meta.HasCredentials = recordedServices(preflight.Grant), true
	result.Meta.MCPServers = need.MCPServers
	result.Meta.IsCrawlerLeftOut = isCrawlerLeftOut
	result.Meta.DeliveryHash = deliveryHash
	if isSandboxed {
		if err := containWorktree(&result.Meta, wt.Path); err != nil {
			return Result{}, errors.Join(err, s.teardownLaunch(ctx, host.Record{}, project, wt.Path, scratch, result.Meta.ID))
		}
	}

	// Publish metadata as soon as the worktree exists, before the harness can
	// start: a task whose launch later fails is then addressable and cleanable
	// through `goblins peek`/`goblins cleanup` instead of an unnameable orphan the CEO
	// has to hunt down by hand.
	result.Meta.SpawnGen = fmt.Sprintf("s%d", time.Now().UTC().UnixNano())
	result.Meta.FirstGen = result.Meta.SpawnGen
	if selection != nil {
		result.Meta.PipelineClass = selection.Class
		result.Meta.PipelineHash = selection.Hash
	}
	// nativeHost is the host this spawn launched, the only native terminal its
	// teardown may close.
	var nativeHost host.Record
	if err := state.WriteTaskMeta(s.StateDir, result.Meta); err != nil {
		return Result{}, errors.Join(
			fmt.Errorf("spawn: publish task metadata: %w", err),
			s.teardownLaunch(ctx, nativeHost, project, wt.Path, scratch, result.Meta.ID),
		)
	}

	// recordLaunchFailure records cause as the task's launch failure.
	recordLaunchFailure := func(id string, cause error) error {
		line := "failed: " + bounded(state.NormalizeStatusDetail(cause.Error()), 1000)
		if err := state.AppendStatus(s.StateDir, id, line); err != nil {
			return errors.Join(cause, fmt.Errorf("spawn: record launch failure: %w", err))
		}
		return cause
	}
	// fail records the exact cause and tears the half-built task down cleanly
	// (close its terminal, return the worktree, retire the metadata). A launch
	// failure with the terminal still running keeps it instead, with the task
	// record and worktree, delivered or not, so the session stays addressable
	// for `goblins peek` and recovery rather than leaving an orphan behind.
	fail := func(result Result, cause error) (Result, error) {
		cause = recordLaunchFailure(result.Meta.ID, cause)
		if err := s.teardownLaunch(ctx, nativeHost, project, wt.Path, scratch, result.Meta.ID); err != nil {
			cause = errors.Join(cause, err)
		}
		return result, cause
	}
	if err := validateLineValues("worktree", wt.Path); err != nil {
		return fail(result, err)
	}
	git, err := s.worktreeGit()
	if err != nil {
		return fail(result, err)
	}
	if err := worktree.Validate(ctx, git, project, wt.Path); err != nil {
		return fail(result, fmt.Errorf("spawn: validate task worktree: %w", err))
	}
	if helper.branch != "" {
		switched, err := s.commands().Run(ctx, execx.Request{Dir: wt.Path, Name: "git", Args: []string{"switch", "--quiet", "--create", helper.branch}})
		if err == nil && switched.ExitCode != 0 {
			err = errors.New(strings.TrimSpace(string(switched.Stderr)))
		}
		if err != nil {
			return fail(result, fmt.Errorf("spawn: cut the helper's branch %s from %s: %w", helper.branch, helper.parentBranch, err))
		}
	}

	if err := os.MkdirAll(taskTmp, 0o755); err != nil {
		return fail(result, fmt.Errorf("spawn: create task temporary directory: %w", err))
	}
	if deliveryText != "" {
		if err := fsx.AtomicWriteFile(filepath.Join(taskTmp, "delivery.json"), []byte(deliveryText)); err != nil {
			return fail(result, err)
		}
	}
	if err := createScratch(scratch); err != nil {
		return fail(result, fmt.Errorf("spawn: create the task's scratch folder: %w", err))
	}
	if selection != nil {
		if err := selection.Save(filepath.Join(taskTmp, "pipeline.json")); err != nil {
			return fail(result, err)
		}
	}
	// The worktree starts as tracked files only; provisioning shares the
	// project's config into it, names the install commands its goblin runs
	// first against the shared package caches its terminal names, and
	// materializes the token-authenticated subset of the project's MCP
	// servers. A server that authenticates by bearerTokenEnvVar reaches the
	// goblin only when the environment its terminal's host is built with sets
	// that variable, and one whose entry holds a value only when the task's
	// brief names it.
	provision, err := s.Worktrees.Provision(ctx, project, wt.Path, taskTmp, s.goblinHasVariable(userEnv, preflight), need.MCPServers...)
	if err != nil {
		return fail(result, fmt.Errorf("spawn: provision worktree environment: %w", err))
	}
	connectors, err := s.planConnectors(ctx, req.Harness, req.Account, userEnv, need.MCPServers)
	if err != nil {
		return fail(result, fmt.Errorf("spawn: %w", err))
	}
	connectorConfig, err := writeConnectors(taskTmp, connectors)
	if err != nil {
		return fail(result, fmt.Errorf("spawn: %w", err))
	}
	codexServers, err := codexMCPServers(req.Harness)
	if err != nil {
		return fail(result, fmt.Errorf("spawn: %w", err))
	}
	settings, err := s.goblinSettings(req.Harness)
	if err != nil {
		return fail(result, fmt.Errorf("spawn: %w", err))
	}
	piExtension, err := s.goblinPiExtension(req.Harness)
	if err != nil {
		return fail(result, fmt.Errorf("spawn: %w", err))
	}
	codexHooks, hooksNotice := s.codexHooks(req.Harness)
	launch, err := adapter.Build(harness.LaunchSpec{
		BriefPath:       req.BriefPath,
		TaskTmp:         taskTmp,
		Scratch:         scratch,
		Model:           req.Model,
		Effort:          req.Effort,
		PiExtensionPath: piExtension,
		MCPConfig:       provision.MCPConfig,
		ConnectorConfig: connectorConfig,
		Settings:        settings,
		CodexMCPServers: codexServers,
		CodexHooks:      codexHooks,
		Subagents:       subagents,
		Implement:       req.Implement,
	})
	if err != nil {
		return fail(result, fmt.Errorf("spawn: build harness launch: %w", err))
	}
	if err := s.claudeAccountEnvironment(launch.Env, req.Harness, req.Account); err != nil {
		return fail(result, err)
	}
	launch.Dir = wt.Path
	mergeProvisionEnv(launch.Env, provision.Env)
	// The shared package caches fill in behind the project's own redirects,
	// so a project that names a cache location keeps it and every other one
	// builds against the fleet's single store. They are not secrets, so they
	// ride the launch environment rather than the restricted credentials file.
	mergeProvisionEnv(launch.Env, preflight.Caches)
	// The release cooldown comes after the project's redirects, so a project
	// that names its own cutoff keeps it.
	cooldown, uvLocks, err := s.Worktrees.Cooldown(ctx, wt.Path, time.Now())
	if err != nil {
		return fail(result, fmt.Errorf("spawn: %w", err))
	}
	mergeProvisionEnv(launch.Env, cooldown)
	if err := containEnvironment(launch.Env, result.Meta); err != nil {
		return fail(result, err)
	}
	s.nativeEnvironment(launch.Env, result.Meta)
	// Every goblin is told to report its outcome through goblins notify, so the
	// CEO is woken with the actual PR URL, question, or failure reason instead
	// of the watcher guessing from its screen.
	if req.BeforeLaunch != nil {
		if err := req.BeforeLaunch(); err != nil {
			if teardownErr := s.teardownLaunch(ctx, nativeHost, project, wt.Path, scratch, result.Meta.ID); teardownErr != nil {
				return result, errors.Join(err, teardownErr)
			}
			return result, err
		}
	}
	packInstruction, recordPack, err := s.writeContextPack(ctx, result.Meta, string(brief), false)
	if err != nil {
		return fail(result, err)
	}
	launch.Instruction = spawnInstruction(req.BriefPath, brief, result.Meta, provision.Install, provision.InstallRefused) + packInstruction
	mode := result.Meta.Mode
	if result.Meta.Parent != "" {
		mode = helper.parent.Mode
	}
	launch.Instruction += namedTestsInstruction(isEveryTestInCI, mode)
	launch.Instruction += cooldownInstruction(cooldown)
	launch.Instruction += sandboxInstruction(result.Meta)
	launch.Instruction += launch.SubagentInstruction
	if selection != nil {
		launch.Instruction += selection.Instruction(req.ID, filepath.Join(taskTmp, "pipeline.json"))
	}
	if isServicesNeeded {
		launch.Instruction += servicesInstruction(result.Meta)
	}
	launch.Instruction += credentialsInstruction(project, preflight.Grant)
	if len(provision.EnvHeld) > 0 {
		launch.Instruction += " The project's checkout holds " + strings.Join(provision.EnvHeld, ", ") + ", which your worktree was not given: a worktree gets an env file only when the project's worktree manifest names it. When your task needs one, say so in a blocked report that names the file and why, and never copy it yourself."
	}
	launch.Instruction += mcpInstruction(provision.MCPHeld)
	launch.Instruction += skillsInstruction(skills)
	if len(provision.Install) > 0 {
		// The card says what the goblin does first until its own first
		// report, which this line comes before.
		if err := state.AppendStatus(s.StateDir, req.ID, "working: installing its dependencies first: "+strings.Join(provision.Install, " && ")); err != nil {
			return fail(result, fmt.Errorf("spawn: record the dependency step: %w", err))
		}
	}
	if nativeHost, err = s.launchNativeHost(req.ID, req.Harness, launch, userEnv, preflight, false); err != nil {
		return fail(result, err)
	}
	// Its release error, if any, is returned with the result once the brief
	// is delivered: the goblin is running either way.
	_ = endTurn()
	nativeHost, err = s.briefNativeHarness(ctx, req.ID, nativeHost, req.Harness, launch, userEnv, preflight)
	if err != nil && !errors.Is(err, fleet.ErrQueuedForToolCall) {
		if host.Running(nativeHost) {
			launchKept = true
			return result, recordLaunchFailure(req.ID, fmt.Errorf("%w; the native terminal is still running and its task and worktree are kept; inspect it with goblins peek %s before recovering it", err, req.ID))
		}
		return fail(result, err)
	}

	result.Output = successOutput(result.Meta) + "\ngoblin: " + goblin.String()
	if err := recordPack(); err != nil {
		result.Output += "\ncontext pack: " + err.Error()
	}
	if req.Delivery != nil {
		result.Output += fmt.Sprintf("\ndelivery: mode=%s posture=%s surface=%s risk=%s reason=%s", req.Delivery.Mode, req.Delivery.Posture, req.Delivery.Surface, req.Delivery.Risk, req.Delivery.Reason)
	}
	if notice := containedNotice(nativeHost); notice != "" {
		result.Output += "\n" + notice
	}
	if hooksNotice != "" {
		result.Output += "\n" + hooksNotice
	}
	if len(provision.Install) > 0 {
		result.Output += "\ndependencies: the goblin installs them as its first step, in its own terminal: " + strings.Join(provision.Install, " && ")
	}
	if provision.InstallRefused != "" {
		result.Output += "\n" + installRefusedLine(project, provision.Install, provision.InstallRefused)
	}
	if len(uvLocks) > 0 {
		result.Output += "\n" + uvLockCooldownLine(uvLocks)
	}
	if isServicesNeeded {
		result.Output += "\nservices: the goblin holds " + auth.ProjectName(project) + "'s local services for its full-stack check with goblins services up, and releases them with goblins services down"
	}
	if len(provision.EnvHeld) > 0 {
		result.Output += "\n" + envHeldLine(project, provision.EnvHeld)
	}
	if len(provision.MCPDropped) > 0 {
		result.Output += "\nmcp: withheld OAuth-only servers from the goblin: " + strings.Join(provision.MCPDropped, ", ") + " (declare a token-authenticated form in the project .mcp.json to reach goblins)"
	}
	if len(provision.MCPTokenUnset) > 0 {
		result.Output += "\nmcp: withheld servers whose token variable is not set for the goblin: " + strings.Join(provision.MCPTokenUnset, ", ") + " (declare the variable as a project credential to reach goblins)"
	}
	if len(provision.MCPHeld) > 0 {
		result.Output += "\n" + mcpHeldLine(req.ID, provision.MCPHeld)
	}
	for _, line := range connectors.lines(req.ID) {
		result.Output += "\n" + line
	}
	if provision.MCPWorktreeOccupied {
		result.Output += "\nmcp: the worktree already held a .mcp.json this spawn did not write, so it was left alone; a harness that reads its working directory sees that file, not the filtered configuration"
	}
	if provision.MCPProjectTracked && len(provision.MCPDropped)+len(provision.MCPTokenUnset)+len(provision.MCPHeld) > 0 {
		// Only worth saying when something was actually withheld: if nothing
		// was dropped, a working-directory-reading harness sees exactly the
		// servers the filtered config would have given it.
		result.Output += "\nmcp: the project tracks .mcp.json, so the worktree keeps that file exactly as committed; a harness that reads its working directory sees every server declared there, including the ones the filtered config withholds"
	}
	if preflight.Warning != "" {
		result.Output += "\n" + preflight.Warning
	}
	if line := auth.WithheldLine(req.ID, project, preflight); line != "" {
		result.Output += "\n" + line
	}
	if preflight.Refusal != "" {
		// Reached only under --yolo: the Overlord's override is recorded in
		// the output rather than silently swallowing what it overrode.
		result.Output += "\nauth: dispatched with --yolo over " + oneLine(preflight.Refusal)
	}
	return result, nil
}

// envHeldLine says, by file name only, which env files the checkout holds
// that the worktree was not given, and the one line of the project's worktree
// manifest that shares them.
func envHeldLine(project string, held []string) string {
	return "env: the checkout holds " + strings.Join(held, ", ") + ", which this worktree was not given. A worktree gets an env file only when " +
		worktree.ManifestPath("data", project) + " names it: \"link\": [\"" + strings.Join(held, "\", \"") + "\"]"
}

// installRefusedLine says why the goblin was given no install step, or none
// for what has no lock beside the one it was given, and the installs a
// manifest may name instead.
func installRefusedLine(project string, install []string, refused string) string {
	left := "none installed"
	if len(install) > 0 {
		left = "the rest not installed"
	}
	return "dependencies: " + left + ", since " + refused + ". Lock the project and name its locked install in " + worktree.ManifestPath("data", project) +
		": npm ci, pnpm install --frozen-lockfile, yarn install --frozen-lockfile, uv sync --locked, or uv venv then uv pip sync --require-hashes for requirements compiled with --generate-hashes"
}

// uvLockCooldownLine says that uv in the worktree takes no cutoff from the
// terminal, and where the project sets its own.
func uvLockCooldownLine(uvLocks []string) string {
	return "cooldown: uv takes no cutoff from the goblin's terminal, since the worktree tracks " + strings.Join(uvLocks, ", ") +
		" and uv sets aside a lock that does not record its terminal's cutoff; the project sets its own with [tool.uv] exclude-newer = \"" + strconv.Itoa(worktree.CooldownDays) + " days\" in pyproject.toml"
}

// cooldownInstruction tells a goblin which variables hold its package
// managers to releases at least worktree.CooldownDays old, and that a newer
// release is the CEO's call.
func cooldownInstruction(cooldown map[string]string) string {
	return " Your terminal's " + strings.Join(slices.Sorted(maps.Keys(cooldown)), ", ") + " hold its package managers to releases uploaded at least " + strconv.Itoa(worktree.CooldownDays) + " days ago, so a hijacked release is found and pulled before it reaches you." +
		" Never unset or override them: when your task needs a newer release, say so in a blocked report."
}

// codexMCPServers names the operator's Codex MCP servers a Codex goblin turns
// off, and refuses one it cannot turn off; any other harness has none to turn
// off.
func codexMCPServers(kind harness.Kind) ([]string, error) {
	if kind != harness.Codex {
		return nil, nil
	}
	servers, err := harness.CodexMCPServers()
	if err != nil {
		return nil, err
	}
	return servers, harness.CheckCodexMCPServers(servers)
}

// reservedLaunchEnv names the environment the launch contract owns. It is
// explicit rather than read off the launch map at merge time because the
// contract is written in stages: the adapter stamps GOTMPDIR and GOBLINS_ROLE at
// build, nativeHostEnvironment adds GOBLINS_HOME and GOBLINS_STATE_OVERRIDE when it
// builds the host's environment, and a manifest or credential merged in
// between must not be able to claim a name the launch has not written yet.
//
// The cache root belongs to the contract for the same reason: the task's Go
// temporary directory is derived from os.UserCacheDir, which reads
// LOCALAPPDATA on Windows, XDG_CACHE_HOME on Linux and HOME whenever that is
// unset, and HOME alone on darwin. All three are reserved because a manifest
// that redirected any of them would leave any goblins command run from that terminal
// computing a different directory than the process that created it.
var reservedLaunchEnv = []string{"GOTMPDIR", "TEMP", "TMP", "TMPDIR", "GOBLINS_HOME", "GOBLINS_STATE_OVERRIDE", "LOCALAPPDATA", "XDG_CACHE_HOME", "HOME", harness.RoleVariable}

// reservedLaunchName reports whether name belongs to the launch contract:
// one of the names the contract owns, or one the adapter already set on the
// launch. The comparison is case-insensitive because Windows compares
// environment names without case, so gotmpdir and GOTMPDIR are the same
// variable and a differently cased name is a collision, not a sibling.
func reservedLaunchName(env map[string]string, name string) bool {
	for _, reserved := range reservedLaunchEnv {
		if strings.EqualFold(name, reserved) {
			return true
		}
	}
	for existing := range env {
		if strings.EqualFold(name, existing) {
			return true
		}
	}
	return false
}

// mergeProvisionEnv folds provisioning's environment redirects into the
// launch. The harness environment is the launch contract, so a redirect that
// collides with a reserved name loses rather than redirecting it.
func mergeProvisionEnv(env map[string]string, redirects map[string]string) {
	for name, value := range redirects {
		if reservedLaunchName(env, name) {
			continue
		}
		env[name] = value
	}
}

// preflightCredentials resolves the credentials of the services need names
// once, before the terminal and worktree exist, so both the refusal decision
// and the injected environment come from the same probe run rather than two.
// It is the one way a spawn, a resume and a switch come by a terminal's
// credentials.
func (s Service) preflightCredentials(ctx context.Context, project string, need auth.Need) (auth.Result, error) {
	if s.Auth == nil {
		return auth.Result{}, nil
	}
	result, err := s.Auth.Preflight(ctx, project, need)
	if err != nil {
		return auth.Result{}, fmt.Errorf("spawn: project auth preflight: %w", err)
	}
	return result, nil
}

// oneLine flattens a multi-line refusal for the single-line spawn output.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func (s Service) project(req Request) (string, error) {
	project := req.Project
	if project == "" {
		project = s.Project
	}
	if project == "" {
		return "", errors.New("spawn: project is required")
	}
	info, err := os.Stat(project)
	if err != nil {
		return "", fmt.Errorf("spawn: project %q: %w", project, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("spawn: project %q is not a directory", project)
	}
	canonical, err := fsx.Canonical(project)
	if err != nil {
		return "", fmt.Errorf("spawn: canonicalize project %q: %w", project, err)
	}
	return canonical, nil
}

func validateRequest(req Request) error {
	switch req.Kind {
	case "ship":
		if !validMode(req.Mode) {
			return fmt.Errorf("spawn: ship task requires mode no-mistakes, direct-PR, or local-only")
		}
	case "scout":
		if req.Mode != "" || req.Yolo {
			return errors.New("spawn: scout task must not include mode or yolo")
		}
	default:
		return fmt.Errorf("spawn: unsupported task kind %q", req.Kind)
	}
	return nil
}

// validateHelperRequest refuses a helper that could push or open a pull
// request: its parent does both, so a helper is a ship task in local-only
// mode.
func validateHelperRequest(req Request) error {
	if req.Parent == "" {
		return nil
	}
	if err := state.ValidTaskID(req.Parent); err != nil {
		return fmt.Errorf("spawn: parent: %w", err)
	}
	if req.Kind != "ship" || req.Mode != "local-only" {
		return errors.New("spawn: a helper is a ship task in local-only mode: its parent pushes and opens the pull request")
	}
	return nil
}

func requireBrief(req Request) error {
	if req.BriefPath == "" {
		return errors.New("spawn: brief path is required")
	}
	absolute, err := filepath.Abs(req.BriefPath)
	if err != nil {
		return fmt.Errorf("spawn: resolve brief path: %w", err)
	}
	if !filepath.IsAbs(req.BriefPath) {
		return errors.New("spawn: brief path must be absolute")
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return fmt.Errorf("spawn: brief %q: %w", absolute, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("spawn: brief %q is not a regular file", absolute)
	}
	return nil
}

func validateDeliveryContract(req Request, data []byte) error {
	if req.Kind != "ship" {
		return nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		mode, found := strings.CutPrefix(line, "Delivery contract: mode=")
		if !found {
			continue
		}
		fields := strings.Fields(mode)
		if len(fields) == 0 {
			return fmt.Errorf("spawn: brief delivery contract for %s has an empty mode", req.ID)
		}
		mode = fields[0]
		if mode != req.Mode {
			return fmt.Errorf("spawn: delivery mismatch for %s: brief says mode=%s, request says mode=%s", req.ID, mode, req.Mode)
		}
		return nil
	}
	return nil
}

func validateRequestLineValues(req Request) error {
	return validateLineValues(
		"request project", req.Project,
		"request brief", req.BriefPath,
		"request kind", req.Kind,
		"request mode", req.Mode,
		"request harness", string(req.Harness),
		"request model", req.Model,
		"request effort", req.Effort,
		"request title", req.Title,
		"request route lane", req.RouteLane,
		"request route reason", req.RouteReason,
		"request account", req.Account,
		"request implement lane", req.Implement.Name,
		"request implement model", req.Implement.Model,
		"request implement effort", req.Implement.Effort,
		"request review lane", req.Review.Name,
		"request review model", req.Review.Model,
		"request review effort", req.Review.Effort,
		"request verify lane", req.Verify.Name,
		"request verify model", req.Verify.Model,
		"request verify effort", req.Verify.Effort,
		"request fix lane", req.Fix.Name,
		"request fix model", req.Fix.Model,
		"request fix effort", req.Fix.Effort,
	)
}

func validateLineValues(values ...string) error {
	for index := 0; index < len(values); index += 2 {
		name, value := values[index], values[index+1]
		for _, char := range value {
			if unicode.IsControl(char) {
				return fmt.Errorf("spawn: %s contains control character %U", name, char)
			}
		}
	}
	return nil
}

func (s Service) worktreeGit() (worktree.Git, error) {
	if s.Worktrees.Git != nil {
		return s.Worktrees.Git, nil
	}
	if s.Worktrees.Commands == nil {
		return nil, errors.New("spawn: worktree Git dependency is required")
	}
	return worktree.RunnerGit{Commands: s.Worktrees.Commands}, nil
}

// partialResult is the task's identity before its harness starts: its
// terminal is the native host named by its id.
func partialResult(req Request, project, taskTmp, worktree, scratch string) Result {
	meta := state.TaskMeta{
		Scratch:        scratch,
		ID:             req.ID,
		Window:         "native",
		EndpointTaskID: req.ID,
		Worktree:       worktree,
		Project:        project,
		Harness:        string(req.Harness),
		Kind:           req.Kind,
		TaskTmp:        taskTmp,
		Brief:          req.BriefPath,
		Model:          valueOrDefault(req.Model),
		Effort:         valueOrDefault(req.Effort),
		Backend:        "native",
		Title:          req.Title,
		Parent:         req.Parent,
		RouteLane:      req.RouteLane,
		RouteReason:    req.RouteReason,
		Account:        req.Account,
	}
	meta.ImplementLane, meta.ImplementModel, meta.ImplementEffort = req.Implement.Name, req.Implement.Model, req.Implement.Effort
	meta.ReviewLane, meta.ReviewModel, meta.ReviewEffort = req.Review.Name, req.Review.Model, req.Review.Effort
	meta.VerifyLane, meta.VerifyModel, meta.VerifyEffort = req.Verify.Name, req.Verify.Model, req.Verify.Effort
	meta.FixLane, meta.FixModel, meta.FixEffort = req.Fix.Name, req.Fix.Model, req.Fix.Effort
	if req.Kind == "ship" {
		meta.Mode = req.Mode
		meta.Yolo = yoloString(req.Yolo)
	}
	return Result{Meta: meta}
}

// teardownLaunch closes the task's terminal, returns the worktree, removes the
// task's scratch folder and its task temporary directory, and retires the
// task metadata. It is the clean-failure path: every step after the close is
// attempted and their failures joined, so one stuck teardown step never leaves
// the rest undone. It closes only nativeHost, the host its spawn launched, and
// a terminal that does not close stops the teardown: the task stays
// addressable, and nothing is removed from under a harness that may still run.
func (s Service) teardownLaunch(ctx context.Context, nativeHost host.Record, project, worktree, scratch, id string) error {
	if err := host.Close(s.StateDir, nativeHost, nativeCloseWait); err != nil {
		return fmt.Errorf("spawn: close native terminal: %w; its worktree, temporary directories and task record are left in place", err)
	}
	var errs error
	if err := s.Worktrees.Return(ctx, project, worktree); err != nil {
		errs = errors.Join(errs, fmt.Errorf("spawn: return task worktree: %w", err))
	}
	// Removing the scratch folder belongs to this teardown rather than to a
	// later cleanup: cleanup reads <id>.meta to find a task at all, so once
	// the metadata is retired only the janitor's sweep of folders no task
	// owns would find it. A folder that is a running Git Bash's /tmp stays,
	// for that sweep to remove once it is not; see home.RemoveScratch.
	if heldBy, err := home.RemoveScratch(ctx, scratch, liveTemps); err != nil {
		errs = errors.Join(errs, fmt.Errorf("spawn: remove the task's scratch folder %s: %w", scratch, err))
	} else if heldBy != "" {
		errs = errors.Join(errs, fmt.Errorf("spawn: the task's scratch folder %s was left in place: the Git Bash in %s has it as /tmp for every shell of this user, and the janitor removes it once none does", scratch, heldBy))
	}
	// The task temporary directory goes for the same reason as the Go one, and
	// with the same urgency: cleanup finds a task through <id>.meta, so once
	// the metadata is retired nothing can remove this directory again. Left
	// behind, it refuses the retry of the very spawn that just failed with
	// "conflicts case-insensitively with retained task temporary directory".
	// It also holds the rendered credential script, so removing it here is the
	// credential scrub for a launch that never became a task.
	if err := fsx.RemoveAll(filepath.Join(s.StateDir, "tasktmp", id)); err != nil {
		errs = errors.Join(errs, fmt.Errorf("spawn: remove task temporary directory: %w", err))
	}
	if err := os.Remove(filepath.Join(s.StateDir, id+".meta")); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = errors.Join(errs, fmt.Errorf("spawn: retire task metadata: %w", err))
	}
	return errs
}

// liveTemps reads which folders running msys runtimes have as /tmp.
var liveTemps = home.LiveTemps

// createScratch makes a task's scratch folder and, beside it, the folder
// every goblin shares, which the task's TMP names: Git Bash mounts whatever
// TMP its first shell has as /tmp, whether or not the folder is there.
func createScratch(scratch string) error {
	return errors.Join(os.MkdirAll(scratch, 0o755), os.MkdirAll(home.SharedTempBeside(scratch), 0o755))
}

// scratch is the task's scratch folder under the home, refused before anything
// is built when the home names none.
func (s Service) scratch(id string) (string, error) {
	if strings.TrimSpace(s.ScratchRoot) == "" || !filepath.IsAbs(s.ScratchRoot) {
		return "", fmt.Errorf("spawn: the home's scratch folder %q is not an absolute path", s.ScratchRoot)
	}
	return filepath.Join(s.ScratchRoot, id), nil
}

// ensureProjectSeeded makes an unborn or empty primary project workable before
// the first worktree acquisition, so a freshly created empty GitHub repo is
// seeded with an initial commit instead of having no remote branch to base a
// worktree on.
func (s Service) ensureProjectSeeded(ctx context.Context, project string) error {
	git, err := s.worktreeGit()
	if err != nil {
		return err
	}
	if _, err := git.EnsureSeeded(ctx, project); err != nil {
		return fmt.Errorf("spawn: prepare project for worktree acquisition: %w", err)
	}
	return nil
}

// spawnInstruction is the full first instruction a goblin receives: read the
// brief, install the worktree's dependencies first when install names any,
// then report outcomes through goblins notify so the CEO is woken with the real
// payload rather than a guess from its screen.
func spawnInstruction(briefPath string, brief []byte, meta state.TaskMeta, install []string, refused string) string {
	return harness.BriefInstruction(briefPath) + deliveryInstruction(meta, brief) + dependencyInstruction(meta.Worktree, install, refused) + heavyRunInstruction() + processInstruction() + notifyInstruction(meta)
}

// deliveryInstruction names the frozen delivery mode of a task and the one
// validation owner that mode gives it, over whatever its brief says, and
// keeps its ask-user decisions the CEO's. Only a no-mistakes task has a gate
// run, so only its instruction names goblins pipeline respond, which refuses
// every other mode (issue 1952). Its checks fit the type of its change, which
// the goblin reads from the change itself, as Infinitary's runbooks leave
// that judgment to the worker (#3259). A scout, which goblins spawn records
// as a local-only ship task, is known by its brief's kind line: its report is
// its deliverable and it changes no code, so it is given no checks to run.
// Work the Overlord marks careful, delivered direct-PR with no gate run,
// runs its one review and one reread on another provider with goblins
// careful (#3269).
func deliveryInstruction(meta state.TaskMeta, brief []byte) string {
	if meta.DeliveryHash == "" {
		return ""
	}
	checks := fleet.BriefVerification(meta.ID, meta.Mode) + " Fit your checks to your change. A fix starts from a test that reproduces its bug, seen failing before the fix and passing after it. A change to a view a person sees runs only the browser tests that show that view, never the whole browser suite, since this machine's memory is short, and keeps a picture of each such view from before your first edit and after your last, taken by those tests, for your pull request or, when you open none, your report. A change of documentation alone needs no new test: the checks above are all it runs."
	if fleet.IsCareful(brief) && meta.Mode == "direct-PR" {
		checks += " Your brief marks this task careful. Before its pull request, commit your whole change, audit your diff with your harness's code-review skill and fix what it finds, then run goblins careful " + meta.ID + " once: a worker on another provider reviews your branch's whole change read-only and prints what it finds. Fix what it finds, then run goblins careful " + meta.ID + " --reread once, which rereads only what changed since. A branch gets one of each, so start the review when your change is whole, and when either fails report it with goblins notify --blocked rather than run it again."
	}
	if fleet.BriefDelivery(brief)["kind"] == "scout" {
		checks = "A scout's report is its deliverable: it changes no code, so it runs no tests."
	}
	askUser := " The implementation worker never decides an ask-user question of its own: report it to the CEO and follow the returned decision."
	if meta.Mode == "no-mistakes" {
		askUser = " Until its run's review repair cycles are spent, the implementation worker never decides its own ask-user finding, except to accept one that is no defect from the review's second round as above: report it to the CEO and apply the returned decision through goblins pipeline respond."
	}
	return " Your delivery mode is " + meta.Mode + ", frozen at " + filepath.Join(meta.TaskTmp, "delivery.json") + " before validation: it supersedes the brief's mode line and Verification section. " + checks + " Follow only this path and its required checks, and add no manual review gate." + askUser
}

// heavyRunInstruction tells a goblin that one heavy run goes at a time on the
// machine: how a whole suite or any other heavy local run stands in the line
// goblins gate turn keeps, what the wait looks like, how to start it in the
// background with goblins gate turn --detach rather than a process start of its
// own, which on 2026-10-14 left blank windows on the Overlord's desktop, and
// which runs still need the CEO's word because no turn covers them. Runs that tested at once took
// three times as long and failed on their time limits with no assertion
// failing, which a goblin then read as a real failure.
func heavyRunInstruction() string {
	exe, err := os.Executable()
	if err != nil {
		exe = "goblins"
	}
	return " One heavy run goes at a time on this machine. Start a whole test suite, a full build, a browser suite or any other heavy local run as " + exe + " gate turn -- <command>: it waits while another such run holds the turn or free memory is under 4 GiB, with no time limit of its own, says on standard error which run it waits for, then runs your command and exits with its code (125 means it took no turn and ran nothing)." +
		" Its wait has no time limit, so start it in the background as " + exe + " gate turn --detach <log-file> -- <command>: it starts the run hidden and detached, writes its pid to <log-file>.pid, appends its output to <log-file> with a last line that says how it ended, and tells you when it ends." +
		" Start a heavy run that way, never with a process start of your own, such as Win32_Process Create, Start-Process or start, which opens a window on the Overlord's desktop. A test you run by name needs no turn." +
		" A WSL or Docker run, and a load or stress run, still need the CEO's word first, since no turn covers them." +
		" Before you wait on or retry the gate daemon, the heavy-run line or the Docker engine, read their state with " + exe + " shared, the same under every harness: it only reads what the supervisor checks each minute, says busy, never stopped, for a live daemon that missed a reply, and says whether to go, wait or ask. When it says wait, report it with --waiting-on gate-daemon, memory or docker and do not poll: you are told once when it is usable. Never start, stop or restart a shared service."
}

// processInstruction tells a goblin that what it starts is its own to end:
// in tests browsers run headless and programs hidden unless a picture needs
// a window, every start is tracked by its pid and ended by that pid, and no
// retry or poll runs without a cap. The Overlord on 2026-10-11 asked that
// what goblins open to run or check tests finishes and is cleaned up, and
// that nothing is forgotten or runs in loops, which the supervisor's start
// watch tells the CEO of.
func processInstruction() string {
	return " Every process you start is yours to end. In tests run browsers headless and programs with their windows hidden, unless a picture needs a window." +
		" Note the pid of each process you start in the background and end it by that pid, never by its name, once you no longer need it and before you report done." +
		" Give every retry and every polling loop a cap." +
		" The supervisor tells the CEO of a window you show on the Overlord's screen, a command you start again and again, and anything you leave running."
}

// dependencyInstruction tells a goblin to install its worktree's dependencies
// as its first step, with the commands provisioning named, and nothing when
// it named none. The spawn leaves the install to the goblin so it holds up no
// other start; the goblin's tool may cut a long command short, so it is told
// how long one can take here.
//
// When provisioning refused to install what has no lock, the goblin is told
// why, and that installing it by resolving versions itself is what the
// refusal stops.
func dependencyInstruction(worktree string, install []string, refused string) string {
	instruction := ""
	if len(install) > 0 {
		commands := make([]string, len(install))
		for index, command := range install {
			commands[index] = "\"" + command + "\""
		}
		instruction = " Your worktree's dependencies are not installed yet: before you build or test anything, run " + strings.Join(commands, ", then ") + " in " + worktree + ", stopping at the first that fails." +
			" On this machine an install can take many minutes, so run it where your tool's time limit cannot cut it short, such as in the background, and wait for it to end." +
			" Install only into this worktree, never another's."
	}
	if refused != "" {
		instruction += " The spawn gave you no step that installs what has no lock: " + refused + "." +
			" Never install it by resolving versions at a package index yourself: when your task needs it, say so in a blocked report that names the lock the project lacks."
	}
	return instruction
}

// briefNeedsServices reports whether the brief's Delivery section says the
// task needs its project's local services (services: needed), and refuses
// one that says so for a project that declares none, or a services line
// spawn does not know.
func (s Service) briefNeedsServices(data []byte, project string) (bool, error) {
	isNeeded, section := false, ""
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if heading, found := strings.CutPrefix(line, "## "); found {
			section = strings.TrimSpace(heading)
			continue
		}
		key, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if section != "Delivery" || !found || strings.TrimSpace(key) != "services" {
			continue
		}
		if strings.TrimSpace(value) != "needed" {
			return false, fmt.Errorf("spawn: the brief's Delivery line %q is not one spawn knows: write services: needed, or leave the line out", strings.TrimSpace(line))
		}
		isNeeded = true
	}
	if !isNeeded {
		return false, nil
	}
	_, err := services.LoadManifest(s.Worktrees.DataDir, project)
	if errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("spawn: the brief needs %s's local services, but the project declares none: write %s", auth.ProjectName(project), services.ManifestPath(s.Worktrees.DataDir, project))
	}
	if err != nil {
		return false, fmt.Errorf("spawn: the brief needs %s's local services: %w", auth.ProjectName(project), err)
	}
	return true, nil
}

// isEveryTestInCI reports whether the record of the project checkout says
// its CI runs every test. A project with no record says nothing of it, and
// one whose record cannot be read refuses the spawn or the switch, as
// routing refuses it.
func (s Service) isEveryTestInCI(checkout string) (bool, error) {
	manifest, path, err := project.LoadForCheckout(s.Worktrees.DataDir, checkout)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("spawn: read %s: %w", path, err)
	}
	return manifest.Verification.IsEveryTestInCI, nil
}

// namedTestsInstruction tells a no-mistakes goblin of a project whose CI runs
// every test that a whole suite of its own repeats CI and only holds the
// machine's one heavy line, so it runs the named tests of its change and
// leaves the rest to CI (#3066). A direct-PR worker runs the tests its
// change touches by name already, and a local-only one has no CI. mode is the
// goblin's own, or for a helper its parent's, whose pull request takes the
// helper's work to CI.
func namedTestsInstruction(isEveryTestInCI bool, mode string) string {
	if !isEveryTestInCI || mode != "no-mistakes" {
		return ""
	}
	return " This project's CI runs every test, its browser suite too, on each pull request. Run the named tests of your change, which need no turn, and never goblins gate test, a whole package tree or the browser suite by hand: CI runs them, and your pipeline's Test step runs the baseline."
}

// servicesInstruction tells a goblin whose brief needs its project's local
// services the one command that holds them and the one that releases them.
func servicesInstruction(meta state.TaskMeta) string {
	exe, err := os.Executable()
	if err != nil {
		exe = "goblins"
	}
	return " Your brief needs " + auth.ProjectName(meta.Project) + "'s local services for its full-stack check." +
		" Before that check run " + exe + " services up " + meta.Project + " --task " + meta.ID + ", which starts them, or shares them with the tasks already holding them, and waits while memory is short, saying why." +
		" Once the check is done run " + exe + " services down " + meta.Project + " --task " + meta.ID + ", and your cleanup releases them if you have not."
}

// skillsInstruction names the skills the brief gives its goblin to load
// before it starts, so it loads those rather than every skill whose
// description seems to fit, several of which repeat each other or the
// repository's own rules (#3067), and nothing when the brief names none.
func skillsInstruction(skills []string) string {
	if len(skills) == 0 {
		return ""
	}
	return " Your brief names the skills this task loads: " + strings.Join(skills, ", ") + ". Load each of them before you start, and no other skill that repeats one of them or the repository's own rules."
}

// notifyInstruction tells a goblin how to report its outcome through goblins
// notify, so the CEO is woken with the actual payload instead of the watcher
// guessing from its screen. A helper reports to its parent instead, and a
// ship goblin is told it may ask for a helper. A local-only goblin opens no
// pull request, so it reports done with its report instead of one.
func notifyInstruction(meta state.TaskMeta) string {
	exe, err := os.Executable()
	if err != nil {
		exe = "goblins"
	}
	if meta.Parent != "" {
		return helperInstruction(exe, meta)
	}
	id := meta.ID
	offer, ticket := "", ""
	if meta.Kind == "ship" {
		offer = helperOffer(exe, id, meta.Mode)
		// The supervisor opens the task's ticket after it starts and names it
		// in the task's tasktmp folder.
		if meta.TaskTmp != "" {
			ticket = " Before you open a pull request, read " + filepath.Join(meta.TaskTmp, "ticket.md") + ": when it exists, the task has a GitHub issue that teammates follow, and each pull request's body says Part of #N with the issue number it names."
		}
		// A gate opens its own pull request at the head its review, tests
		// and lint passed, and waits on its CI; a direct-PR goblin opens
		// its own, and each push to a ready one is a hosted run.
		// A push while a ready pull request's CI runs cancels that run after
		// it billed its minutes: on one private repository in one week of
		// October 2026, 18 runs ended so, a push 1 to 14 minutes after the
		// last.
		// The Command Center's shipped card tells him in one line per pull
		// request what changed for the people who use the project.
		ticket += " Each pull request's body has a \"## For you\" heading with one plain-English line under it saying what changes for the people who use the project, which the Command Center's shipped card shows, and a change only to tests, docs or tooling says so."
		switch meta.Mode {
		case "direct-PR":
			ticket += " Open each pull request ready, with gh pr create and no --draft, once its head is the one you mean to merge and its local checks pass: that starts its CI, and you report it done once that run is green. Open it as a draft, with gh pr create --draft, only while fix rounds are still coming, and mark it ready with gh pr ready <url> once, on the head you mean to merge, only after the draft state check on its head has finished, or the whole workflow runs twice on that head. After that push only to finish its change or fix a failing check, every fix for that run in one push and only once that CI has ended, since a push while it runs cancels it after it billed its minutes. Rerun a check that failed by chance with gh run rerun <run-id> --failed, that job alone, and name the flake's issue in the pull request."
		case "no-mistakes":
			ticket += " Your gate opens your pull request ready, so every push to it runs CI again: push a later round, your own commits included, once, whole, and only once the pull request's CI has ended, since a push while it runs cancels it after it billed its minutes."
		}
	}
	completion := "on completion with a PR run: " + exe + " notify " + id + " --done --pr <url>."
	if meta.Mode == "local-only" {
		completion = "you open no pull request, so on completion write your report to a file and run: " + exe + " notify " + id + " --done --report <file>, which the home keeps as data/" + id + "/report.md, where cleanup reads it as your delivery."
	}
	return " Report outcomes to the CEO: " + completion + " A done report may carry up to three lessons that the next goblin in this repository should know: add each as --lesson \"<one plain line>\" followed by --cites \"<the stamp of a status line of yours it stands on, or words that line holds>\" for every line it rests on; the CEO accepts or rejects each. When your own answered question ruled the task finished with no pull request, such as an issue that closes as no defect, a duplicate or already fixed, close the issue and run: " + exe + " notify " + id + " --done --closed <issue-url> --decision <sequence>, with the sequence its --blocked notify printed; that needs a question with choices, so never close one on your own word. When blocked on a decision run: " + exe + " notify " + id + " --blocked \"<question>\"; the CEO reads it as body text, so lead with one short sentence that is the actual question, put the details on lines of their own that start with \"- \" (a real line break, such as `n in PowerShell), and mark with **two asterisks** only the verdict or the blocking item, never the whole question; those lines say in plain words what you recommend and why and what each choice does, and run IDs, finding codes, paths and other evidence go after a line that reads only Details:, which the board folds away; when the question has a fixed set of choices, name them after one literal options: marker separated by |, as in \"<question> options: Fix it next (Recommended) | Keep 300 s\", ending the choice you recommend with (Recommended); each choice is the answer itself as a short phrase, never a bare letter or number like a, b or 2, which notify refuses, and details stay in the \"- \" lines. goblins drain renders those as the decision's options; the CEO answers it, and his answer arrives here as a message. Never wait on the CEO for a choice you can undo: take the better option, say which with --working, and keep going; a choice you cannot undo or make yourself is a question for --blocked, never one asked in your reply. On failure run: " + exe + " notify " + id + " --failed \"<reason>\". To say you are back at work or what you are doing run: " + exe + " notify " + id + " --working \"<what>\"; when you wait on another task, a gate run, CI, a deploy or the Overlord personally (his sign-in, his click, his page) instead of asking a question run: " + exe + " notify " + id + " --waiting-on <task-id|run-id|overlord|ci|deploy|memory|gate-daemon|docker> \"<why>\"; a wait on the Overlord becomes a card in his Command Center only with what he acts on, --lavish <html-file>, --run <command.ps1> or --link <https-url>, and one with none reaches the CEO alone; a choice the CEO can make, such as whether to start something now or later, is a question, not a wait on the Overlord: ask it with --blocked and options." +
		" When the Overlord must answer on a Scrawl page (his review page; call it Scrawl when you name it to him), open it with lavish-axi <html-file> --no-open, then run: " + exe + " notify " + id + " --waiting-on overlord \"<why>\" --lavish <html-file>, and never run lavish-axi poll yourself: the supervisor polls the page, and his answer reaches you through the CEO." +
		" Write the page by the lavish skill: brief, with a figure drawn from the code for architecture or a flow, and any pick declared in a <script type=\"application/json\" data-lavish-choices> block of short answers, which draws a radio list; his pick reaches you as the option's exact text, and a page without it shows him no choices." +
		" When your browser or computer-use work reaches a step only the Overlord can take, such as creating an account, signing in, a CAPTCHA, accepting terms, an identity check or a token to copy, never take it yourself, and never send it as a chat message or a Scrawl walkthrough: send him one Command Center card and wait on it, with the wait run in the background so you go on the moment the card closes: " + exe + " auth request --project <project> --task " + id + " --why \"<what the step is for>\" --link <the exact https page> [--step \"<a click he makes>\"]... [--plain NAME --label NAME=\"<a few words>\"]... [SECRET_NAME]... --wait." +
		" Ask only for what he must enter: a secret named by itself goes straight to the vault and never to you, and each --plain value comes back to you as NAME=value. A card that asks for nothing gets his Done. When the step must happen in your own browser session, such as a sign-in it keeps, add --window: it gives the card Take control, which opens the link in your own browser on the board's screen; he takes the step there and hands it back with a few words, which your wait prints; while he drives, your browser commands are refused, so wait for the card to close." +
		" When you see the step done yourself, close the card with " + exe + " auth request --done <card> --task " + id + ", take back one you no longer need with " + exe + " auth request --withdraw <card> --task " + id + " --reason \"<why>\", and wait on it again with --wait-on <card>. Exit 3 means he skipped it: go on without it, and exit 4 means he answered in his own words instead, which it prints: act on them as his word." +
		" When the Overlord must run a command himself, never paste it into your words: write it to a .ps1 file and run: " + exe + " notify " + id + " --waiting-on overlord \"<why>\" --run <command.ps1>; his card shows the exact command and runs it with one click in a terminal on his card, where he types into it, and you are told how it ended." +
		" For a successful browser walkthrough or a Scrawl presentation that needs no answer, use lavish-axi --no-open and report its safe URL with goblins present --id <stable-id> --task " + id + " --generation <GOBLINS_SPAWN_GEN> --kind browser|review --url <safe-url>. Refresh only while live and report --state ended when finished. A viewing choice never pauses your work. See docs/native-board.md; do not publish secrets, query parameters or browser history." +
		" Browsers are for people: what goes straight to an agent needs none, so read a page, a picture or text as a file. Use your browser or computer automation only for an end-to-end live test of a UI the Overlord can oversee, a sign-in or credential step that needs a person, or automating a person's procedure." +
		" Never open a Scrawl page you wrote in your own browser to read or check it: run " + exe + " page check <html-file>, which draws it in a hidden Chrome at a desktop and a phone width, saves a picture of it at each for you to read, lists the layout issues the Overlord would see and closes." + offer + ticket
}

func (s Service) releaseTaskLock(dir, name string) error {
	if s.ReleaseLock != nil {
		return s.ReleaseLock(dir, name)
	}
	return lock.ReleaseExclusiveNamed(dir, name)
}

// rejectTaskIDAlias prevents Windows task-state collisions before a spawn can
// create any terminal or worktree resources. Task IDs remain case-preserving in
// metadata, but their retained state artifact paths are not case-distinct on
// Windows.
func rejectTaskIDAlias(stateDir, id string) error {
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return fmt.Errorf("spawn: list task state artifacts: %w", err)
	}
	live := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".meta") {
			live[strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))] = true
		}
	}
	for _, entry := range entries {
		extension := filepath.Ext(entry.Name())
		if entry.IsDir() || (!strings.EqualFold(extension, ".meta") && !strings.EqualFold(extension, ".status")) {
			continue
		}
		existingID := strings.TrimSuffix(entry.Name(), extension)
		// A status log whose task has no metadata is the history of a task
		// that finished and was cleaned up. It is kept for the record, not as
		// a claim on the id: refusing the id for it is what forced a cleaned-up
		// task to be respawned under an invented suffix.
		if strings.EqualFold(extension, ".status") && !live[existingID] {
			continue
		}
		if taskIDsAlias(stateDir, id, existingID) {
			return fmt.Errorf("spawn: task ID %q conflicts case-insensitively with retained task state for %q", id, existingID)
		}
	}

	taskTmp := filepath.Join(stateDir, "tasktmp")
	entries, err = os.ReadDir(taskTmp)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("spawn: list task temporary directories: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() && taskIDsAlias(taskTmp, id, entry.Name()) {
			return fmt.Errorf("spawn: task ID %q conflicts case-insensitively with retained task temporary directory %q", id, entry.Name())
		}
	}
	return nil
}

// taskIDsAlias reports whether id and existingID, a name in dir, name one
// file there: without regard to case where dir's file system ignores case, as
// Windows does.
func taskIDsAlias(dir, id, existingID string) bool {
	return state.ValidTaskID(existingID) == nil && fsx.EqualPath(filepath.Join(dir, existingID), filepath.Join(dir, id))
}

func (s Service) sleep(ctx context.Context, duration time.Duration) error {
	if s.Sleep != nil {
		return s.Sleep(ctx, duration)
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func validMode(mode string) bool {
	switch mode {
	case "no-mistakes", "direct-PR", "local-only":
		return true
	default:
		return false
	}
}

func valueOrDefault(value string) string {
	if value == "" {
		return "default"
	}
	return value
}

func yoloString(value bool) string {
	if value {
		return "on"
	}
	return "off"
}

func successOutput(meta state.TaskMeta) string {
	if meta.Kind == "ship" {
		return fmt.Sprintf("spawned %s harness=%s kind=%s mode=%s yolo=%s window=%s worktree=%s", meta.ID, meta.Harness, meta.Kind, meta.Mode, meta.Yolo, meta.Window, meta.Worktree)
	}
	return fmt.Sprintf("spawned %s harness=%s kind=%s window=%s worktree=%s", meta.ID, meta.Harness, meta.Kind, meta.Window, meta.Worktree)
}

func bounded(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
