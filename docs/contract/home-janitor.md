## The janitor

The watcher runs the janitor in the background at most once an hour and keeps its record in `state\janitor.json`, which `goblins runtime`, the session digest and the board read.
When free disk on the home's drive or its Dev Drive falls under the clean mark, `disk_clean_gb` or `disk_floor_gb` when that is higher, since the last pass read it at or above, the watcher runs the janitor at once, and every pass under the mark frees what is safe sooner, as the bullets below say.
Every check that decides a removal refuses when it cannot read what it checks, and it never touches Docker volumes, the Overlord's checkouts, caches outside the home, or uncommitted work; work not on a project's default branch is kept as a local tag, `archive/<branch>`, before its worktree goes.
Only an installed home's janitor that reads its own `state` folder sweeps at all, since it judges what is a task's by that state's records while it finds what it sweeps from the home's root, its Dev Drive folder and the machine; any other run sweeps nothing and says so in its record.
A run under the home with `GOBLINS_STATE_OVERRIDE` naming another state, or a home that is not installed on the same Dev Drive folder, has none of the records of the tasks those folders hold, and on 2026-12-02 one such run removed two paused tasks' worktrees (#3237).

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
  It is proven the terminal's own exactly as a pause proves it ([Pausing and automatic resume](dispatch-pausing.md#pausing-and-automatic-resume)): by the terminal's mark, by its place in the task's folders, or by a parent that is the terminal's own.
  A machine service, a gate's agent and a desktop program the Overlord uses are never among them.
- A detached tree of a terminal that still runs, one whose parents no longer reach the terminal's host, is ended once its goblin has rested and the tree has done nothing, both for an hour, which takes two sweeps.
  A tree did something when a process joined it or left it, or when the processes it still holds used a tenth of a second of processor time between them.
  It is never judged by its processes' time added up, which falls when one that used the processor exits.
- A terminal a pause, a resume, a stop, a switch or a cleanup is changing is left to that command.
