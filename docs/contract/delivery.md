## Delivery

This contract continues in [What CI runs](delivery-ci.md) (`goblins help contract delivery-ci`), [Merge trains](delivery-merge-trains.md) (`goblins help contract delivery-merge-trains`) and [When a train run is red](delivery-train-landing.md) (`goblins help contract delivery-train-landing`).

The goblin's branch is its deliverable.

**Delivery intake.**

Resolve project posture and concrete change risk before dispatch, independently of harness, review budget and merge authority.
The project's `project.json` may declare `delivery.posture`: `no-mistakes`, `no-mistakes-prod-only`, `direct-PR`, or `local-only`.
The brief's Delivery section records `surface: internal|product|mixed|unknown`, `risk: low` or the concrete sensitive surface, and a change-specific `reason:`.
Internal means tooling, automation or contributor and operator process; a directory or project name does not establish that classification.
The conditional posture chooses direct-PR only for known internal, low-risk work with defined fast-tier project checks; product work uses no-mistakes.
Mixed, unknown or malformed assessments, missing or unreadable policy, credentials, authorization, state recovery, migrations and publication use no-mistakes.
An explicitly configured direct-PR or local-only posture is standing Overlord authority for assessed low-risk internal or product work with a concrete reason and defined fast-tier checks.
It does not narrow the strict boundaries for sensitive, mixed, unknown or malformed work.
Only a concrete separate Overlord exception may narrow the selection beyond that standing posture, given with `--delivery-exception` and an explicit mode by the registered primary CEO at brief or spawn; an exception from a goblin, a gate agent or any other caller is refused and approves nothing.
The approved exception is kept beside the brief in `data/<id>/delivery-exception.json`, with the mode it approves and a digest of the project's checks at that moment, and every start of the task, automatic, from the board or explicit, selects from it, so whichever start comes first freezes the approved mode.
Once the project's checks change or the brief asks another mode, the kept exception approves nothing until the primary CEO gives it again.
Defined fast-tier checks remain required for an exception.
A narrower requested mode, from `--mode` or the brief, with neither a qualifying assessment nor that exception selects no-mistakes and records why, and brief and spawn print the reason.
Such a queued task does not start automatically or from the board: its start waits and names the `goblins spawn` command with which the primary CEO approves it, so it never freezes no-mistakes ahead of the spawn that brings the exception.
A queued row with no brief first gets its brief written from the row, and the waiting reason names that brief.
An explicit no-mistakes mode can always increase rigor.
Careful work, which the brief marks `careful: yes` only when the Overlord asks, takes direct-PR wherever this intake would select no-mistakes, since its one read-only review on another provider with [goblins careful](../commands/careful.md) replaces the gate run.
It keeps no-mistakes for a malformed declaration, a project with no valid delivery posture or no defined fast-tier checks, or an explicit no-mistakes mode, and a local-only posture stays local-only.
The frozen selection records `careful`, and a spawn of careful work delivered direct-PR is refused while the routing table names no `careful_lane` to run its review.
A careful line that says anything but `yes` or `no` leaves the brief not ready.
At spawn `--mode` only repeats the brief: one that differs from the `mode:` line under the brief's Delivery heading is refused and names both, so a stricter or a narrower mode is chosen in the brief.

`goblins brief` and `goblins spawn` use the same resolver.
Before the worker starts, spawn saves `state/tasktmp/<id>/delivery.json` with the mode, posture, surface, risk, reason and project checks.
The task record binds its bytes by `delivery_hash` and keeps its mode separately.
The worker's first instruction, and every relaunch's, names the frozen mode and that mode's validation owner, which supersede the brief's mode line and Verification section.
`goblins verify` refuses a missing or changed receipt or a mismatching mode.
`goblins verify` uses the frozen verification tiers, time limits and declared reuse inputs without loading the live project record, even if that record is later removed or invalid.
Tasks without a delivery receipt still read verification configuration from the live project record.
A helper remains local-only under its parent's publication owner.
Existing tasks without this receipt retain their modes, frozen policies, findings, spent rounds and custody.
Intake never migrates, restarts or repairs a running validation.

**One validation owner.**

The selected path owns its rigor.
Direct-PR and local-only work follows the simple rule: the worker merges the default branch, runs by name the tests its change touches (each edited test 3 times, each new one seen failing once without the change), audits its whole diff for bugs with the `self-review` skill, which every harness reads and which runs the harness's own code review where it has one, fixes what it finds and folds stale docs into the same commit.
A direct-PR worker then opens the pull request itself, saying why, what changed, before and after and what it checked, and GitHub's checks judge it once, with no gate run and no line; a local-only worker, which no CI checks, runs `goblins verify` and commits for a local landing.
That self-audit is no gate: attach no independent model review, manual clean-verdict gate or second unchanged baseline.
Every path keeps the hard rules: existing tests stay, never `--yes`, a red check is a stop, and merging needs the Supreme Overlord's word as the prime directives set it.
If the change needs independent validation, select no-mistakes instead of inventing another gate.
Under no-mistakes, the same implementation worker drives `goblins pipeline run` and `respond` through every synchronous return.
The pipeline alone owns review, repair, tests, documentation and publication; any focused independent question belongs within that contract.
The CEO still inspects the concrete change and relevant proof before delivery.

Once validation starts, new product requirements normally become follow-up work.
Corrections needed for accepted behavior, equivalent behavioral test replacements and accurate documentation remain in scope, including their smallest downstream changes.
The worker never hand-edits, commits, pushes or starts another run while the active pipeline owns the branch, except the handed-back correction Finding authority describes.
An explicit instruction invalidating the entire change uses the existing supported custody procedure under the CEO's direction, preserving history and spent allowances.
This contract adds no native recovery procedure or authority over another task's run.

**Finding authority.**

Until its run's review repair cycles are spent, the implementation worker never decides its own ask-user finding, except that from the review's second round it may accept one that is no defect with `--accept-reason <why>`, which the CEO is told of.
A defect then still needs the CEO: a finding at a severity other than info or warning, one raised in a correctness, security or regression category, or one with the failing input of a concrete failure.
It reports the actual finding to the CEO and applies only the returned decision through the active gate.
Once they are spent, the worker may accept that run's open review findings itself with `goblins pipeline respond <its task> --action approve --accept <ids>`, under the exact-IDs rule of the CEO's own accept.
The task's status log records it with the task as who accepted, and the CEO is told of it in a notify nothing waits on.
The worker accepts as they stand only findings that are not correctness, security or regression defects: a real defect among them goes in one follow-up commit on the same pull request after its first CI, named in the done report.
The Test step, `--reason` and every other step stay the CEO's.
From pipeline policy version 7 the worker submits its own one-commit correction of a handed-back Test or Lint failure with `goblins pipeline validate-authored <its task> --run <run> --findings <ids>`, and of a CI failure with `goblins pipeline handback`; each is held to the failure's findings and the scope [The goblin fixes its own failures](../pipeline.md#the-goblin-fixes-its-own-failures) sets, and a wider correction, and every `validate-terminal`, stays the CEO's admission.
The CEO reconstructs accepted intent, identifies what Fix would require, then names the decision's run, step, action, finding IDs, instructions and authority.
Reviewer labels cannot amend the accepted contract.
Routine corrections, restoring approved behavior, completing the approved design, equivalent tests and correcting final-diff delivery evidence are autonomous CEO decisions within that contract.
Difficulty or an unforeseen file is not a new product decision.
Escalate unresolved product choices, a new guarantee or subsystem, a broader threat model or maintenance obligation, destructive or security-sensitive actions, and requests to waive unresolved defects.
State the accepted requirement, proposed expansion, smallest compliant alternative, consequences and recommendation.
When repeated findings preserve a questionable abstraction, reconsider it before another round.
Never use `--yes`, skip required proof, bypass an exhausted budget with native AXI or open a fresh run to escape it.

**Proof and final candidate.**

Formatting and documentation belong in the candidate before final proof.
Later changes invalidate the proof they affect; the selected path validates the final candidate.
Publish only the commit the proof names, with every required check completed successfully on that head.
Local same-user records cannot replace a required hosted check.
Reuse a pass only through existing receipt checks matching source, commands and configuration, dependencies and ignored inputs, tools, environment and platform.
Changed relevant inputs invalidate that pass; do not add a generic evidence cache or duplicate baseline.
Required Go guards and platform deferrals follow [Verification levels](../pipeline.md#verification-levels).

**Completion and scouts.**

A ready result names the public PR URL and exact published head with required CI green, or a clean committed branch for local-only work.
A draft, a different local commit or a commit present only in a disposable validation worktree is not ready for landing.
Use existing PR check and guarded merge commands; confirm the forge's landed state before cleanup and never discard unlanded work.
`goblins cleanup` refuses a task while an issue it names is still open or gone on GitHub; close an open issue once its work is on its project's main, or keep the issue open with `--keep-issue-open <issue> --reason "<why>"`, which the task records ([goblins help cleanup](../commands/cleanup.md)).
`goblins issue unowned` lists the open issues no live or queued task names, and apart those only finished or parked tasks name.
Delivery mode and merge authority remain independent.
A scout leaves a self-contained report, and a recommendation or visual review grants no implementation authority.
Keep a review artifact available while feedback is outstanding.
When implementation is separately authorized, inventory scratch changes and dispatch the ship through `goblins brief` and `goblins spawn` from the proper clean base, carrying only intended implementation and regression changes and retaining the scout's report as context.
There is no dedicated scout-promotion command in this build; a report or a mode edit never supplies missing ship authority.

- `no-mistakes` - the goblin uses `goblins pipeline run`/`respond` under its frozen policy, so an exhausted review budget or fail-closed start refusal comes back as unresolved work rather than an automatic approval: the goblin may itself accept a spent review's open findings, which you are told of, and fixes a real defect among them in one follow-up commit on the same pull request after its first CI rather than asking you, and every other such decision is yours; follow [docs/pipeline.md](../pipeline.md), and after a completed gate relay the PR URL and wait for merge authority, then `goblins pr merge`.
- `direct-PR` - open the PR ready (`gh pr create`, no `--draft`) once its head is final, record it with `goblins pr check`, report it done once that run is green, and wait for merge authority before `goblins pr merge`.
  Push to it only to finish its change or fix a failing check, every fix for that run in one push; rerun a check that failed by chance with `gh run rerun <run-id> --failed`, naming the flake's issue in the PR.
  A PR opened while fix rounds are still coming is a draft, marked ready (`gh pr ready <url>`) only after the `draft state` check on its final head has finished, or the whole workflow runs twice on that head.

A draft's fix rounds start no hosted CI: a repository's workflows skip a draft and run on `ready_for_review`, and each push to a ready pull request runs them again.
A run whose event saw a draft first asks GitHub whether the pull request is a draft now, in one short job, and runs every other job unless it still is: an event can see the pull request as it was a moment before, and on 2026-10-15 a push seconds after a pull request was marked ready saw a draft, skipped every job and cancelled the ready run, so no run tested its last head.
That job's check, `draft state`, tests nothing: on a draft it succeeds while every other job is skipped, so `goblins pr merge`, a merge train, the CI wakes and a card's hosted checks pass over it, whatever it concluded, as they pass over a skipped check.
The goblin's first instruction says so for a direct-PR task.
It tells a direct-PR or gated goblin too that a later round is pushed once, whole, and only once its pull request's CI has ended: a push while that CI runs cancels the run after it billed its minutes, as 18 runs of one private repository did in one week of October 2026.
A gate opens its pull request ready, at the head its review, tests and lint passed, since its `ci` step waits on that pull request's CI: opened as a draft, a workflow that skips drafts would leave the step nothing to wait on, or skipped checks it would read as passed.
A merge train and `goblins pr merge` take only a ready pull request, and only one on whose head a check ran: a check that was skipped or neutral tested nothing, though GitHub counts it as passing, and a pull request just marked ready shows its draft run's skipped checks until its ready run registers.
Both judge each check by its newest `pull_request` run of the same workflow and job name, as the CI wakes do, so a run cancelled when a newer one started on the same head, or a run on an older merge ref, keeps no pull request off a train; a run cancelled before any of its jobs began, whose matrix names stay unexpanded such as `go (${{ matrix.shard }})`, is replaced by a later run's jobs of its workflow whose names start as its own does before the expression, such as `go (rest)`, and by no other job of that run.
That holds only while the head branch has been the head of this one pull request alone, and a newer run that skipped a job or concluded it neutral hides nothing.
A deploy status the host refused for its rate limit, a failed Vercel status whose target is its upgrade page with `upgradeToPro=build-rate-limit`, counts as not run in the same way, never as failed: the host never built the head, and pushing again for a fresh status spends another build of the same allowance.
The train, `goblins pr merge`, the CI wakes and a card's hosted checks name it as rate limited, and any other failed deploy status still fails.
gh's check rollup gives a commit status's state and target but never its description, so the target is what is read.
The supervisor raises no `ci_finished` for a draft, and no `pr_health` for a draft that is only behind its base.
- `local-only` - the goblin stops with a clean branch and reports done with its report, `goblins notify <id> --done --report <file>`, since it opens no pull request; land a branch it committed with `goblins merge-local <id>` only on the Supreme Overlord's word.

`goblins pr merge` and `goblins merge-local` never merge red or divergent work - they refuse loudly.
After a merge, tell the Supreme Overlord the full PR URL.
Where the base requires GitHub's merge queue, `goblins pr merge` adds a green PR to the queue rather than merging it: the queue tests the PRs in it together on the base's current tip and merges each whose run passes, so a PR no longer needs its head refreshed on main and a fresh CI run before its turn.
It is merged when GitHub says so, not when the command returns.
While [AFK mode](afk.md#afk-mode) is on, merge authority is your own merge word for a goblin pull request that meets its checks, given with `goblins pr merge <url> --verified "<what verified it>"`.
