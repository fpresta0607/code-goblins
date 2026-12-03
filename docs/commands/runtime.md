# goblins runtime

`goblins runtime [--json]`

What is running on this machine and who owns it.
Every container, running or exited, grouped by owner: a live goblin's bench stack, a project's own local stack, the Overlord's, or unowned - each with the evidence behind the attribution, a restart loop named with its count, and the named volumes nothing mounts.
The local services stacks `goblins services` holds for tasks: who holds each, what goblins started of it and the memory it was measured to take.
Every listening dev server with the directory it is actually running in (read from the process itself, because a dev server's command line does not carry it), whether that directory is a live worktree, a retired one or a main checkout, and a plain verdict on stopping it.
What the machine has left: memory, commit (memory plus page file), disk, Docker's share, the WSL virtual machine's footprint, and the memory limits each running stack declared, with a Dispatch line saying whether the next goblin fits, which needs the free memory and commit the next start needs (the memory floor plus its start cost, as admission counts it) and free disk at or above the disk floor, read as every start reads it ([the snapshot's `disk`](../native-board.md#board-and-orchestration)), or naming what is short.
What the home holds on disk by bucket (each task's worktrees and scratch, each shared cache, the binaries, state and data), what the verification store holds outside the home (its execution records and logs, kept passes and reports), or that its folder could not be named, what the gate's home held when the janitor last measured it, each harness's data folder (Claude Code's, Codex's and pi's) with the fleet's conversations held in it as the janitor last measured them, as at least what it could read when part could not be, when the home's data was last filed, with how many folders that pass filed and how many wait, and the janitor's last sweep: when it ran, what it removed and freed, what it reports, and the processes it ended as a terminal's own or left for you, each with its pid, its memory and its command.
Where each project deploys, read from its own manifests and credential notes, and the commands that run and tear down its stack locally.
Read-only throughout: where it finds something that should be retired it names `goblins reap` rather than acting
