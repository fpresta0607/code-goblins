## What CI runs

A pull request's checks come from `.github/workflows/go.yml`, whose jobs run at once: the frontend's checks, the board's browser tests across the shards in the browser job matrix, each slow Go package in two jobs and cmd/goblins in eight, and every other package in one.
A merge train's run and a run on the default branch start every one of them, so nothing reaches the default branch that the full set did not test.
A push to the default branch starts none of them again when a pull request run of the same workflow that started every job passed on the push's exact tree and first parent, which is what a merge train's run is for the tree the train lands: that run leaves a record named for the pair, kept a week, and the push's plan job finds it with `tools/pushreuse`, takes it only from a green pull request run whose head is in this repository, and names it in the push's `test` check.
Any other push, one whose records cannot be read, and one whose pull request was tested on an older main start every job as before, and `install.yml` reuses its own records the same way.
From 2026-09-14 to 2026-10-14, 482 of 623 pushes to main ran a tree their pull request had just passed on the same main.
A pull request's own run starts the jobs its change can alter, which a `plan` job chooses first (`tools/ciplan`), and tests only the Go packages its change reaches, read as `goblins gate test --plan` reads them under `config/verify.json`.
The `linux` job tests each of them Linux builds, a Windows job of named packages runs when the change reaches one of them, and the `rest` job tests only those Linux cannot stand in for: one Windows builds otherwise, one that asks `runtime.GOOS`, and one Linux leaves out or skips a test of.
The `macos` job runs when the change reaches a package macOS builds otherwise than Linux, and the `frontend` and browser jobs when the board's source changed or a file they read outside it.
A change whose Go files Windows builds as Linux does, none asking `runtime.GOOS`, leaves Windows to Linux on every package Linux tests: a Windows job then runs only for a reached package Linux builds no file of or leaves out, and the `macos` job only when a changed Go file builds otherwise on macOS.
The Windows-only tests of the packages left to Linux run in the merge train's run, which starts every job, so nothing lands on the default branch untested on Windows.
It starts every job when the change touches a workflow, `config/verify.json`, the plan's own code, `go.mod` or `go.sum`, or a file the policy does not account for, since what the rule cannot be sure of widens the run.
`JOBS`, at the top of the workflow, lists each job with what can change its result, and the plan's log says for each job whether it runs and why.
So a pull request that changes only a document nothing embeds starts no test job, one that changes only the board starts the frontend and browser jobs, and one that changes Go tests the packages its change reaches on Linux, and on Windows and macOS only where Linux cannot stand in for them.
A push cancels the run of the pull request's older head and skips that run's `test`, so the new head's run starts at once.
Its browser tests are the specs that cover its change and the critical path, which the plan names and one `browser-named` job runs in place of the shards, unless the change reaches what the browser tests read outside the board, changes a board file no spec covers, such as `package.json`, or is covered by more than one shard's share of specs: then the shards run every spec, as they do in every merge train's run.
The one check branch protection requires, `test`, passes only when the plan and every job it started passed: a job the plan left out shows as skipped, and a skipped job is a pass only then and only in a pull request's own run.
A test that fails runs once more in its own job: a Go test by its name once the job's other tests have ended, and a browser test at once in a fresh browser.
One that passes on its second try leaves the run green and is named, with its job and its package or spec file, as a warning titled Failed once on the `test` check and in the run's summary, so a failure by chance neither fails a pull request nor passes unseen: `gh run view <run>` prints each one.
One that fails twice fails its job, and so does a failure no test names in full, such as a package that does not compile or a panic or timeout that cut the tests short, since running the named test again would pass over the tests it never reached.
A Go job whose every failure is a named test that failed twice keeps their names, and a rerun of that job, as the merge train makes, runs only those tests, three rounds on its fresh machine, in place of the job's share: when every round passes, each is named Failed once and the job passes, and the first round that does not pass fails it.
A rerun of a job that failed any other way runs its whole share again.
A run takes as long as its slowest job, about 8 minutes on GitHub's runners as measured on 2026-10-10, where it took 20 while the browser tests ran as one job.
A pull request's own run waits for the plan first and is then as long as the slowest job it starts, so it is shorter when its change reaches few jobs.
A pull request reaches the default branch after its own run and then its train's, which is under 20 minutes from its push when nothing waits for a runner.
Runs of one account share its runners: when eight runs started together on 2026-10-10, each job waited 13 to 15 minutes for a runner, so a burst of pushes or merges costs more than the sum of its runs.

## The board's render budget

Every change to the board keeps the Overlord's rule of 2026-10-27, that it loads intelligently: panels, terminals and long histories load on demand and are windowed, an update redraws only what it changed, an animation runs only while something happens and stops off screen and under reduced motion, and nothing polls when an event can say it.
`frontend/tests/render-budget.spec.ts` holds the board to it in CI: an idle board commits nothing between its minutes, a snapshot that changes nothing or only the meters redraws no card, one that changes one goblin redraws that card alone, and a board with no goblin at work asks for no animation frame.
A change that needs more widens that budget in the same pull request and says why, and the goblin's done report shows the render counts or a profile of its change.
