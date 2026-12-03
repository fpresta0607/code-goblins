## The CEO home

This contract continues in [The janitor](home-janitor.md) (`goblins help contract home-janitor`) and [Cache trimming and disk reports](home-janitor-caches.md) (`goblins help contract home-janitor-caches`).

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
| `state\` | The fleet's own record, which `goblins` writes and you never edit: task records, status logs, the wake queue and the board's database; `harnesses.json`, where each harness keeps its configuration and skills; `janitor.json`, the janitor's last sweep; `services.json`, the local services stacks `goblins services` holds for tasks; `accepted-start-hooks.json`, the start hooks `goblins start-hook accept` let through; `codex-guard\`, each live task's [codex guard](dispatch-pausing.md#pausing-and-automatic-resume); `archive\`, each retired task's text record; and `backups\`. |
| `data\` | Your data, laid out as the next table shows. |
| `config\` | `pipeline.json`, the gate policy, and `fleet.json`, the fleet's settings: `memory_floor_gb` (4, the free memory and commit under which nothing starts and the supervisor pauses a goblin), `disk_floor_gb` (15, checked on the home's drive and on its Dev Drive), `disk_wake_gb` (10), `disk_clean_gb` (25, the clean mark, under which the janitor frees what is safe at once, never under `disk_floor_gb`), `caches_cap_gb` (20), `caches_tight_cap_gb` (10, the caches' cap under the clean mark), `goblin_disk_gb` (5, what one live goblin's worktrees or scratch folder may hold before it is told to clear what it can rebuild), `stale_work_days` (7, the days a paused task or held backlog row may go without activity before the work review calls it stale, at least 1), `conversation_days` (7, the days nothing may be written in a harness's conversations held in a working folder of the fleet's before the janitor removes them, at least 1), `temp_patterns`, the fleet's temporary folders the janitor removes (see [The janitor](home-janitor.md#the-janitor)), `github_owners`, the organizations whose repositories the fleet owns beside the account `gh` works as, and `weekly_floor_percent`, the percent of `claude`'s and `codex`'s weekly allowance the fleet keeps back (5 unless set, read and set with `goblins allowance-floor`), and `claude_accounts`, the Claude accounts Claude goblins run on, each a name and its own Claude Code folder, added with `goblins accounts add`, and `openrouter_cap`, what goblins may spend over OpenRouter, `monthly_usd` in a month and `task_usd` on one task, set with `goblins openrouter-cap`, without which the lane table's last resort lane takes no work. No setting counts goblins: memory alone decides how many run, and `goblins install` and `goblins update` take a `max_live_goblins` an older build left there out of the file and say so, since this build refuses a key it does not read. `dev-drive.json`, which `goblins dev-drive move` writes, names the folder on a Dev Drive that holds the next three rows' folders instead of the home. |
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
