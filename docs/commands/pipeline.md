# goblins pipeline

`goblins pipeline config-drift \| config-apply \| migrate <id> \| run <id> [--branch <b>] --intent-file <file> [--closes <issue>]... [--size-override <reason>] \| respond <id> [--branch <b> \| --run <run>] --action <fix\|approve> [--findings <ids>] [--instructions <text>] [--accept <ids>] [--accept-reason <text>] [--reason <text>] [--scope-decision <answered-notify-sequence> [--scope-finding <id>]] \| recover <id> [--branch <b> \| --run <run>] \| handback <id> [--branch <b> \| --run <run>] [--revalidate-publication] [--resume --receipt <receipt>]`

`goblins pipeline status <id> [--run <run>]`

`goblins pipeline terminal-preflight <id> --run <predecessor>`

`goblins pipeline validate-authored <id> [--branch <b>] --admission-file <file>`

`goblins pipeline validate-authored <id> --run <run> --findings <ids>`

`goblins pipeline validate-terminal <id> [--branch <b>] --admission-file <file>`

Drive a gated task under its frozen policy: report or apply the owned shared no-mistakes settings in an explicit idle window, whose refusal names the gate runs it waits for, explicitly migrate a task's frozen snapshot to the current policy the shared config already runs while preserving its class and repair cap, which never needs the daemon stopped, validate a bounded gate start under the version-specific contract, taking the run's intent from the file `--intent-file` names (a short one may be given with `--intent <text>`) and handing it to no-mistakes in a file, never on a command line, where Microsoft Defender detected a long intent as a lure and Windows refused the start, answer one parked gate with an explicit fix or a no-op approval, return source custody through [supported recovery](../pipeline.md#driving-a-task), or return eligible published CI failures to their contributor through [native handback](../pipeline.md#driving-a-task).
`status` prints a run as the gate recorded it, the latest run of the branch the task's worktree has checked out or the one `--run` names, which is refused unless one of the task's worktrees has its branch checked out: its status, head and pull request, then each step with its status, how long since it moved and what it last did, and the open findings of each step not completed. It reads the gate's database alone, so it takes no lock and never waits on the daemon, and the CEO reads a run with it while a command on that run holds its lock (#3216).
Each other command acts in the task's own worktree, or with `--branch` or `--run` in whichever of its worktrees, an extra one `goblins worktree add` recorded included, has that branch checked out; a branch or run none of the task's worktrees has is refused.
For `respond`, `recover` and `handback`, a selected run must be its branch's latest; preflight and admission bind an exact predecessor under the [native admission rules](../pipeline.md#driving-a-task).
See [native handback](../pipeline.md#driving-a-task) for `--revalidate-publication` authorization, receipt-bound continuation and refusal behavior.
For selected fixes, see the [informational finding translation contract](../pipeline.md#driving-a-task).
`--accept` with approve is the registered CEO's own decision to take open findings as they stand under the [exact-IDs rule](../pipeline.md#driving-a-task), recorded in the task's status log; the task's own goblin may make it from its own terminal on its run's review step, for findings that are no defects from the review's second round and for any once that run has spent its review repair cycles, recorded with the task as who accepted and told to the CEO in a notify nothing waits on, and every other goblin accept is refused naming who may accept and why.
`--accept` with fix is the registered CEO's decline of the open findings the fix leaves out, named exactly and recorded the same way; they reach the native gate as `--ignore`, and a goblin with review repair cycles left may decline only findings that are no defects, from the review's second round.
`--accept-reason` goes with `--accept`, says on one line why its findings are taken as they stand and is recorded with the accept; the task's own goblin must give one for findings that are no defects while repair cycles remain, and a defect, as [the review rule](../pipeline.md#driving-a-task) defines it, then needs the CEO.
Once its cycles are spent, a goblin takes as they stand only findings that are not correctness, security or regression defects, and a real defect among them goes in one follow-up commit on the same pull request after its first CI, named in the done report.
For a recognized native configured Test command failure with an empty action, the primary CEO must supply both `--accept` naming every open finding, including the failure, and a nonblank `--reason`.
That response binds the native approval to the recorded run and preserves the failed command as an explicit Test exception; other empty or unknown findings remain refused.
`--reason` with approve is the reason an approved Test exception keeps, handed to the native engine's own `--reason` and recorded in the task's status log; it is the registered CEO's alone, a goblin is refused, and a reason on any other gate, with a fix, or blank or of more than one line is refused, so no approval is ever inferred from one.
`--scope-decision <answered-notify-sequence>` is the registered primary CEO's explicit Review-fix handoff for one selected finding, never ordinary guidance and never available to a goblin or gate descendant.
`--scope-finding <id>` names which selected finding the decision answers and is required with `--scope-decision` when `--findings` lists multiple repairs.
With a single selected repair, its ID is the default scope finding.
The reference is this task's own `notify-<task>-<sequence>` ID or its bare sequence; another task's notify is refused.
A blank `--scope-decision`, as an unset variable gives, is a decision given and refused rather than read as no decision.
It reads the exact answer of that task's current-generation blocked notify, binds it to typed native `get_run` and `axi rounds --json` evidence, and sends it once through native `--scope-decision-file` with the exact run.
The controller retains the request hash, decision bytes and native outcome privately in `review-scope-decisions.jsonl`, and reports the response only once native's own rounds evidence keeps that exact decision.
An old native method, an uncertain acknowledgement, or changed decision, finding, source, configuration or round remains refused without a fallback, retry or new run.
It requires a native build carrying the typed accepted-Review-scope contract: `get_run` RunInfo naming the parked Review round, `--scope-decision-file`, and an `axi rounds --json` document whose round publishes `id`, `step_result_id`, `reviewed_head_sha` and `trusted_config_sha` and whose top level has the `scope_decisions` array; an earlier build cannot carry it: a round missing those fields is refused before the scope file is written or a response is sent, and any refusal or unkept `scope_decisions` acknowledgement is recorded with its exact native outcome in `review-scope-decisions.jsonl`, with no ordinary-response fallback, automatic retry or new run.
From policy version 6 `run` starts each gate role on the task's own harness as a launch selection no-mistakes proves before any agent starts, as [A gate on its task's own harness](../pipeline.md#a-gate-on-its-tasks-own-harness) describes.
A new run's start sizes its checks by what its branch changes, moves each role along its harness's tiers by that size and records the size and its rule, as [Checks sized by risk](../pipeline.md#checks-sized-by-risk) describes.
Reattachment after a bounded hold, a synchronized published head or an accepted CI handback follows the [reattachment contract](../pipeline.md#driving-a-task).
Mode eligibility follows [Task classes](../pipeline.md#task-classes).
`run`, `respond`, `handback`, `validate-authored` and `validate-terminal` drive no gate of a task whose brief carries `sandbox: needed`, and name the steps that would run its code on the host, as [Credentials by need](../contract/authentication-credentials.md#credentials-by-need) says.
Validation admission is the registered primary CEO's decision: `validate-authored` submits a declared authored correction, while `validate-terminal` explicitly accepts an unchanged terminal candidate and selects its successor's fresh profile.
From policy version 7 the one exception is the task's own goblin's one-commit correction of a Test or Lint failure its gate handed back: `validate-authored <id> --run <run> --findings <ids>` names that run, still parked at the failure, and exactly its open findings, and the driver admits it to the run's own validation family, held to the scope [The goblin fixes its own failures](../pipeline.md#the-goblin-fixes-its-own-failures) sets.
A run already stopped, and a Test step whose every open finding is `test-command-no-turn`, are not handed back and stay the CEO's.
Under version 7 `respond --action fix` on a Test, Lint or CI step is refused, except a Test rerun of nothing but `test-command-no-turn`, which asks no repair agent, and a goblin's `handback --resume` is held to its CI failure's scope.
`terminal-preflight` is read-only and available to the registered primary CEO or that task's own goblin; its private observations grant no execution or completion authority.
See [terminal validation admission](../pipeline.md#driving-a-task) for the controller JSON requirements, source and policy checks, native feature dependencies, replay rules and private result records.
Never auto-approves and never skips a step; exit 3 means unresolved work, and its refusal names who decides it.
Full contract in [docs/pipeline.md](../pipeline.md)
