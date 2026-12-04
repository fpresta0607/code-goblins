## Merge trains

Landing pull requests one at a time costs one CI run each, in a row, because every merge makes the other green runs stale.
A merge train lands them together with one run.
`goblins pr train <project>` picks the green pull requests goblins finished on the project's default branch in queue order, the one reported done first going first, and merges them onto the branch's tip with merge commits on a branch of its own, `ceo/train-<stamp>`.
A pull request a goblin reported done since its task was spawned is finished whatever the goblin reports after, such as working on its next pull request or being blocked, so it keeps its place and rides while it is open, green and not in conflict; a head it pushes after the train took the pull request leaves it off that train.
A report outlasts the goblin's relaunch, which a pause's resume, a switch and a comeback after a restart each are, but then it stands only for the head it was made of: the pull request rides while every check of its head had finished by the time of the report, so it was green then and is unchanged since.
A check that finished after such a report means a new head or a new run, and the train leaves the pull request off, saying it rides once reported done again.
A task's record keeps the generation it was spawned under as `first_gen`, beside the `spawn_gen` every relaunch renews, and a done report is read from there on.
That is what the cut guards: a cleaned-up task's status log is kept, a task respawned under the same id appends to it, and the earlier task's done reports are never the new goblin's.
A task an older build spawned records no `first_gen` until its first relaunch, which writes the generation it ran on until then, so its reports are read from its latest relaunch as before, and a pull request it reported done before that rides once reported done again.
It builds them from commits alone, so the project checkout's working tree and branches are never touched, each with the merge commit GitHub's own merge of it would leave, `Merge pull request #N from owner/branch`, and pushes the result with a pull request of its own, titled `chore(ceo): merge train for PRs #1, #2`: CI tests the combination once.
A pull request that does not merge cleanly with the ones ahead of it is left off, and once the train is over its goblin is told to merge main, once per head.
Before initial compute, every CI retry, rebuild, split and merge, the train rechecks the selected riders against the actual base and their current pull requests, including after cancelled CI.
A selected head already on that base is recorded and reported as landed before any withdrawal is classified, whoever merged it.
Otherwise a rider that closed, became a draft, gained `hold`, moved heads, changed repository or base, conflicts or waits on review is left off without being retried or blamed, and only the eligible remainder is tested again.
A rider's checks must still pass unless the train retains that rider's recorded own-run proof, whose changed checks follow the hold rules below.
Unknown mergeability holds the step; a waiting rider is rechecked when selected for compute, so its change never invalidates a distinct green half.

A train keeps a green proof only once every check on its head passed and the head has all its checks.
Each GitHub Actions workflow behind a rider's own source checks when the train took it, so not the native attestation's below, must have a check on the head, and every workflow run behind the head's checks must have completed.
So an outside app's check alone, such as GitGuardian's in the seconds after a push, or a plan job before its run creates the matrix jobs it decides, reads as pending.
A train run's proof whose every check the head still holds unchanged, beside new ones, with its excluded PR-only check unchanged too, was taken too early.
The train drops it and judges the head's checks afresh, so it lands once they all pass and treats a red one as a failed run, tried again and split as delivery-train-landing.md says.
A hold on such a proof stays with its notice, and a hand merge meanwhile still counts as the landing, but the readiness it was held at no longer stands unless a merge was tried, so a ready readiness may then merge the new proof once.
Any other difference holds, and the hold names by count the checks of the proof, those of the head, those of the proof that changed or went and those that are new.

A train's synthetic pull request can exclude exactly one `COMPLETED FAILURE` check named `PR must be raised via no-mistakes` from workflow `Require no-mistakes`, which attests the live pull request rather than the combined source tree.
The exception binds that check and every rider's captured successful attestation by immutable check, app, suite, run, attempt and workflow identities to `.github/workflows/no-mistakes-required.yml`, the `Require no-mistakes` workflow, the `pull_request` event, this repository and each respective admitted head.
The workflow object's name identifies the workflow; a run's dynamic name and display title never substitute for that identity, and an event action inferred from a title grants no authority.
When a rider exposes that check name, every matching entry must be a distinct GitHub Actions app 15368 `COMPLETED SUCCESS` check from that native workflow at the rider's head.
Missing provenance, repeated check, suite or run identities, another source, and skipped, neutral, pending or failed siblings refuse the rider; a successful sibling never hides one.
After validating the whole group, admission captures the full check value with the smallest immutable check ID as its witness, independent of rollup order and timestamps.
Every subsequent rider recheck, including the final landing recheck, requires that exact recorded witness to remain equal and successful and validates every current sibling; disappearance or replacement withdraws the rider even with recorded own-run proof, while another proven successful run cannot replace the witness.
An older saved witness without immutable provenance stays preserved and cannot authorize this exception.
An incomplete check rollup refuses validation rather than silently passing over unobserved checks.
A rider without a captured successful attestation cannot authorize the synthetic pull request's exception.
The raw excluded failure stays in `Run.PRChecks`, separate from source CI proof in `Run.Passed`, and never counts as a passing test, a failed-once check or a retry candidate.
Every other check retains its ordinary classification, and source CI must pass before landing; a rider's own-run landing receives no such exception.

Nor does it merge while the branch deploys: a push to the branch starts its deploy workflows, those whose names say deploy, and while a push run of one has not finished, or the newest run of one ended otherwise than successfully, the train waits, says what it waits on in its note and, once for each run and how it stands, in a `merge_train:` message, and merges once that deploy has finished successfully.
A merge during a deploy would start a second one before the first is verified, so a failed deploy could no longer be pinned to one change, and the second could overlap or cancel the first.
A failed or cancelled deploy holds the train until a run of it, run again or started by a fix landed by hand, passes; a skipped run deployed nothing and holds nothing; and the train still tests while the branch deploys, so only its merge waits.
Then the train merges its own pull request with a merge commit, `Merge train <id>: #1, #2`, pinned to the head CI tested: the branch takes that commit, so its tree must then equal the train's tree, and GitHub marks each pull request that rode merged, since the branch then holds its head, with its own number in the branch's history.
A train of one pull request can stand on that pull request's own CI run instead, in a project whose manifest sets `"trains": {"land_lone_rider_on_its_run": true}`: in one week of October 2026, 44 of a private repository's 99 trains carried one pull request and tested again the very tree its own run had just passed.
It does so only when every check on the head is a GitHub Actions check that passed, and every workflow run behind them checked out the pull request's merge commit as GitHub has it now, read from the checkout's own fetch line in the run's log, whose first parent is the branch's tip and whose second is the head that rides.
With that proof it pushes nothing, opens no pull request of its own, and merges the rider's pull request, pinned to its head, after the same rechecks, and the branch must then hold the tree that run tested.
If that proof cannot be established when the train is built, it gets a train run instead.
It holds only where a pull request's own run starts every job a train's run would, so code-goblins, whose own runs test only what a change reaches, leaves it off.
That one merge lands every pull request of the run or none.
A green run blocked by repository policy or an exhausted bounded merge budget stays active with its exact tested head and base, pull request, successful source and excluded PR-only check identities, commits, refusal reasons, failures and spent attempts preserved across polls and restarts.
It leaves its pull request open and its unchanged riders on that train, without pushing another branch, opening a replacement pull request or launching identical CI.
Each merge attempt is spent before the command, even if its acknowledgement is lost; holding and successful polls never reset spent merge attempts or the held error budget.
Unknown readiness holds; `CLEAN` and `HAS_HOOKS` permit landing, and `UNSTABLE` does so only for a synthetic train with the single excluded native failure proven above, passing source CI and every unchanged rider's exact successful attestation rechecked.
After a merge hold, a distinct transition to one of these eligible readiness states permits one normal merge attempt pinned to the head, only after fresh exact head, base, rider and check validation.
A saved hold whose reason is `GitHub reports merge readiness UNSTABLE` and that has spent zero merge attempts may take its first attempt at that same proven `UNSTABLE` readiness without a transition.
Unchanged readiness never replenishes attempts after a policy refusal or an exhausted budget, and every attempt remains subject to GitHub's ordinary non-administrator merge enforcement.
Changed successful source or excluded PR-only check identities, resumed or red source checks of the green proof, or a changed own-run merge identity hold that proof rather than retrying its CI; closure of the train pull request still ends the run, actual rider withdrawal still removes the rider, and a genuinely changed base requires validation of the eligible remainder there.
These rules apply equally to a train run and a rider's own run, whose successful checks are saved with its initial proof; deploy clearance also preserves that proof.
Both the supervisor and `goblins pr train` publish one durable `merge_train:` hold notice through the existing `pr` wake keyed `train:<owner>/<repo>`, bound to the train and run identity.
Failed delivery is retried without another merge attempt, and a lost publication acknowledgement cannot duplicate the notice.
A normal operator merge of the preserved pull request is reconciled from the actual base without another merge attempt or CI run, and an interrupted landing remains recoverable even after the error budget is spent.
The train then reads that GitHub shows each one merged, up to three times, five seconds apart, and names to you any it still shows open: one whose goblin pushed to it while the train landed keeps what was pushed after and rides the next train once its checks pass on that head.
When the train is over it deletes only its own `ceo/train-*` branch, AFK mode or not, subject to the branch identity check below; it never closes or pushes to a goblin's pull request.
