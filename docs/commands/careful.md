# goblins careful

`goblins careful <task> [--reread]`

Run the one read-only review that a task the Overlord marks careful gets before its pull request, by a worker on another provider than the goblin's.
A goblin runs it from its own worktree once its whole change is committed, after it audited its diff with its harness's code-review skill, and it prints what the reviewer found.
`--reread` runs it once more after the fixes, on only what changed since the review, beside the review's findings, and says which of them the fixes closed.
It replaces the gate run for careful work, as [delivery intake](../contract/delivery.md#delivery) selects.

Only a task whose frozen delivery is careful work delivered direct-PR is reviewed: its brief said `careful: yes` when it started, which the CEO writes only when the Overlord asks, and it takes no gate run.
Any other task is refused, and so is one whose goblin runs a model of the same maker as the careful lane's, since that would be no other provider.
The reviewer is Pi on the routing table's `careful_lane`, a Pi lane with a model, started in the task's worktree with only its read, grep, find and ls tools, no MCP server, no saved session and no project extensions, so it changes nothing.
The review reads the branch's change since it left the default branch, as `origin/HEAD` or `origin/main` names it, and a worktree with changes that are not committed is refused, since a pass reads only commits.
A branch that took in the default branch between the review and the reread is reread by comparing its own commits then and now, so the reread reads none of the default branch's changes.
It is off until the home's `data/routing.json` names that lane, such as `"careful_lane": "<its Pi lane>"`, and until then a spawn of careful work delivered direct-PR is refused.

A branch gets one review and one reread, so the spend stays bounded: a second of either is refused, and so is a reread before a review, of a branch with nothing new, or of a review that left no findings.
Each is recorded in the task's `state/tasktmp/<id>/careful.json` before Pi starts, so one that fails is spent as well, and the goblin reports the failure with `goblins notify --blocked` rather than run it again.
A lane over OpenRouter runs only while [goblins openrouter-cap](openrouter-cap.md) sets a monthly cap and the key's spend this month can be read and is under it, as for the last resort lane.
The diffs and the findings are kept beside the record as `careful-review.diff`, `careful-review.md`, `careful-reread.diff` and `careful-reread.md`.
One pass is stopped after 30 minutes.
