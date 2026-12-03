## The CEO home

`$GOBLINS_HOME` is the one folder that holds everything the fleet writes: `%LOCALAPPDATA%\CodeGoblins`, or `$XDG_DATA_HOME/code-goblins` or `~/.local/share/code-goblins` on Linux and macOS, for every install, from the desktop installer, the one-line install or `goblins install` run in a checkout alike, unless `GOBLINS_HOME` names another folder.
New installations keep the home outside the source checkout; existing checkout homes follow the [legacy checkout activation boundary](ownership.md#legacy-checkout-activation).
The home is local and private by default, and nothing in it is pushed anywhere.
`goblins install` keeps the home, and the Dev Drive folder its worktrees, scratch and caches moved to, open only to the account it runs as, SYSTEM and Administrators, and so does `goblins dev-drive move` for the folder it makes: a folder made under a drive's root, as a home `GOBLINS_HOME` puts there or the Dev Drive folder is, lets Authenticated Users modify it, so any second account on the machine could read and write the fleet's records and every goblin's work.
The first install that narrows a folder walks everything in it, which takes minutes for a folder holding hundreds of thousands of files, and an install that finds it narrowed reads only the folder itself.
A file or folder in it whose access list the install may not change, such as one an elevated program made, keeps its access with everything it holds: the install names the first few, finishes, and leaves `.ceo-narrowing-unfinished` in the folder so the next install narrows it again; the move records the move all the same, says so and exits 1, and the next install or move narrows the folder again.
On Linux and macOS the install gives the home and its folders mode 0700 instead, open only to the account it runs as, which shuts out what they hold without changing or walking it.
It is laid out the same way on every machine:

| Path | What it holds |
| --- | --- |
| `bin\` | `goblins.exe` and the desktop window, on PATH. Build retention follows the README's build update guidance. |
| `state\` | The fleet's own record, which `goblins` writes and you never edit: task records, status logs, the wake queue and the board's database; `harnesses.json`, where each harness keeps its configuration and skills; `janitor.json`, the janitor's last sweep; `services.json`, the local services stacks `goblins services` holds for tasks; `accepted-start-hooks.json`, the start hooks `goblins start-hook accept` let through; `resource-watch.json`, the last hour of the supervisor's [watch of the machine](../native-board.md#the-watch-of-the-machine), which `goblins doctor` prints; `codex-guard\`, each live task's [codex guard](dispatch.md#pausing-and-automatic-resume); `archive\`, each retired task's text record; and `backups\`. |
| `data\` | Your data, laid out as the next table shows. |
| `config\` | `pipeline.json`, the gate policy, and `fleet.json`, the fleet's settings: `memory_floor_gb` (4, the free memory and commit under which nothing starts and the supervisor pauses a goblin), `disk_floor_gb` (15, checked on the home's drive and on its Dev Drive), `disk_wake_gb` (10), `disk_clean_gb` (25, the clean mark, under which the janitor frees what is safe at once, never under `disk_floor_gb`), `caches_cap_gb` (20), `caches_tight_cap_gb` (10, the caches' cap under the clean mark), `goblin_disk_gb` (5, what one live goblin's worktrees or scratch folder may hold before it is told to clear what it can rebuild), `stale_work_days` (7, the days a paused task or held backlog row may go without activity before the work review calls it stale, at least 1), `conversation_days` (7, the days nothing may be written in a harness's conversations held in a working folder of the fleet's before the janitor removes them, at least 1), `default_answer_minutes` (10, how long a goblin's low-stakes question waits for the CEO before the supervisor takes the goblin's own recommendation, 0 for never), `temp_patterns`, the fleet's temporary folders the janitor removes (see [The janitor](#the-janitor)), `github_owners`, the organizations whose repositories the fleet owns beside the account `gh` works as, and `weekly_floor_percent`, the percent of `claude`'s and `codex`'s weekly allowance the fleet keeps back (5 unless set, read and set with `goblins allowance-floor`), and `claude_accounts`, the Claude accounts Claude goblins run on, each a name and its own Claude Code folder, added with `goblins accounts add`, and `openrouter_cap`, what goblins may spend over OpenRouter, `monthly_usd` in a month and `task_usd` on one task, set with `goblins openrouter-cap`, without which the lane table's last resort lane takes no work, and `resource_lines`, the lines of the supervisor's [watch of the machine](../native-board.md#the-watch-of-the-machine), each a measure's line past which it wakes the CEO: `processor_busy_percent` (90, the performance cores busy, more than 0 and at most 100), `memory_free_gb` (6, the less of free memory and free commit), `file_access_ms` (1000, one look at a drive's folder), `gate_wait_minutes` (30, the longest wait in the heavy line) and `gate_reply_ms` (1000, the gate daemon's answer to a health call), each more than 0, a line the file leaves out keeping its default. No setting counts goblins: memory alone decides how many run, and `goblins install` and `goblins update` take a `max_live_goblins` an older build left there out of the file and say so, since this build refuses a key it does not read. `dev-drive.json`, which `goblins dev-drive move` writes, names the folder on a Dev Drive that holds the next three rows' folders instead of the home. |
| `worktrees\<project folder>\<task id>\` | Each goblin's git worktree of a checkout, with its extra worktrees, `<task id>-<name>`, beside it, or in another project's folder for an extra of that project. A task an older build spawned keeps the worktree its record names, under its project's `.worktrees`. Whatever removes a goblin's folders, `goblins cleanup`, `goblins worktree remove`, a failed spawn's teardown, the janitor, `goblins reap` or `goblins uninstall`, removes a link in them as a link and never what it points at, and removes a worktree as `goblins cleanup` does. |
| `scratch\<task id>\` | Each goblin's `TEMP`, `TMPDIR` and `GOTMPDIR`: its build output, test homes, logs and whatever its tools put in a temporary folder, which go with the task. |
| `scratch\.tmp\` | Every goblin's `TMP`, the one temporary folder they share and the one nothing removes: Git Bash makes the `TMP` of its first shell `/tmp` for every shell of the user, so it can be no task's folder ([Dispatching](dispatch.md#dispatching)). What asks Windows for the temporary folder lands here, as a Go program's `os.TempDir` does, while a Go test's `t.TempDir()` follows `GOTMPDIR` and stays with its task, and the janitor removes the ones `temp_patterns` names a day after their last write. |
| `caches\` | The package caches every goblin shares, one folder per tool, kept under `caches_cap_gb`. With a Dev Drive, `worktrees\`, `scratch\` and `caches\` are in `CodeGoblins\` at its root for every goblin started since the move, and a goblin started before keeps its folders here until it ends. |

The target for a home is small: the binaries, records under 200 MB, capped caches, and about 0.2 GB for each running goblin, which leaves when its work merges.
`goblins runtime` shows what each bucket holds, beside the gate's home by folder and each harness's data folder with the fleet's conversations among it, as the janitor last measured them, and what its last sweep freed by kind; the session digest's `STORAGE:` line says it in one line.
`data/` is your data, laid out the same way in every home:

| Path | What it holds |
| --- | --- |
| `data/backlog.md` | Open work in three sections. `## Queued` is work waiting to start, and `tasks-axi` manages its rows; they are in priority order, top first, so dispatch from the top. The Supreme Overlord reorders them by dragging Tasks on the board, which moves each row with its indented detail lines and changes nothing else in the file; the row of a task that already has a live task record is in progress, not queued, and stays where it is. `## Parked` is work set aside on purpose: nothing lists it as work to start, and moving a row back under Queued revives it. A row parked in place with `(hold-kind: parked)` counts as parked too. `## Done` is finished work: when cleanup retires a delivered task, its row moves there by itself with its detail lines. tasks-axi moves the oldest Done rows to `data/done-archive.md`, where a row still closes its task, so a brief closed without a dispatch, as one folded into a group, is not read as queued once its row moves there. |
| `data/overlord.md` | The Supreme Overlord's standing directives, word for word. |
| `data/memory/` | The CEO's memory: `MEMORY.md`, its index, and one file per fact (see [Memory](../../AGENTS.md#memory)). |
| `data/memory-archive.md` | Recoverable history governed by the [memory contract](memory.md). |
| `data/memory/startup.json` | Verified warm ranges and cold routes over original source owners, optional memory layers, derived by `goblins memory sync`; see [memory](memory.md). No automatic legacy migration. |
| `config/startup-memory-budget`, `config/startup-context-budget` | Estimated-token allowances for combined memory and complete captured startup packages; see [budgets](memory.md#budgets-and-exceptions). |
| `data/routing.json` | The execution lanes, yours to tune. |
| `data/projects/<project>/` | One folder per project, named for its checkout's folder: `auth.json`, `worktree.json`, `project.json` and `services.json`. |
| `data/<task>/` | One folder per task that is queued or under way: `brief.md` (what to do), `report.md` (what a scout found or a ship task delivered), `decisions.md` (the rulings made for it, each with its date) and `deliverables/` (files handed to the Overlord). |
| `data/archive/finished/<task>/` | A finished task's folder. |
| `data/archive/parked/<task>/` | A brief set aside before it was dispatched. |
| `data/archive/filed.md` | Every move filing made, and any pass that failed or was cut short. |
| `data/archive/backlog-history.md` | The backlog's history: notes and sections that are over, moved out of `backlog.md` with their headings, so a read of the backlog reads only work. |

The supervisor files a laid-out home's data every ten minutes, so finished and abandoned work leaves `data/` without anyone asking:

- A finished task's folder moves to `data/archive/finished/<task>/`.
  Finished means no task record is left in `state/`, a status log or a state archive entry shows the task was dispatched, and its brief has not changed since; a brief written again for the same id is a new brief.
- A brief nothing ever dispatched moves to `data/archive/parked/<task>/` once it has sat unchanged for three days, or as soon as a `## Parked` row names it, and gets a `## Parked` row saying where its brief went, so the board stops showing it as Queued.
- A finished folder stays while an open backlog row names it by task id, or while anything still read names a path into it, such as `data/<task>/handoff.md`: the open rows of `backlog.md` with their detail lines, `overlord.md`, both memory folders (`data/memory/` and Claude Code's own), the brief of every live or undispatched task, and every open Command Center question, review item and run card.
  An open row is a row under any heading but `## Done` that is not checked off; a Done row, a checked row, and the notes and history between rows name what is over, so they keep nothing.
  A finished folder kept in place is still read, so what its own `brief.md` and `handoff.md` name by path stays too, and so on.
  A day after, the janitor trims it as it trims a filed one, keeping too what the text that keeps it names by path at the folder's top, such as `data/<task>/shots/` for `data/<task>/shots/before.png`.
  A brief with a queued row is queued work however old it is.

To revive a parked brief, move its folder back to `data/<task>/` and its row back under `## Queued`.
A folder a process holds open stays put for the next pass, and the failure is written once in `data/archive/filed.md`.
A pass files at most a hundred folders, so a home that fell behind is caught up a step a pass, and a pass cut short says so once in `data/archive/filed.md` and leaves the rest for the next.
`state\filing.json` keeps the last pass, when it started, what it filed, how many folders wait, why it could not file and every folder it left in place and why, so a supervisor that restarts waits out the ten minutes from there, and `goblins runtime` shows it beside the janitor's sweep.

`goblins install` lays out a new home's `data/`, and repairs a laid-out one by creating what is missing without overwriting any file; `data/.layout` marks a folder it laid out.
A `data/` that already held work before this layout existed is left exactly as it is, because laying it out would move the operator's files.
`goblins home migrate` lays out such a home, and only on its owner's word: see the [command reference](../commands/home/migrate.md).
Keeping `data/` in a private repository of your own, as a backup, is an opt-in and never a requirement: the fleet works the same without one.
`data\.gitignore` keeps binaries, archives and logs out of such a backup: `goblins install` adds its block of patterns once and keeps every line you wrote.

### The janitor

The watcher runs the janitor in the background at most once an hour and keeps its record in `state\janitor.json`, which `goblins runtime`, the session digest and the board read.
When free disk on the home's drive or its Dev Drive falls under the clean mark, `disk_clean_gb` or `disk_floor_gb` when that is higher, since the last pass read it at or above, the watcher runs the janitor at once, and every pass under the mark frees what is safe sooner, as the bullets below say.
Every check that decides a removal refuses when it cannot read what it checks, and it never touches Docker volumes, the Overlord's checkouts, caches outside the home, or uncommitted work; work not on a project's default branch is kept as a local tag, `archive/<branch>`, before its worktree goes.

- A worktree in the home's `worktrees` folder that no task records goes once its work is safe: clean and on the default branch, or clean with commits of its own, first kept as an archive tag.
  One holding uncommitted work is never touched and is reported.
  A worktree a project registers away from those folders, which a harness's own tooling left in a checkout or a scratchpad and no task of this home records, goes by the same rule.
  A worktree a live session may still be using is kept and named in the record with why, and one in a checkout is left out of the strays, while one in the home is still reported: one a process works in, one a process works anywhere in a folder of the same repository that holds it, as a session's subagents each work in a worktree under the session's checkout, and one whose HEAD, index, HEAD reflog or a file git sees in it, tracked or untracked, changed within the hour.
  A worktree in the home also waits an hour from when it was made, since a spawn makes it a moment before its record, while one in a checkout is dated by its last change alone.
  A worktree an older build put in a checkout's `.worktrees` is only reported, however clean, and only when this home's records name it, as `goblins reap` finds it: it is found through a checkout every home on the machine shares, and `goblins cleanup` or `goblins reap` retires it.
- Build cleanup follows the README's build update guidance.
- A folder that `temp_patterns` names, in the machine's temporary folder, in `scratch\.tmp` or in the gate's `tmp`, which every gate run's agents and checks have as their own and nothing of the gate's sweeps, and a finished task's scratch folder, go once nothing in them was written for a day, no running process names them and no running Git Bash has them as `/tmp`.
  A folder holding a git repository, or a checkout linked to one, is kept and reported, while a checkout whose `.git` file names a gitdir under that very file, which cannot exist, is linked to none and goes like any other: fallow audit leaves its base checkouts so, hundreds of them in the gate's `tmp`.
  Under the clean mark a finished task's scratch folder goes once nothing in it was written for an hour, since a spawn makes the folder a moment before its record.
  A finished task's scratch folder is kept, however old and however tight the disk, while an open backlog row, `overlord.md`, a memory file, the brief of a live or undispatched task, an open Command Center card or question, a pending wake or the status log of a task the home still records names a path in it, written as Windows or as Git Bash writes it, and none goes when what names them cannot all be read.
  `scratch\.tmp` itself, the folder every goblin's `TMP` names, is never removed, whatever is in it.
  A folder that is still `/tmp` for a running Git Bash, as the scratch folder of a goblin started before `TMP` named the shared folder can be, is kept and reported until the last shell of that Git Bash ends: the janitor asks each running Git Bash by its own `cygpath`, which changes nothing a running shell sees, and when one cannot be asked no temporary folder goes.
  `goblins cleanup` and a failed spawn's teardown leave such a scratch folder the same way and say so.
- A retired task keeps its text record: a day after cleanup archived it, its folder in `state\archive` keeps its Markdown, plain-text and status files and loses its scratch, logs, build output and evidence, and once filing moves its data folder to `data\archive\finished`, or keeps it in `data` because something still names it, that folder keeps the same and its `deliverables`.
  A document handed to the Overlord with `goblins deliver` is kept in `state\reviews` either way.
  A folder holding a git repository is never trimmed and is reported.
- `state\backups` keeps the newest two backups of each kind.
- A harness's conversations held in a working folder of the fleet's, under the home's `worktrees` or `scratch` folders or the gate's `worktrees`, go once nothing in them was written for `conversation_days`: Claude Code's folder for that working folder under its `projects`, pi's under its `sessions`, and each Codex rollout under its `sessions` or `archived_sessions` that names it, each harness's data folder found as `harnessmap` finds it.
  A conversation stays, however old, while a task the home records, live or paused, works in that folder or one inside it, while a task's record names its session as the one it resumes, and while the working folder itself is still there, as a worktree no task records or a gate run's checkout the gate keeps.
  A conversation held anywhere else, as the Overlord's own sessions in his checkouts and the CEO's in the home, is never looked at, and none goes while a task record or a folder that decides it cannot be read.
  Each removal is in the sweep's record with its size, and each harness's data folder is measured with the fleet's conversations among it.
- What an earlier move of the gate's home onto the Dev Drive left there and no gate home uses goes: the copy a move ended outright or undone left in the gate's folder on the Dev Drive, which the move's marker names, less every folder a link of the gate's home leads to, and each `no-mistakes.left-*` folder a move set aside beside it.
  Nothing goes while a move holds its lock, while the gate's home is on the Dev Drive or is a junction to it, or while the user's `NM_HOME` names the Dev Drive.
  The copy goes only when the move's marker names it and it holds none of a daemon's own files, `socket`, `daemon.pid` or `daemon.lock`: a copy a move by hand made stays, and so does one a daemon has run in.
  A `no-mistakes.left-*` folder needs no marker, since it holds only what a move set aside, which the old home holds newer.
  A move that fails removes such a copy rather than putting it back.
- A local services stack `goblins services` started that no live task holds is stopped, keeping its named volumes, and so is the Docker engine goblins started for it once nothing it did not start runs on it.
- A browser session's folder under `.chrome-devtools-axi\sessions` in the user's profile goes once the bridge its pid file names no longer runs and nothing wrote to it for a day.
  One that holds anything but the tool's own three files is never touched.
- Nothing of a goblin that works is idle, however still it sits.
  Every background command a harness starts through Git Bash is detached from its terminal's host, and nothing the sweep can read says which of them the goblin still waits on: a gate waiter that blocks for hours, a watch on a quiet file, a test it reads from.
  They end with the goblin, at its pause, stop, cleanup or relaunch, and show on the board under it meanwhile.
  A goblin works unless both hold: the last outcome it reported is `done` or `failed`, and the monitor reads it at its prompt with no turn in progress and nothing asked.
  The CEO's terminal and a run item's always work, and so does a goblin whose state cannot be read.
- The browser bridge of a running terminal whose goblin has delivered and rests is ended once the rest and the bridge's disuse have both lasted an hour, by when the tool last wrote the session's files.
  A bridge keeps its page drawing whether or not anything drives it, so its processor time never says it is idle.
- A process a terminal of the home left running is ended once the terminal has no host: a goblin's, the CEO's or a run item's, whether it was paused, retired or failed.
  A pause, a stop, a cleanup and a relaunch each end what their own goblin left, so this pass ends what one of them ran out of time on, and what a goblin that failed left.
  It is proven the terminal's own exactly as a pause proves it ([Pausing and automatic resume](dispatch.md#pausing-and-automatic-resume)): by the terminal's mark, by its place in the task's folders, or by a parent that is the terminal's own.
  A machine service, a gate's agent and a desktop program the Overlord uses are never among them.
- A detached tree of a terminal that still runs, one whose parents no longer reach the terminal's host, is ended once its goblin has rested and the tree has done nothing, both for an hour, which takes two sweeps.
  A tree did something when a process joined it or left it, or when the processes it still holds used a tenth of a second of processor time between them.
  It is never judged by its processes' time added up, which falls when one that used the processor exits.
- A terminal a pause, a resume, a stop, a switch or a cleanup is changing is left to that command.
- `caches` is trimmed back under `caches_cap_gb` with each tool's own prune (`uv cache prune`, `pnpm store prune`, `npm cache verify`, `go clean -cache`, `go clean -modcache`), the tool used longest ago first; Playwright's browsers are measured and never deleted.
  Under the clean mark the cap is `caches_tight_cap_gb`, or `caches_cap_gb` when that is lower.
  First the sweep removes the entries of Go's build cache that Go has not used for a day, or for an hour under the clean mark, one by one, as Go's own daily trim does, which runs beside other builds, so this needs no turn in the line.
  Under the clean mark, Go's build and module caches are left out of the trim, the build cache's entries and both prunes, while a Go command runs on the machine, a build or a test that trimming them can break, and while the process list cannot say none does; the sweep notes it.
  Go's two prunes delete their whole cache, so each prune starts only while the machine's heavy line has one slot that no run holds or waits for, and runs as `goblins gate turn --as "the janitor, pruning the <tool> cache" --wait 30s -- <prune>`, whose turn no run that waits its turn builds beside, and which the line reclaims if it dies.
  A run that takes the line between that read and the prune's turn keeps the prune waiting 30 seconds at most, after which it runs nothing and the sweep trims no further, leaving the rest to the next sweep.
  The removal of the home's old caches after a move to a Dev Drive starts each folder only while the line is free the same way, though a run that takes its turn once a removal has started is not stopped.
  A sweep that finds the line not free, or a line of two slots, deletes no more and leaves the rest to the next sweep.
  It notes why, and `goblins runtime` shows the sweep's notes.
  A run outside the line, as a test run by name, is not seen and can build beside a prune.
- A bucket holding an entry the sweep cannot read, as a folder another account owns, is named under `goblins runtime`'s table of buckets, since its size, and the home's, is then only what could be counted.
  The sweep notes when the caches could not all be read, as their size against `caches_cap_gb` is then a lower bound.
- It measures the gate's home, where the gate keeps the repositories it gates and a checkout for each run: the folder the gate runs from, and the gate's folder on the Dev Drive when that is another, as a home moved there by hand reaches it through junctions.
  The gate's own daemon trims that home, and the janitor removes only the fleet's temporary leaks in its `tmp` and what earlier moves of it left on the Dev Drive, as the bullets above say; the `disk_low` wake shows what it holds beside the home's buckets, and `goblins runtime` shows it by folder.
  It counts, in the folder the gate runs from, the checkouts of runs the gate's database records as completed whose `worktree.retention`, 24 hours unless its `config.yaml` says otherwise, counted from when each was last written, ended before a gate run last finished, apart under a repository folder that is a junction, which the gate's reaper skips, and under one of its own; a failed or cancelled run's checkout the gate may keep on purpose, for work it could still continue, and is not counted.
  The gate's reaper runs at its daemon's start and as each run finishes, never on a timer, so a checkout whose retention ended after the last run finished, as after a quiet night, is one the reaper has not had a turn at yet and is not counted.
  A `worktree.retention` of `unlimited` or 0 keeps every checkout, and then none is counted.
  The supervisor raises one `disk` wake, `gate_growth`, naming each cause, when it finds one it had not woken for, and again only after a pass finds that cause gone and a later one finds it back.
  It files the junction cause as a root issue on the gate's repository, whose dedup turns a repeat into a dated comment on the open issue.
  A completed run's checkout under the gate's own folder is one the gate's current source removes itself, so the wake says to check the installed gate's version and its daemon log, and to file what that shows.
- A live goblin whose worktrees or scratch folder the last pass, made since the task was first spawned, measured over `goblin_disk_gb` is told once, by the supervisor, while its terminal runs, to clear what it can rebuild and keep every file its reports, cards and questions name, and all uncommitted work.
  A paused goblin is told once it runs again, a later task under the same id is told again, and a send that reaches no terminal is tried on the next two readings and then reported.
  The fleet never removes a live or paused task's worktree or scratch folder on its own.
- It reports, and wakes the CEO with an `orphan` wake when it reports something it had not reported before: a worktree no task records, a new folder or file in the projects root that is no checkout, a retired task's folder it would not trim, and a `data` folder over 200 MB.
  The report of a `data` folder over 200 MB names its five largest folders and why filing leaves each where it is.
  It reports `data/backlog.md` too when its sections but `## Queued`, `## Parked`, `## In flight` and `## Done` that hold no open row pass 64 KB, with their size and five largest sections: history, which belongs in `data/archive/backlog-history.md`.
  It moves none of it, since such a section can hold open work written as prose, which belongs in a row.
- It names, and never ends, the processes nothing proves the fleet's own: a browser bridge with no mark whose parent is gone, and a gate agent's process whose gate is gone.
  They reach you as one `orphan` wake for all of them, raised once for each process, with its pid, its age, the memory of its tree and its command, with the value of any argument named as a secret left out.
  End by pid what is the fleet's leftover and leave what is the Overlord's.
  Nothing about the sweep is shown to him.
