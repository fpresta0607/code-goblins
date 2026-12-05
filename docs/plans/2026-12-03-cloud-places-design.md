# Cloud places: tasks in Claude and Codex cloud sessions and on GitHub's hosted runners

The Supreme Overlord asked on 2026-12-03 for goblin work to run in Claude Code cloud sessions, in Codex cloud tasks and on GitHub's hosted runners, chosen, monitored and balanced by the CEO beside this PC and the other machines ([#3400](https://github.com/fpresta0607/code-goblins/issues/3400)).
Every task today holds a worktree, caches and scratch on the PC, or on a machine paired with it (#3031), so the fleet is capped by their free memory and disk.
A cloud place runs a task on compute the Overlord's plans and GitHub already include, and brings it back as a pull request.

This builds on two designs.
The [cloud handoff](2026-11-24-cloud-handoff-design.md) hands a running task to a cloud session the Overlord starts by hand, and names starting cloud sessions from `goblins` as a later design: this is that design.
Other machines (#3031, `internal/fleetlink`) add a project's **Runs on** choice, which this design extends rather than sits beside.

## What exists today

- `goblins link runs-on <project> [this-pc|automatic|<machine>]` sets where a project's new tasks run ([goblins link](../commands/link.md)).
  `fleetlink.Board.Where` reads it for each start, and `automatic` picks the machine with the most free memory among this PC and the machines in reach.
- The supervisor's start reads `Where` before it checks this PC's room (`internal/supervisor/start.go`), and the board shows a placed task's row with "Runs on <machine>" (`internal/supervisor/placed_tasks.go`).
- `quota-axi` reads each Claude account's week and Codex's windows (`internal/quota`), each Claude account the home names keeps its own floor ([goblins accounts](../commands/accounts.md), [goblins allowance-floor](../commands/allowance-floor.md)), and `internal/actionsbilling` reads the month's Actions minutes.
- `internal/handoff` screens a packet as a public issue is screened before any of it leaves the PC, and the supervisor already watches for a cloud pull request into a handed-off task's branch.
- `goblins auth request` raises one Command Center card for a step only the Overlord can take, and a secret he enters goes to the vault, never to an agent.

## Places

A place is where one task's work runs.
Two exist: this PC, and a paired machine by its name.
This design adds three, each named by the word `goblins link runs-on` takes:

| Place | Word | For |
|---|---|---|
| Claude Code cloud session | `claude-cloud` | private repositories, on the Overlord's Claude plans |
| Codex cloud task | `codex-cloud` | private repositories, on his ChatGPT plan once it is confirmed to include Codex |
| GitHub-hosted runner | `github-runner` | public repositories, on GitHub's free standard runners |

Each place's facts below come from its provider's documentation, linked, and from one real run on 2026-12-03 on a throwaway branch of this repository, closed and deleted after.

### Claude Code cloud session

Documentation: [Claude Code on the web](https://code.claude.com/docs/en/claude-code-on-the-web), [cloud environments](https://code.claude.com/docs/en/cloud-environments).

- **Start.** `claude --cloud "<prompt>"` starts a session on the GitHub repository and branch of the directory it runs in, so the branch must be pushed first; no flag names another repository or branch.
  Read from the real run: it is interactive only.
  With `-p` it refuses ("--cloud cannot be combined with --print"), and without a terminal it refuses ("--cloud requires an interactive terminal").
  Run in a hidden pseudo console it printed `Created cloud session: <title>`, a `https://claude.ai/code/session_...` link and `claude --teleport <session-id>` within 12 seconds, and nothing more is needed of that process, which is then ended by its pid.
- **Talk to it and stop it.** `claude -p --output-format json --cloud <session-id> "<message>"` sends a running session a message without a terminal.
  Read from the real run: it answered `{"ok":true,"session_id":...,"url":...}` in 2 seconds, so the CEO can steer a session or tell it to stop from a command.
  No command archives or cancels a session: the documentation names only archive and delete in the web interface, so a stop is a message, and a session that ignores it is archived from its link on the Overlord's card.
  An idle session pauses after a few minutes and its machine may later be reclaimed.
- **What it can reach.** An Ubuntu machine; the real run had 4 cores, 15 GiB of memory, 60 GB of free disk, git, Go (fetched on first use), Node 22, Python 3.13 and Docker.
  Network access is set per environment: none, limited (the default: GitHub and package registries), full, or a list of domains.
  The real run, on the default, reached GitHub, the Go module proxy and npm, and its proxy refused other hosts with 403.
  It reaches repositories through the Claude GitHub App or the account's GitHub connection; in the real run `gh` was installed but not signed in, and the session pushed its own `claude/...` branch and opened a draft pull request through its own tools.
  An environment carries environment variables and network secrets, which its proxy attaches so the session never sees them, and a setup script run as root.
- **How long.** No session length and no concurrency cap are documented; a foreground command times out at 2 minutes by default and at most 10.
- **What it uses.** Pro, Max, Ultra, Team and Enterprise plans include it, and it counts toward the plan's usage "alongside the rest of your Claude and Claude Code usage", with no separate charge for the machine.
  So a Claude cloud start reads the chosen account's plan from `quota-axi` and refuses a plan not on that list; on 2026-12-03 the account the real run used read a plan that includes it.
- **Sign-in.** A claude.ai account; an API key, a Console sign-in, Bedrock and Vertex are refused.
  Read from the real run: the pull request it opened was authored by the account `gh api user` names on the PC, as the handoff design found, and its draft started this repository's draft check.
  It opened the draft 59 seconds after the start.

### Codex cloud task

Documentation: [Codex cloud](https://learn.chatgpt.com/docs/cloud), [cloud environments](https://learn.chatgpt.com/docs/environments/cloud-environment), [internet access](https://learn.chatgpt.com/docs/cloud/internet-access), [commands](https://learn.chatgpt.com/docs/developer-commands?surface=cli), [pricing](https://learn.chatgpt.com/docs/pricing).

- **Start.** `codex cloud exec --env <environment-id> --branch <branch> "<prompt>"` submits a task; `codex cloud list --json`, `codex cloud status <task-id>` and `codex cloud diff <task-id>` read it, and `codex cloud apply <task-id>` applies its diff to a local checkout (codex-cli 0.160.0's own help).
  No command opens a pull request or cancels a task: the web interface does both.
- **What it can reach.** A container, by default the `universal` image, at the chosen branch of a repository its environment names.
  A setup script runs first with internet access; during the agent's own work internet access is off by default, or on with a list of domains.
  Secrets reach only the setup script; environment variables last for the whole task.
- **How long.** No task length or concurrency cap is documented.
- **What it uses.** Codex is included in the ChatGPT Free, Go, Plus, Pro, Business, Edu and Enterprise plans; local and cloud work share the plan's allowance, and "cloud tasks may use more of your allowance than local messages".
  An API key's use is billed separately and gives no cloud tasks.
- **Sign-in.** ChatGPT sign-in through `codex login`, and an environment created for the repository on the web.
- **No real run yet.** On 2026-12-03 this PC's Codex sign-in read `Logged in using ChatGPT`, but `codex cloud list` answered 401, "Could not parse your authentication token. Please try signing in again", and `quota-axi --provider codex` read `auth_required`.
  So whether his plan includes Codex was not confirmed, and no Codex work starts until it is ([Confirming Codex](#confirming-codex)).
- **Signed in again.** At 23:47Z the same day he signed in again on a run card, and the first two confirmations held: `quota-axi --provider codex` read plan `team`, his ChatGPT Business plan, which includes Codex, with fresh windows, and `codex cloud list --json` answered.

### GitHub-hosted runner

Documentation: [Actions limits](https://docs.github.com/en/actions/reference/limits), [Actions billing](https://docs.github.com/en/billing/managing-billing-for-your-products/managing-billing-for-github-actions/about-billing-for-github-actions), [running a workflow by hand](https://docs.github.com/en/actions/using-workflows/manually-running-a-workflow), [the GITHUB_TOKEN](https://docs.github.com/en/actions/security-for-github-actions/security-guides/automatic-token-authentication), [Claude Code GitHub Actions](https://code.claude.com/docs/en/github-actions).

- **Start.** `gh workflow run <workflow> --ref <branch> -f <input>=<value>` starts a `workflow_dispatch` workflow, which must exist on the default branch; `gh run view <run-id>` reads it, and `gh run cancel <run-id>` stops it.
  Read from the real run: a push-triggered job on a throwaway branch waited 1 minute 52 seconds for a runner, and `gh run cancel` ended it 22 seconds after the call.
- **What it can reach.** The real run's `ubuntu-latest` had 4 cores, 15 GiB of memory, 87 GB of free disk, git, Go, Node 24, Python 3.14, Docker and `gh`, no Claude or Codex CLI, and open internet: GitHub, the Go module proxy, npm, Anthropic's and OpenAI's APIs all answered.
  It holds only what the workflow and the repository's secrets give it.
- **How long.** A job on a GitHub-hosted runner runs at most 6 hours.
  GitHub Free runs up to 20 standard jobs at once, shared with every CI run.
- **What it uses.** Standard hosted runners are free for public repositories and use no included minutes; a private repository's minutes are billed, so a private repository never goes here.
  The harness inside it is the Claude Code GitHub Action, which with `claude_code_oauth_token` (made by `claude setup-token`) uses the Claude subscription of the person who made the token "instead of API billing".
  The [Codex GitHub Action](https://github.com/openai/codex-action) describes only an OpenAI API key, which is billed per use and outside his plan, so Codex never runs on a runner.
- **Sign-in.** The repository's secret `CLAUDE_CODE_OAUTH_TOKEN`, the Overlord's step.
  A pull request opened with the workflow's `GITHUB_TOKEN` starts no other workflow, so its CI would never run: the runner pushes a branch only, and the PC opens its pull request with `gh` as the account it works as.

## Choosing

The CEO picks each task's place, by rule unless he names one by hand.

**Which projects.** A project goes to a cloud place only once its Runs on says so: `goblins link runs-on <project> claude-cloud`, `codex-cloud`, `github-runner`, or `cloud`, which picks among the three by the rule below.
`automatic` keeps the meaning #3031 gave it, the most free memory among this PC and the machines in reach, so no project set to it moves to a cloud place by this design.

**By hand.** A brief's Delivery block may carry `place: <word>` with any of the words above, `this-pc` or a machine's name, and it wins over the project's setting, subject to the refusals below.

**The rule**, for a project set to `cloud`, in order:

1. A task stays on this PC when it cannot leave: its project runs local services ([services](../contract/services.md)); its brief names an MCP server or a credential its place's environment does not hold ([Credentials](#credentials)); its delivery mode is `local-only`; it claims no GitHub issue, since the issue is the only ask a cloud place is sent; or its repository's default branch is not protected ([Credentials](#credentials)).
2. A public repository tries `github-runner`, while its workflow and secret are installed and the runner budget has room, then `claude-cloud`, then `codex-cloud`.
3. A private repository tries `claude-cloud`, then `codex-cloud`.
   A place is tried only while its budget has room and, for Codex, once Codex is confirmed.
4. Otherwise it waits for room as a start on this PC does today, and the board says which budgets are short.

**Refusals.** A start at a place is refused, naming why, for a private repository at `github-runner`, for `codex-cloud` before Codex is confirmed, and for any reason of rule 1.
A refused hand choice is never moved elsewhere silently: the start waits and says why.

**The preview.** `goblins route` prints the place it would pick and why, such as `place: claude-cloud (private repository; issue #N; account with the most week left N%)` or `place: this-pc (its project runs local services)`, and the CEO reads it before a start, as it reads the lane today.

## Balancing

Each place has a budget, read before every start there, and a start never takes a place past it.

| Place | Budget | Read from |
|---|---|---|
| This PC | free memory, free disk and the room for a start, as today | `CheckLaunch` |
| A paired machine | its free memory and whether it is full, as today | its beat |
| `claude-cloud` | each Claude account's week above its floor, and at most `cloud_places.claude.most_running` sessions per account | `quota-axi`, the place records |
| `codex-cloud` | Codex's windows above Codex's floor, and at most `cloud_places.codex.most_running` tasks | `quota-axi`, the place records |
| `github-runner` | at most `cloud_places.github_runner.most_running` runs across every repository of the home, since GitHub Free's 20 concurrent jobs are shared by all of them and by CI, and the token's Claude account's week above its floor | the place records, `quota-axi` |

- A cloud session shares its account's week with that account's goblins, so the same floor holds both, and a Claude cloud start takes the account with the most week left above its floor, as a Claude goblin does.
- A Codex cloud task may use more allowance than local work, so a Codex start reads Codex's windows fresh, never older than `quota.MaxAge`.
- `cloud_places` sits in the home's `config/fleet.json`; the shipped defaults are 2 Claude sessions per account, 2 Codex tasks and 4 runner runs for the whole home, and each is read anew at every start.
- A task counts against its place's budget while its record is `starting` or `working`, and stops counting once it is `pull-request`, `failed`, `stopped` or `finished`.
- When a place's budget is short, rules 2 and 3 try the next place; a task named to a place by hand waits instead.

## Monitoring

**Records.** Each task at a cloud place has a record at `state/cloud-places/<task>.json`: its place, the account or environment it runs on, the session, task or run it runs as, its branch once it is known, the issue it claims, when it started, its time limit, when it last moved, its pull request, its packet's digest, and its state: `starting`, `working`, `pull-request`, `failed`, `stopped` or `finished`.
It is a record of its own, as a handoff's is, beside `fleetlink`'s placements, since the place answers through its provider and GitHub rather than through a machine's beat.
The branch of a runner or Codex task is the one the PC names in its packet, `goblins/<task>`, and is known from the start.
A Claude session names its own `claude/...` branch, so its record holds none until a pull request with the task's marker appears, and before that the supervisor reads no branch for it.

**What the supervisor reads**, every 2 minutes for a task with a record, each call bounded by `ghCallTimeout`:

- for every place, the open pull requests holding the task's marker, and once a branch is known, its head, through the reads it already makes of open pull requests in watched repositories;
- for `codex-cloud`, `codex cloud status <task-id>`;
- for `github-runner`, `gh run view <run-id> --json status,conclusion`.

**Wakes.** The supervisor wakes the CEO when a cloud task:

- opens its pull request, or moves its head, once per new head;
- fails: Codex reads failed, the run ends anything but success, or a session's pull request closes unmerged;
- stalls, which each place reads by what it can see: a run still queued, or a Codex task still pending, `cloud_places.stall_minutes` after its start, 45 by default; and at every place an open pull request whose checks failed and whose head has not moved for as long.
  A Claude session's status cannot be read and it pushes nothing until it is done, so before its pull request only its time limit watches it, and no stall is raised;
- runs past its time limit, `cloud_places.limit_minutes`, 180 by default, or the brief's own; at the limit the supervisor stops it as **Stop** does, then wakes the CEO.

**After a stop.** **Stop** and the limit move the record to `stopped` at once, whether or not the place obeys, so it frees its budget's place then.
A Claude session that ignores the stop message keeps its link on the Overlord's archive card, and a pull request it opens after the stop raises one wake and is never landed without the CEO's word.

**The board.** A cloud task shows on the board like any other task, in the rows `placedTasks` builds for #3031's machines: its place ("Claude cloud", "Codex cloud", "GitHub runner"), its status, its run time, its pull request, and a link to the session, task or run.
**Stop** on its card stops it where it runs: `gh run cancel` on a runner; on Claude a message telling the session to stop and push nothing more, with the session's link on a Command Center card for the Overlord to archive it once it ignores that; on Codex, which has no stop command, the task's link on that card.
`goblins status` names the cloud tasks, and the CEO's digest counts them by place.

## Results

Results come back through GitHub, as a handoff's do, and the cloud's work reaches the PC's disk only for a Codex task, for as long as its diff is applied.

- **Claude cloud** pushes its own `claude/...` branch and opens the pull request itself into the default branch, ready, as the packet says; its author is the account `gh` works as.
- **Codex cloud** ends with a diff and no pull request, so the PC applies it with `codex cloud apply` in a temporary worktree, commits it on the task's branch, pushes, opens the pull request and removes the worktree.
  That worktree is a start on this PC like any other: it waits for room and disk, and the cleanup that removes it is tested.
- **The runner** pushes the task's branch with its job's token, and the PC opens the pull request, since one the token opens starts no CI.

Each pull request says `Part of #N` for the issue it claims, and holds the marker `<!-- goblins-task <task-id> -->`, by which the supervisor ties it to its task.
The task's frozen delivery mode lands it like any other: GitHub's checks judge it, the supervisor records it as `goblins pr check` does, and the merge train lands it.
A check that needs Windows, which none of the three places runs, is judged by GitHub's Windows jobs alone, and the packet tells the place to say in its pull request which commands it could not run.
The cloud never merges, never marks another pull request ready and never pushes to a branch that is not its own.
The packet says so, but a prompt enforces nothing: the place's own GitHub access could push to the default branch, so the default branch's protection is what stops it ([Credentials](#credentials)).

## Credentials

**The packet.** A cloud place is sent one prompt, the start packet, and nothing else of the home.
It names the repository, the issue it claims, the default branch, for a runner or Codex task the branch `goblins/<task>` to push, the delivery mode and the verification commands frozen at intake, each Windows-only one marked as the handoff marks them, and the rules: branch from the default branch, push only to your own branch, open one pull request with `Part of #N` and the marker, say in its body what you ran and what you could not, never merge, never mark anything else ready.
It carries no brief, decision, status line or memory: the issue is the ask, so a task with no issue is not sent (rule 1).
Every packet passes the screen `goblins issue file` applies to a public repository's issue, on private repositories too, and a start refuses, naming the line, rather than redacting it.

**What a place may hold.** A task goes to a place only when that place holds the credentials its brief's Authentication section names and no other:

- GitHub is reached through the place's own GitHub connection: the Claude GitHub App or the account's connection, the Codex environment's repository, or the runner's job token, scoped by the workflow's `permissions` to `contents: write`.
- That access can write any branch the repository leaves open, and the ask comes from an issue anyone may have written on a public repository.
  So a repository takes cloud tasks only while its default branch is protected by a rule or ruleset that refuses a direct push and requires a pull request, read through `gh api repos/<owner>/<repo>/rules/branches/<default>` before every start; this repository's `main` already holds a `pull_request` rule.
  The other tasks' branches are not protected, and a cloud task's pushes to them would show as a moved head their own goblins refuse to build on, as a handoff's return refuses today.
- At first a cloud place takes only briefs whose credentials line names `github` or `none` and whose MCP line names none; every other brief stays on this PC.
- A service the Overlord later grants to a place goes into that place's own store, never a prompt: a Claude environment's network secret, a Codex environment's secret, a repository secret.
  Each grant is his card through `goblins auth request`, and the home records which services each place's environment holds, never their values.

**The runner's workflow** is `.github/workflows/goblins-task.yml`, installed in a public repository by a pull request of its own.
It runs on `workflow_dispatch` alone, which only an account with write access can start, so a pull request from a fork never runs it and never sees its secret; it never runs on `pull_request` or `pull_request_target`.
Its job's `timeout-minutes` is the task's limit, at most 360, and it runs the Claude Code GitHub Action with the packet as its prompt and `CLAUDE_CODE_OAUTH_TOKEN` from the repository's secrets.
The packet reaches it as a workflow input, which a public repository shows in its run's log, which is one more reason every packet is screened as a public issue is.

**His steps**, each one Command Center card through `goblins auth request`, never a chat message:

- each Claude account that takes cloud sessions connects to GitHub on claude.ai with access to the repositories it may work on;
- a public repository that takes runner tasks gets `CLAUDE_CODE_OAUTH_TOKEN`: he runs `claude setup-token` on a run card, the value goes to the vault as a secret, and `goblins` sets the repository's secret from the vault without printing it;
- Codex: he signs in again with `codex login` on a run card, then creates an environment for each private repository that takes Codex tasks on its page on the web.

### Confirming Codex

His words read as Codex being part of the ChatGPT plan he took on 2 Dec, and no Codex work starts on that reading alone.
After his sign-in, `goblins` confirms it from the account itself, and records when:

1. `quota-axi --provider codex --json` names a plan that includes Codex, with fresh windows.
2. `codex cloud list --json` answers, which a plan without Codex cloud access or a stale sign-in does not.
3. The repository's environment is listed, so a start has an `--env` to name.

Until all three hold, `codex-cloud` refuses each start with the step that is missing, and the route preview says so.

Read on 2026-12-03 at 23:47Z, after his sign-in: the first two hold.
The third waits for the Codex pull request's card, which asks him for an environment per private repository, since Code Goblins goes first and, being public, needs none.

## Where this meets #3031's machines

The work builds on `internal/fleetlink`, not beside it.
The CEO is told of each of these as it lands, so the two lines of work never fight over them:

- `fleetlink.ThisPC` and `fleetlink.Automatic` gain siblings for `claude-cloud`, `codex-cloud`, `github-runner` and `cloud`, and `Board.SetRunsOn` accepts them.
  Those words are reserved: pairing (`goblins link add`, `goblins join`) refuses a machine named with one, so `runs-on <project> cloud` can never mean a machine called `cloud`.
- `Board.Where` stays about machines: it reads only a project's name and this PC's free memory, and the choosing rule needs the task's brief, delivery mode, issue, repository and budgets.
  So for a project set to a cloud word `Where` answers "" as for this PC, and a new per-task chooser, `cloudplace.Choose`, decides first, given the task's start plan.
- Every caller of `Where` asks `cloudplace.Choose` before it, so a cloud word never reaches `Board.Place` as a machine's name:
  the supervisor's start (`internal/supervisor/start.go`), which starts the task at the chosen place where it now places it on a machine;
  the scheduler (`internal/supervisor/scheduler.go`), whose one placing task per pass stays for machines, while cloud starts go through the start path with their own budgets;
  and `goblins spawn`'s `placeElsewhere` (`cmd/goblins/link.go`).
- `placedTasks` builds a cloud task's row as it builds a placed task's, so the board shows every place in one list.
- `goblins link runs-on` and its page document the new words.

## Not goals

- Running the supervisor, the board or the home in a cloud place.
- Moving a running task to a cloud place: that is `goblins handoff`, which stays as it is.
- Running a private repository's work on a GitHub-hosted runner, or any repository's work on another repository's runner.
- Codex on a runner, which bills an API key outside his plan.
- Moving any task to a cloud place because this design landed: a project goes there only once its Runs on says so.

## Tests

- The choosing rule, each step and each refusal, as a table over a project's record, the repository's visibility, the brief's credentials and MCP lines, its delivery mode, its issue and each place's budget, with the route preview's words.
- A public repository with no runner workflow goes to `claude-cloud`, and a repository whose default branch takes a direct push goes nowhere but this PC.
- `goblins link runs-on <project> cloud` sets the cloud chooser even beside a paired machine, and pairing refuses a machine named `cloud`, `claude-cloud`, `codex-cloud` or `github-runner`.
- No cloud word reaches `Board.Place` from the start, the scheduler or `goblins spawn`.
- Each budget: a start at a full place goes to the next by rule and waits by hand, a stale `quota-axi` reading counts as no room, and a stopped task frees its place at once.
- The start packet: built from a task whose brief, decisions and status lines hold marker text, it carries none of them; it refuses a credential value, a private key, a key-shaped word, a path on this machine, a teammate's name, an @mention other than the owner and a private project's name, on private repositories as on public ones.
- Each place's start, read and stop against a recorded command line, never a real provider: the Claude start's pseudo console output parsed for its session, a Codex status per state, a run's status per conclusion.
- The supervisor raises one wake per new head, one per failure, one stall and one time limit, and stops a task at its limit; a Claude session with no pull request yet raises no stall, and its record holds no branch until its marked pull request appears.
- The runner workflow runs on `workflow_dispatch` alone, with `contents: write` and the task's limit.
- Codex stays refused until each of the three confirmations holds.
- The new package, `internal/cloudplace`, holds the logic and its tests and runs on the Linux CI job, with `cmd/goblins`, the supervisor and the board as thin callers, as `internal/handoff` does.

## Pull requests

In this order, each under the 2,000-line review, each test seen failing first:

1. This design.
2. **Places and choosing**: `internal/cloudplace` with `cloudplace.Choose`, the repository and default branch protection read, the runner's room and the issue a brief claims, `goblins link runs-on` taking the reserved words through `fleetlink` and pairing refusing them, and `goblins route` naming the place.
   Nothing starts at a cloud place yet.
   A project needing Windows, a device or the home has no flag of its own, since a project reaches a cloud place only once the CEO sets its Runs on to one.
3. **Monitoring**, in two pull requests, all against a place whose provider is a test double:
   first the records, the supervisor's reads, its four wakes and the stop at the limit;
   then the board's place, status, run time and pull request on the rows `placedTasks` builds, `goblins status` and the digest.
   **Stop** on a card comes with each place's own pull request, since a place without its provider has nothing to stop it with.
4. **Claude cloud**: the start packet and its screen, the budgets, `cloudplace.Choose` before every caller of `Board.Where`, the start in a hidden pseudo console under the chosen account, the session's record, **Stop** on its card with the stop message and the archive card, and the card that connects an account to GitHub.
   The start packet and budget preview ship first.
   The local preflight then checks the selected Claude account's fresh plan, the task's approval and the account's repository access, and screens the packet before the provider can receive it.
   The preflight runs before machine placement and is tested with provider doubles.
   A separate change wires the provider start and Stop controls.
5. **GitHub runner**: the workflow, the pull request that installs it in a public repository, the secret card and setting the secret from the vault, the start, read and cancel, **Stop** on its card, and the PC opening the pull request.
6. **Codex cloud**: the sign-in card, the three confirmations, the start, read and apply, **Stop** on its card with the task's link, and the PC opening the pull request.
   It says `Fixes #3400`.

## Open questions

These reached the Overlord as one card, published by the CEO, and on 2026-12-03 he answered "Take all five recommendations".
So each is decided:

1. **Which projects go to a cloud place first?**
   Only Code Goblins, as `cloud`, until a week of its tasks has run there, so one public repository proves the runner and Claude cloud before private work moves.
   Every other project keeps its Runs on until he says otherwise.
2. **Which Claude accounts take cloud sessions?**
   Every account the home names, each connected to GitHub once on his card, so cloud sessions follow the same week-balancing as goblins.
3. **How does a runner sign in to Claude?**
   A token from `claude setup-token` on one of his accounts, as the repository secret `CLAUDE_CODE_OAUTH_TOKEN`, so it uses his plan and bills nothing per use.
4. **What time limit does a cloud task get by default?**
   3 hours: `cloud_places.limit_minutes` ships as 180.
5. **Codex: sign in now so the CEO can confirm the plan?**
   Yes: he signs in again with `codex login` on a run card the CEO publishes, and the Codex place stays shut until the three confirmations hold.
   He signed in at 23:47Z, and the first two confirmations hold ([Confirming Codex](#confirming-codex)).
