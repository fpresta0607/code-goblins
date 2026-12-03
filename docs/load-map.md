# Where agents look for their rules

This page maps every file the CEO, its goblins and the no-mistakes gate read for instructions, rules, skills, commands, hooks and MCP servers, in the order each harness reads them.
It exists because the same knowledge can reach an agent through several doors, and a rule placed behind the wrong door either never loads or loads twice.

The facts below were read from the installed harnesses' own source and documentation and checked against live sessions.
Versions checked: Claude Code 2.1.281, Codex CLI 0.154.0, Pi 0.85.1 and no-mistakes v1.75.1.
Recheck a row when you upgrade a harness.

## At a glance

| | Claude Code | Codex | Pi |
| --- | --- | --- | --- |
| Global instructions | `~/.claude/CLAUDE.md` | `~/.codex/AGENTS.override.md`, else `~/.codex/AGENTS.md` | `~/.pi/agent/AGENTS.md` (or `CLAUDE.md`) |
| Project instructions | `CLAUDE.md` (not `AGENTS.md`) | `AGENTS.md`, capped at 32 KiB | `AGENTS.md`, else `CLAUDE.md` |
| Where the project walk stops | the git root, including a worktree's own | the git root, including a worktree's own | the filesystem root |
| Always-loaded rules | `~/.claude/rules/*.md`, `.claude/rules/*.md` | none | none |
| Skills, user | `~/.claude/skills` | `~/.codex/skills`, `~/.agents/skills` | `~/.pi/agent/skills`, `~/.agents/skills` |
| Skills, project | `.claude/skills` | `.agents/skills`, `.codex/skills` | `.agents/skills`, `.pi/skills` |
| Same skill name in both | user copy wins, listed once | **both listed** | project copy wins |
| Commands or prompts | `~/.claude/commands`, `.claude/commands` | none (`~/.codex/prompts` is not read) | `~/.pi/agent/prompts`, `.pi/prompts` |
| Hooks | settings files, merged, plus plugins | `hooks.json` and `[hooks]`, per trusted layer, each hook hash-trusted | extensions |
| MCP | `~/.claude.json`, `.mcp.json`, plugins | `config.toml` only | none |

## Claude Code: the CEO and Claude goblins

**Instructions.**
Claude reads a managed policy file if one exists, then `~/.claude/CLAUDE.md`, then `CLAUDE.md` and `.claude/CLAUDE.md` in each directory from the repository root down to the working directory, each followed by its `CLAUDE.local.md`.
`@path` imports expand up to four levels deep.
A `CLAUDE.md` in a subdirectory loads when Claude first reads a file there.
Claude never reads `AGENTS.md` on its own: this repository's `CLAUDE.md` links to `AGENTS.md`, so the CEO reads the contract with a file read rather than having it injected.

A goblin's worktree sits in the CEO home at `$GOBLINS_HOME\worktrees\<project folder>\<id>`, outside the project checkout, and has its own `.git` file.
Claude stops its upward walk there: a live probe showed that a worktree loads neither the `CLAUDE.md` nor the `.claude/skills` of a folder above it, so the CEO contract at the home's top never reaches a goblin.

**Rules.**
Every file in `~/.claude/rules/` and then `.claude/rules/` loads at startup unless its frontmatter names `paths:`, in which case it loads when Claude reads a matching file.
Rules sit beside `CLAUDE.md` with no precedence between them, so a rule that repeats or contradicts `CLAUDE.md` is paid for twice or followed arbitrarily.
Only Claude reads these directories.

**Skills.**
Claude lists skills from `~/.claude/skills`, the project's `.claude/skills`, nested `.claude/skills` below the working directory, enabled plugins (namespaced `plugin:skill`) and skills synced from claude.ai.
It does not read `.agents/skills`; `goblins install` puts the skills Code Goblins ships once in `~/.agents/skills`, with a junction to each from `~/.claude/skills`, so Claude Code sees them too.
When a user skill and a project skill share a name, the user copy wins and the listing shows one entry, so a project skill can be silently shadowed.
`skillOverrides` in settings sets a skill to `on`, `name-only`, `user-invocable-only` or `off`.
Every listed description is paid for in every session; a skill body loads only when used.

**Commands and subagents.**
`~/.claude/commands` and `.claude/commands` are listed with the skills.
Subagents come from `.claude/agents`, `~/.claude/agents` and plugins.

**Hooks.**
Hooks merge across every settings scope: managed settings, `--settings`, `.claude/settings.local.json`, `.claude/settings.json`, `~/.claude/settings.json`, and enabled plugins.
A `SessionStart` hook's output is injected into the session; output larger than 10,000 characters is saved to a file and only a preview of about 2 KB is injected.
The CEO's own SessionStart digest therefore stays within 9,000 bytes, and names a file that holds what it leaves out.
The CEO's hooks are in no settings file of the user: a Claude Code CEO's terminal starts with them, `claude --settings <home>\state\ceo-claude-settings.json`, which the start writes anew each time, and Claude Code adds that file's hooks to the user's own for that session alone.
The same file sets `autoCompactWindow` to 400,000 tokens, which wins over a window the user's settings hold, one `/autocompact` saved included, so the CEO compacts at about 342K under a `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` of 90, or 367K without one, rather than near its model's 1M; only `CLAUDE_CODE_AUTO_COMPACT_WINDOW` in the environment beats it.
A Claude Code goblin's settings file, `state\goblin-claude-settings.json`, sets the same 400,000-token window, so a goblin compacts at about 342K too: every request reads the whole conversation again, and in the week to 2026-10-27 goblins on the model's own window carried a median 302K tokens into each request and up to 882K, which made reading that context again 83 percent of what they spent.
A Claude Code resume of a transcript past 5 MiB loads only what follows its last compaction, so a CEO comes back on its conversation by the context that resume loads, at most 400K tokens, whatever the transcript's size on disk.
`goblins install` takes out the ones a build before 2026-10 merged into `~/.claude/settings.json`, where every Claude Code session on the machine ran them.
Every goblin pane carries `GOBLINS_ROLE=goblin`, and the CEO's hooks do nothing when they see it.
They do nothing in any other session either: only [the CEO's own session](contract/supervision-session.md#the-ceos-own-session), the agent native terminal `ceo` runs, gets the digest, the guards and the rewakes, so a Claude Code session you open yourself is never given the fleet's wakes.
On a machine where the hooks are still in the user's settings, such a session pays one start of `goblins.exe` for each hook it fires, which leaves on its environment before it reads the home: about 0.1 second each with a dozen sessions firing at once on 2026-10-09.
Once an install has taken them out it starts nothing.
In the CEO's own session each hook is one start of `goblins.exe`, which is started at its harness's priority: on 2026-10-10 it took 0.02 seconds to come to exist beside ten busy threads kept to the goblins' cores, and about 0.7 where goblin work had every core.
From its first act the hook runs one priority class above normal, as the fleet's other controls do, so its own work, about a millisecond for a pre-tool guard, does not wait behind the goblins' builds as well.

**MCP.**
The CEO's session gets servers from `~/.claude.json` (user and per-project), the project's `.mcp.json` once approved, enabled plugins, and claude.ai connectors.
A Claude goblin is launched with `--strict-mcp-config --mcp-config <file>`, so it gets exactly the servers in that file and none of the user, plugin or claude.ai servers.
The one exception is a plugin's browser sign-in connector it is given that is signed in on this PC, Mobbin by default, which rides a second `--mcp-config` under the name Claude Code keeps its sign-in by ([Credentials by need](contract/authentication-credentials.md#credentials-by-need)).

**Auto-memory.**
Claude keeps a per-repository memory index (`MEMORY.md` under `~/.claude/projects/<repository>/memory/`) and loads it every session.
It is keyed to the repository, so every worktree of that repository shares it: a Claude goblin working on code-goblins loads the same index as a Claude CEO there.
That index is Claude Code's own; the CEO's memory is in its home, under "The CEO's memory" below.

## Codex

**Instructions.**
The global file is `~/.codex/AGENTS.override.md` if it is non-empty, otherwise `~/.codex/AGENTS.md`.
Project files load from the project root (the nearest `.git`, which a worktree's `.git` file satisfies) down to the working directory, one per directory: `AGENTS.override.md`, else `AGENTS.md`, else any configured fallback name.
`CLAUDE.md` is not read unless it is configured as a fallback.
All project files share one budget, `project_doc_max_bytes`, 32 KiB by default; the global file does not count against it.
Past the budget the text is cut off.

This repository keeps `AGENTS.md` below 30 KiB, leaving room under that default budget.
The core routes conditional procedures to named ceo-* skills and [contract references](contract/ownership.md), and command contracts to `goblins help <command>`.
`goblins help contract <topic>` retrieves one embedded procedure without reading the live home or loading other procedures.
See [Loading and installation](contract/ownership.md#loading-and-installation) for how references and skill entry points reach source checkouts and installed homes, and the [legacy checkout activation boundary](contract/ownership.md#legacy-checkout-activation) before claiming that an existing home's context changed.

**Skills.**
Codex scans, in order: the project's `.codex/skills` directories (nearest first), `~/.codex/skills`, `~/.agents/skills`, its system skills, plugins, and the project's `.agents/skills` from the root down to the working directory.
It removes duplicates by `SKILL.md` path, never by name, so the same skill at two paths is listed twice, and a bare `$name` mention of an ambiguous name is ignored.
Codex already reads the project's `.agents/skills`, so a `.codex/skills` junction to it only adds a second route to the same skills; `install.cmd -Dev` no longer creates one and removes the one an earlier bootstrap made.

**Prompts.**
Codex 0.154 has no loader for `~/.codex/prompts`; commands reach Codex as skills or plugins.

**Hooks.**
Codex reads `hooks.json` and the `[hooks]` table of `config.toml` from each enabled layer: system, user, and each trusted project `.codex`.
A worktree takes its project hooks from the main checkout's `.codex`.
A hook runs only when its hash is trusted in the user configuration (review it in `/hooks`).
A Codex session the fleet starts, the CEO's included, takes the board's native hooks as `-c` overrides of its own launch, and `goblins hooks install codex` writes them into `~/.codex/hooks.json` for one it did not start ([native hook setup](native-board.md#native-hook-setup)).

**MCP.**
Servers come only from `[mcp_servers]` in the `config.toml` layers; a project `.mcp.json` is never read.
A Codex goblin therefore starts none of them: spawn and switch read each server the operator's `config.toml` (in `CODEX_HOME`, or `~/.codex`) defines and turn it off with `-c mcp_servers.<name>.enabled=false`.
It gets neither the operator's own Codex servers nor the filtered project configuration spawn prepares.

**Trust.**
Project `.codex` configuration and hooks load only for a trusted project.
Trust is looked up by exact path, and a worktree resolves to its main checkout.

## Pi

**Instructions.**
Pi reads one context file per directory, the first of `AGENTS.override.md`, `AGENTS.md`, `AGENTS.MD`, `CLAUDE.md` and `CLAUDE.MD`: first `~/.pi/agent/`, then every directory from the filesystem root down to the working directory.
It does not stop at the git root, but in a nested worktree it skips the enclosing checkout's file when it has the same name as the worktree's own.
There is no size cap.
`SYSTEM.md` and `APPEND_SYSTEM.md` replace or extend the system prompt; `--no-context-files` turns context files off.

**Skills.**
Pi ranks project skills first (`.pi/skills`, then `.agents/skills` from the working directory up to the git root, both only in a trusted project), then `~/.pi/agent/skills`, then `~/.agents/skills`, then packages.
The first skill with a name wins and later ones raise a collision warning; a linked duplicate of the same directory is dropped silently.

**Prompts, hooks and MCP.**
Prompt templates come from `~/.pi/agent/prompts` and a trusted `.pi/prompts`.
Pi has no hooks file: extensions play that role, from `~/.pi/agent/extensions`, a trusted `.pi/extensions`, settings and packages.
`goblins hooks install pi` writes the CEO's extension to `~/.pi/agent/extensions/goblins-native.ts`.
Pi has no MCP support.

**Trust.**
Pi asks only when the project has `.pi` resources or an `.agents/skills` directory in the working directory or an ancestor; a trusted parent directory covers the folders under it, and spawn answers for a goblin's worktree, which sits outside its project, for that run only.

## What `goblins spawn` adds to a goblin

Everything in the user rows above still loads for a goblin; spawn adds the following on top.

1. **The worktree.** `$GOBLINS_HOME\worktrees\<project folder>\<id>`, detached from the default branch, with its own `.git` file, so project instructions and skills come from the worktree's checkout of the project.
   A goblin working on code-goblins itself therefore reads this repository's `CLAUDE.md` or `AGENTS.md`, which both say it is a contributor, not the CEO.
2. **The pane environment.** `GOBLINS_ROLE=goblin`, `GOBLINS_HOME`, `GOBLINS_STATE_OVERRIDE`, `TEMP`, `TMPDIR` and `GOTMPDIR` in the task's scratch folder, `TMP` in `scratch\.tmp`, the folder every goblin shares, since Git Bash makes the `TMP` of its first shell `/tmp` for every shell of the user, the shared cache roots, and the credentials of the services the task's brief names, which ride the terminal's environment rather than being typed.
   Its `PATH` begins with the task's codex guard folder, `state\codex-guard\<id>`, which the supervisor arms while Codex's included allowance is used up, so a `codex` the goblin starts by name is refused rather than billed to paid credits ([Pausing and automatic resume](contract/dispatch-pausing.md#pausing-and-automatic-resume)).
   After it comes the home's `caches\crawler\bin`, so every goblin, whatever its harness, finds `goblin-crawl`, the [crawler connector](crawler.md), unless its brief writes `connectors: none`.
3. **The launch.** Claude: `--dangerously-skip-permissions --strict-mcp-config [--mcp-config <file>] [--mcp-config <connectors>]`, drawn in the interface the operator's `tui` setting names, as the CEO is, with `CLAUDE_CODE_DISABLE_BG_SHELL_PRESSURE_REAP=1`, so Claude Code does not end a goblin's background shells for low memory, among them its queued `goblins gate turn`: the line ends the run it lets use the machine's spare memory instead ([docs/pipeline.md](pipeline.md#any-command-in-the-line)).
   Codex: `--no-daemon --dangerously-bypass-approvals-and-sandbox -c tui.copy_on_select=always`, so it runs its own app-server under the terminal that started it instead of joining a shared background one an earlier session left running, and it draws on its own full screen and copies what a drag selects when the button is released.
   `--no-daemon` is passed only where the installed Codex's help (`codex --help`, which spawn reads to validate it) lists it, since a Codex without it would refuse the launch.
   Pi: `--tui-mode fullscreen`, where its help offers it, so it draws on its own full screen too.
   Model and effort flags follow the lane table in `data/routing.json`.
   Each harness's trust dialog is confirmed automatically.
4. **MCP.** The token-authenticated subset of the project's `.mcp.json`, written under the task's temporary directory: Claude receives it by flag, and Codex and Pi do not use it.
   A server whose entry holds a value, in a command server's `env` map or in a header, is in it only when the task's record names the server: its brief named it on its `mcp:` line or `goblins auth grant <id> --mcp <server>` added it since, and `goblins auth revoke <id> --mcp <server>` has not taken it out.
   A relaunch writes it again from the project's file.
   A Claude goblin is also handed `connectors.json` beside it, the plugins' browser sign-in connectors it is given that are signed in on this PC ([Credentials by need](contract/authentication-credentials.md#credentials-by-need)).
   Spawn also leaves a copy at the worktree's `.mcp.json` when that path is free, which no harness the fleet runs now reads.
5. **The first message.** "Read the brief at <path> and follow it exactly," followed by the task's [frozen delivery selection](contract/delivery.md#delivery), when present, how to report with `goblins notify` and, in `no-mistakes` mode, the task's frozen pipeline policy.

## The no-mistakes gate

**Why this repository has a `.no-mistakes.yaml`.**
It is this repository's own settings file for the no-mistakes gate, the local pipeline (review, test, document, lint, push, pull request, CI) every change passes before it merges.
Four of its settings shape how the gate runs.
It sets `disable_project_settings: true`, so the gate's reviewers and fixers never load this repository's `AGENTS.md` or `CLAUDE.md` as project instructions and keep their assigned gate phase separate from the project's operating contract.
It sets how many automatic fix rounds review, rebase and CI may take, and names no test or lint count, so the machine config that the home's pipeline policy sets governs both.
It sets `rebase.strategy: merge`, so the gate's rebase step merges a moved main into the branch instead of replaying the branch's commits onto it.
A published branch is kept current by merging main in, and a replay drops that merge's resolution, conflicts where the branch head merges cleanly and needs a force-push to publish; a merge keeps the reviewed head as its first parent, publishes as a fast-forward and still stops on a real conflict (issue 1949).
It carries the review instruction that asks whether a change is reached by its tests through the real caller, as `review.path_instructions` scoped to the Go, TypeScript and TSX files a change touches.
That instruction is adapted, in this repository's own words, from the ECC library at [`affaan-m/ecc`](https://github.com/affaan-m/ecc) commit `d2ef2680594f9a17526a6e1a2e18b3d242c5d17b`: the test-analysis idea in its `agents/pr-test-analyzer.md`, and its `skills/ai-regression-testing/SKILL.md` and `rules/common/code-review.md` where they bear on the same question.
Nothing from that repository is installed, copied or executed here.
The gate trusts this file from the default branch, so a pushed branch can neither add nor weaken the review rules that review it, and `goblins pipeline run` refuses to start a run in a repository without it.

**What a gate agent reads.**

1. `config.yaml` in the gate's home (`NM_HOME`, else `~/.no-mistakes`; [goblins dev-drive move](commands/dev-drive.md) moves it): the agent chain, each agent's arguments, automatic fix limits and timeouts. From pipeline policy v6 a run the CEO drives carries its own chain as a launch selection, and this file's chain serves only the other runs.
2. The repository's `.no-mistakes.yaml`, from the trusted default branch.
3. For a CEO-managed task, `goblins pipeline run` first checks the task's frozen policy snapshot (`state/tasktmp/<id>/pipeline.json`, taken from `config/pipeline.json` at spawn) against the live configuration and refuses on drift.
4. The agent then runs in the gate's own worktree with `NO_MISTAKES_GATE=1`, and with project instructions neutralized: Claude through `--setting-sources`, Codex through `project_doc_max_bytes=0`, and Pi through `--no-context-files`.
   With the setting on, the gate refuses any other agent, because it cannot neutralize one.
5. User-level files still load: the agent's global instructions, rules, skills and hooks.

## The CEO's memory

The Claude SessionStart hook prints the [brief startup digest](commands/session-start.md) only in the CEO's own session and names `state/session-digest.md` for the remaining context.
Before a Claude CEO compacts, `goblins hook pre-compact` writes `state/compact-checkpoint.md` from the fleet's disk state: each goblin and its last three status lines, lifecycle holds and AFK mode, open Command Center items and unanswered goblin questions, the goblins waiting on the CEO, unacknowledged wakes, and the newest `data/ceo-handoff-*.md` by modification time.
It runs only for the live session that holds the primary home's lock, produces no output, and never blocks compaction.
After compaction the brief digest names that checkpoint first under READ THIS NEXT, or says it is missing, unreadable or older than fifteen minutes.
The checkpoint warns that holds declared only in conversation are absent; the CEO's own handoff must record them.
Re-run `goblins install` to register the PreCompact hook; this change needs no supervisor restart or new terminal hosts.
A Codex or pi CEO gets the same checkpoint through its native hooks, which only spool the event: as the supervisor ingests Codex `PreCompact` or pi `session_before_compact` it writes the checkpoint, for the registered CEO while that CEO holds the primary home's lock.
As it ingests Codex `PostCompact` or pi `session_compact` it queues one `check` wake that names the checkpoint, or says no fresh one was written, and types it into the idle CEO like any other wake; a replayed event queues nothing new.
A goblin's compaction, or one in a session that does not hold the home, writes nothing and wakes no one.
A Codex CEO's launch carries these events, or, in a home whose paths a Codex hook cannot hold, `goblins hooks install codex` adds them ([native hook setup](native-board.md#native-hook-setup)), and Codex runs them only once they are trusted in `/hooks`; re-run `goblins hooks install pi` to add them for a pi CEO.
The `state/session-digest.md` file holds the last composed long digest; the [memory contract](contract/memory.md#owners-and-startup) owns source validation, delivered ranges, retrieval and legacy behavior.
Apart from the shipped lane table, `data/routing.json`, `data/` is the operator's private fleet state and never part of this repository.
A Claude CEO also loads its auto-memory index for the folder it runs in, which is Claude Code's own and stays authoritative for a Claude Code CEO; a CEO in another harness or another folder never sees it.
Importing that memory into the shared home follows the [`goblins home migrate` reference](commands/home/migrate.md).
The `stow` skill owns combined memory curation, declared-tier capture, corrections and open work held in this session; directives stay word for word and individually approved pinned offloads are separate from the pass.
The [memory contract](contract/memory.md) defines selective retrieval, lossless dry-run plans and complete startup accounting for all three harnesses, including global rules, skill discovery index, brief and emitted digest.
The `project-check` skill assesses what the home knows about one project through `goblins project check`, and names no tool of one harness, so it reads the same in all three.

## Third-party skills

The tools the fleet drives publish their own skills, and this repository does not copy them.
Install each once at user scope with `npx skills add kunchenguid/<tool> --skill <tool> -g`, so Codex and Pi find it in `~/.agents/skills` and Claude Code in `~/.claude/skills`; both installs in [the installation guide](https://github.com/fpresta0607/code-goblins/blob/main/docs/install.md) add all three for you.

A copy inside this repository would reach only sessions opened in this checkout, never a goblin working on another project, and would compete with the user copy under the collision rules above.
`goblins doctor` checks that these tools are installed but not yet that their skills are; checking for each skill at user scope is a natural next addition to it.

## Keeping it clean

- One skill, one directory: a skill this repository owns lives in `.agents/skills/` in the source and is installed once, into `~/.agents/skills`, with a junction from `~/.claude/skills`, and a third-party skill is installed once at user scope from its owner.
- `goblins doctor` prints where each harness keeps its configuration and skills, and flags a skill kept as a real folder in more than one skills folder, a junction whose target is gone, and a harness folder that is missing.
- A rule every harness should follow belongs in the global instruction file each harness reads (keep those files identical with hardlinks), not in `~/.claude/rules`, which only Claude reads.
- `SessionStart` output is paid for in every session and every goblin; a hook that repeats a skill description adds cost and nothing else.
- Keep `AGENTS.md` below 30 KiB so the complete shared core fits the smallest default project-instruction budget.
