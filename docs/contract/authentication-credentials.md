## Credentials by need

A goblin's terminal carries the credentials of the services its task names, and of no other.
Any command a goblin starts can read what its terminal carries and spend with it, so a task that needs no service carries none.

- A brief names its services on one line under its Authentication heading, by their names in the project's manifest: `credentials: github, stripe`, or `credentials: none`.
  `goblins brief` writes the line as `credentials: none` and lists the manifest's services beside it, so a task carries a service only once you name it.
  A brief names a service, never a value.
- `goblins spawn` reads that line.
  A name the manifest does not declare refuses the spawn and says what the manifest does declare, and `--yolo` does not clear it.
- Every new task states explicit `credentials:` and `mcp:` choices, a helper under the [helper contract](dispatch-workers.md#helper-goblins) and every other task under the [brief readiness contract](../commands/brief.md).
- Briefs generated from backlog rows or root issues explicitly record the manifest's `"default": true` service names, or `credentials: none`, and `mcp: none` when written.
  A later change to the manifest's defaults does not change those brief choices.
- Only the services a task carries are probed, and only one of those that is red refuses its spawn.
  A service that declares a variable one of them declares is checked with them, because an identity verdict is about the value.
- The spawn says what it withheld on a line of its own, such as ``auth: withheld 2 of acme-api's services (neon, stripe), grant one with `goblins auth grant <id> <service>` ``, and its instruction tells the goblin which services it carries.
- The task's record names its services (`credentials=` in `state/<id>.meta`, names only), and a resume, a switch and the comeback after a restart give the new terminal exactly those.
  A change to the brief or to the manifest's defaults after the spawn changes nothing for a running task.
- Which services a task carries is shown by name, never by value: in the Credentials column of `goblins fleet-view` (and `credentials` in its JSON), and under Workspace in the goblin's panel on the board.
  A task an older build started reads `all stored (older build)` until its next terminal.
  On the board's Connectors page a service the task does not carry reads Not given among that goblin's connectors, and its detail view offers Connect, which does what `goblins auth grant` does, as the Goblins card of the project's service does for each of its goblins; it is not probed for the goblin and offers nothing to store.
- `goblins auth grant <id> <service>` is the one way a task comes by a service after its spawn, and it is yours to run.
  A goblin that needs one says so in a blocked report that names the service and why, and never asks for a value.
  The command is refused in a goblin's terminal and in a gate agent's.
- `goblins auth revoke <id> <service>` takes a service back, as when you granted it for one step of the task, and it is yours to run, refused where a grant is.
  The task's record no longer names it, so no later terminal of the task carries it, and its `auth.ps1` is rewritten without it.
  A terminal running then keeps what it already holds of the service until it ends, since nothing takes a variable back out of a running process: `goblins switch <id> --restart` starts one without it.
  A service the task does not carry is refused and nothing changes.
- A helper narrows what its parent carries and never widens it, before its preflight and its terminal.
  Its explicit `credentials:` and `mcp:` lines select subsets of the services and value-bearing MCP servers the parent carries: `credentials: none` and `mcp: none` give a read-only reviewer nothing.
  A name the parent does not carry refuses the start, saying what the parent carries, rather than widening it.
  The narrowed set is the helper's record from then on, so a resume, a switch and a credential refresh keep it without reading the parent again.
  A later grant or revoke changes the parent's record alone.
- A name stored in a project's scope that no service declares reaches no terminal.
  The spawn names it, and declaring a service for it in the manifest is what lets a brief name it.
  Taking a service out of a manifest therefore takes its credentials away from every later terminal and every later refresh.
- A token-authenticated MCP server whose variable the task does not carry is withheld from it, on the `mcp:` line the spawn already prints.
- An MCP server whose entry in the project's `.mcp.json` holds a value reaches a goblin by need, as a stored credential does.
  An entry holds a value when anything in a command server's `env` map or in a header is more than a reference to one variable: `${NAME}`, alone or after `Bearer`, holds nothing, and any other text or number does.
  Such a server is withheld unless the brief names it on an `mcp:` line beside `credentials:`, such as `mcp: supabase, linear`, or `mcp: none`.
  `goblins brief` writes the line as `mcp: none` and lists the servers it could name.
- A server whose entry holds no value passes as before, and a server that authenticates by `bearerTokenEnvVar` stays under the `credentials:` line, since it reaches a goblin only when its terminal carries that variable.
- The spawn names each server it withheld so and the line that grants one, such as ``mcp: withheld 2 servers whose entry holds a value (linear, supabase), grant one with `goblins auth grant <id> --mcp <server>` ``, and its instruction tells the goblin the same.
  A name the project's `.mcp.json` does not define, other than a plugin's connector an installed plugin defines (below), refuses the spawn and says which names it does define, and `--yolo` does not clear it.
- The task's record names the servers it was given so (`mcp=` in `state/<id>.meta`, names only).
  `goblins auth grant <id> --mcp <server>` adds one and `goblins auth revoke <id> --mcp <server>` takes one out, and both are yours to run.
  A harness reads its MCP servers when it starts, so either reaches the goblin at its next terminal: `goblins switch <id> --restart`.
  Until then a revoked server stays with the harness running.
  A helper is given what its parent's record names when the helper starts, narrowed the same way by its own `mcp:` line.
- Every relaunch, a resume, a switch or the comeback after a restart, plans the task's MCP configuration again from the project's `.mcp.json`, for the servers its record names and the variables its new terminal carries, and writes it once the old harness has stopped.
  So a server granted since reaches the goblin, and one whose entry was given a value since is withheld.
- The [crawler connector](../crawler.md) is no credential, so every goblin carries it with no line in its brief.
  A brief leaves it out with an optional `connectors: none` line beside `credentials:` and `mcp:`; no line carries it, and any other value, or a second line, refuses the brief at `goblins brief ready` and at the spawn.
  The task's record keeps the choice (`connectors=none` in `state/<id>.meta`), so a resume and a switch leave it out too, and a helper of a task that left it out goes without it.
- No delivery mode needs a stored credential.
  A goblin pushes and opens its pull request through `git` and `gh`, which hold their own login on this machine, and no `goblins` command it runs reads one.

A task an older build spawned has a record that names no services, and its terminal already holds everything its project's scope held, which nothing can take back out of a running terminal.
Its next terminal, at a resume, a switch or the comeback after a restart, carries the manifest's default services and no other.
Its record names them from then on, and the relaunch says so in its output and in the task's status log, which is where you read it after an automatic resume.
A relaunch also removes the credential script a refresh wrote for the task's last terminal, `auth.ps1` in its tasktmp folder, which for such a task holds everything its project had stored.
The new terminal starts with what the task carries in its environment, so nothing in the task's folder says more than its record.
A paused task keeps that script until it is relaunched.
`goblins auth refresh <id>`, a grant or a revoke rewrites it at once for what the task carries.
Grant it what it still needs.
Such a task was also handed every MCP server by its entry's shape, and its record names none.
Its next relaunch withholds every server whose entry holds a value: the relaunch names them and the line that grants one in its output, tells the goblin, and writes a `credentials:` record of what it took into the task's status log.
Its running harness keeps the servers it started with until then.

**Connectors signed in on this PC.**
A browser sign-in connector is an MCP server that signs in through the browser and whose sign-in Claude Code keeps itself, such as Mobbin's.
A goblin can never take that browser step, so a Claude goblin starts with `--strict-mcp-config`, which keeps out every server it is not handed, the claude.ai connectors and every plugin connector it is not given included.
A plugin's connector it is given is the one exception (#3204).
Claude Code names it `plugin:<plugin>:<server>`, such as `plugin:mobbin:mobbin`, and keeps its sign-in by that name.
A Claude goblin is handed it in a second `--mcp-config`, `connectors.json` in its tasktmp folder, which holds the entry under that same name as the plugin installed at user scope in the goblin's Claude Code folder defines it, so the goblin uses that sign-in with no browser step.
It is given the connectors `claude_goblin_connectors` in `config/fleet.json` names for every Claude goblin, `plugin:mobbin:mobbin` unless the file says otherwise, and the ones its record names: its brief's `mcp:` line, or `goblins auth grant <id> --mcp plugin:<plugin>:<server>` since.
Each start, a spawn or a relaunch, asks Claude Code with `claude mcp get <name>` whether each one is signed in, reads only its Status line, and hands over only the ones that are connected.
One that is not signed in is withheld, and the start says so on its `mcp:` line, such as ``mcp: withheld plugin:mobbin:mobbin, not signed in on this PC, so it waits on his sign-in``.
He signs in from `/mcp` in his own Claude Code, and `goblins switch <id> --restart` then gives it to the goblin.
A connector a task names that no installed plugin defines is withheld and named too, while a default one that is not installed is left out without a word.
A brief's `mcp:` line or a grant that names a connector no installed plugin defines is refused by name.
`goblins auth revoke <id> --mcp <name>` takes a granted one out of the record, and the task's next start hands it no `connectors.json` for it.
A connector `claude_goblin_connectors` names reaches every Claude goblin until the file stops naming it, and an empty list gives none.
Codex and Pi goblins are given none.
Nothing here reads Claude Code's credential store: the entry comes from the plugin's own files and the state from Claude Code, by names and connection states only.
