## When a train run is red

When it is red, the train first runs the failed jobs of that run again, once, with `gh run rerun <run> --failed`, because a check can fail by chance: only a check that is red a second time is a failure the train acts on.
A test that failed by chance has had its second try inside its job by then ([What CI runs](delivery-ci.md#what-ci-runs)), so what the train's second try answers is a job that failed outside its tests, such as a runner that died or an install that failed, or a test that failed twice in a row, which a Go job's rerun confirms alone.
A run that is green on its second try lands as a green run does, and the train's record and its `merge_train:` message name each check that failed once and passed when it ran again, with its link, so a test that fails by chance is counted and never hidden.
A test that failed once inside a check that still ended green is counted the same way: as a run passes, the train reads the run's Failed once warnings in one call, and its record and its `merge_train:` message name each such test, or say that they could not be read, which never holds a landing back.
No run is tried a third time: whether a run was tried again is read from GitHub's own count of its attempts, so a restart in the middle of asking never asks twice, and a failure stands only once the workflow run itself ended red on its second attempt, since a pull request's checks can show the first try for a while after.
A red check that no workflow run stands behind, such as another service's, cannot be run again and is acted on as it stands.
When the run is red a second time, the train is halved: the first half rides alone, every half that passes lands, and the halving goes on until one pull request fails alone, each of those runs with a second try of its own.
That pull request's goblin gets the failing checks with their links, in its own terminal, and the pull requests not yet tested wait for the next train.
No pull request is blamed while the branch's own push CI is red at the commit the run was built on: the train stops and says to fix the branch first.
A run whose base moved before it landed is built again on the new tip and tested again after reconciling heads already on that base and rechecking the remaining riders; after three such runs in a row the train stops and asks you to hold merges.
This also applies after a partial landing: only the eligible remaining source is validated on the changed base.
Every step is recorded before it acts, so a restart or a network failure in the middle of one, even halfway through landing, is taken on by the next step, and a merge that went through although its answer was lost is found on the branch.
Before publishing, rebuilding or finishing, the train checks the remote branch against its recorded heads; branch writes and deletion require an exact conditional lease, so an externally added commit is never overwritten or deleted.
An unknown or changed branch identity holds for reconciliation, including during restart and error cleanup; each poll it holds counts as a failed step, so it reaches you after three consecutive failed polls, but it never stops the train.
A successful push whose acknowledgement was lost resumes publication of the recorded head without rebuilding or pushing it again, and an unrecorded open train pull request is recovered by its branch.
Before green proof, transient command and network failures retain their bounded handling: a failed step is retried on the next poll, reaches you after three consecutive failed polls and stops after five, unless landing recovery or branch identity requires a hold.
A run without green proof whose checks never appear stops after 20 minutes and one whose checks never finish after three hours.
A new train pull request receives its CI window immediately before creation, including after publication recovery; recovering an already-created pull request never renews its saved deadline.
A start that is cut short, as by one read that ran out of time, is kept and counts as the train's first failed step, so the next poll resumes its recorded build or publication rather than starting a replacement train.
Each outcome reaches you as a `pr` wake keyed `train:<owner>/<repo>`, starting with `merge_train:`, and names any goblin it could not tell, for you to relay; while AFK mode is on, each pull request a train merges is logged as merged with the run that proved it, and one whose selected head the train finds already on its base is logged as already there, once in the stretch.
The supervisor writes each of those lines, from the train's own record and the state GitHub gives the pull request, whoever started the train: a `goblins pr train` started detached does not run under the registered CEO, which the log of a decision needs, so it asks the supervisor to log the landing instead of writing it.

On GitHub a train that landed leaves nothing closed without merging, which GitHub draws in red: its pull request reads merged, and so does every pull request it landed.
A finished train that did not land its last run closes that run's pull request with how it ended, the failed checks and what landed before it: the one place on GitHub a train that went red says so.
Halving adds no second one, because each half that passes merges a pull request of its own and the half after it opens a new one, and a train that stopped before it pushed anything opened none.
A train an older build started uses the same landing checks: its pull request is retitled and labelled before it merges, and a landing that build left half done follows the partial-landing validation above.

A train's pull request wears the `merge-train` label from the time it opens, and the train makes sure of the label again before it merges one, so a pull request an older build opened, or one whose label was taken off, merges wearing it too.
The notes GitHub writes for a release list every merged pull request, and this repository's `.github/release.yml` leaves that label out, so a release's list of what changed, and the board's Update item that reads it, name each pull request a train landed and never the train.
A repository's first train makes the label, and a label the repository already has is left as its owner keeps it.
The label never stops a train: one that could not be put on reaches you as a `merge_train:` wake that names the pull request and the command that puts it on by hand.
Another repository that asks GitHub for a release's notes leaves the label out in a `.github/release.yml` of its own.

The supervisor runs trains by itself: on its GitHub poll, when two or more green pull requests goblins finished wait on one default branch, or one has waited alone 10 minutes since its goblin first reported it done, it starts a train, and it takes each running train a step on every poll, also once the goblins of its repository have left.
A project's manifest can make one alone wait longer for a second to share a train run with, `"trains": {"lone_rider_wait_minutes": 30}`, up to 240; one that can land on its own CI run still rides after 10 minutes, since that costs no run and a second would save nothing.
A train that ends on a poll's step reads the open pull requests again and starts the next train on that same poll, so a pull request reported done while a train ran rides as soon as that train is over.
`goblins pr train` joins the train already running in the project and waits until it is over.
Each train records every CI run it starts, with the pull requests it tested and how it ended.
The board shows one card for each batch of pull requests: a train that landed nothing is folded into the later train that took its pull requests on, which counts its runs on from it, and one that landed nothing and was not retried shows once, saying why.
A running train heads In progress, and a finished one heads Completed for six hours.
**Shipped card.** Each pull request a train lands, and each one `goblins pr merge` merges on its own, is told to the Overlord on one shipped card in his Command Center that says in plain words whether the change is live, as [the board's documentation](../native-board.md#shipped-cards) describes.
A train that landed nothing makes no card.
A finished card lists every pull request on its train, and one it could not merge or left for the next train says there what happens next.
A click on a train's card opens its panel: every pull request of the batch with its goblin, and every run with the pull requests it tested and how it ended, each one tap from GitHub.
While a train runs, hold other merges to its branch: a merge outside it makes the train test again.
PR health wakes leave alone a train's own pull request and the pull requests a running train carries.

A pull request rides when it is into the default branch from this repository, opened by the account `gh` works as (a teammate's never rides, even one a goblin reported), its goblin's latest reports are `done` naming it, every check on its own head passed and at least one of them ran rather than being skipped, it is not a draft, wants no review, is not in conflict with the base, and carries no `hold` label.
Label a pull request `hold` to keep it off every train: one only the Supreme Overlord's word merges (recovery, security, money paths) or one he said to wait on (`gh pr edit <n> --add-label hold`, after `gh label create hold` once per repository).
A project whose every pull request waits on its owner's word declares it in its `project.json` with `"delivery": {"pull_requests_land_held": true}`.
Its pull requests then land only once they carried `hold`: no train takes one, and `goblins pr merge` refuses one, whose labels and label history never held it, whoever opened it, and the reason names the `gh pr edit` that holds it.
Taking the label off is the owner's word, and the pull request rides again.
The gate opens a pull request with no label, so the declaration guards where a pull request lands rather than where it opens.
`goblins pr merge` finds the record through the checkouts whose origin is the pull request's repository, whatever their folders are named: the checkout of every task the fleet records, the ones the trains read, and every checkout under the machine's projects root, so a project kept elsewhere or a machine with no projects root recorded is read too.
It refuses the pull request when any of their records holds it.
A pull request a train found broken stays off trains until its head changes.

**Firstmate attribution.**

The intake, validation ownership, finding authority and completion contracts adapt the delivery sections of [Firstmate at bb3e690](https://github.com/kunchenguid/firstmate/tree/bb3e6906548b5c03d3212e9f060bafde982e0cf1) and its validation-supervision, ask-user-authority, ship-landing and scout-completion skills.
The upstream notice is retained here for the adapted material.

MIT License

Copyright (c) 2026 Kun Chen

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.
IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
