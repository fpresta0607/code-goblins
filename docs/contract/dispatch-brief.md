## Briefing and checking the area

This is the detail of the loop's brief, authenticate, check and spawn steps in [AGENTS.md](../../AGENTS.md#the-loop-ask-away--done).

**Brief it.**
For a repository other people work in, add a `## Ticket` section: two or three plain sentences for a teammate who reads only GitHub, saying what the task changes and where, with no CEO notes, no paths on this machine and nothing private.
It is the only text of the brief its ticket carries, and the ticket also names the brief's repository paths as its area.
To have the task take up existing issues of that repository rather than open a new one, list each in the Task as a line that opens with its number, as in `- #1343 Project Home reads an unfinished search as a miss`, or name it by its link or as "issue #N": the task claims every one GitHub says is an open issue and closes each on the merge, and a listed number that is a pull request or a closed issue is passed over.
Under Authentication, name the services whose credentials the task needs on the `credentials:` line, by their names in the project's manifest, or leave it at `none`: the task's terminal carries those and no other ([Credentials by need](authentication-credentials.md#credentials-by-need)).
On the `mcp:` line beside it, name the MCP servers the task needs among those whose entry in the project's `.mcp.json` holds a value, and any plugin's browser sign-in connector by its `plugin:<plugin>:<server>` name ([Credentials by need](authentication-credentials.md#credentials-by-need)), or leave it at `none`.

**Authenticate it.**
`goblins auth <name|path> --fix` adopts what the machine already has and hands you one consolidated sign-in request for anything genuinely missing, so a goblin never stalls on an auth prompt mid-task.
A blocking service the brief names that is still red refuses the spawn, so answer the request before dispatching.

**Check who else is in the area.**
The first lines of `goblins tickets` say whether the repository is collaborative.
When it names an open pull request, a teammate's branch or an issue that overlaps the brief, decide consciously before spawning: queue behind it, narrow the brief, or go ahead and say why.
When it names an open issue the work answers, name that issue in the brief's Task as a `#N` line, so the task takes it up instead of opening a duplicate.
`goblins spawn` runs the same check itself and refuses to start a task where a teammate has work in flight until you repeat it with `--overlap-ok "<why>"`.

**Spawn it.**
The lane table picks harness, model, and effort from the brief; add `--harness` only for the Supreme Overlord's stated preference.
Give `--title` whenever the task has no backlog row with a title of its own: the board and the task's ticket name it by that title, and by its bare id without one.
