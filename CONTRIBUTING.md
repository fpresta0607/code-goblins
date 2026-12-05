# Contributing

Thanks for wanting to contribute to code-goblins.

## Workflow

1. Fork [`fpresta0607/code-goblins`](https://github.com/fpresta0607/code-goblins) and clone your fork.
2. Create a branch and make your changes.
3. Run the checks below.
4. Commit with a conventional message - the repo uses `feat(scope):`, `fix(scope):`, `docs(scope):`, and `test(scope):`.
5. Push your branch and open a pull request against `main`.

## Checks

A source build runs `npm ci` and `npm run build` in `frontend` before `go build`: `goblins.exe` embeds the board they build, and one built without it serves a page saying the board was not built.
See [Development](README.md#development) for the requirements before installing a source build.
`go vet` and `go test` need Go alone.
The build lands in `internal/boardweb/dist/board`, which git ignores: a board change commits its source, never its build.

```sh
cd frontend
npm ci
npm run build
cd ..
go run ./cmd/goblins gate prepush
go build ./cmd/goblins
```

Before a direct push, run `goblins gate prepush`.
It picks what your change can break and runs it one check at a time: the imports of every package the change reaches, the tests that read the whole tree, the changed packages, for a change under `frontend` the type check, the lint, the unit tests and the browser specs the change touched or names, then `go vet` of what the change reaches and the packages that import it, nearest first.
For fleet tasks, follow the [selected validation owner](docs/contract/delivery.md#delivery).
It names each check with why before it runs any, and stops at the first failure with one line that names the check and the test.
`--plan` shows the pick and runs nothing.
A slow package runs without the tests this machine has timed at 2 seconds or longer, so nobody has to guess which tests to run by name.
Two kinds of slow test still run: every test in a test file your change touched, and the tests under 15 seconds in the test file named for a source it touched, as `spawn_test.go` is for `spawn.go`.
It starts no check after its time limit, 15 minutes unless `--limit` says otherwise, and names everything it left to CI, which tests what your change reaches on the pull request's own run and every package and browser spec in the merge train's run that lands it: on a Windows machine the whole suite takes an hour or more, where CI's parallel jobs take about eight minutes.
The tests that read the whole tree run here whatever you changed, because a pull request's own run starts only the jobs its change can alter, and a guard in a job it did not start would first fail in the merge train.
`goblins gate test` is the gate's own test step, which runs less, and `go test ./...` still runs everything here when you want it.
See [Verification levels](docs/pipeline.md#verification-levels) for its required guards and platform rules.

CI runs the same steps on `windows-latest` for every push to `main` and every pull request, as parallel jobs defined in [.github/workflows/go.yml](.github/workflows/go.yml).
The `linux` job builds and vets every package on `ubuntu-latest`, vets them for Windows too, and tests every package outside the workflow's `LINUX_EXCEPT` list, whose packages wait on a later layer of the Linux port ([#2366](https://github.com/fpresta0607/code-goblins/issues/2366)) and leave the list as that layer lands.
The `macos` job does the same on `macos-latest`, with cgo on, for the macOS port ([#2535](https://github.com/fpresta0607/code-goblins/issues/2535)), outside its `MACOS_EXCEPT` list.
On a pull request's own run each tests only the packages its change reaches.
A test that is about Windows itself, such as one of consoles, junctions or drive letters, takes a `_windows_test.go` name, so it runs only on Windows, and a test of anything else holds on every system.
A pull request's own run starts only the jobs its change can alter, which the `plan` job chooses with `tools/ciplan`, and a merge train's run and a run on `main` start every job.
A pull request must keep green every job its run starts: the one required check, `test`, passes only when the plan and every job it started passed.
A test that fails in CI runs once more in its job (`tools/citest` for Go, Playwright's own retry for the browser tests): one that passes then is named as a Failed once warning on the `test` check, and one that fails twice fails the job, so fix a test named there rather than leaning on its second try.
A rerun of a Go job that failed that way runs only the tests that failed twice, three rounds that must all pass, in place of the job's share.
A new package needs no change to `.github/workflows/go.yml`, because the `rest` job tests every package no other job names.
A new job does: `JOBS` at the top of that file says what can change each job's result, the plan answers for each job, and `test` counts it, and the workflow's own tests fail until all three agree.
A browser spec or a unit test of the board that reads a file outside `frontend` must have that file listed under the job's paths in `JOBS`, which `frontend/src/outside-reads.test.ts` checks.
A new browser spec needs none either: `frontend/tests/browser-share.ts` deals the spec files out among the browser jobs by the seconds `frontend/tests/browser-durations.json` records, and one more number in that job's `shard` list is one more job when they grow slower than the slowest Go job.
When the jobs' times drift apart, `node tests/browser-durations.ts <run-id>`, run in `frontend` on a go workflow run whose browser jobs all passed, rewrites that file from the run.

`cmd/goblins/winres.json` is the Windows version resource and manifest every build of `goblins.exe` carries, through the `rsrc_windows_*.syso` files beside it.
After changing it, regenerate them in `cmd/goblins` with `go run github.com/tc-hib/go-winres@v0.3.3 make --in winres.json --arch amd64,arm64` and commit them; CI fails when they differ, and a release stamps its own version into them.
Build release and deployment binaries with `-trimpath`, so a commit builds to the same file wherever it is built.

## Repo layout

See [Repo layout](README.md#repo-layout) in the README.

## Tests

Unit tests are deterministic: they inject fake subprocess runners and scripted clocks instead of requiring installed tools.
Telemetry and pipeline database regressions that build fixtures through the `sqlite3` CLI skip when it is absent from PATH.
The authored-recovery guards in `internal/pipeline` require the CLI and fail if it is absent.
CI puts the release pinned in `.github/workflows/go.yml` on PATH before the suite using only the Actions cache.
On Windows, `TestPipelineScopeDecisionNativeFixture` runs when `GOBLINS_REVIEW_SCOPE_NATIVE_FIXTURE` points to the compiled test binary built by overlaying [the native Review fixture](internal/pipeline/testdata/native-review-scope-journey_test.go) into the installed native CLI's source revision.
The fixture supplies its own repository, database, and IPC endpoint, and the managed command reads it through the in-process SQLite runner.
The real-container tests in `internal/sandbox/container_linux_test.go` are the other exception: they build only on Linux, skip unless `GOBLINS_REAL_DOCKER=1`, and then fail unless `docker info` reports an engine that runs Linux containers, so run them with `GOBLINS_REAL_DOCKER=1 go test -run RealContainer ./internal/sandbox` on a Linux machine with Docker.
The [sandbox workflow](.github/workflows/sandbox.yml) runs them that way on `ubuntu-latest` once a pull request that changes the sandbox's paths is ready, and fails unless all three pass.
A test in any package that reads a gate fixture through `pipeline.Reader` and the real `sqlite3` runs its commands through `pipelinetest.FixtureCommands`, which runs `sqlite3` without the gate's one-minute bound on a state read, since a loaded machine has taken that whole minute only to start `sqlite3` and failed a test before its assertions ran.

Use a one-minute deadline when a Go test polls for readiness.
The [stall guard](stall_bounds_test.go) counts the sleeps across retries even when the limit is in the loop body or the loop ranges over a fixed integer with an early exit.
If the guard flags a fixed wait that deliberately verifies silence, keep the wait and give the reason in a `stall-accepted:` comment.

A test must never resolve the fleet home its shell exported.
`internal/home.Resolve` refuses the `GOBLINS_HOME` and `GOBLINS_STATE_OVERRIDE` values the process was launched with whenever the caller is a test binary, so a test that needs a home points both at its own directory.
That refusal cannot cover the real `goblins` binary, which is not a test binary, so a test that execs it - or a shell that resolves it - builds its environment through `ceoTestEnv` in `cmd/goblins`, and the exec helpers fail a test that would hand the child the inherited fleet.
The machine's projects root is a second inherited value with no such refusal behind it, so a test package that builds a production `reap.Collector` or `watch.Config` pins `GOBLINS_PROJECTS_ROOT` at an empty temporary directory in its own `TestMain`, as `cmd/goblins` and `internal/watch` do.
The process value answers before the user scope, so the pin keeps the package off this machine's registry and off whichever checkouts its operator keeps.

```sh
go test ./...
```

### Tests that start a program

A test that needs some program to start uses the one stand-in program, `internal/standin/program`: `standin.Put` writes it to a path and `standin.Bytes` gives its content to serve or pack.
`standin.Env` says what it does for a command: record it, print something, exit with a code, keep running, or copy itself into a home as an install does.
It is built once for each Go toolchain into `goblins\standin` in the user's cache folder and reused by every test run from every checkout, and two builds of it are the same bytes.

A test never serves or runs a copy of its own test binary where the stand-in would do.
A test binary is a new unsigned program at every build, and Microsoft Defender asks its cloud about a program it has never met before it lets it start: 0.7 to 5 s on the Overlord's PC on 2026-10-10, and 39 s under load, which is past a launch deadline.
The install tests used to serve such a copy as the `goblins.exe` that `install.ps1` downloads, renames and runs, which is what a dropper does, and Defender's verdict on those bytes then named the test binary itself, 22 times in two weeks.
No stand-in is named after a program Windows ships, such as `rundll32.exe`, since a file with such a name outside Windows' own folders is how malware hides.
`internal/standin`'s tests fail on a new copy of a test binary and on such a name, and list the test files that still make a copy for a stand-in that runs their package's own code.
A test that only needs bytes it never runs uses bytes that are no program.

A stand-in script first on PATH never carries the name of a program Windows ships either, such as `powershell.cmd`: the script under test names such a program by its own path, the test stands in for what that program is given to run, and `installtest.StrippedCommand` refuses the stand-in.

A test writes no copy of `install.ps1`.
Microsoft Defender sent each pinned or changed copy a test wrote to Microsoft, as an unsigned script nobody has seen that downloads and runs programs.
A test that runs the pinned script pipes `pinned(...)` to `Invoke-Expression`, which pins it in memory, as the one-line install runs the published script as text.

The real-session acceptance suite needs real Herdr, Claude Code, Codex, and Pi, and is opt-in:

```powershell
$env:GOBLINS_PLAN3_REAL = '1'
powershell -NoProfile -ExecutionPolicy Bypass -File tests/acceptance/plan3_windows.ps1
```

It creates a disposable project under a unique temporary root and refuses to run against a production checkout.
Before it builds or runs anything it points `GOBLINS_HOME` at the disposable home under that root and `GOBLINS_STATE_OVERRIDE` at that home's `state` directory, so a shell that already exports a fleet home cannot hand the nested `go test` run or the real `goblins` binary the running fleet, and it restores both afterwards.

## Making a release

A release is a tag: `vX.Y.Z` pushed on `main`.
`release.yml` builds `goblins.exe`, `goblins-window.exe` and `CodeGoblinsSetup.exe` from it, scans them with Microsoft Defender, writes `SHA256SUMS`, pins `install.ps1` to the tag, and leaves a draft release; it never publishes by itself.
It signs the three programs when the `release` environment holds the whole signing identity, says in the draft's notes that the release is unsigned when it holds none, and stops when it holds only part of it.
A signed release signs its pinned `install.ps1` too, with the same certificate, and stops when that signature does not verify: Microsoft Defender sends an unsigned script that downloads and runs programs to Microsoft from every PC that meets it.

Before the tag:

- `go run ./tools/notices -check` passes after `npm ci` in `frontend`, so `THIRD_PARTY_NOTICES` lists what the release ships.
- `frontend/src/whats-new-releases.ts` opens with the release's What's New entry: its version, its day, and each feature a person sees on the board, with a title, one sentence, an icon, a picture and an example of what you type or click and what happens.
  Take each picture from the board's own build with made-up data, never from a live board, and keep it a webp in `frontend/src/whats-new/<version>/`.
  `node --experimental-strip-types --test src/whats-new-releases.test.ts` in `frontend` passes, so every picture is present and within its budget and the entry names nothing private.
  The board opens the entry once in each browser after the update.

Before publishing the draft:

- Its notes say signed or unsigned as intended, and list a SHA-256 for each program.
- Its list of what changed names no merge train.
  `.github/release.yml` leaves out a train's own pull request by its `merge-train` label, so one listed there merged without the label: take that line out of the draft, and put the label on the pull request.
- `defender-scan.txt` shows Defender actively protecting, with nothing excluded and no detection.
- The draft's `install.ps1`, run on a clean machine or in the install workflow, installs the three programs, and opening the app shows the board.

## Conventions

- Table-driven tests for parsers, classifiers, flag mapping, and state transitions.
- Typed errors that preserve the failed operation, target, and external stderr.
- Start every process with `execx.Command` or `execx.CommandContext`, and add creation flags with `|=` rather than assigning them.
  On Windows they keep a console program from opening a window when the program starting it has no console of its own, and `internal/sourceguard`'s tests fail on any process start in fleet code that goes around them.
- Read fleet files with `fsx.ReadFile` or `fsx.Open`, append to them with `fsx.OpenAppend`, and replace them with `fsx.AtomicWriteFile`.
  On Windows a reader that does not share the file for deletion, as `os.Open` and `os.ReadFile` do not, blocks every replace of that file while it reads, and `internal/sourceguard`'s tests fail on any read or append in fleet code that goes around them.
- One sentence per line in Markdown.
- Never name an AI product, company, model, agent, or assistant identity as a commit co-author - not in a `Co-Authored-By` trailer, not anywhere else in a commit message, and not in a pull request body.

## Questions

Open an issue.
