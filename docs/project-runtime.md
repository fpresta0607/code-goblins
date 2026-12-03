# Project runtime contracts

Code Goblins keeps secrets in the existing auth store and keeps infrastructure shape in `data/projects/<project>/project.json`. The runtime manifest is strict JSON: unknown fields fail closed, provider strings are intentionally open-ended, and credential values are never valid manifest data.

```json
{
  "project": "northwind",
  "services": [
    {"name":"postgres","kind":"database","provider":"supabase","environment":"production","location":"remote","env":["DATABASE_URL"],"health":["psql","$DATABASE_URL","-c","select 1"]},
    {"name":"redis","kind":"redis","provider":"upstash","location":"remote","env":["REDIS_URL"]},
    {"name":"vectors","kind":"vector-store","provider":"qdrant","location":"remote","env":["QDRANT_URL","QDRANT_API_KEY"]},
    {"name":"frontend","kind":"frontend","provider":"vercel","environment":"production"},
    {"name":"backend","kind":"backend","provider":"fly","environment":"production","depends_on":["postgres","redis","vectors"]}
  ],
  "deployment": {
    "required": true,
    "targets": [
      {"name":"web","provider":"vercel","command":["vercel","--prod"],"verify":["curl","-f","https://app.example.com/api/health"]},
      {"name":"api","provider":"fly","command":["flyctl","deploy"],"verify":["curl","-f","https://api.example.com/health"]}
    ]
  },
  "verification": {
    "fast":[["go","test","./internal/foo/..."]],
    "full":[["go","test","./..."]],
    "changed_only":true,
    "ci_runs_every_test":true,
    "max_fast_seconds":90,
    "max_full_seconds":900,
    "reuse":{"tiers":["fast"],"inputs":["internal/boardweb/dist"],"tools":[["go","version"],["goblins","version"]],"environment":["GOFLAGS"],"max_age_hours":24}
  },
  "security": {
    "mode":"risk",
    "fast":[["gitleaks","detect","--no-git"]],
    "deep":[["govulncheck","./..."]],
    "triggers":["auth","payments","migration","infra"]
  },
  "hygiene":{"supersede_clean":true},
  "routing": {
    "default_lane":"open-builder",
    "escalate_to":"subscription-rescue",
    "lanes": {
      "open-scout":{"harness":"pi","model":"openrouter/your-preset","effort":"low"},
      "open-builder":{"harness":"pi","model":"your-open-model","effort":"medium"},
      "subscription-rescue":{"harness":"codex","effort":"high"}
    }
  },
  "budgets": {
    "scout":{"warn_context_tokens":30000,"compact_context_tokens":50000,"restart_context_tokens":80000,"max_repair_rounds":1},
    "builder":{"warn_context_tokens":50000,"compact_context_tokens":75000,"restart_context_tokens":110000,"max_repair_rounds":2}
  }
}
```

`goblins spawn` without `--harness` deterministically classifies the task and selects a lane from the manifest's `routing` block when it defines lanes, otherwise from the fleet table in `data/routing.json` (`goblins doctor` prints it).
A missing, stale, or unparseable quota-axi is no evidence of exhaustion.
Explicit `--harness`, `--model`, and `--effort` remain authoritative overrides, and `--auto` is an alias for the default.
A project without a manifest routes from the fleet table and gets no capsule.
Spawn writes `runtime-capsule.md` and `task-capsule.json` under the task temporary directory, containing names and policy, never secret values.
The brief it hands the goblin asks for `evidence.json` as JSON of explicit string, number and boolean fields, under 256 KB, from a writer that ends within a minute.
It names `[IO.File]::ReadAllText` for a file's content, never `Get-Content`, whose Windows PowerShell 5.1 string carries provider objects that `ConvertTo-Json` walks: one evidence writer grew to 7.9 GB that way and never wrote its file.

### Root issue repository

The optional `issue_repository` field names the GitHub repository for operational root issues, as `owner/name`, for example `"issue_repository": "acme/private-ops"`.
`goblins issue file`, merge trains and the supervisor file there; when the field is empty or absent, or the project has no record, they use the checkout's origin.
Malformed values are refused before filing.
The selected repository must still belong to the fleet and have issues enabled, and its visibility determines the public-data screening; credentials are screened on every destination.
This setting grants no credentials, moves no existing issues and leaves code repository operations and test identities unchanged.
New issues carry an opaque source identity so projects sharing one issue repository remain distinct; existing issues without that identity belong to the repository that holds them.

### Risk paths

The optional `risk_paths` field adds the project's own paths whose change keeps a gate run's checks on the strongest model however small it is, by rule, for example `"risk_paths": {"production": ["services/api/"], "schema": ["*.sql"]}`.
A rule name every project has, which is credentials, merging, money or production, gains the paths, and any other name is a rule of its own.
Each rule name is one word with at least one path, and a path pattern that cannot be read is refused when the record loads.
So is a pattern with `**`, which is not read: a name with no slash already matches at any depth, as `k8s/` matches every `k8s` folder.
So is a pattern with a `\`, since a path is written with `/`, as git writes it.
[Checks sized by risk](pipeline.md#checks-sized-by-risk) says how a run is sized and how the patterns match.

### Execution routing

Board starts and automatic starts pass only the engine settings explicitly named by the backlog row or brief, with the row winning separately for each field.
An unspecified harness, model or effort stays empty until spawn chooses it, and a generated brief preserves those empty settings.
The queued snapshot therefore describes preferences rather than predicting a dispatched model.
The board labels empty queued fields Automatic and saves each field independently.
An explicitly empty backlog field overrides the brief, so returning a field to Automatic does not restore an older brief preference.
A helper follows its own brief's classification and explicit engine settings, independently of its parent's model.
Its mode stays local-only, its project and branch stay owned by its parent, and its brief cannot expand inherited credentials or MCP access.
Invalid explicit settings and a conflicting helper mode are refused before its status or brief is written.

When quota-axi reports a provider or model scope as `exhausted_now`, fallback follows only the capability order the policy declares:

| Task | Permitted lane order |
| --- | --- |
| Class-specific work, including mechanical and scout | Class lane, default lane, escalation lane |
| Ordinary work | Default lane, escalation lane |
| High-risk work or a second attempt | Escalation lane only |

Each lane is tried at most once.
If none of the permitted lanes is usable, spawn refuses with their quota evidence and reset time when known.
High-risk work also refuses when no escalation lane is configured.
Available quota in an unrelated light lane cannot authorize a downgrade, and arbitrary model names do not establish equivalent capability.
The existing `routed` diagnostic names the selected lane, class, risk, policy source, wanted lane when fallback occurred and evidence for each lane tried.
The spawn's task record names the model and effort it actually launches.

The committed `data/routing.json` currently ships Claude lanes: `deep` and `scout` use `fable` at `xhigh`, `build` uses `opus` at `high`, and `mechanical` uses `sonnet` at `medium`.
Installation writes this table only where it is missing, so a home's tuned policy may differ.
This routing fix changes neither that shipped table nor any private home's table.

A conservative Codex proposal, to be applied separately after capability-safe fallback is installed, is:

| Lane | Harness | Model | Effort | Intended work |
| --- | --- | --- | --- | --- |
| `mechanical` | `codex` | `gpt-6-luna` | `medium` | Narrow, explicitly specified edits with regression checks |
| `build` (default) | `codex` | `gpt-6.1-sol` | `high` | Ordinary implementation and debugging |
| `scout` | `codex` | `gpt-6.1-sol` | `medium` | Investigations that produce a report |
| `deep` (escalation) | `codex` | `gpt-6-astra` | `high` | Architecture, security, migrations, rescue and retries |

These identifiers and effort levels were present in the local Codex catalog on 2026-10-12.
The allocation is a proposed policy, not a measured equivalence or a benchmark result.
Official model documentation describes [GPT-6 Luna](https://developers.openai.com/api/docs/models/gpt-6-luna), [GPT-6.1 Sol](https://developers.openai.com/api/docs/models/gpt-6.1-sol) and [GPT-6 Astra](https://developers.openai.com/api/docs/models/gpt-6-astra).
Local catalog availability does not prove account quota, and API pricing does not establish subscription consumption.
No paid model probe or automatic paid-provider fallback is required to choose or validate the routing policy.

Verification is tiered. `goblins verify <task> --tier fast` is the default changed-scope gate; `full` is the project regression gate; `deep` is for expensive validation. Every command produces structured timing, exit, scope, task and source evidence, the source being the commit and the git tree of the files git does not ignore as they were on disk, read once its turn was taken and again once it had ended, as docs/pipeline.md says. Ignored files, such as installed dependencies, are no part of it. A command whose two reads differed, could not be read, or were incomplete tested no one source, so it fails whatever its exit code, and its failure says why. Each command waits its turn in the machine's one line for heavy runs and runs as a measured execution, whose record its result names, and its time limit starts when it starts, so its wait in line never counts against it. A tier that names no command, or an empty one, fails, and so does a tier whose result cannot be saved. Before it waits, a tier saves one entry with status `running`, so a tier ended in its wait never leaves an earlier pass standing, and a tier that runs nothing saves one entry with status `not_run` and why. Each command's entry says `passed`, `failed` or `timed_out`. What a command leaves running more than ten seconds after it exits is ended and named on standard error and in the command's entry, and the tier keeps the command's own result. A machine service it started, such as Docker Desktop, serves the whole machine, so it is left running and named apart, under `spared`. A tier with an empty command runs none of its commands. A security mode that asks for no scan of a change runs nothing, saves an empty result and passes. `goblins security` follows the project security mode. `goblins deploy` executes every declared target and its verification command, so GitHub CI cannot substitute for a required Vercel/Fly/Railway/custom deployment.

A tier takes a pass it already has instead of running when the record declares `verification.reuse` and names the tier among its `tiers`, of `fast`, `full` and `deep`: a tier not named runs every time.
The declaration names the files and folders inside the worktree that git ignores and the checks read (`inputs`), commands whose output names the tools they run (`tools`), the variables they read (`environment`), and how old a pass may be (`max_age_hours`, a day unless set, a week at most).
The key of a pass is the project, the tier, its commands, its time limit, the stamped `goblins` build that verifies, the complete source as docs/pipeline.md describes it, where the branch left the default branch (`origin/HEAD` or `origin/main`), a digest of the inputs, each tool's output, a digest of each variable's value, so that no secret is written down, and the operating system and architecture.
The key is read three times, each within two minutes: before the tier and after it, outside the machine's line, and once the tier's first command holds its turn, inside it, since the worktree can change while the tier waits.
Each command's own source reads come within its turn.
A pass is kept only when every command passed on that very source and the key reads the same after the tier as at its turn, and it is taken again only for the same key, within its age, while it is a whole pass and each command's execution record is there and still shows a pass on that source.
Only the first command reads the key at its turn, so a declared input an earlier command changes leaves the tier's pass unkept.
A tier that finds at its turn a pass kept for the key it reads then, as one a run ahead of it in the line kept while it waited, takes that pass instead of running and says when the pass was kept, and its first command's execution record says it never started and why.
A tier whose key, or whose pass, cannot be read at its turn runs and keeps no pass, which it says.
Taking a pass at the turn saves a run only when the pass is there by then: identical runs are never merged or cancelled, a run that waits behind another of the same key still waits its turn, the run ahead keeps its pass only once it has given its turn back, so a run right behind it can miss the pass and run the tier again, and a tier without `reuse` never takes one.
A taken pass is saved with each result naming it under `reused`, with `reused_at` and `reused_for`, the task that took it, while the result's other fields are the original run's, and the tier says so on standard error.
A record without `reuse` runs every time, and so does an unstamped `goblins` build, an incomplete source, an input that is a link or a junction, a tool command that fails, or a worktree with no default branch to measure against, which the tier says.
What the key does not hold can change a check's result unseen: files outside the worktree, the network and services, the time of day, every variable not declared, line endings, modes and the case of a name as docs/pipeline.md says, the Windows build, and a change made and undone between the two reads of the key.
A `goblins` a tier's command starts from its PATH is another build than the one that verifies, so a tier that runs `goblins` declares `["goblins","version"]` among its tools.
Files git ignores by `.git/info/exclude` or a user's `core.excludesFile`, as the dependencies and `.env` copies goblins links into a worktree, are no part of the source, so a check that reads them declares them as inputs.
A dependency folder goblins links in is a junction, which no key reads, so a record declares a file inside it instead, as a lockfile or an install marker.
A pass is kept for a week at most, and taken only while the execution records it names are kept.
These same-user records save a local run and approve no GitHub check.

A record whose `verification.ci_runs_every_test` is true says the project's CI runs every test, its browser suite too, on each pull request.
Each no-mistakes goblin of that project is then told at spawn, and again when a switch starts it in a new conversation, to run the named tests of its change, which need no turn, and never `goblins gate test`, a whole package tree or the browser suite by hand, since CI runs them and its pipeline's Test step runs the baseline before the push (#3066).
`goblins gate turn` tells such a goblin so once when its own run starts `goblins gate test` or a whole browser suite, as [its page](commands/gate/turn.md) says.
A direct-PR worker runs the tests its change touches by name before each push, and a local-only one has no CI, so neither is told.
A helper is told as its parent is, since its work reaches CI on its parent's pull request.
A spawn or a switch into a project whose record cannot be read is refused, as routing refuses it, and a switch so refused leaves the goblin running as it was.

When a direction is rejected, `goblins supersede <task> --reason ...` records a durable supersede event, writes cleanup instructions, and steers the worker to remove unshipped debris before continuing. `goblins hygiene <task>` reports suspicious test debris without deleting it.

## Checking a project

`goblins project check <project>` says whether what the home knows about a project is still true.
It reads the checkout and the project's files under `data/projects/<project>/` and changes neither.
It starts no command of the project and probes no service.
The one thing it asks outside this machine is where the remote's default branch is, with `git ls-remote`, which writes nothing to the repository.

Every line of its report has the same shape: how bad it is, the area and the check, what was found, the evidence it rests on, and the fix.

```text
high record/record-missing: the project has no record, so nothing steers its routing, verification or deployment | evidence: no file at C:\Users\you\AppData\Local\CodeGoblins\data\projects\northwind\project.json | fix: write that file (docs/project-runtime.md lists its fields)
ok configs/env-files-ignored: git ignores 2 of the project's 2 env files | evidence: git check-ignore names .env, web/.env.local. Examples, which are committed on purpose: .env.example
project northwind: checkout passed, record failed (1 high), gate passed, configs passed, connectors passed, instructions passed
```

The severities are `ok`, `low`, `medium`, `high` and `critical`.
An area passes when none of its lines is worse than `low`, and the command exits 0 when every area asked for passes.
`--area <area>` assesses one area and may be repeated.
`--json` prints the same report for a program, with the drafted record in it.

| Area | What it proves |
| --- | --- |
| `checkout` | This machine has a checkout of the project. The line says which branch and commit were read and when that branch was last fetched, and whether the remote's default branch is still at that commit. |
| `record` | `project.json` is there, the loader takes it, and it names the project it is filed under. Each command of its verification and security tiers is a program this machine has. A record with no verification command is reported, because `goblins verify` then has nothing to run and fails the tier. |
| `gate` | `.no-mistakes.yaml` is on the default branch, a gate's start takes it under the home's pipeline policy, and each command it names has its program, its script files and its package script. Its test step is the repository's own command, since without one an agent chooses what runs. The repository has a workflow for the gate's ci step to wait for, and CI runs the test runners the gate's test command starts. No env file a goblin's worktree shares holds a production value the test setup does not name, and no credential a task's terminal carries is read by the repository and left unnamed by the test setup. |
| `configs` | Git ignores every env file of the project except the examples it commits on purpose. What an env file holds decides its line, not what it is called. A credential or the address of a production store in a file git does not ignore is critical, and the report names its variable and never its value. An environment set to production is no credential and nothing to rotate, so it does not count there. A tracked env file that holds none, such as a demo setup committed on purpose, is a `low` line, `env-file-committed`, and nothing tells the reader to rotate. `worktree.json` shares files the checkout holds and installs with programs and files that exist, and each install it names installs a lock with hashes, since one that resolves versions at a package index gives a goblin no install step (`worktree-install-unlocked`). `services.json` names a compose file the project has, services that file declares, an env file the checkout holds and a check that can run. |
| `connectors` | Every service `auth.json` declares has a user the check can name. Every credential the code reads from the environment, an env example names or an MCP connector in `.mcp.json` authenticates with is declared by a service. |
| `instructions` | Each build, test and lint command `AGENTS.md` and `CLAUDE.md` name has its program, its files and its package script. The ones that are there are listed with their kind for whoever runs or dry-runs them. A deploy, a publish and a migration are listed apart and never run. An install is listed apart too, since a worktree's own install step does it. |

Tracked files are read at the default branch as the checkout last fetched it, never from the folder.
A checkout that lags its remote or sits on another branch would otherwise answer for a repository that no goblin's worktree is cut from.
Each line names the commit it read.

### How old the reading is

Every line that says what it read at the default branch also says when that branch was last fetched, and how long before the run that was.
The time is the last fetch that named the branch, which git keeps as `FETCH_HEAD`, or else the last time the branch moved in this checkout.
The check then asks the remote where its default branch is.
A spawn fetches before it cuts a worktree, so a remote that has moved gives a goblin files the check did not read.
That is `remote-moved`, a `medium` line, and its fix is a `git fetch` in the checkout and a second run.
The check itself never fetches.
A remote that does not answer within 20 seconds, or wants a sign-in, is `remote-unanswered`, a `low` line.
What git writes when it fails is never printed, since it can hold the remote's address.
A checkout that names no default branch of a remote has nothing to compare with, and the folder's own commit is read.

### A project with no checkout

A project the home holds a folder for and this machine has no checkout of is a finding, `checkout-missing`, and not an error.
So is a folder that is no git checkout, such as a leftover folder inside another repository, where git would otherwise answer for the repository around it.
What needs no repository is still read: the record whole, and whether the loaders take `worktree.json`, `services.json` and `auth.json` and whether each names this project.
The verdict says how much of each area was read: `gate not assessed`, `configs passed (the home's files alone)`.
An area that was not assessed never passes, so `--area gate` exits 1 for such a project and `--area record` can exit 0.

### Letter case

Where the checkout's file system ignores case, as Windows and a Mac's default volume do, a folder answers to its name in any letter case.
There the project is named as its checkout's folder is spelled on disk, however the path was typed.
The names inside `project.json`, `worktree.json` and `auth.json` are compared with it by the same rule: without regard to case where the file system ignores it, and exactly elsewhere.
One that names another project is a `medium` line in its area.

### What a command needs

A command of the gate file, of the record, of an instruction file and of a worktree's install runs in a worktree, which is cut from the default branch.
So the default branch answers for every file, folder and package script such a command names.
A file the default branch gained since the folder was last pulled is there.
A copy that only the branch the folder sits on tracks is not, and the line says so.
The check of `services.json` is the one command that runs in the checkout itself, so the folder's files answer for it.

A file git does not track is in a worktree only in two cases, and what the checkout's own folder happens to hold does not answer for it:

- `worktree.json` gives it to the worktree: a path under `link`, or under `dependencies.paths` with the `link` strategy. The folder is then read, since the worktree holds what the folder holds.
- The worktree's install step makes it: a path under `.venv`, `venv` or `node_modules`, when an install command of `worktree.json`, or the one the lockfile at the default branch names, makes that folder.

So `.venv/Scripts/python.exe` is found where the worktree's install is `uv venv` and reported where no install step makes a virtual environment, whether or not the Overlord's own folder has one.
The check reads the install the way a spawn does, through the same function, so the two cannot disagree.
The record's tiers are judged by the same rule, since `goblins verify` runs them in a worktree.

What a command writes does not have to exist before it runs.
The check passes over the target of `-o`, of a flag named for output such as `--outfile`, and of a redirect, the destination of `cp` and `mv`, and everything `mkdir`, `touch`, `tee` and `rm` name.
What the same command reads is still judged.

An instruction file is prose, and prose shows the shape of a command with a name its writer made up, such as "run one test file with `npx tsx --test tests/someFile.test.ts`".
A path counts as made up only when both of these hold:

- its file name holds a placeholder word: some, example, sample, foo, bar, baz, qux, your, my, placeholder, xxx or xyz
- no commit the default branch can reach ever held the path

The second is what keeps a file that is really missing reported: one that was deleted, renamed or moved was once held, whatever it is called.
A folder above the file is never asked, so a missing file under `example/` is still a `high` line.
In a shallow clone the history cannot say, so there every missing path is reported.
A command with a made-up path is not dropped.
It is listed on its own line, `instruction-example-paths`, with its file and line.
The rule is for instruction files only: a made-up path in the gate file is a fault.

### Services and credentials

The connectors area reads names only.
`goblins auth <project> --check` is the command that asks each service whether it answers, and its sign-in request names what only the operator can supply.

A declared service counts as used by one rule, and the draft keeps a service by the same rule:

- a tracked file outside documents and tests reads one of its variables, or
- its own entry in `auth.json` says what uses it outside the repository: a method of `cli`, or a probe, a login or an identity command, whose program is the tool, or
- its entry has a note

The fleet pushes with `gh` in every project and no repository names `GITHUB_TOKEN`, so reading the repository alone can never show that a service is unused.
The goblin that types a command is a reader too.
`connector-unused` is therefore only a service that nothing reads and whose entry says nothing.
The line `connectors-examined` names each service used through a tool, with whether this machine has the tool, and each kept on a note alone, which the check cannot verify.

`connector-undeclared` leaves out three kinds of name, since the fleet supplies none of them:

- a harness's own billing key, which no manifest may inject
- a name only a file under `.github` reads, where GitHub supplies it
- a publishable name

The last two are named on the `connectors-examined` line, so what was left out is seen.

### A test run that can reach production

A goblin's worktree is given its own read-only copies of the env files `worktree.json` lists as `link`, and of no other: with no `worktree.json`, or with one that names no `link`, it is given none.
The gate area reads those files, and the env files the repository tracks, and counts a variable as a production value when it is one of these:

- a live secret key, by its prefix
- an environment switch set to production, prod or live: a variable whose name ends in the word `ENV`, `ENVIRONMENT`, `MODE` or `STAGE`, as `NODE_ENV`, `PLAID_ENV` and `STRIPE_MODE` do, under a public name too
- an address of a data store, a queue or a reporting sink whose host is not this machine, by a word of its name such as `DATABASE`, `REDIS` or `SUPABASE`
- an address on another host that carries a login, whatever it is named: a password in front of its host, or a credential in its query
- a value that starts the way a secret key does, whatever variable holds it
- a variable named like a credential whose value is shaped like one and is no test key or publishable key
- plain text under the name of a credential a person types, a password, a passphrase, a shared secret or an access code, unless it reads as a placeholder: `ADMIN_BASIC_PASSWORD`, `SMTP_PASS`, `CRON_SECRET`

A variable is named like a credential when its name ends in `KEY`, `TOKEN`, `SECRET`, `PASSWORD`, `PASS`, `PASSWD`, `PWD`, `PASSPHRASE`, `PASSCODE`, `DSN`, `CREDENTIAL` or `CREDENTIALS`, or in `CODE` or `CODES` after `ACCESS`, `AUTH`, `INVITE` or `SECURITY`.

The address of a production store under a public name, such as `NEXT_PUBLIC_SUPABASE_URL`, is no credential alone and is not counted.
Where the same file holds a key of that service, the line names the address beside it: the key "opens the host" the address names.

**Every count is a floor.**
A rule that reads a name and the shape of a value cannot be closed, so each line says so, and the line `test-env-examined` names every variable whose value was passed over, under why:

- a placeholder under a credential's name, such as `changeme`, `your-key-here` or a local default like `postgres`
- plain text under a credential's name in a file git tracks, which git already publishes
- plain text under the name of a key or a token, which a service issues and no person types
- long random text under a name the rules take for no credential
- an address on another host whose name says no data store

A reader who knows the project can then judge each one.

A publishable key is handed to every browser by design, so it is no credential.
The value is asked first, since it can say what a name cannot.
A key that starts the way a secret one does, or whose own payload names a role other than `anon`, is a credential whatever variable holds it.
A key whose payload names the role `anon`, or that starts `pk_`, `pk.` or `sb_publishable_`, is publishable.
Where the value says nothing the name decides: `PUBLIC` or `PUBLISHABLE` anywhere in it, the word `ANON`, or a prefix a bundler ships to the browser, `VITE_`, `REACT_APP_` or `GATSBY_`.

An env template is read as an example under any of its usual spellings: `.env.example`, `env.template`, `.env-example`, `example.env`.

### What loads an env file

A file in the worktree is not a file a test reads.
The check says what loads each env file, as far as a tracked file shows it, and claims a test only where one does:

- **A test or its setup**: a test file, a `conftest.py`, a runner's config, or the pytest section of `pyproject.toml`.
- **The application's own code**: source code outside the scripts folders, such as a settings class with `env_file`. A test that starts the application runs that code.
- **A script**: a file under `scripts`, `script`, `bin`, `tools` or `ops`, a shell file, a `Makefile`, or a package script.
- **The local stack**: a compose file or a `Dockerfile`.
- **A framework**: `next`, `vite`, `astro`, `nuxt`, `@sveltejs/kit`, `@remix-run/dev`, `react-scripts` or `gatsby` among a package file's dependencies, whose development server and build load `.env`, `.env.local` and the `.env.development` and `.env.production` files by its own rule.

A load is one of these in a tracked file: a dotenv library in any language, `--env-file`, `env_file`, `loadEnvConfig`, `loadEnvFile`, `read_env(`, an import of decouple, or `next/jest`.
A loader loads the env file its line names, and `.env` when it names none, which is what the libraries do.
A document, a lockfile and a list of dependencies name a loader and load nothing.

Where a test, its setup or the application's own code loads the file, a production value is left out when the test setup names its variable.
That is how a project pins what its tests may see.
What is left is reported as `test-reaches-production`, by variable and reason, never by value or host.
The line is `critical` when a live key or a production environment is among them, or when the gate names no test command, since an agent then chooses what the test step runs.
Otherwise it is `high`.

Where no test loads the file, the line is `worktree-holds-production`, and it says what does load it: scripts, the development server, the local stack, or nothing the check knows.
It counts every production value in the file, the ones the test setup names too, since a setup clears nothing for a script.
It is `critical` when a live key or a production environment is among them and `high` otherwise, whoever chooses the test step, since no test stands between the step and the file.
The values are in the worktree either way, within reach of what loads the file and of whoever reads it.

The check reads names, so a setup that clears variables by a rule is not seen and its variables stay on the line.
The lasting fix is on the fleet's side: name a development env file, or none, as `link` in `worktree.json`, so no worktree holds production at all.

### What counts as the test setup

The test setup is every place the check reads for a variable a project pinned for its tests:

- a file a test runner loads before the tests, by its name: `conftest.py`, `pytest.ini`, `tox.ini`, `.env.test`, a setup or config file of jest, vitest, playwright, mocha or cypress, `phpunit.xml`, and the helper files of rspec and minitest
- `pyproject.toml` and `setup.cfg`, when they hold a pytest section
- each test command: the gate's own, or where the gate names none, the test commands the workflows run and the instruction files name, since an agent that chooses the test step chooses among those

A test command is followed through the package script it runs, three deep at most, to the commands that script comes to.
Of each the check reads three things:

- the script it hands an interpreter to run, such as `scripts/gate_test.py` in `uv run scripts/gate_test.py`
- the files it loads before the tests with `--import`, `--require` or `-r`
- the text of the command and of the scripts themselves, since a script can set a variable in front of what it runs

A test file a command names is no setup.
One that reads a variable has not pinned it, so what follows the script on its line, and a file handed to a test runner, to `-m` or to `--test`, is not read.

A suite of `node --test`, `tsx --test`, `go test`, `cargo test`, `dotnet test` or unittest has no setup file: each test file sets what it needs, in a process or a package of its own, so nothing pins a variable for a whole run.
The line says so by the command that starts it, in place of "none this check knows", which is kept for a test command the check can make nothing of.

### What a task's terminal carries

An env file is one of two roads a test run has to production.
The other needs no file: a spawn writes the stored credentials of a task's services into the task's terminal, and a test run started there inherits them.
`link` in `worktree.json` does not touch that road.

Service selection for new briefs and existing task records follows [Credentials by need](contract/authentication-credentials.md#credentials-by-need).
The check evaluates the manifest's default service set separately from services a brief must request explicitly.

The gate area reads `auth.json` and names, for each service, the variables a terminal would carry.
A variable counts as within a test run's reach when both of these hold:

- a tracked file of source code names it as a word of its own, in any letter case: application code or a test, and not a document, a settings file, an env file or a file under `.github`, where GitHub supplies the value
- no place of the test setup names it

A publishable name is left out, as on the env file line, and so is a variable named for tests, such as `TEST_DATABASE_URL`: one of its words is `TEST` or `TESTING`.
Both are named on the line that says what was examined.

What is left is `terminal-reaches-production`, with each variable beside the first tracked file that reads it.
It is `high` when a default service carries one, and `critical` when the gate names no test command as well.
It is `medium` when only a service a brief has to name carries one.
The fix is in the repository, a test setup that names each variable with a value for tests, or in the home, taking `default` off a service or keeping it off the credentials line of a task that runs the tests.

The line `terminal-credentials-examined` says what was read either way: each service with its variables, which services are marked default, which are read by no tracked file, which were left out as publishable, and which services are optional.
The check reads `auth.json` and the repository and never opens the credential store.
So it names variables, and cannot say whether one is stored or whether what it holds is a test value: a terminal carries a variable only when the store holds it.

### Drafting a record

`goblins project check <project> --draft <file>` writes the record the run can vouch for.
It starts from the record that is there, so nothing a person set is drafted away, and fills only what that leaves empty:

- `services` from the services `auth.json` declares and the check counts as used, with credential names and no value
- `verification.fast` from the gate's test command, when that command can run as written, one command for each part of it

A draft has to pass the check that wrote it, and a record with no verification command fails the record area.
So for a record with none, where the gate names no test command a record can hold, the fast tier is filled from the next place the repository names its tests:

1. the test commands its workflows run at the repository's root, each a plain command that can run as written
2. the test commands its instruction files name that can run as written at the root

The check runs none of them.
The command prints where the tier came from on a `draft tier:` line, and `--json` carries the same sentence as `draft_tier`.
Prove each command before the draft is placed.
Where the repository names no test command anywhere there is none to vouch for, so no draft is written, and the command says why and exits 1.

It leaves `verification.full` and `deployment` alone.
A wrong deploy command is one `goblins deploy` would run.
A draft is never written over a file, and never under the home's `data/projects`, where a record steers routing and verification for live spawns.
A person reads the draft, completes it and places it.

### What a gate's start asks of the gate file

`goblins pipeline run` asks three things of a repository's gate file before it starts a gate run, and refuses the run when one fails.
The check asks the same three, each through the pipeline's own code and against the home's policy, `config/pipeline.json`, so every answer is the pipeline's verdict and not a second copy of its rule.

- **The file is there.** A repository with no `.no-mistakes.yaml` at its default branch is refused at the start of every gate run. That is `gate-file-missing`, a `high` line, and it quotes the pipeline's answer. A gate started any other way leaves every step to an agent's choice.
- **Its automatic fix counts are within the policy's.** A gate file may lower how often a gate repairs a step by itself and may never raise it. A count above the policy's, a count the policy does not govern, and a file the pipeline's reader does not take, such as one with YAML anchors, are `gate-file-refused`, a `high` line. Counts the policy takes are `gate-limits-read`, an `ok` line.
- **The agent it pins is one the policy takes.** Before policy version 6 a pin other than the policy's own gate agent is refused: `gate-agent-refused`, a `high` line. From version 6 a run's own launch selection replaces a repository's agent, so a pin decides nothing and the line is `ok`.

With no policy file the check can read, a count is `gate-limits-unjudged` and a pin is `gate-agent-unjudged`, both `low` lines.
A gate file that sets no count and pins no agent, and that the pipeline's reader takes, has no line.

The start also asks things of the task and not of the project, which the check does not read: that the task's work is committed, that no earlier run of its branch is unresolved, that its own branch still holds the gate file, and that its branch is [small enough for one review pass](pipeline.md#driving-a-task).
It asks too that the checkout's copy of the default branch is the remote's, which is what `remote-moved` reports.

### What the check cannot see

The check says only what it read, and these are outside it today:

- What the credential store holds. The terminal line names the variables `auth.json` declares and never opens the store, so it cannot say whether one is stored or whether its value is a test one.
- What the user's own environment sets. A task's terminal starts from it, less the variables of services the task does not carry, so a credential set there reaches every terminal and no line names it.
- A credential only a program reads. A test that starts `gh` uses `GITHUB_TOKEN` though no tracked file names it, and such a variable is listed as read by no tracked file.
- A secret in plain text under a name that does not say so. The env file line names the values it passed over under a credential's name, a random shape or an address, and a plain value under a plain name is not among them. Every count of production values in an env file is a floor.
- A load it has no idiom for, such as a file a program opens and parses by hand, and a loader whose env file is named in a variable. A loader is matched to an env file by the file's name and not by the folder it runs in.
- What a test runner loads by its own rule with no word of it in a tracked file.
- A test setup that pins a variable by a rule and not by name, and a test command the check can make nothing of.
- A checkout below another folder of the projects root. `--unfiled` looks one folder down.
- A program an install step makes outside `.venv`, `venv` and `node_modules`, such as a binary a build writes to `bin`. It is reported as not in a worktree.
- Whether the remote has moved, when the remote does not answer.

### Checkouts the home holds no folder for

`goblins project check --unfiled` takes no project.
It names each checkout directly under the machine's projects root that the home holds no folder for under `data/projects`, one `ok` line each, `checkout-unfiled`.
A spawn can be sent into any of them, and the line says what it would be given there: no env file, since a worktree is given one only when a `worktree.json` names it, no credential from the credential store, since a project with no `auth.json` has no service to grant, and no record to steer its routing or its verification.
It names the env files the checkout holds at its root, which stay in the checkout, and opens none of them.
A last line, `checkouts-examined`, counts the checkouts it looked at and names the home's folders that have no checkout directly under the root, which may be kept elsewhere.
A folder counts as a checkout when it holds a `.git`.
The command exits 0 whatever it names, since a checkout the home knows nothing of is no fault.
To file one, run `goblins project check <its path>` and place what it drafts.

### The project-check skill

The command proves what can be proved without starting anything.
The `project-check` skill is the rest of the pass, one text for every harness, installed with the other skills Code Goblins ships.
It runs `goblins project check` and `goblins auth <project> --check`, then proves each listed build, test and lint command by running it or its dry form.
It runs no deploy, no migration and no test while the report holds a `test-reaches-production` line.
It completes the draft from evidence, proves it in a scratch home with `--area record`, and writes a report with one line for each finding.
A fix in the home's files is the CEO's to place.
A fix inside the project's repository is written up with its proposed text for a follow-up task, which ships through that repository's own gate.
