# goblins gate turn

`goblins gate turn [--as <name>] [--gate-run <run-id>] [--test-comparison-sha <sha>] [--wait <duration>] [--execution-limit <duration>] [--memory <size>] [--low-priority] [--light] [--docker] [--detach <log-file>] -- <program> [<argument>...]`

Run any heavy command in the line `goblins gate test` and `goblins gate prepush` take their turns in, so one such run goes at a time on the machine whoever started it: another repository's test command under its gate, a goblin's own suite, or a run one of the Supreme Overlord's sessions starts.
It waits while another run holds the turn and, at the head of the line, while free physical memory or free commit is under the line's floor, with no limit of its own but for a run that a gate's agent started, as below: the limits that end a run are its command's, its caller's and the line's hold of a heavy run.
While it waits it says on standard error, as it starts to, whenever its place in line changes and once a minute, which run holds the turn (its name or folder, its command, its task and goblin, and for how long) and where this run stands.
Then it starts the command with the arguments after `--`, unparsed and with no shell in front, and the command's standard output, standard input, working folder, environment and exit code are its own, except for the fixed settings a required test environment adds, as below, and the exit 124 of a run its `--execution-limit` or the line's hold ended.
Every line of `goblins`'s goes to standard error and starts with `goblins gate turn: `, and with the turn free and memory to spare it writes none but the one line below for a goblin whose project's CI runs every test, or one saying that its project's record cannot be read to tell whether it does.
Exit 125 means the run gave no result of its command's, since it took no turn and ran nothing or it ended the command for memory, as below, and 126 that the command could not be started, or that a required test environment was refused before it started.
A wrapper that is ended leaves a turn the next run takes at once, and ends its command with everything the command started, since the command runs in a job of its own that nothing it starts can leave.
Once its command's own process has exited, interrupted or not, what the command left running may go on for ten seconds, after which the run ends it and names each process by name and pid, but a machine service the command started, such as Docker Desktop, is left running and named.
The run is a measured execution, kept in the report store with its wait, CPU time, memory and processes and none of its output, and while free memory or free commit stays under the desktop reserve, 2 GiB of each unless the store's `reserve.json` says otherwise, for ten seconds, it ends its command with everything the command started and exits 125 with a last line that says why, since what the command was ended at is no result of its own.
A command that waits on a no-mistakes gate (`no-mistakes axi run`, `respond` or `answer`, or `goblins pipeline run` or `respond`), named directly or in a shell's command string, takes no turn and exits 125 with a line saying to run the gate's command without `goblins gate turn`, and any heavy command beside it in a turn of its own, since the gate's test command takes its own turn and a turn held through the gate's agents' work only keeps every other run waiting.
A script the command runs is not read.
A command that takes turns itself, as `goblins gate test` and `goblins gate prepush` do, runs inside the turn its wrapper holds, which `GOBLINS_VERIFY_TURN` names to it.
A no-mistakes goblin's own run of `goblins gate test` or of a whole browser suite (`playwright test` or `npm run test:browser`), named directly or in a shell's command string, in a project whose `project.json` sets `verification.ci_runs_every_test`, says once as it starts that CI runs every test on each pull request and that the named tests of the change need no turn, and then runs as asked (#3066).
A browser suite's words are read as Playwright 1.63.0's test command reads them (#3129).
They are the words after `playwright test` in the same statement, which ends at the first `&`, `|`, `;`, `(`, `)`, `{`, `}`, `<`, `>` or line end outside quotes.
A quoted part stays in its word, as `'slow tests'` does, and so does an argument of the command that holds a space but no suite.
A word of only digits or `*` right before a `<` or `>` is a redirect's stream (`2>&1`, `2>$null`, `*>`) and not a word of the suite.
After `npm run test:browser`, npm reads each option before `--` as its own, with the next word as the value of `-C`, `--prefix`, `-w`, `--workspace`, `--loglevel`, `--script-shell` and `--userconfig`, and passes every other word, and every word after `--`, to the suite.
These narrow the run to named tests, which are told nothing:

- any word that is neither an option nor an option's value, which Playwright takes as a test file filter (`tests/afk.spec.ts`, `tests/board`, `afk.spec.ts:42`, `afk`)
- `-g` or `--grep` with its value in any form (`-g afk`, `-gafk`, `--grep afk`, `--grep=afk`)
- `--only-changed`, `--last-failed` and `--test-list`, which each run a chosen part

Nothing else narrows it:

- every other option in either form (`--reporter=line`, `--config=x`) and the npm separator `--`
- the next word after `-c`, `--config`, `-j`, `--workers`, `--add-reporter`, `--browser`, `--global-timeout`, `-G`, `--grep-invert`, `--last-failed-file`, `--max-failures`, `--output`, `--repeat-each`, `--reporter`, `--retries`, `--run-agents`, `--shard`, `--test-list-invert`, `--timeout`, `--trace`, `--tsconfig`, `--ui-host`, `--ui-port` and `--update-source-method`
- every word after `--project` up to the next option, since it takes a list
- the next word after `--debug`, `-u` and `--update-snapshots` when it is not an option
- `--grep-invert`, which is not `--grep`

A group of short flags, as `-xj 4`, reads as its flags one by one, up to one that takes a value, whose value is the rest of the group or, for its last flag, the next word.
`--project=chromium firefox` names one project and the filter `firefox`, since Playwright reads a list only after a bare `--project`.

A helper is told as its parent would be, since its work reaches CI on its parent's pull request.
A detached run says it once, from the `goblins gate turn` that started it, and a gate's run, a direct-PR or local-only goblin's and a project with no record are told nothing.
A no-mistakes goblin whose project's record cannot be read is told so instead.
The floor is 4 GiB on a line of one slot, or this run's `--memory` and the desktop reserve when the two ask more, and on a line of two what each run holding a slot may still use, its expected memory less what it commits now and the room Docker needs for one that starts Docker, then this run's own expected memory and the desktop reserve, never under 4 GiB.
`--memory <size>`, as `--memory 7GiB`, is the most memory the run is expected to use, 2.5 GiB without it.
A run whose command starts Docker, which `--docker` declares for a script whose words the run does not read and which the command says when the program it runs, or one a shell's command string among its arguments runs first or after `&`, `&&`, `|`, `||`, `;` or `(`, is the `docker` or `docker-compose` program or `goblins services up`, a light run's included, waits for the floor, its own expected memory and the room Docker needs, on top of what the runs holding a turn may still use on a line of two or beside the slots, since Docker's engine, its virtual machine and the stack on them take memory no process of the run's holds: the run's project's services stack's cost, measured or else declared in its `services.json`, nothing while a task holds that stack, and 2 GiB for the engine and virtual machine when the project declares no stack; while it waits it says so.
`--light` has the run take a light turn beside the slots once free memory covers what the runs holding the slots and the light runs may still use, its `--memory` and the desktop reserve, however many runs hold the slots, and end at its `--execution-limit` with everything it started, exit 124 and a last line that says the light run outlived its bound; it needs both.
A command whose last runs in the same folder the line's records show ended by themselves in under a minute and 1 GiB runs light without `--light`, bounded at 2 minutes, and when that bound ends it, it says so and runs again at once in a full turn, as [Light runs beside the line](../../pipeline.md#light-runs-beside-the-line) says.
A record whose command never started is no run of the command and is not counted.
That is a record refused before its command started, at the end of its wait or on an interrupt, and one still pending in line or admitted, as a wait whose process was ended outright leaves it.
The full turn runs on the same standard output, error and input, so its output can hold the ended run's partial output before the full run's, and a command with side effects runs twice.
`--as` names the run to whoever reads the line, as a gate names its repository, branch and run.
`--wait` bounds the wait for the turn, as `--wait 30s`: a run that takes no turn within it runs nothing and exits 125, and once it has its turn the wait no longer counts.
`--execution-limit <duration>`, as `--execution-limit 5m`, bounds the run from its admission through what its command leaves running, and a run it ends exits 124 even if its command exited zero, as [docs/pipeline.md](../../pipeline.md#any-command-in-the-line) says.
A heavy run holds its turn only while it works: one whose processes use under 7 seconds of processor time in 20 minutes, of the time the machine was awake, is ended and exits 124, and one without `--execution-limit` has a cap of 90 minutes, past which it keeps the turn only while it still works, for 30 minutes more at most, as **A turn's hold** in [docs/pipeline.md](../../pipeline.md#any-command-in-the-line) says.
A run whose work runs in Docker or WSL is never taken for idle.
Its last line, and the line typed into its goblin, say why the line ended it and what to do next.
A run that a gate's agent started, which the gate's `NO_MISTAKES_GATE` in its environment says, waits three minutes at most whatever `--wait` says, since its gate counts the wait against the agent's invocation budget: with no turn by then it runs nothing and exits 125 with a line that tells the agent to commit its work without the run, which the gate's Test step checks in a turn of its own.
The gate's own Test step, which `--gate-run` names, has no such limit.
`--low-priority` has the run wait at the lowest priority: it takes its turn only while no ordinary run waits, and an ordinary run that joins the line after it still goes first, unless the low-priority run is already taking its turn or has waited the line's two hours, as the desktop's CI jobs wait, and `goblins gate turns` marks it.
`--gate-run <run-id>` and `--test-comparison-sha <sha>` are the gate daemon's Test wrapper arguments, its full native run and the comparison its Test step selected.
A run with `--gate-run` stands in line as a gate's Test step, as `goblins gate test` and `goblins gate lint` do when a gate's step runs them in its run's checkout, ahead of every waiting run that is not one, and any run of a task stands by the priority on its backlog row, as [Taking turns](../../pipeline.md#taking-turns) says.
A gate's Test step finds its task through its run's recorded managed checkout, whichever of the run's checkouts its command runs in, and that read checks no provenance.
With them the run reads that run's project, and when the project requires a `test_environment` or names `test_evidence` in its machine-local `project.json` it verifies, before it waits and again once it has its turn, that it runs in that run's checkout or in the clone of that comparison, and for a `test_environment` that the registered task's existing `.venv` is the one required.
It then starts the command, with a required binding's fixed `UV_PROJECT_ENVIRONMENT`, `UV_PYTHON`, `UV_NO_SYNC`, `UV_OFFLINE` and `UV_PYTHON_DOWNLOADS` settings added and no other change to its environment, or exits 126 with the reason and starts nothing.
A Test step whose task's brief carries `sandbox: needed` runs its command string as `sh -c` in a container of the task's image, with only the step's checkout mounted, the checkout's `.git` read-only and none of the host's variables, and removes the container once the step ended.
It exits 126 and starts nothing when Docker cannot start, or when its task cannot be read, unless the run is no fleet task's, as the Overlord's own repositories' runs are.
A gate's Test step of a project whose `project.json` declares `light_test` runs light, within the record's bound or a shorter `--execution-limit`, except that one whose record names `test_evidence` runs light, and is given it as `GOBLINS_TEST_EVIDENCE`, only for a task whose frozen policy runs the changed-files check; see [A project whose hosted CI is its test evidence](../../pipeline.md#a-project-whose-hosted-ci-is-its-test-evidence).
Without `--gate-run`, or for a project that requires no `test_environment` and names no `test_evidence`, the run binds no environment and checks no checkout, but a run whose project it cannot read exits 126, since whether one is required is then unknown.
`--detach <log-file>` starts the same run in the background and returns at once: hidden, in a console with no window that its command shares, out of its caller's job, its output and errors appended to `<log-file>` with a last line that says how it ended, and its pid written to `<log-file>.pid`.
It is the one way a goblin starts a heavy run in the background, and the goblin of any harness is told when it ends, as a Codex or pi goblin is of its own background run.
See [docs/pipeline.md](../../pipeline.md#any-command-in-the-line)
