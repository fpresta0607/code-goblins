# goblins careful

`goblins careful <task> [--reread]`

Run the one read-only review that a task the Overlord marks careful gets before its pull request, by a worker on another provider than the goblin's.
A goblin runs it from its own worktree once its change is whole, after it audited its own diff with its harness's code-review skill, and it prints what the reviewer found.
`--reread` runs it once more after the fixes, on only what changed since the review, beside the review's findings, and says which of them the fixes closed.
It replaces the gate run for careful work, as [delivery intake](../contract/delivery.md#delivery) selects.

Only a task whose brief's Delivery section says `careful: yes`, which the CEO writes only when the Overlord asks, is reviewed, and any other is refused.
The reviewer is Pi on the routing table's `careful_lane`, a Pi lane with a model, started in the task's worktree with only its read, grep, find and ls tools, no saved session and no project extensions, so it changes nothing.
The review reads the branch's change since it left the default branch, as `origin/HEAD` or `origin/main` names it.
It is off until the home's `data/routing.json` names that lane, such as `"careful_lane": "<its Pi lane>"`.

A branch gets one review and one reread, so the spend stays bounded: a second of either is refused, and so is a reread before a review, of a branch with nothing new, or of a review that left no findings.
Each is recorded in the task's `state/tasktmp/<id>/careful.json` before Pi starts, so one that fails is spent as well, and the goblin reports the failure with `goblins notify --blocked` rather than run it again.
A lane over OpenRouter runs only while [goblins openrouter-cap](openrouter-cap.md) sets a monthly cap and the key's spend this month can be read and is under it, as for the last resort lane.
The diffs and the findings are kept beside the record as `careful-review.diff`, `careful-review.md`, `careful-reread.diff` and `careful-reread.md`.
One pass is stopped after 30 minutes.
