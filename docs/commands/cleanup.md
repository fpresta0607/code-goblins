# goblins cleanup

`goblins cleanup <id> [--force-archive] [--keep-issue-open <issue>... --reason "<why>"]`

Close the task tab and return a finished, proven-inactive task's worktrees and scratch: its worktree (in the home, or where its record says for a task an older build spawned), every extra worktree it recorded with `goblins worktree add`, and its scratch folder are removed and their git administrative entries pruned, an extra of another project's in that project's checkout, and the worktrees the project, or an extra's own project, registers inside those folders, which the task's own harness left there, are returned with them and named in its output, and work that is not on the default branch is first kept as a local tag, `archive/<branch>`.
A task whose gate run is still open is refused before anything changes, as a paused goblin's is, since a pause of any reason leaves its run running, and so is one whose gate cannot be read, which is never taken for one with no run.
`goblins kill <id>` aborts that run after keeping its commits and retires the task, whatever state the task's worktree is in.
While the task's worktree is gone or no longer a Git worktree, it names no branch, so the kill finds the run its pause or resume saved, by its id, and aborts the newest run on that run's branch, once its head is pinned in the gate repository and fetched into the project checkout, and leaves what is left of the worktree in place (issue #2246).
A paused task's run is the one its pause saved, read by its id whatever state the task's worktree is in, so `--force-archive`, for a worktree that cannot be validated, and the cleanup of an empty folder refuse it the same way.
A task whose lifecycle record, where a pause saves its run, cannot be read is refused as one whose gate cannot be read is, and the refusal names that record and `goblins kill <id>`.
The kill writes a fresh record over one that is no valid record, reads the run of the task's branch in place of the saved one, aborts an open one after keeping its commits and retires the task (issue #2263).
A worktree gone or no longer a Git worktree names no branch, so its run is not read, as for a task with no saved run, and a record whose read failed, rather than one read whole that is no record, is refused by the kill too until a later read finds it.
The run of the worktree's branch is read as well while that folder is still a Git worktree, since a goblin that runs again can start a newer run there, and either run still open refuses.
A worktree already gone, or a folder no longer a Git worktree, names no branch, so the saved run's own branch is read in its place, as the kill reads it, and a task with no saved run retires without its run being read.
A task whose project checkout is gone (issue #1578), or whose gate holds no database, names no run either way, as its kill aborts none, so the kill's own retirement goes through.
A task that names an issue still open on GitHub is refused before anything changes, with each open issue named as `owner/name#N`, whichever way it retires, `--force-archive` and an empty folder's included.
The issues a task names are those its brief names to take up in its Task or Acceptance criteria, or in a section added to the brief later under a heading that starts `## ADDED`, which is read as a Task of its own (by address, as "issue #N", or as a bare `#N` that opens a line of its Task, and in an added section also as "issue N" or "issues N and M", its heading included), those its branch's gate runs were started to close with `goblins pipeline run --closes`, and those its pull requests name, which GitHub links them to close or their body names after a closing word or "Part of".
Its pull requests are the one `goblins pr check` recorded, each its done reports named and each its ticket named.
A bare number belongs to the project's issue repository, its project record's `issue_repository` or else its origin.
An issue GitHub reports gone, as a deleted issue or a mistyped number is, refuses the cleanup as well, named as `owner/name#N (gone on GitHub)` apart from the open ones, since a gone issue is never taken for a closed one.
A pull request or a repository GitHub will not show refuses it too, since an issue it cannot read is never taken for a closed one either.
Close each open issue once its work is on its project's main, or retire the task with an open or gone issue by `--keep-issue-open <issue>`, written `owner/name#N` or as its address and repeated for each, with `--reason "<why>"`.
The task's status log records each issue kept open as `issue-kept-open: <issue>: <reason>` and the output names it.
A keep that names no open or gone issue of the task, and a keep without a reason, are refused.
`goblins kill`, which stops work unfinished, and `goblins reap --apply` check no issue.
`goblins issue unowned` lists the open issues that no live or queued task names ([goblins help issue unowned](issue/unowned.md)).
A task any of whose worktrees holds uncommitted work is refused before anything changes, never destroyed. goblins removes a worktree's files itself, by the removal every goblin folder goes through, which removes a link as a link and never walks into what it points at: a junction pnpm makes in `node_modules`, which can lead into the store every project on the machine shares, or one into the checkout.
A path past 260 characters and a read-only file go the same way.
It never runs `git worktree remove`, because Git for Windows takes a junction for a folder: it deletes what the junction points at, and it stopped with "Directory not empty" at a junction its own deletion had left dangling, having already deleted the worktree's `.git` link and its record of the worktree.
The `.git` link goes last, so a removal that stops, as one does at a file a running program still holds, puts back the tracked files it took and leaves the clean worktree git still knows.
A removal another process's hold stopped retires the task all the same, since its work is kept by then, and the output names the worktree it left for the janitor, which returns it once nothing holds it.
Any other stop refuses, and running `goblins cleanup` again finishes it.
A recorded worktree that is an empty folder, no Git worktree at all, holds no work, so the folder is removed and the task retires the same way.
One another process holds, as its working directory, is left for the janitor the same way, and git's record of the worktree it was is pruned, so the janitor removes it.
A native task has no tab: it is returned once its terminal has ended, or while its harness waits at its ready composer with no turn in progress, and then its terminal is closed, which ends the harness.
What the goblin left running outside its terminal, a dev server, a watcher or a browser bridge, is ended next, before any worktree is returned, by the rule a pause proves a process the task's own with ([Pausing and automatic resume](../contract/dispatch-pausing.md#pausing-and-automatic-resume)), and the command names each one it ended.
What somebody else runs in the task's folders, under a program of theirs that still runs, is left.
Once its record is retired it releases every local services stack the task held, and the last holder's release stops what goblins started of it ([Project local services](../contract/services.md#project-local-services)).
It holds the task against every other command for as long as it runs: a `goblins pause`, `goblins resume`, `goblins kill`, `goblins switch` or the scheduler's own resume of the task that starts meanwhile is refused before it changes anything, with one line saying the task is being cleaned up, and a cleanup that finds one of those in flight is refused before it removes anything, to be run again once that has finished.
Whichever of the two started first goes on.
`goblins kill` runs this cleanup itself as its last step, under the hold its stop already has, after that stop has aborted any gate run the task had open.
