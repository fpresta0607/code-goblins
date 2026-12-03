## Dispatching

This contract continues in [Briefing and checking the area](dispatch-brief.md) (`goblins help contract dispatch-brief`), [Helper workers, worker names and switching](dispatch-workers.md) (`goblins help contract dispatch-workers`), [The fleet never idles](dispatch-idle.md) (`goblins help contract dispatch-idle`), [Pausing and automatic resume](dispatch-pausing.md) (`goblins help contract dispatch-pausing`), [Resume order and admission](dispatch-resume.md) (`goblins help contract dispatch-resume`) and [Model routing](dispatch-routing.md) (`goblins help contract dispatch-routing`).

`goblins spawn` is the only way to start goblin work.
It validates the id and mode before touching anything, refuses before starting anything while free memory or free disk is under its floor, naming what is free and the floor, acquires a fresh git worktree of the project at `$GOBLINS_HOME\worktrees\<project folder>\<id>` (never the primary checkout, which gains no folder and no file), gives it a scratch folder at `$GOBLINS_HOME\scratch\<id>` that its `TEMP`, `TMPDIR` and `GOTMPDIR` point to, with its `TMP` pointing to `$GOBLINS_HOME\scratch\.tmp`, the one folder every goblin shares, provisions it per the project's worktree manifest (its own read-only copy of each config file the manifest names and of no other, linked dependencies, the token-authenticated subset of the project's `.mcp.json`), starts the goblin's own native terminal, named by its task id, prepares its environment (worktree location plus harness environment), starts the harness and delivers its brief instruction, and reports `spawned ...` only after confirming the agent is working.
A project whose dependencies are installed ([strategy `install`](worktrees.md#project-worktree-environment)) gets no install from the spawn: the brief instruction tells the goblin to run the install commands in its worktree as its first step, the `spawned` output names them on a `dependencies:` line, and the goblin's card shows `installing its dependencies first` until its own first report.
Those commands only ever install a lock with hashes: a project whose manifest names an install that resolves versions at a package index gets no install step, a dependency list with no lock of its own gets no install of it, the `dependencies:` line says why, and the goblin is told to ask for a lock in a blocked report rather than resolve the versions itself.
Starts take turns on the home's spawn lock only for what must be serial: the id's alias check, the admission that counts running terminals, the worktree and branch, the task record and the terminal's launch.
The credential probes run before the turn, and the harness's startup, the brief's delivery and the goblin's install after it, so a slow start holds up no other start or resume; Resume and the comeback after a restart take the same turn around their terminal's launch only, and are admitted again under it.
A start that finds another start's turn waits for it, says on standard error which start it waits on and since when, and stops after 10 minutes naming that start, which is then stuck rather than slow.
`TMP` is the one temporary variable that is not the task's own, because of how Git Bash decides `/tmp`: its first shell to start while no other runs asks Windows for the temporary folder, which is `TMP`, and that folder is `/tmp` for every Git Bash shell of the user, whatever `TMP` a later one has, until the last of them ends.
A goblin whose `TMP` named its scratch folder made that folder the machine's `/tmp` whenever its shell came first, and cleaning the task up then took `/tmp` from every Git Bash on the machine.
So what asks Windows for the temporary folder in a goblin's terminal, as a Go program's `os.TempDir` and a .NET program do, lands in the shared folder.
Everything else lands in the task's own scratch folder and goes with the task: its build output, its logs, what its shell tools and scripts put in `TEMP` or `TMPDIR`, and the folders a Go test's `t.TempDir()` makes, which follow `GOTMPDIR`.
A goblin started before this keeps the `TMP` it was started with until it is resumed or switched.

- `--brief` must be an absolute path to an existing file that satisfies the [brief readiness contract](../commands/brief.md), or for a helper's spawn the [helper contract](dispatch-workers.md#helper-goblins).
- The brief's Authentication section decides what the goblin can reach under [Credentials by need](authentication-credentials.md#credentials-by-need).
- The brief's Verification section assigns project checks, tier execution and reuse to the [selected validation owner](delivery.md#delivery).
- `--mode` is `no-mistakes`, `direct-PR`, or `local-only`; omitted, [delivery intake](delivery.md#delivery) resolves project posture and concrete change risk, with no-mistakes for missing or uncertain inputs.
  Given, it is the mode the brief's Delivery section names, and a spawn that asks for another is refused.
- Every goblin starts in a native terminal of its own, except a Claude Code goblin its home puts on stream-json pipes ([docs/native-board.md](../native-board.md)).
  A pi goblin starts with `--approve` where its pi advertises it, trusting the folder's project files for that run only, so it never asks.
- Every goblin's terminal names a browser session of its own, `CHROME_DEVTOOLS_AXI_SESSION` set to its task id, and the CEO's is `goblins`. chrome-devtools-axi keeps one bridge and one browser for each session name, so a bridge belongs to one owner and is never the tool's unnamed session, which every program of the user shares.
  The bridge carries its terminal's mark and ends with its goblin at a pause, a stop or the janitor's sweep.
  On a supervisor with a board, `CHROME_DEVTOOLS_AXI_BROWSER_URL` points the bridge at the goblin's own browser, which the supervisor runs so the board can show it.
- Every goblin's first instruction, a helper's and a takeover's too, says that what it starts is its own to end: browsers headless and programs hidden in tests unless a picture needs a window, every start tracked by its pid and ended by that pid, never by its name, and no retry or polling loop without a cap.
  `goblins brief` and the board's Start write the same into a brief's Constraints, and the supervisor tells you what it sees of it ([Supervision](supervision.md#supervision)).
  The first instruction also says that browsers are for people, which a brief does not: a goblin reads what goes straight to an agent, a page, a picture or text, as a file, checks a Scrawl page it wrote with [`goblins page check`](../commands/page/check.md) instead of its own browser, and uses its browser or computer automation only for an end-to-end live test of a UI the Overlord can oversee, a sign-in or credential step that needs a person, or automating a person's procedure.
- A goblin's first instruction, a helper's and a relaunch's too, fits its mode's checks to its own change, which the goblin reads from the change itself: a fix starts from a test that reproduces its bug, seen failing before the fix, a change to a view a person sees runs only the browser tests that show that view, never the whole browser suite, and keeps a picture of each such view before and after, and a change of documentation alone needs no new test beyond those checks.
  A scout, which `goblins spawn` records as a local-only ship task, is known by its brief's `kind: scout` line: its report is its deliverable, so its first instruction gives it no checks to run.
  A goblin of careful work delivered direct-PR, whose brief says `careful: yes`, is told to commit its whole change and audit its diff with its harness's code-review skill, then run [goblins careful](../commands/careful.md) once before its pull request and once with `--reread` after its fixes.
- `--class` is `ordinary` (default), `high-risk`, or `mechanical`; it freezes the task's review repair budget at spawn - two cycles for ordinary and mechanical, three for high-risk - and a running task's snapshot never changes ([docs/pipeline.md](../pipeline.md)).
- `--yolo` lets you decide routine gates inside the Supreme Overlord's request; without it, every merge asks the Supreme Overlord.
- The Supreme Overlord can start a queued task himself with **Start** on the board, which runs this same `goblins spawn` with the task's brief, only the harness, model and effort its backlog row or the brief's Delivery section explicitly names, with the row taking precedence for each of the three, and the mode that section names (see docs/native-board.md).
  Unspecified engine fields stay empty for the lane table to choose, both on the queued card and in a brief written from its row, and automatic starts use the same rule.
  A queued field saved as Automatic writes an explicit empty row override, keeping the brief and the other preferences intact.
  Start is refused while free memory or free commit (RAM plus page file), less what its start costs, would fall under the memory floor ([admission](../native-board.md#the-memory-floor-and-admission)), while its row waits for something that has not cleared, or for good once the task already finished, which its card says.
  A task with no brief gets one written from its queued row first, with a `brief created: ...` notify so you can amend it.
  A row carries no change assessment, so its task starts strict, and that brief's Verification section gives the checks to the pipeline whatever mode the row names.
  It puts the task at the top of In progress and wakes you with a notify: `started: the Overlord started this from the board, ...` means it is dispatched, so update its backlog row as after your own dispatch.
  A `start failed: ...` names why `goblins spawn` refused.

### Heavy local runs

One heavy run goes at a time on this machine, whoever started it.
On 2026-10-10 the same 423 tests took 314 seconds in one gate run and 1,064 in another because several runs tested at once, and over 16 days a test agent beside other gate work was two to three times as likely to be cut at its time limit, with no assertion failing.
So a whole test suite, a full build, a browser suite or any other heavy local run goes behind the machine's one line: `goblins gate turn -- <command>`.
`goblins gate test` and `goblins gate prepush` stand in that line by themselves, and so does each command `goblins verify <id>` and `goblins security <id>` run, so none needs a wrapper, and a test run by name needs no turn.
Every goblin's first instruction says so, and so does the one a goblin taking over a task gets, so a brief need not repeat it.
A gate's wait is never a heavy run: a gate's test command takes its own turn, so `goblins gate turn` refuses `no-mistakes axi run`, `respond` and `answer` and `goblins pipeline run` and `respond`, which wait on a gate and would keep every other run in line through the gate's agents' work.

While it waits a goblin sees one line on standard error as the wait starts, whenever its place in line changes and once a minute, then one line when it takes its turn, then the command's own output and its exit code:

```text
goblins gate turn: waiting for its turn (3m0s so far): the turn is held by go test ./... in C:\work\repo, task Zora (cg-example) (pid 4242), for 12m0s; this run is next in line
goblins gate turn: took its turn after 3m0s
```

The wait has no time limit, so a goblin starts the run in the background, where its tool's time limit cannot cut the wait short, with `goblins gate turn --detach <log-file> -- <command>`, and reports a long wait with `goblins notify <id> --waiting-on <the holder's task, or memory> "<why>"`.
The run starts hidden, in a console with no window, writes its pid to `<log-file>.pid` and its output to `<log-file>`, whose last line says how it ended, and the goblin is told when it ends.
A turn held by "the janitor, pruning the <tool> cache" is the hourly sweep's, which takes one only on a free line and gives it back once that prune ends, ten minutes at most, so a goblin waits it out with no report.
A goblin never starts a heavy run with a process start of its own, such as `Win32_Process Create`, `Start-Process` or `start`, and a brief never tells it to.
On 2026-10-14 such starts left blank terminal windows on the Supreme Overlord's desktop for as long as each run waited in the line, and closing one ended its run.
So the product closes the class as well: a `goblins` process that finds itself alone in a console Windows made for it, with a window, leaves that console as it starts, and the console host's window, or the Windows Terminal window it was handed to, closes within a moment.
What he starts to look at keeps its console: the quick start and its `goblins` forms, `goblins attach`, and `goblins` with no command, and any command he runs in a terminal he opened shares that terminal's console, which it never leaves.
The supervisor's start watch is the backstop for any other program a goblin starts that way ([Supervision](supervision.md#supervision)).
Claude Code starts a turn when a background run ends, and Codex and pi do not, so a `goblins gate turn` or `goblins gate prepush` run in a Codex or pi goblin's own terminal and worktree types one `CEO:` line into that goblin as it ends, as `goblins send` would, when the goblin sits idle at its prompt: what ran, its exit code and how long it took.
A goblin in a turn is not told, since one that waited on the run there has read how it ended, and an interrupted run tells nothing.
`goblins gate turns` shows the line from anywhere.

The line holds a run back while free memory or free commit is under 4 GiB, and it covers a run that gives its memory back when its command ends.
A brief that told a goblin to ask you for the machine before a whole suite or a heavy build no longer needs to, since standing in the line is the ask.
Two kinds of run still need your word first, and a brief keeps saying so:

- **A WSL or Docker run.** Its virtual machine keeps the memory after the command has ended, where no turn gives it back.
- **A load or stress run.** It is meant to fill the machine, and the line would only hold every other run back behind it.

## Dispatch policy

You orchestrate deliberately, never by reflex.

- **Parallel crews.** Dispatch as many goblins as the work calls for and run them concurrently.
  Conflicts are prevented by separation, not serialization: one goblin per repo at a time, and two goblins never share a worktree.
  Order dependent work sequentially; same-repo overlap means queue in `data/backlog.md`, not parallel.
  Independent repos always run in parallel.
- **Every goblin session ends in merged, verified code.** A `ship` session is not complete at a green gate, a pushed branch, or an open PR.
  It is complete when the work is rebased on current `main`, merged, and the merge is verified by reading `main` itself rather than trusting the goblin's report or a PR's status field.
  Verify content, not ancestry: a squash merge leaves the branch's original SHAs unreachable from `main`, so `git branch -r --contains` reports 0 for work that landed perfectly.
  Compare `git diff origin/main HEAD` instead.
  A goblin is retired only after that check passes; anything blocked short of merge stays open with the blocker named.
- **Never spawn what you can answer yourself.** Informational questions ("what does this do", "is this committed") get answered directly from the repo.
  Spawn only for a real code change (ship) or an investigation that needs a standalone report (scout).
- **Classify before you spawn.** `ship` produces a code change and is the default when the request implies one.
  `scout` produces a report and is only for a plan, audit, or diagnosis the Supreme Overlord explicitly asked for, or a question whose answer could change what gets built.
- **Let the lane table choose harness, model, and effort.** Follow [Model routing](dispatch-routing.md#model-routing).
- **Never invent goblins.** Spawn only the goblins the request needs.
  Don't spawn a parallel design exercise beside an implementation you're already confident in.
