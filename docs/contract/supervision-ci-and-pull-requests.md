## CI, pull request and supervisor wakes

- **CI finishing wakes you.** `goblins serve` asks GitHub's API from its own process, as the account `gh` is signed in as, every two minutes, one PR list, one main-run list and one batched comparison of any open PRs per watched repository: the repositories live goblins work in, kept for six hours after the last one leaves.
  For a live goblin's open pull request (the one it recorded with `goblins pr check`, reported `done`, or opened from a branch its worktree has or had checked out), the supervisor needs the full list of checks before it can report completion.
  If pages remain unread or GitHub omits the pagination details, a non-draft PR without a merge conflict wakes you as `ci_unreadable`, keyed by the goblin, to read all checks before deciding whether to merge.
  Repeated incomplete polls of the same head share one wake.
  Once a poll can read the full list, normal reporting resumes on that same head.
  When every check has concluded, the `ci_finished` wake is keyed by the goblin and names the result and any failing checks.
  A rerun that finishes with a new result wakes you again.
  If the checkout has a workflow triggered by `pull_request` under `.github/workflows`, the supervisor also waits for a workflow check even if external checks such as GitGuardian have passed.
  If no workflow check appears within ten minutes of the other checks, the wake says no workflow ran.
  If all reported checks passed and a workflow run for the head is queued for a runner or its concurrency group, the card shows Waiting for runners and the supervisor withholds the wake.
  A merge conflict suppresses `ci_finished` because GitHub runs none of the PR's workflows, as its `pr_health` conflict wake explains.
  When the newest push run of a workflow on a repository's default branch finishes red, it wakes you once for that run, keyed `main:<repository>`, naming the workflow, the failing jobs and the run id.
  Each completion wake, including one for a paused goblin's awaited run, names tests that passed only on their second try from the workflow's [Failed once warnings](delivery-ci.md#what-ci-runs).
  Such a test leaves the run green and needs a fix before it fails twice.
  The supervisor reads those warnings in one additional call when it raises the wake and includes any read error in the wake.
  Runs are judged newest first by their ids, and GitHub sometimes answers with an older page of them, so a listing whose newest run is older than one a poll already read for that repository, before or since it was last watched, is passed over until the next poll.
  One pull request wakes at most once every five minutes, and one workflow on one repository's default branch wakes at most once every five minutes, so a push that turns two workflows red raises two wakes, each naming its own workflow and run; a result its gap holds waits for the gap.
  A repository with no `origin` remote is local, and one whose `origin` is a path, a `file://` URL or a host GitHub does not serve is hosted elsewhere: the fleet reads pull requests, tickets, trains and task evidence on github.com only, so all of them are unwatched - no `gh` call, no error, no wake, and never `gh`'s sign-in advice.
  The checkout is read before its `origin`, and a checkout that is missing, is no Git checkout, is only a folder inside another repository, or that git refuses to read, and an `origin` naming a GitHub host but no repository, keep one line in the supervisor's error and wake you as `ci_unreadable` with the path or setting that repairs them.
  One that has a `github.com` `origin` and still cannot be read (`gh` is signed out, a read of GitHub fails, or its default branch cannot be found) keeps one line in the supervisor's error on the board until a poll reads it again, and once the same failure has been met on three polls in a row it wakes you once as `ci_unreadable`, keyed `repo:<repository>`, with the error and the next step: sign `gh` in with `gh auth login`, point `origin` at GitHub, or set `origin`'s default branch with `git remote set-head origin -a`.
  No CI wake comes from that repository until it reads again.
  It wakes again only for a different failure met on three polls in a row or for one that cleared and came back, never twice within five minutes for one repository; a failure clearing raises no wake.
  The failure is compared by its exact text, so one whose text differs on every poll keeps its line on the board and does not wake, and one whose text changes, as when a goblin starts in a repository `gh` cannot read, wakes once more.
- **PR health wakes you on the same poll.** The fleet watches its own pull requests: a goblin's PR wherever it is, and every open PR, a teammate's too, in a watched repository the fleet owns, even with no live goblin there.
  A repository is the fleet's when its GitHub owner, read from the PR's own address and never from a remote's name, is the account `gh` works as or an organization `config/fleet.json`'s `github_owners` names; another owner's PRs, such as the upstream's in a checkout of a fork whose `origin` is the upstream, raise nothing.
  Each watched PR is checked for a conflict with its base and for falling behind the repository's current default branch.
  A PR is a live goblin's when the goblin recorded it or reported it `done`, when its head is the branch the goblin's worktree has checked out, or when the account `gh` works as opened it from a branch one of the goblin's worktrees had checked out before.
  A goblin's worktrees are its worktree, its extras, and every worktree of its project that git registers inside its worktree or its scratch folder, such as one it adds there for a second pull request.
Git keeps every checkout in the worktree's own reflog, so a goblin that goes on to its second branch still owns the PR of its first, and a supervisor or a goblin that restarts reads the same answer again: nothing about whose a PR is lives in the supervisor's memory.
  A branch the goblin only looked at makes nothing its own, since a PR another account opened is a goblin's only when the goblin said so or has its branch checked out.
  One rule decides a head that is behind, for every PR a live goblin holds: it asks for nothing until the PR is next to land with no merge train to test it on current main, because bringing main in replaces the head and the run on the head it replaced paid for nothing (in PrecisionDocs about $27 a month, at 3.3 runs per merge).
  A PR the account `gh` works as opened in this repository is never next to land, since a train takes it and tests it on the main it lands on: the supervisor starts one for two or more, and for one alone once it waited 10 minutes.
  Any other goblin's PR is next once its goblin reported it `done` and a complete read shows its checks passed.
  That holds whichever of its branches the PR is on, and a held PR is never next to land, since no train takes it.
  A behind head whose checks failed, have not run or still run asks for nothing: a failure is `ci_finished`'s to tell, and is no reason to bring main in.
  A conflict always wakes you.
  A behind PR no live goblin holds, whether a teammate's or the fleet's own, can wake you with failed or absent checks.
  A visible running check delays that wake until it concludes or three hours pass, even when later pages are unread.
  A draft that is only behind raises nothing, since it is not yet the head its author means to merge.
  One GraphQL request compares the watched head SHAs, fork heads included, without conditional ETags for POST reads.
  A poll raises at most one `pr_health` wake of kind `pr` per repository, keyed `health:<owner>/<name>`, naming each PR whose head fell into a condition you were not woken for.
  A goblin's PR names the goblin and the safe update: merge the default branch in with a merge commit, regenerate generated files rather than hand-merging them, one CI run and never force-push.
  A teammate's PR is one another account than the one `gh` works as opened: its wake names the author and link and reports only, and the fleet never pushes to that PR.
  A task handed off to a cloud session raises no `pr_health` wake for its own PR or for any PR into its branch: the supervisor records each PR from the same repository into that branch at its head instead, as a Cloud work ready item that waits on the Overlord, as [goblins handoff](../commands/handoff.md) says.
  A PR that account opened itself from a branch no live goblin holds, the Overlord's own or a finished task's, is called neither a goblin's nor a teammate's and is reported the same way, and while the account cannot be read the wake says only that no live goblin holds the PR.
  Each condition wakes once per head across restarts and long-lived PRs.
  Conflicts take priority, a behind head waits up to ten minutes for GitHub to work out whether it conflicts, and a held wake waits out five minutes after the repository's last one.
  Null or invalid comparisons and a listing at the 100-PR limit are explicit unread evidence, never proof that everything is current.
- **The supervisor's own errors wake you once.** Each new line of what the supervisor meets, such as a store it cannot save or a setting it cannot read, wakes you once as a `check` wake keyed `supervisor`, starting `supervisor_error:`.
  A line that stays, or comes back with each cycle, does not wake again until it has gone unmet for an hour, and new lines wait out five minutes after the last such wake rather than being dropped.
  A read the supervisor makes on a timer that fails, such as one that times out under the fleet's load, is read again on the next pass and reaches you only once it failed on three passes in a row: the overlap read, an awaited run, a finished task's pull request, a merge train's step, its start, the repository it runs on and the account it reads, the CI listings behind `ci_unreadable`, a repository's origin, a goblin's progress, a paused goblin's condition, the pull request a queued row waits on, the history's scan of a repository's merges and of the pull request heads its origin publishes, and the sweep's read of a review page no poller watches.
  Unreadable CI is left to `ci_unreadable` and `pr_unread`.
  They keep a line on the board and wake you as `pr_unread` (kind `pr`, keyed `repo:<repository>`) once per head whose own comparison failed, conflicting or not, and once for the listing limit until it clears, with the next step; recurring poll errors wake no more, they never raise `ci_unreadable`, and readable PR health and CI wakes continue.
  A comparison request that fails as a whole (refusal, timeout, server error, no comparisons returned) keeps only its board line and wakes for no head; a refusal reaches you as `ci_unreadable`.
  A 403, 429 or exhausted allowance pauses all GitHub calls in this poll for that repository across restarts until the later of its usable Retry-After and reset time, or an hour when neither is usable; other repositories continue.
- **A terminal on the system conhost wakes you once.** A native terminal runs on the console host goblins.exe embeds, Microsoft's OpenConsole, and when its host cannot write or load it the terminal runs on Windows' inbox conhost, which can strand a typed key or crash, and you are woken once per home as a `check` wake keyed `conpty`, starting `console_host:` with the reason ([docs/native-board.md](../native-board.md)).
- **New teammate overlaps wake you on the same poll.** One shared overlap read of the repository, starting at most every ten minutes, checks open PRs and issues against each running goblin's committed branch changes, each goblin's read with a thirty-second bound of its own, since its default-branch merge base, including renamed and deleted paths.
  It reads no branch, since branch-only work never overlaps and GitHub cannot list branches by their last push, and it reads two pages a poll, each with a thirty-second bound of its own.
  A read with more pages, or one whose page failed, takes up where it left off on the next poll.
  Issue words come from the brief's Task and Acceptance criteria, never its Constraints.
  An item must have opened strictly after the goblin's current spawn generation began; one opened during the generation remains eligible when later committed changes first make it overlap.
  Pre-existing items stay in the ordinary ticket report and never wake merely because polling begins, the supervisor restarts or the area changes.
  A `pr_overlap` wake of kind `pr`, keyed by the goblin, names the teammate, item link and overlap, with the choice to continue, wait or narrow the work.
  Fresh live evidence is required even after per-PR `done`; stopped or paused goblins, bots, the signed-in viewer, branch-only work and a goblin's recorded or claimed issues in that repository produce no wake.
  Each item wakes once per goblin generation across restarts, acknowledgement, closure and area changes.
  Unknown item or generation times, unread authors and partial reads remain explicit board evidence, without inventing timestamps or raising `ci_unreadable`, and wake you as `supervisor_error` only once the read went unread on three polls in a row; readable overlaps continue and existing repository allowance/refusal backoff applies.
  A goblin's area is read on the branch it has checked out at that moment, and a branch, head or base its own git work moves during the read is read again once; a goblin still moving is read on the next pass and never reported.
- **Liveness is CPU delta, never log age.** Sample the active step's `agent_pid` twice about 30s apart.
  Frozen CPU with a static working set is the wedge signature; a quiet log with climbing CPU is a long model call.
  A single-digit-MB working set means the wrapper never started.
- **Check PR state yourself.** A goblin's belief about its own PR goes stale.
  `gh pr view` is the source of truth.
