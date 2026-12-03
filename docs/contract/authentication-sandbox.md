## The credential gate and the sandbox

This is a gate on what `goblins` puts into a terminal, not a sandbox.
A goblin runs as the Supreme Overlord's Windows user, so a CLI's own login and the task's own record stay within its reach.
What the gate ends is a test run, a gate step or a one-off script spending with a credential its task never named.

Beside it, a path boundary holds a goblin's tool calls before each runs: Claude Code's and pi's file tools and shell commands, and a Codex goblin's shell commands.
A Codex goblin's file edits, made with its `apply_patch` tool, are outside the boundary until #2255 lands, so untrusted work run on a Codex goblin cannot rely on the boundary for its file edits.
A call that names a path in the credential store, which is `goblins`'s file store and Windows' `Credentials`, `Protect` and `Vault` folders, or in `~/.ssh`, is refused, as is a credential program such as `cmdkey`.
A call that writes outside the goblin's worktree, its scratch folder, the temporary folder goblins share and the caches its terminal names is refused too.
The refusal names the path, and a refused call never ran, so it wrote nothing.
The boundary reads the paths a call names: those of the file tools, and the words and redirects of a shell command.
What a program the command starts opens is not seen, so the boundary keeps a goblin's own reach in line and is no wall against code that sets out to cross it: such code runs in a container, as the next paragraph says.
A gate's agents run without the goblin's hooks and are not held to it yet.

A brief whose code is not to be trusted adds `sandbox: needed` under `## Authentication`.
Any other value, or a second line, refuses the brief at `goblins brief ready` and at the spawn, and every task without the line runs as an ordinary process.
The project names the container's image in its devcontainer, `.devcontainer/devcontainer.json` or `.devcontainer.json`, as an `image` field.
A devcontainer that builds its image, with `build`, `dockerFile` or `dockerComposeFile`, is refused, since the build would run the untrusted Dockerfile on the engine outside the line; the project names a built image instead.
A spawn is refused before anything starts when `docker` is not on PATH or the project names no image, and a helper of a sandbox task is a sandbox task too.
A spawn in mode no-mistakes is refused too, naming direct-PR and local-only, since a gate would run the task's code on the host, as below.
The task keeps its worktree and branch, and the task's record keeps the image and the worktree's `.git` link (`sandbox_image` and `sandbox_git` in `state/<id>.meta`).
Its goblin's harness runs on the host, where its shell runs only `goblins`, `git` and `gh`, from its worktree, by name or by an absolute path outside the worktree and scratch folder.
A host command is simple commands joined by `&&`, each of plain words and quoted text, so Bash and PowerShell read it alike.
A plain word holds letters, digits, `.`, `_`, `/`, `:`, `=`, `@`, `%`, `+`, `-` and `~`, so a path is written with `/`.
Quoted text holds no backslash, `$`, backtick, parenthesis, quote of the other kind or typographic quote.
Anything else is refused, naming the character, so a pipe, a redirection, a `;`, a variable and a command of its own all run in the container.
What the two shells would read as different words is refused too: a backslash outside quotes, which Bash takes off and PowerShell keeps; a word that starts with quoted text and goes on after it; an empty quoted word, which Windows PowerShell drops; a `,`, which PowerShell reads as a list; an `@` that starts a word; an unquoted word that starts with `-` and holds a `.`, which Windows PowerShell splits; and `--%`.
Host git runs only `status`, `diff`, `log`, `show`, `add`, `commit`, `push`, `fetch`, `pull`, `switch`, `checkout`, `branch`, `rebase`, `merge`, `reset`, `restore`, `stash`, `tag`, `rev-parse`, `ls-files` and `blame`, with no option before its command.
It is refused `rebase -x`, and `--exec`, `--upload-pack`, `--receive-pack`, `--recurse-submodules` and `--recursive` or any start of them, each of which starts a program or reaches a submodule, and `--output` or any start of it, which writes the file it names.
Host gh runs only the commands that write no file on this PC: `api`, `auth status`, `issue` `comment`, `create`, `edit`, `list` and `view`, `pr` `checks`, `comment`, `create`, `diff`, `edit`, `list`, `ready`, `status` and `view`, `repo view`, and `run` `list`, `view` and `watch`, and none of the options above that start a program or reach a submodule.
Any other could make a repository host git reads, as `gh run download` and `gh repo clone` unpack one where they run, or run a program of its own, as an alias or an extension does.
`goblins gate test`, `goblins verify`, `goblins security`, `goblins deploy` and `goblins services` are refused there, and the goblin runs what they run in the container with [`goblins sandbox run`](../commands/sandbox.md), in the machine's heavy line.
A gate's Test step of the task runs its command in the same image, with the gate's checkout alone mounted.
A run that cannot start Docker runs nowhere, never on the host instead.
Code in the container can write the worktree, so the task's host git reads hooks from an empty folder, runs with its fsmonitor off, takes no folder it finds for a bare repository, and reads attributes from the empty tree, so no filter, diff or merge driver the worktree names runs.
A sandbox task's project cannot use submodules: every host command is refused while the worktree holds a `.gitmodules`, whose `ignore` lines would have host git recurse into a submodule the container made, or the worktree's index names a gitlink or a sparse directory, which could hold one.
`goblins` reads the index itself, without running git, and refuses an index split across a shared index too.
Every host command is also refused while the worktree's `.git` link differs from the one its spawn recorded, and the container sees the `.git` link read-only.
Every host command but `goblins sandbox run` and `goblins notify` waits while a `.git` other than the worktree's own link is anywhere in the worktree, since host git would read that repository from a folder under it or once a checkout brings in its gitlink.
The refusal names the `.git` it found and how to remove it in the container.
Those commands wait too while a container of the task may run, from the moment `goblins sandbox run` records it until it removed it, since the container could make a repository between the walk and the command.
A walk of the whole worktree for a `.git` took 2.2 to 2.9 seconds on a warm worktree of 77,160 entries with its `node_modules`, and 27 seconds on the first, cold walk.
So `goblins sandbox run` walks the worktree once as its container ends, and a host command walks it again only once something may have made a `.git` since the last walk that found none.
Host git and gh write none, as above, and the goblin's file tools make none: its path boundary refuses a write whose path in its worktree holds a `.git`, in any case, with dots or spaces after it or a stream after a colon, each of which Windows opens as `.git`.
What may make one has the next host command walk: a `goblins sandbox run`, from before its container starts, and every other `goblins` command but `goblins notify`, which may write a file it names, as `goblins gate turn --detach` its log.
Such a `goblins` command run beside a walk, in a tool call made at the same time, can still write after that walk found the worktree clean.
A Codex goblin's host commands walk the worktree every time, since its `apply_patch` edits are outside the boundary until #2255 lands.
A relaunch of the task by `goblins switch` or a resume has the next host command walk too, once its last harness has stopped, so a goblin started after a Codex goblin trusts no walk from before that goblin's edits.
A walk token, which each of those `goblins` commands, each relaunch and each walk replaces, and the token of the last walk that found the worktree clean, are kept in the task's tasktmp folder, which no container mounts and no goblin's boundary lets it write.
A gate runs only its Test step's command in the container: the agents of its Review, Test, Document and Lint steps run their own shells on the host, as do the prepare, lint and format commands a gate file names.
So a sandbox task is delivered in mode direct-PR or local-only, and `goblins pipeline run`, `respond`, `handback`, `validate-authored` and `validate-terminal` drive no gate of a sandbox task: each names those steps and runs nothing.

## Status words are earned

| State | What it establishes | Blocking |
| --- | --- | --- |
| `green` | resolved, and everything the manifest declared as checkable passed | no |
| `missing` | the credential is nowhere the manifest allows this project to look | yes |
| `wrong_target` | the credential works and points at somebody else's instance | yes |
| `unauthorized` | the service answered and rejected the credential | yes |
| `expired` | the service said the credential expired; never printed on weaker evidence | yes |
| `unreachable` | nothing answered: refused connection, unresolvable host, timeout | yes |
| `failed` | the check failed and did not say why | yes |
| `unverified` | resolved, but the probe tool is absent or the check could not run | no |
| `skipped` | an optional service is unconfigured, which is a choice | no |

A probe, identity check or login that runs past its 20 s limit is ended with everything it started, the CLI behind an npm `.cmd` shim such as `vercel.cmd` included, and when it printed anything first its `unreachable` detail quotes that line, which separates a tool that answered and then did not exit from one that never answered.

Before asking the Supreme Overlord for anything, run `goblins auth <project> --fix`: it adopts what the machine already holds (a project's gitignored local `.env`, the token `gh` already owns, the token `flyctl` already holds) into that project's scope rather than asking twice.
Ask once, with the consolidated sign-in request that command prints, instead of letting goblins fail one credential at a time.

Never ask for a secret value in chat and never put one in a brief.
When a value is genuinely missing, file `goblins auth request --project <p> [--task <id>] --why "<what it is for>" [--link <url>] [--step "<text>"]...
NAME [NAME...]`, with the page to get the values from and a `--step` for each thing he does there: the Supreme Overlord pastes each value on the request's card in the Command Center, or types it in the terminal the card opens, and you are woken with the names stored, never the value.
If he pastes a secret into chat anyway, tell him to roll it and never repeat it.
Goblins follow the same rule, filing for their own task with `--task <its id>`, and send a browser step only he can take as one card ([A browser step only he can take](authentication.md#a-browser-step-only-he-can-take)).
A request stores a value.
It grants no service: a goblin whose task does not carry the service that declares the name says so in a blocked report, and you grant it with `goblins auth grant`.
