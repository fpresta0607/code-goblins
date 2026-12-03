package spawn

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fpresta0607/code-goblins/internal/auth"
	"github.com/fpresta0607/code-goblins/internal/execx"
	"github.com/fpresta0607/code-goblins/internal/fleet"
	"github.com/fpresta0607/code-goblins/internal/fleettree"
	"github.com/fpresta0607/code-goblins/internal/fsx"
	"github.com/fpresta0607/code-goblins/internal/harness"
	"github.com/fpresta0607/code-goblins/internal/host"
	"github.com/fpresta0607/code-goblins/internal/lock"
	"github.com/fpresta0607/code-goblins/internal/routing"
	"github.com/fpresta0607/code-goblins/internal/sandbox"
	"github.com/fpresta0607/code-goblins/internal/state"
	"github.com/fpresta0607/code-goblins/internal/worktree"
)

const (
	stopPoll     = 1500 * time.Millisecond
	stopTries    = 20
	handoffLines = 20
)

// SwitchRequest changes one running goblin's harness, model, or effort in
// place: same task id, same worktree, same terminal id. An empty field keeps
// what the task already has.
type SwitchRequest struct {
	ID      string
	Harness harness.Kind
	Model   string
	Effort  string
	// Account is the Claude account the goblin goes on, one the home's
	// config/fleet.json names; empty keeps the task's own while it stays on
	// Claude.
	Account       string
	ForceDirty    bool
	IsResume      bool
	ResumeSession string
	ResumeHandoff string
	ResumeNote    string
	// Restart starts the task's own harness, model and effort again in
	// place while it runs, as for an update of its harness installed since
	// it started, which a switch to the same values otherwise refuses.
	Restart bool
	// InTerminal, with Restart, starts it again in a terminal even where it
	// would start on stream-json pipes, so a person can take a stream goblin
	// over there (#2374). A restart without it hands the goblin back.
	InTerminal bool
	Generation string
	// BriefPath is the fallback for a task whose metadata predates the brief
	// field.
	BriefPath string
	// Admit, when set, makes the relaunch a start: Resume and the comeback
	// add a running terminal, so they take the home's spawn lock as a spawn
	// does, from the check that the task's terminal is not running to its
	// host's launch, and are admitted on the machine's room under it by
	// Admit. A refusal comes back wrapped in state.ErrNoRoom. A switch only
	// replaces a running harness and sets none.
	Admit func() error
}

// SwitchResult reports what the switch changed.
type SwitchResult struct {
	Meta    state.TaskMeta
	From    string
	Handoff string
	Resumed bool
	// Gone is the conversation the relaunch would have resumed but found no
	// transcript of on disk, so it started from Handoff instead.
	Gone   string
	Output string
}

// Switch stops the goblin's current harness, then starts the requested one in
// a native terminal of the same id, in the same worktree. Nothing is torn
// down: the worktree, the branch, and the task id all survive, so committed
// work and an open PR are untouched by construction.
//
// A same-harness switch resumes its recorded session when one is supplied.
// Otherwise it writes a handoff note
// into the task's temporary directory and instructs the new harness to read it
// before anything else.
func (s Service) Switch(ctx context.Context, req SwitchRequest) (result SwitchResult, err error) {
	if err := state.ValidTaskID(req.ID); err != nil {
		return SwitchResult{}, err
	}
	if err := validateLineValues(
		"switch harness", string(req.Harness),
		"switch model", req.Model,
		"switch effort", req.Effort,
		"switch account", req.Account,
		"resume session", req.ResumeSession,
		"resume handoff", req.ResumeHandoff,
	); err != nil {
		return SwitchResult{}, err
	}
	metadataLock := state.MetadataLockName(req.ID)
	if _, err := lock.AcquireExclusiveNamed(s.StateDir, metadataLock); err != nil {
		// A cleanup holds the task's record lock from before it removes
		// anything to its end, so a relaunch that meets it stops here,
		// before it has read, written or started anything.
		if cleaner, readErr := lock.ReadNamed(s.StateDir, state.CleanupLockName(req.ID)); readErr == nil && cleaner.Alive() {
			return SwitchResult{}, fmt.Errorf("switch: task %s is held by %s, so nothing was changed: %w", req.ID, state.CleanupPurpose(req.ID), err)
		}
		return SwitchResult{}, fmt.Errorf("switch: acquire metadata lock: %w", err)
	}
	defer func() {
		if releaseErr := s.releaseTaskLock(s.StateDir, metadataLock); releaseErr != nil {
			releaseErr = fmt.Errorf("switch: release metadata lock: %w", releaseErr)
			if err == nil {
				err = releaseErr
			} else {
				err = errors.Join(err, releaseErr)
			}
		}
	}()

	meta, err := state.ReadTaskMeta(s.StateDir, req.ID)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: read task metadata: %w", err)
	}
	if req.Generation != "" && req.Generation != meta.SpawnGen {
		return SwitchResult{}, errors.New("switch: task session changed before resume")
	}
	if meta.Backend != "native" {
		return SwitchResult{}, fmt.Errorf("switch: task %s runs in backend %q; only a task in a native terminal can be switched", req.ID, meta.Backend)
	}
	required := map[string]string{"worktree": meta.Worktree, "project": meta.Project, "tasktmp": meta.TaskTmp}
	for name, value := range required {
		if value == "" {
			return SwitchResult{}, fmt.Errorf("switch: task %s metadata is missing %s", req.ID, name)
		}
	}

	target := requestedTarget(meta, req)
	if req.Restart {
		target = switchTarget{Harness: harness.Kind(meta.Harness), Model: meta.Model, Effort: meta.Effort, Account: meta.Account}
	}
	if target == (switchTarget{}) {
		return SwitchResult{}, fmt.Errorf("switch: task %s has no harness to switch", req.ID)
	}

	if target.same(meta) && !req.Restart {
		if nativeTerminalRuns(s.StateDir, meta.ID) {
			if req.IsResume {
				return SwitchResult{Meta: meta, Resumed: true, Output: "task already resumed " + meta.ID}, nil
			}
			return SwitchResult{}, fmt.Errorf("switch: task %s already runs harness=%s model=%s effort=%s; nothing to switch", req.ID, meta.Harness, valueOrDefault(meta.Model), valueOrDefault(meta.Effort))
		}
	}

	adapter, err := s.Harness.Get(target.Harness)
	if err != nil {
		return SwitchResult{}, err
	}
	if _, ok := harness.NativeScreens(target.Harness); !ok {
		return SwitchResult{}, fmt.Errorf("switch: %s cannot run in a native terminal yet; task %s was left running as it was", target.Harness, req.ID)
	}

	if _, err := lock.AcquireExclusiveNamed(s.StateDir, switchLockName(req.ID)); err != nil {
		return SwitchResult{}, fmt.Errorf("switch: acquire task lock: %w", err)
	}
	defer func() {
		if releaseErr := s.releaseTaskLock(s.StateDir, switchLockName(req.ID)); releaseErr != nil {
			releaseErr = fmt.Errorf("switch: release task lock: %w", releaseErr)
			if err == nil {
				err = releaseErr
			} else {
				err = errors.Join(err, releaseErr)
			}
		}
	}()

	project, err := fsx.Canonical(meta.Project)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: canonicalize project %q: %w", meta.Project, err)
	}
	worktreePath, err := fsx.Canonical(meta.Worktree)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: canonicalize worktree %q: %w", meta.Worktree, err)
	}
	if fsx.SamePath(worktreePath, project) {
		return SwitchResult{}, fmt.Errorf("switch: worktree %q is the primary checkout", worktreePath)
	}
	git, err := s.worktreeGit()
	if err != nil {
		return SwitchResult{}, err
	}
	if err := worktree.Validate(ctx, git, project, worktreePath); err != nil {
		return SwitchResult{}, fmt.Errorf("switch: validate worktree: %w", err)
	}

	dirty, err := s.worktreeStatus(ctx, worktreePath)
	if err != nil {
		return SwitchResult{}, err
	}
	isResumeInPlace := target.same(meta)
	if dirty != "" && !req.ForceDirty && !isResumeInPlace {
		return SwitchResult{}, fmt.Errorf("switch: worktree %q has uncommitted changes; commit them or rerun with --force-dirty:\n%s", worktreePath, dirty)
	}

	if err := adapter.Validate(ctx, s.commands()); err != nil {
		return SwitchResult{}, fmt.Errorf("switch: validate harness %s: %w", target.Harness, err)
	}
	// The relaunched harness needs the project's declared environment
	// redirects, and a malformed manifest is knowable now. Reading it here
	// rather than after the stop keeps a config typo from leaving the goblin
	// with no harness at all. Nothing is provisioned or installed by a switch.
	manifest, err := worktree.Resolve(s.Worktrees.DataDir, project)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: resolve worktree manifest: %w", err)
	}
	isEveryTestInCI, err := s.isEveryTestInCI(project)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("%w; task %s was left running as it was", err, req.ID)
	}
	mode := meta.Mode
	if isEveryTestInCI && meta.Parent != "" {
		parent, err := state.ReadTaskMeta(s.StateDir, meta.Parent)
		if err != nil {
			return SwitchResult{}, fmt.Errorf("switch: read the record of the helper's parent %s: %w; task %s was left running as it was", meta.Parent, err, req.ID)
		}
		mode = parent.Mode
	}
	namedTests := namedTestsInstruction(isEveryTestInCI, mode)
	// A Codex goblin turns off the operator's MCP servers, and a server it
	// cannot turn off is refused while the old harness still runs.
	codexServers, err := codexMCPServers(target.Harness)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: %w", err)
	}
	// A relaunch reuses the task's own scratch folder and recreates it, and
	// the shared folder beside it, if it is missing; cleanup removes it with
	// the task. Both the path and the folder are knowable now - an unwritable
	// one is a fleet-wide misconfiguration, and discovering it after the stop
	// would leave the goblin with no harness.
	scratch, err := state.TaskScratch(s.StateDir, meta)
	if err != nil {
		return SwitchResult{}, err
	}
	if err := createScratch(scratch); err != nil {
		return SwitchResult{}, fmt.Errorf("switch: create the task's scratch folder: %w", err)
	}
	briefPath := meta.Brief
	if briefPath == "" {
		briefPath = req.BriefPath
	}
	// A switch re-injects the credentials of the services the task's record
	// names, the ones its spawn gave it and any granted since, but never
	// refuses on a red service: the goblin is already running, and stranding
	// work in a stopped harness would cost more than the missing credential.
	// The probes run before the stop, so one that fails leaves the harness
	// running, and before any turn, since they can take seconds each.
	preflight, err := s.preflightCredentials(ctx, project, taskNeed(meta))
	if err != nil {
		return SwitchResult{}, fmt.Errorf("%w; task %s was left running as it was", err, req.ID)
	}
	// Its credentials ride its terminal's environment, as its spawn gave them.
	userEnv, err := s.userEnvironment()
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: read the user's environment: %w; task %s was left running as it was", err, req.ID)
	}
	// The task's MCP configuration is planned again from the project's
	// .mcp.json, as a spawn of it would be now, for the servers its record
	// names and the variables its next terminal sets. The one its last
	// terminal was started with is not handed on: it can hold a server whose
	// entry holds a value, given before such servers were withheld, and it
	// holds none granted since. It is planned here and written after the
	// stop, so a .mcp.json that cannot be read leaves the goblin as it was.
	mcp, err := worktree.PlanMCP(project, s.goblinHasVariable(userEnv, preflight), meta.MCPServers...)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: plan the task's MCP configuration: %w; task %s was left running as it was", err, req.ID)
	}
	// The connectors are planned the same way, for the harness and the
	// account the task starts on now, and written after the stop.
	connectors, err := s.planConnectors(ctx, target.Harness, target.Account, userEnv, meta.MCPServers)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: %w; task %s was left running as it was", err, req.ID)
	}
	connectorConfig := ""
	if connectors.config != nil {
		connectorConfig = filepath.Join(meta.TaskTmp, connectorsConfigName)
	}
	// The new launch is built while the old harness still runs, so a model or
	// an effort the new one refuses leaves the goblin as it was.
	settings, err := s.goblinSettings(target.Harness)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: %w; task %s was left running as it was", err, req.ID)
	}
	piExtension, err := s.goblinPiExtension(target.Harness)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: %w; task %s was left running as it was", err, req.ID)
	}
	codexHooks, hooksNotice := s.codexHooks(target.Harness)
	subagents, err := s.subagentRoutes(target.Harness, target.Model)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: %w", err)
	}
	// A relaunch on the task's own engine keeps the implement worker its
	// spawn chose; an engine the CEO changes leaves the goblin implementing
	// its own work, as publishSwitch records.
	var implement routing.ExecutionLane
	if target.same(meta) && meta.ImplementModel != "" {
		implement = routing.ExecutionLane{Name: meta.ImplementLane, Harness: meta.Harness, Model: meta.ImplementModel, Effort: meta.ImplementEffort}
	}
	launch, err := adapter.Build(harness.LaunchSpec{
		BriefPath:       briefPath,
		TaskTmp:         meta.TaskTmp,
		Scratch:         scratch,
		Model:           target.Model,
		Effort:          target.Effort,
		PiExtensionPath: piExtension,
		MCPConfig:       mcp.Config(meta.TaskTmp),
		ConnectorConfig: connectorConfig,
		Settings:        settings,
		CodexMCPServers: codexServers,
		CodexHooks:      codexHooks,
		Subagents:       subagents,
		Implement:       implement,
	})
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: build harness launch: %w; task %s was left running as it was", err, req.ID)
	}
	if err := s.claudeAccountEnvironment(launch.Env, target.Harness, target.Account); err != nil {
		return SwitchResult{}, fmt.Errorf("%w; task %s was left running as it was", err, req.ID)
	}

	// Stop before anything else is written, so a harness that refuses to exit
	// leaves the task exactly as it was.
	current, err := s.Harness.Get(harness.Kind(meta.Harness))
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: current harness %q has no adapter: %w", meta.Harness, err)
	}
	from := describe(meta.Harness, meta.Model, meta.Effort, meta.Account)
	endTurn := func() error { return nil }
	if req.Admit != nil {
		if endTurn, err = s.takeLaunchTurn(ctx, "the relaunch of "+req.ID); err != nil {
			return SwitchResult{}, err
		}
		defer func() {
			if turnErr := endTurn(); turnErr != nil {
				err = errors.Join(err, turnErr)
			}
		}()
		// The start this relaunch can race is a spawn of the same task: it
		// publishes the task's record before its terminal runs and holds its
		// turn until it does. A relaunch that read the record in between, as
		// goblins goblins resume does for every recorded task whose terminal is
		// not running, finds that terminal running once its own turn comes,
		// and must leave it alone.
		if nativeTerminalRuns(s.StateDir, meta.ID) {
			if req.IsResume {
				return SwitchResult{Meta: meta, Resumed: true, Output: "task already resumed " + meta.ID}, nil
			}
			return SwitchResult{}, fmt.Errorf("switch: task %s already runs; another start launched it while this relaunch waited for its turn", req.ID)
		}
		if err := req.Admit(); err != nil {
			return SwitchResult{}, fmt.Errorf("%w: %w", state.ErrNoRoom, err)
		}
	}
	// The look at the task above can be minutes old by now: the credential
	// probes ran since, and a relaunch may have waited for its turn on the
	// spawn lock. What took the task away meanwhile without its record lock,
	// as the teardown of the failed spawn it waited on does, is found here,
	// before anything is stopped, written or started.
	if err := s.stillThere(ctx, git, meta.ID, project, worktreePath); err != nil {
		return SwitchResult{}, err
	}
	// The release cooldown and the brief's skills are read before the old
	// harness stops, so a worktree git cannot list, or a skills line that
	// names no skill, leaves the task running as it was.
	cooldown, _, err := s.Worktrees.Cooldown(ctx, worktreePath, time.Now())
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: %w", err)
	}
	brief, err := fsx.ReadFile(briefPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return SwitchResult{}, fmt.Errorf("switch: read the brief: %w; task %s was left running as it was", err, req.ID)
	}
	skills, err := fleet.BriefSkills(string(brief))
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: %w; task %s was left running as it was", err, req.ID)
	}
	// A native terminal ends with its harness, and its job ends what the
	// harness started in it, so nothing is left to wait on.
	if err := s.stopNative(ctx, meta.ID, current.Control()); err != nil {
		return SwitchResult{}, err
	}
	// What had left the job, as everything Git Bash starts has, is ended
	// here, while no terminal runs for the task: once the next harness
	// starts, it and what it starts are the task's own by the same folders
	// and the same terminal's proofs. The next harness cannot reach what the
	// last one left in the background, so a server left running would hold
	// its port against the one the goblin starts again.
	left := s.endLeft(ctx, meta)
	// A harness's own tooling leaves worktrees of its own, in the task's
	// scratch folder or inside the checkout the goblin worked in, and nothing
	// of the next harness would reach them. They go now, while no harness of
	// the task runs, on the rule the task's own worktrees get: unlanded work is
	// kept as an archive tag first, and one holding uncommitted work stays and
	// is named.
	left += s.returnHarnessStrays(ctx, git, project, meta, scratch, worktreePath)
	// A worktree a build before this one provisioned shares its config files
	// with the checkout as hard links, so a goblin editing .env there edits
	// the Overlord's own file. Each ends here, while no harness of the task
	// holds it open: one the project's manifest names becomes the worktree's
	// own copy, and one no manifest names is removed from the worktree. A
	// link that cannot be ended is said and does not stop the relaunch, which
	// would leave the goblin with no harness.
	copied, removed, ownErr := s.Worktrees.OwnConfig(project, worktreePath)
	if len(copied) > 0 {
		left += "\nconfig: " + strings.Join(copied, ", ") + " in the worktree was the checkout's own file under a second name, and is now the worktree's read-only copy"
	}
	if len(removed) > 0 {
		left += "\nconfig: removed " + strings.Join(removed, ", ") + " from the worktree. It was the checkout's own file under a second name, which no manifest names, and the checkout's file is untouched. A worktree gets an env file only when " + worktree.ManifestPath("data", project) + " names it in link"
	}
	if ownErr != nil {
		left += "\nwarning: a file the worktree shares with the checkout could not be made its own (" + ownErr.Error() + "), so an edit to it in the worktree still edits the checkout's file"
	}
	// The planned MCP configuration replaces the last terminal's here, while
	// no harness of the task reads it. One that cannot be written stops the
	// relaunch: the launch names that file, and what the last terminal left
	// there can hold a server this task is no longer given.
	mcpTaken, err := s.Worktrees.WriteMCP(ctx, mcp, worktreePath, meta.TaskTmp)
	if err != nil {
		return SwitchResult{}, fmt.Errorf("switch: write the task's MCP configuration: %w\nthe native terminal now has no harness: %s was stopped and nothing was started. Work in %s is untouched; start one with `goblins switch %s --harness <h>`", err, from, worktreePath, req.ID)
	}
	if len(mcp.Held) > 0 {
		left += "\n" + mcpHeldLine(req.ID, mcp.Held)
	}
	if _, err := writeConnectors(meta.TaskTmp, connectors); err != nil {
		return SwitchResult{}, fmt.Errorf("switch: %w\nthe native terminal now has no harness: %s was stopped and nothing was started. Work in %s is untouched; start one with `goblins switch %s --harness <h>`", err, from, worktreePath, req.ID)
	}
	for _, line := range connectors.lines(req.ID) {
		left += "\n" + line
	}

	launchMeta := meta
	var resumeRecord state.Lifecycle
	meta.ResumeOperation = ""
	if req.IsResume {
		var err error
		resumeRecord, err = state.ReadLifecycle(s.StateDir, meta.ID)
		if err != nil {
			return SwitchResult{}, err
		}
		if resumeRecord.Action != "resume" || resumeRecord.Phase != "resuming" || resumeRecord.Generation != meta.SpawnGen {
			return SwitchResult{}, errors.New("resume controller changed before launching the harness")
		}
		meta.ResumeOperation = resumeRecord.Operation
	}
	// A task an older build spawned, whose record names no services, is
	// narrowed here, at its first relaunch: its record names them from now on.
	// It is said only where something was withheld, since a project with
	// nothing stored gave such a task nothing to lose.
	isNarrowed := !meta.HasCredentials && len(preflight.Grant.Withheld)+len(preflight.Undeclared) > 0
	meta.Credentials, meta.HasCredentials = recordedServices(preflight.Grant), true
	// A credential script is what a refresh wrote for the task's last
	// terminal, and one written before the task's services were narrowed
	// holds everything its project had stored. The new terminal starts with
	// what the task carries in its environment, so the script goes with the
	// terminal it was written for, and nothing in the task's folder says more
	// than its record. One that cannot be removed is said and does not stop
	// the relaunch, which would leave the goblin with no harness.
	scriptNote := ""
	if err := os.Remove(filepath.Join(meta.TaskTmp, state.AuthScriptName)); err == nil {
		scriptNote = "\nauth: removed the credential script written for " + req.ID + "'s last terminal. Its new terminal starts with what the task carries"
	} else if !errors.Is(err, os.ErrNotExist) {
		scriptNote = "\nwarning: the credential script written for " + req.ID + "'s last terminal could not be removed (" + err.Error() + ") and may hold more than the task carries now. Run goblins auth refresh " + req.ID + " to rewrite it"
	}
	// Publish the replacement generation before its first native hook can run.
	if err := s.publishSwitch(&meta, target); err != nil {
		return SwitchResult{}, err
	}
	if req.IsResume {
		resumeRecord.Generation = meta.SpawnGen
		if err := state.WriteLifecycle(s.StateDir, resumeRecord); err != nil {
			return SwitchResult{}, err
		}
	}
	launchMeta.SpawnGen = meta.SpawnGen
	resumed, gone := resumesConversation(launchMeta, target, adapter, worktreePath, req)
	handoff, nativeHost, packNote, err := s.relaunchHarness(ctx, launchMeta, target, adapter, launch, worktreePath, briefPath, string(brief), dirty, req.ID, namedTests, manifest.Env, cooldown, preflight, userEnv, mcp.Held, skills, req, resumed, endTurn)
	if err != nil {
		// The failure may have come after the new harness was already
		// running, so the terminal is checked again before it is described.
		// Reporting an empty terminal that actually holds a live harness sends
		// the operator to `goblins switch` again, which would stop a working
		// goblin and lose its context.
		to := describe(string(target.Harness), target.Model, target.Effort, target.Account)
		recovery := fmt.Sprintf("the native terminal now has no harness: %s was stopped and %s did not start. Work in %s is untouched; start one with `goblins switch %s --harness <h>`",
			from, to, worktreePath, req.ID)
		if nativeTerminalRuns(s.StateDir, meta.ID) {
			recovery = fmt.Sprintf("the native terminal still holds a live %s: it started but the switch did not complete cleanly. Work in %s is untouched. Steer the native terminal directly or inspect it with `goblins peek %s` - do NOT rerun `goblins switch`, which would stop a running harness.",
				to, worktreePath, req.ID)
		}
		err = fmt.Errorf("%w\n%s", err, recovery)
		if appendErr := state.AppendStatus(s.StateDir, req.ID, "failed: "+bounded(state.NormalizeStatusDetail(err.Error()), 1000)); appendErr != nil {
			err = errors.Join(err, appendErr)
		}
		return SwitchResult{Meta: meta, From: from, Handoff: handoff, Resumed: resumed}, err
	}

	result.Handoff = handoff
	result.Resumed = resumed
	result.Gone = gone
	line := fmt.Sprintf("switched: %s -> %s", from, describe(meta.Harness, meta.Model, meta.Effort, meta.Account))
	goneNote := ""
	if gone != "" {
		goneNote = "its conversation " + gone + " was not on disk, so it started fresh from its handoff"
	}
	if result.Handoff != "" {
		line += " handoff=" + result.Handoff
		if goneNote != "" {
			line += " (" + goneNote + ")"
		}
	} else {
		line += " (resumed in place)"
	}
	if err := state.AppendStatus(s.StateDir, req.ID, line); err != nil {
		return SwitchResult{}, fmt.Errorf("switch: record switch: %w", err)
	}
	// An automatic resume prints to nobody, so the narrowing is also a record
	// in the task's status log, where the CEO reads what became of it.
	if isNarrowed {
		if err := state.AppendStatus(s.StateDir, req.ID, "credentials: "+narrowedLine(req.ID, project, preflight.Grant)); err != nil {
			return SwitchResult{}, fmt.Errorf("switch: record the task's services: %w", err)
		}
	}
	if len(mcpTaken) > 0 {
		if err := state.AppendStatus(s.StateDir, req.ID, "credentials: "+mcpTakenLine(req.ID, mcpTaken)); err != nil {
			return SwitchResult{}, fmt.Errorf("switch: record the task's MCP servers: %w", err)
		}
	}

	result.Meta = meta
	result.From = from
	result.Output = fmt.Sprintf("switched %s %s -> %s worktree=%s window=%s", req.ID, from, describe(meta.Harness, meta.Model, meta.Effort, meta.Account), worktreePath, meta.Window)
	if result.Handoff != "" {
		result.Output += "\nhandoff " + result.Handoff
	}
	if goneNote != "" {
		result.Output += "\n" + req.ID + ": " + goneNote
	}
	if notice := containedNotice(nativeHost); notice != "" {
		result.Output += "\n" + notice
	}
	if hooksNotice != "" {
		result.Output += "\n" + hooksNotice
	}
	if packNote != "" {
		result.Output += "\n" + packNote
	}
	result.Output += left + scriptNote
	if isNarrowed {
		result.Output += "\nauth: " + narrowedLine(req.ID, project, preflight.Grant)
		if line := auth.WithheldLine(req.ID, project, preflight); line != "" {
			result.Output += "\n" + line
		}
	}
	if len(preflight.Grant.Unknown) > 0 {
		result.Output += "\nauth: the record of " + req.ID + " names a service its terminal does not carry: " + auth.UnknownLine(project, preflight.Grant)
	}
	return result, nil
}

// endLeft ends what the task's ended terminal left running and says what it
// ended. A sweep that fails does not stop the relaunch, which would leave the
// goblin with no harness: what it missed shows under the goblin on the board
// and ends at its next pause, stop or cleanup, or once it has sat idle.
func (s Service) endLeft(ctx context.Context, meta state.TaskMeta) string {
	if s.EndLeft == nil {
		return ""
	}
	ended, err := s.EndLeft(ctx, meta)
	output := ""
	if len(ended) > 0 {
		output = fmt.Sprintf("\nended %d process(es) the last harness left running: %s", len(ended), strings.Join(ended, ", "))
	}
	if err != nil {
		output += "\nwarning: not everything the last harness left running was ended (" + err.Error() + "), so the rest ends with the goblin's next pause, stop or cleanup, or once it has sat idle for an hour"
	}
	return output
}

// returnHarnessStrays returns the worktrees the project, or an extra's own
// project, registers inside the task's own folders, which a harness's own
// tooling left rather than ceo, and says what became of each. A worktree it cannot prove safe is kept and
// named, never discarded. A read that fails does not stop the relaunch, which
// would leave the goblin with no harness.
func (s Service) returnHarnessStrays(ctx context.Context, git worktree.Git, project string, meta state.TaskMeta, scratch, worktreePath string) string {
	folders := append([]string{worktreePath, scratch}, meta.Extras...)
	returned, err := worktree.ReturnStrays(ctx, s.commands(), git, project, folders)
	if err != nil {
		return "\nwarning: the worktrees a harness left in the task's folders could not be read (" + err.Error() + "), so the janitor returns them"
	}
	return worktree.StrayNote(returned, "relaunch")
}

// resumesConversation reports whether the relaunch resumes the conversation
// request names in place, and gone, that conversation, when it would but the
// harness keeps no transcript of it. Claude Code, Codex and pi each resume a
// recorded conversation, so the resume of a pause does wherever its pause
// recorded one, but only while its transcript is on disk: Claude Code ends
// with code 1 on a --resume it finds no transcript for, and after a disk
// cleanup emptied .claude\projects on 2026-12-01 every goblin relaunched onto
// its conversation died within a second (#3024); pi 0.85.1 writes a session's
// file when its first reply ends and exits on a --session it finds no file
// for. A conversation that is gone starts the harness fresh from a handoff.
func resumesConversation(meta state.TaskMeta, target switchTarget, adapter harness.Adapter, worktreePath string, request SwitchRequest) (resumed bool, gone string) {
	resumed = target.Harness == harness.Kind(meta.Harness) && target.Account == meta.Account && len(adapter.Control().ResumeArgs) > 0 && request.ResumeSession != ""
	if request.IsResume {
		resumed = request.ResumeSession != ""
	}
	if !resumed {
		return false, ""
	}
	userHome, _ := os.UserHomeDir()
	if fleettree.HeldTranscript(userHome, string(target.Harness), worktreePath, request.ResumeSession) == "" {
		return false, request.ResumeSession
	}
	return true, ""
}

// relaunchHarness injects credentials into the target's launch, has a
// sandbox task's next host command walk its worktree for a .git again
// (sandbox.ForgetNestedGitWalk), since a Codex goblin's apply_patch writes
// outside its path boundary, writes the resume instruction or handoff, and
// starts the new harness, ending the relaunch's turn once its host runs.
// Every step after the old harness has stopped lives here, so any failure
// returns through the same empty-terminal recovery. Anything knowable before
// the stop is resolved by Switch and handed in: the built launch, what a new
// conversation is told of the project's CI (namedTests), the project's
// redirects, the release cooldown, its credentials, the user's environment,
// the MCP servers withheld from the task, its brief and the skills it names,
// and whether it resumes its conversation in place.
func (s Service) relaunchHarness(ctx context.Context, meta state.TaskMeta, target switchTarget, adapter harness.Adapter, launch harness.Launch, worktreePath, briefPath, brief, dirty, id, namedTests string, redirects, cooldown map[string]string, preflight auth.Result, userEnv, mcpHeld, skills []string, request SwitchRequest, resumed bool, endTurn func() error) (handoff string, nativeHost host.Record, packNote string, err error) {
	launch.Dir = worktreePath
	// The launch is rebuilt from scratch, so the project's declared
	// environment redirects have to be re-applied or the new harness runs
	// without the caches the spawned one had.
	mergeProvisionEnv(launch.Env, redirects)
	mergeProvisionEnv(launch.Env, preflight.Caches)
	mergeProvisionEnv(launch.Env, cooldown)
	if err := containEnvironment(launch.Env, meta); err != nil {
		return "", host.Record{}, "", err
	}
	if meta.SandboxImage != "" {
		if err := sandbox.ForgetNestedGitWalk(meta.TaskTmp); err != nil {
			return "", host.Record{}, "", err
		}
	}
	s.nativeEnvironment(launch.Env, meta)

	if resumed {
		launch.ResumeSession = request.ResumeSession
		launch.Env["GOBLINS_PARENT_SESSION_ID"], launch.Env["GOBLINS_PARENT_HARNESS"] = "", ""
		resumeArgs := []string{"--resume", request.ResumeSession}
		switch target.Harness {
		case harness.Codex:
			resumeArgs = []string{"resume", request.ResumeSession}
		case harness.Pi:
			resumeArgs = []string{"--session", request.ResumeSession}
		}
		// ResumeArgs lead because codex takes its resume as a subcommand.
		launch.Args = append(append([]string{}, resumeArgs...), launch.Args...)
		launch.Instruction = resumeInstruction(meta, target, s.StateDir, briefPath)
	} else {
		handoff, err = s.writeHandoff(ctx, meta, target, worktreePath, briefPath, dirty)
		if err != nil {
			return "", host.Record{}, "", err
		}
		launch.Instruction = handoffInstruction(handoff, briefPath, meta) + namedTests + cooldownInstruction(cooldown)
	}
	packInstruction, recordPack, err := s.writeContextPack(ctx, meta, brief, resumed)
	if err != nil {
		return handoff, host.Record{}, "", err
	}
	launch.Instruction += packInstruction
	// What the task carries is said before any note the relaunch is given,
	// so the note stays the instruction's last word.
	launch.Instruction += credentialsInstruction(meta.Project, preflight.Grant) + mcpInstruction(mcpHeld) + sandboxInstruction(meta) + skillsInstruction(skills)
	launch.Instruction += launch.SubagentInstruction
	if request.IsResume {
		launch.Lead = harness.RESUME_LEAD
		recovery := harness.RESUME_LEAD + " You are authorized to continue the unfinished task. Do not repeat the pause handoff or stop because the retained context says to pause. Preserve unfinished work and existing decisions. Check interrupted commands and verification results before continuing; do not assume they completed or restart work that is still running."
		if request.ResumeHandoff != "" {
			recovery += " Read the retained pause handoff at " + request.ResumeHandoff + " for recovery, not as a new pause instruction."
		} else if resumed {
			recovery += " No completed pause handoff was saved; recover from the retained conversation, brief, status and worktree."
		} else {
			recovery += " No completed pause handoff was saved; recover from the handoff, brief, status and worktree."
		}
		launch.Instruction = recovery + "\n\n" + launch.Instruction
	}
	if request.ResumeNote != "" {
		launch.Instruction += "\n" + request.ResumeNote
	}
	launch.Instruction += deliveryInstruction(meta, []byte(brief))
	if meta.PipelineHash != "" {
		launch.Instruction += " Continue with the frozen pipeline policy at " + filepath.Join(meta.TaskTmp, "pipeline.json") + "; use goblins pipeline run/respond for this task. Do not reset review budgets or bypass them with native AXI."
	}

	if nativeHost, err = s.launchNativeHost(id, target.Harness, launch, userEnv, preflight, request.InTerminal); err != nil {
		return handoff, nativeHost, "", err
	}
	// Its release error, if any, reaches Switch's caller with the result.
	_ = endTurn()
	if nativeHost, err = s.briefNativeHarness(ctx, id, nativeHost, target.Harness, launch, userEnv, preflight); err != nil {
		return handoff, nativeHost, "", err
	}
	// The harness runs and holds its instruction, so a record that cannot be
	// written is told with the result, never a failed switch: it only
	// repeats entries later.
	if err := recordPack(); err != nil {
		packNote = "context pack: " + err.Error()
	}
	return handoff, nativeHost, packNote, nil
}

// switchTarget is the harness, model, effort and Claude account the task
// should run on after the switch.
type switchTarget struct {
	Harness harness.Kind
	Model   string
	Effort  string
	Account string
}

func (t switchTarget) same(meta state.TaskMeta) bool {
	return string(t.Harness) == meta.Harness &&
		valueOrDefault(t.Model) == valueOrDefault(meta.Model) &&
		valueOrDefault(t.Effort) == valueOrDefault(meta.Effort) &&
		t.Account == meta.Account
}

// requestedTarget fills the request's blanks from the task's current values,
// so `--model` alone keeps the harness it is already running.
//
// Neither a model name nor an effort survives a change of harness - "opus"
// means nothing to codex, and pi may lack an effort claude has - so changing
// harness without naming them resets both to the new harness's defaults
// rather than carrying values the new harness cannot honour. An effort the
// operator still passes explicitly is refused loudly when its launch is
// built.
func requestedTarget(meta state.TaskMeta, req SwitchRequest) switchTarget {
	target := switchTarget{Harness: req.Harness, Model: req.Model, Effort: req.Effort, Account: req.Account}
	if target.Harness == "" {
		target.Harness = harness.Kind(meta.Harness)
	}
	if target.Account == "" && target.Harness == harness.Kind(meta.Harness) {
		target.Account = meta.Account
	}
	if target.Model == "" && target.Harness == harness.Kind(meta.Harness) {
		target.Model = meta.Model
	}
	if target.Effort == "" && target.Harness == harness.Kind(meta.Harness) {
		target.Effort = meta.Effort
	}
	if model := harness.DefaultModel(target.Harness); model != "" && req.Model == "" && (target.Model == "" || target.Model == "default") {
		target.Model = model
	}
	return target
}

func (s Service) publishSwitch(meta *state.TaskMeta, target switchTarget) error {
	if !target.same(*meta) {
		meta.RouteLane, meta.RouteReason = "explicit", "engine changed by the CEO"
		meta.ImplementLane, meta.ImplementModel, meta.ImplementEffort = "", "", ""
		meta.ReviewLane, meta.ReviewModel, meta.ReviewEffort = "", "", ""
		meta.VerifyLane, meta.VerifyModel, meta.VerifyEffort = "", "", ""
		meta.FixLane, meta.FixModel, meta.FixEffort = "", "", ""
	}
	meta.Harness = string(target.Harness)
	meta.Model = valueOrDefault(target.Model)
	meta.Effort = valueOrDefault(target.Effort)
	meta.Account = target.Account
	// The task keeps the generation it was spawned under, and one an older
	// build spawned gains the one it ran on until now.
	if meta.FirstGen == "" {
		meta.FirstGen = meta.SpawnGen
	}
	// A new spawn generation is what tells the watcher and the hooks that the
	// terminal's harness is a different process than the one they last
	// observed.
	meta.SpawnGen = fmt.Sprintf("s%d", time.Now().UTC().UnixNano())
	if err := state.WriteTaskMeta(s.StateDir, *meta); err != nil {
		return fmt.Errorf("switch: publish task metadata: %w", err)
	}
	return nil
}

// stillThere proves a task a relaunch looked at earlier is still one: its
// record is there and its worktree still validates.
func (s Service) stillThere(ctx context.Context, git worktree.Git, id, project, worktreePath string) error {
	const leftAlone = "so nothing was written and no terminal was started"
	if _, err := state.ReadTaskMeta(s.StateDir, id); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("switch: task %s is gone, its record retired since this relaunch looked at it, %s", id, leftAlone)
	} else if err != nil {
		return fmt.Errorf("switch: read task metadata again: %w", err)
	}
	if err := worktree.Validate(ctx, git, project, worktreePath); err != nil {
		return fmt.Errorf("switch: task %s is gone, its worktree removed since this relaunch looked at it, %s: %w", id, leftAlone, err)
	}
	return nil
}

func switchLockName(id string) string {
	return ".switch-" + id + ".lock"
}

// worktreeStatus returns the porcelain status of the worktree, empty when it
// is clean.
func (s Service) worktreeStatus(ctx context.Context, worktree string) (string, error) {
	runner := s.commands()
	if runner == nil {
		return "", errors.New("switch: command runner is required")
	}
	result, err := runner.Run(ctx, execx.Request{
		Dir:  worktree,
		Name: "git",
		Args: []string{"status", "--porcelain=v1", "--untracked-files=all"},
	})
	if err != nil {
		return "", fmt.Errorf("switch: inspect worktree status: %w", err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("switch: git status exited with code %d: %s", result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	return strings.TrimSpace(string(result.Stdout)), nil
}

func (s Service) commands() execx.Runner {
	if s.Commands != nil {
		return s.Commands
	}
	return s.Worktrees.Commands
}

// writeHandoff records everything the new harness needs to pick the task up
// without the old harness's context: where the brief is, what branch the work
// is on, what is committed, and what the goblin last reported.
func (s Service) writeHandoff(ctx context.Context, meta state.TaskMeta, target switchTarget, worktree, briefPath, dirty string) (string, error) {
	var note strings.Builder
	fmt.Fprintf(&note, "# Handoff for %s\n\n", meta.ID)
	fmt.Fprintf(&note, "You are taking over a task in progress. The previous harness (%s) was stopped and you were started in its place as %s. Its conversation is gone; this note is what survives.\n\n",
		describe(meta.Harness, meta.Model, meta.Effort, meta.Account), describe(string(target.Harness), target.Model, target.Effort, target.Account))

	fmt.Fprintf(&note, "## Read first\n\n")
	if briefPath != "" {
		fmt.Fprintf(&note, "The original brief is at %s. It is still the task; nothing about it changed.\n\n", briefPath)
	} else {
		fmt.Fprintf(&note, "The original brief path was not recorded. Ask the CEO for it before assuming the task.\n\n")
	}

	fmt.Fprintf(&note, "## Where the work is\n\n")
	fmt.Fprintf(&note, "- Worktree: %s\n", worktree)
	fmt.Fprintf(&note, "- Project: %s\n", meta.Project)
	// A detached worktree answers "HEAD" to --abbrev-ref, which reads as a
	// branch named HEAD. Say what it actually is instead.
	switch branch := s.gitLine(ctx, worktree, "rev-parse", "--abbrev-ref", "HEAD"); branch {
	case "":
	case "HEAD":
		fmt.Fprintf(&note, "- Branch: none (detached HEAD) - create one before committing\n")
	default:
		fmt.Fprintf(&note, "- Branch: %s\n", branch)
	}
	if head := s.gitLine(ctx, worktree, "rev-parse", "HEAD"); head != "" {
		fmt.Fprintf(&note, "- HEAD: %s\n", head)
	}
	note.WriteString("\n")

	if log := s.gitOutput(ctx, worktree, "log", "--oneline", "-10"); log != "" {
		fmt.Fprintf(&note, "## Commits so far\n\n```\n%s\n```\n\n", log)
	}

	if dirty != "" {
		fmt.Fprintf(&note, "## Uncommitted changes\n\nThis switch was made with --force-dirty, so the worktree deliberately carries uncommitted work. It is intentional; do not revert or stash it.\n\n```\n%s\n```\n\n", dirty)
	} else {
		note.WriteString("## Uncommitted changes\n\nNone. The worktree was clean at the switch, so everything below the last commit is already recorded.\n\n")
	}

	if status := s.recentStatus(meta.ID); status != "" {
		fmt.Fprintf(&note, "## What the previous goblin reported\n\n```\n%s\n```\n\n", status)
	}

	note.WriteString("## What to do\n\nContinue the task from here. Re-read the brief, check the branch state above against it, and carry on. Do not restart work that is already committed, and do not open a second branch or PR for this task.\n")

	path := filepath.Join(meta.TaskTmp, fmt.Sprintf("handoff-%d.md", time.Now().UTC().Unix()))
	if err := os.MkdirAll(meta.TaskTmp, 0o755); err != nil {
		return "", fmt.Errorf("switch: create task temporary directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(note.String()), 0o600); err != nil {
		return "", fmt.Errorf("switch: write handoff note: %w", err)
	}
	return path, nil
}

func handoffInstruction(handoff, briefPath string, meta state.TaskMeta) string {
	instruction := "You are taking over a task in progress. Read the handoff at " + handoff + " first"
	if briefPath != "" {
		instruction += ", then the brief at " + briefPath
	}
	return instruction + ", then continue the work. Do not ask again for a decision already answered in the retained context or recovery notes; follow that answer. Only if a decision is still unanswered and blocks the next step, ask it again with goblins notify --blocked." + heavyRunInstruction() + processInstruction() + notifyInstruction(meta)
}

// resumeInstruction is what a session restarted in place is told. Its retained
// context can be older than the durable record, so it reads the brief as it
// stands now, the task's own status log and its handoff before acting: on
// 2026-10-24 a resumed worker rechecked a pull request the CEO had already
// merged while it was paused.
func resumeInstruction(meta state.TaskMeta, target switchTarget, stateDir, briefPath string) string {
	// No relative brief path is ever invented here: a relative one resolves
	// inside the worker's own worktree, where no brief is. briefPath is the
	// resolved path the relaunch already holds.
	brief := briefPath
	if brief == "" {
		brief = "the task's own brief"
	}
	status := filepath.Join(stateDir, meta.ID+".status")
	handoff := meta.TaskTmp
	if handoff == "" {
		handoff = filepath.Join(stateDir, "tasktmp", meta.ID)
	}
	return fmt.Sprintf("Your session was restarted as %s (was %s). Your prior context is intact. Before acting, read the brief at %s as it stands now, the task's own status log at %s and the handoff kept in %s: work may have landed, been merged or been decided while you were paused, and nothing here overrides what they now say. Do not ask again for a decision already answered there; only a decision still unanswered and blocking the next step goes to goblins notify --blocked.",
		describe(string(target.Harness), target.Model, target.Effort, target.Account), describe(meta.Harness, meta.Model, meta.Effort, meta.Account), brief, status, handoff) + notifyInstruction(meta)
}

// recentStatus returns the tail of the task's status log, which is the only
// record of the previous goblin's own reporting.
func (s Service) recentStatus(id string) string {
	data, err := fsx.ReadFile(filepath.Join(s.StateDir, id+".status"))
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), "\n")
	if len(lines) > handoffLines {
		lines = lines[len(lines)-handoffLines:]
	}
	return strings.Join(lines, "\n")
}

func (s Service) gitOutput(ctx context.Context, dir string, args ...string) string {
	runner := s.commands()
	if runner == nil {
		return ""
	}
	result, err := runner.Run(ctx, execx.Request{Dir: dir, Name: "git", Args: args})
	if err != nil || result.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(string(result.Stdout))
}

func (s Service) gitLine(ctx context.Context, dir string, args ...string) string {
	line, _, _ := strings.Cut(s.gitOutput(ctx, dir, args...), "\n")
	return strings.TrimSpace(line)
}

// describe names a harness, model and effort, and the Claude account after
// an @ when there is one.
func describe(harnessName, model, effort, account string) string {
	described := fmt.Sprintf("%s/%s/%s", harnessName, valueOrDefault(model), valueOrDefault(effort))
	if account != "" {
		described += "@" + account
	}
	return described
}
