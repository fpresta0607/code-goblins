# goblins gate prepare

`goblins gate prepare`

This repository's no-mistakes prepare step, run from `.no-mistakes.yaml`'s `commands.prepare` before the baseline and the first Test agent invocation, installs the locked frontend dependencies a frontend-affected change needs.
It takes no arguments and no flags.
It reads the changed files `goblins gate test` plans from, against the same base, with git alone, and acts only when one of them is under `frontend/`, a lockfile change included.
It lists no Go packages, so a cold `go list ./...` on a loaded machine cannot fail the Test step before any test runs.
A Go-only or documentation-only change prints `goblins gate prepare: no frontend change; no dependencies installed` and starts no installer.
For a frontend-affected change it runs `npm ci` in the validation worktree's own `frontend` directory and nowhere else.
From a warm cache the locked install takes seconds, so it first takes a light turn beside the machine's heavy line, as [Light runs beside the line](../../pipeline.md#light-runs-beside-the-line) says, and waits behind no long run that holds it (#3064).
The light turn expects the install to use 1 GiB and waits only until free memory covers that beside what the runs holding the line may still use and the desktop reserve, and says while it waits.
It ends the install with everything it started after a minute, five times the slowest warm install in the gate's Test step logs.
An install that outlives the minute, as one from a cold cache does, says so and runs again at once in a full turn in the heavy line under the memory floor, as `goblins gate test` takes its turn, and that run's end is the preparation's.
Its output then holds the ended install's partial output before the full run's.
An existing `node_modules` directory does not authorize reuse: every frontend-affected preparation runs the lock's own install, without sharing materialized dependencies between worktrees or adding a receipt or cache.
On Windows it invokes npm through `cmd.exe /d /c npm ci`, so standard `npm.cmd` installations work.
The installer runs without `GOBLINS_HOME`, `GOBLINS_STATE_OVERRIDE` and `NO_MISTAKES_GATE`, which a gate step inherits from the goblin's pane, as `goblins gate test` runs its checks, so a fixture's installer cannot reach the running fleet.
It reports the locked install's elapsed time once the installer ends, both runs included when the install ran again.
That time leaves out every wait for a turn, the full turn's included.

Every failure is explicit and ends preparation before the baseline.
An unreadable change list, such as one with no merge base, refuses with exit 2 and starts no installer.
A turn that cannot be taken refuses with exit 1 and starts no installer, and a full turn that cannot be taken after the light install outlived its bound refuses with exit 1 and runs no install again.
Missing tooling and a nonzero installer exit refuse with exit 1 after naming the install's exit code and error.
A missing or invalid lockfile is rejected by `npm ci` itself rather than validated here.
No failure falls back to an unlocked install, to a resolved version the lock does not name, or to a later Test agent invocation that installs its own dependencies.

Activation requires the `commands.prepare: "goblins gate prepare"` entry on the default branch, from which the gate trusts it, and a reviewed installed goblins build that supports both `goblins gate prepare` and `goblins gate test`.
Its isolated regression fixtures are `cmd/goblins/gate_prepare_test.go`, with the short-temporary-root Windows case in `cmd/goblins/gate_prepare_windows_test.go`.
See [Driving a task](../../pipeline.md#driving-a-task) for the prepare step's place in the line, and [Verification levels](../../pipeline.md#verification-levels) for the plan the test step behind it runs.
