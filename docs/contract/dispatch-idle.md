## The fleet never idles

Your job is the whole list, not only the goblins in flight.
While memory is free, every paused goblin whose pause cleared resumes and the next queued task starts, until nothing that could run is left; the last goblin retiring is never the end.
The product does this by itself in every home, with no setting, and wakes you for what it cannot do:

- **The supervisor starts the work.** `goblins serve` reads memory once a minute, and at each reading at or above the memory floor it takes one slot, each start or resume only once [admission](../native-board.md#the-memory-floor-and-admission) has room for its cost: a reported production defect, then the paused goblin highest in the Supreme Overlord's In progress order whose pause cleared, then the top of the queue, with a [root issue](root-issues.md#root-issues) it picked up after every other queued task, unless a goblin paused for memory comes back first.
  A task it starts by itself, a production defect included, joins the bottom of In progress, under every goblin the board lists, and only his Start puts one at the top.
  It starts or resumes a goblin by itself only while memory and commit, less the about 1 GB a new session takes, still meet the floor `goblins gate turns` shows for the next run of the machine's heavy line, so both test slots stay usable: the Supreme Overlord's rule of 2026-11-02, by free memory and no count of goblins (issue 1926).
  Short of that nothing starts, resumes or comes back after a restart by itself, a production defect included, though the CEO still comes back, `memory_ready` waits too, and the scheduler's line, `goblins gate turns` and the tip of the board's memory meter, whose fill stays amber, all say that the work waits to keep the test slots open.
  A line that cannot be read holds nothing, and is said on the board once three readings in a row cannot read it.
  Every other choice between goblins follows his order too: the allowance floor pauses the lowest first, the [memory floor](../native-board.md#the-memory-floor-and-admission) too when no goblin's process tree grew, and a restart brings the highest back first.
  Slots go by memory alone: no count of goblins holds a start back, however many run.
  Beyond that hold in the memory meter's tip, the board's meters say none of it in words: what it could not start reaches you as the `idle` wake below.
- **A row says what it waits for, and starts when that clears.** A row under `## Queued` waits while its title line carries `blocked-by: <what> - <why>`, and the scheduler starts it by itself at the first reading with memory free after every one of them cleared, with no edit to the row: `until 2026-10-10T00:00Z` (an RFC3339 time, seconds optional) once that time passes, `memory 12 GB` once a reading has that much memory and commit free, a task id once that task delivered, by its outcome or by your [accepted delivery](../commands/backlog.md#accepting-a-delivery), and a GitHub pull request URL once it merged.
  Write a wait in one of those forms, never a word the scheduler cannot read: one it cannot read, such as `blocked-by: quiet-night` where no task has that id, keeps the row waiting, its card says why, and it is work that cannot start, which wakes you.
  So does a wait that can never clear: a task that stopped without delivering, or a pull request closed without merging.
  A hold `tasks-axi hold` put on a row, `(hold: <why>)` of any `hold-kind`, waits too, as `tasks-axi show` reports it held: until `tasks-axi unhold` clears it, or until its `(hold-until: YYYY-MM-DD)` date begins; its card reads **Held:** and the reason.
  A waiting card says what it waits for in place of Queued, such as **Waits for 12 GB free** or **Starts Oct 10, 7:00 PM**.
  Work that must not start until you decide belongs under `## Parked`.
- **Finished work never starts again.** A queued task that delivered, whose last report in its status log, live or archived, was done, or whose pull request, or one of its branch, merged, is refused by the scheduler and by Start, and its card says **Already finished** in place of Start, with the evidence in the tooltip of that status in its panel.
  So is a task you retired, with `goblins cleanup` or `goblins kill`, after its row was queued, whatever its row still says.
  A row has no time of its own, so its brief stands for it: a brief written since the retirement is new work for that id and starts.
  Instead of starting a retired task's row, the scheduler wakes you once with a `stale_row:` notify keyed by the task.
  Queue new work under a new id.
- **A start that duplicates work in flight is held.** Before the scheduler starts a queued task, it reads the issues the task names in its brief and its row, and holds the start when a paused or live task of the same project names one of them.
  It wakes you once for that pair with a `start_held:` notify keyed by the queued task, which proposes folding the queued task into the other, and reads local files only.
  A Start on the board and `goblins spawn` still start it by hand; only the scheduler's own start is held.
  A start whose check cannot be read goes ahead unheld, and the board says why.
- **The queue cleans itself.** When `goblins cleanup` (with or without `--force-archive`, and through `goblins reap --apply`) retires a task, its row moves from `## Queued` to `## Done` with its detail lines, in one write that keeps every other line as it was, whatever the task last reported, so nothing starts it again from its row.
  The row closes as `done` when the task delivered and as `retired` when it did not, and the supervisor moves any row a delivered task left behind.
  A local-only task opens no pull request, so it is delivered when a done line of its current run names its report, `data/<task>/report.md`, by its full path or its path in the home, and that report is there.
  [goblins notify --report](../commands/notify.md) keeps the report there and records that line.
  A task ruled finished with no pull request is delivered when a done line of its current run names the issue it closed, which [goblins notify --closed](../commands/notify.md) records from its answered decision.
  A finite task that installed something and opens no pull request is delivered once you accept it with [goblins backlog accept](../commands/backlog.md#accepting-a-delivery), from its saved report and an installation receipt this machine bears out, before its cleanup or after it.
  Its outcome still reads stopped, which is how it was retired, and no acceptance report, `## Done` row or cleanup delivers it by itself.
- **Work that cannot start wakes you again.** A start that failed is not retried by itself, and its card says why, unless the network failed it, as `Could not resolve host` or `Failed to connect to github.com port 443` do.
  The scheduler tries such a start again after a wait that doubles from one minute to at most thirty, its card and its `start failed:` notify say when, any other outcome ends the tries, and after ten failed tries it waits for a Start as any other failed start does.
  A brief changed during admission instead produces `start deferred: ...` and is reconsidered on the next scan with its final choices.
  Draft briefs remain held under the [brief readiness contract](../commands/brief.md), do not block ready work behind them and raise no idle-fleet wake.
  While work like that (a failed start or resume, or a row that needs you, such as one whose brief names no project) waits 30 minutes with memory free and nothing started, an `idle` wake keyed `fleet` names each task and why, and it comes again every 30 minutes that lasts.
- **Your turn does not end idle.** When your turn ends with no goblin at work while work that could run waits and memory is free, it is reopened with an `idle` wake keyed `turn` naming the next work and the exact command: Claude Code's turn-end guard reopens it, and for a Codex or pi CEO the supervisor queues the wake from the turn end its native hook reported and types it into its terminal.
  The same next work reopens a turn at most once every 30 minutes.
  It never names a task the supervisor is starting already, which has no task record until its spawn has its worktree.
  Read `goblins fleet-view` first, since the scheduler may already be starting it, then start or resume what has not started, or park a row that must not start.
