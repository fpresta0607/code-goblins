# goblins rulings

`goblins rulings "<question>" | --all | --retire <ruling-id> --reason "<why>"`

The shared log of the answers goblins' questions got, kept in `state/rulings` for every goblin and project.
Every answer a goblin's question gets from the CEO, from the Overlord through `goblins answer --in`, or by default is kept as one ruling, and so is the Overlord's change of such an answer on the board: the question's first line, its kind, the choice, the CEO's note as the reason, who gave it, the question it answered and when.
The Overlord's own first answer to a goblin's question on the board is not kept, since only the CEO's answers are the log's.
A changed answer replaces the ruling's choice, and an answer the supervisor took from a ruling is that ruling, never another one.

`goblins rulings "<question>"` is what a goblin runs before it asks: it prints the live rulings whose questions share words with its own, the best match first and at most five, each with its id, the question it answered and when, the choice and the reason.
When one settles the case, the goblin asks with `goblins notify <id> --blocked "<question> options: ..." --ruling <ruling-id>`, the ruling's choice among its options, and the supervisor answers with that choice within a minute, as [goblins notify](notify.md) says.
A ruling whose question shares no words with the goblin's own is about another case, and settles nothing.
A ruling the CEO or the Overlord gave applies even while `default_answer_minutes` is 0, but one kept from an answer taken by default is the goblin's own recommendation, so it applies only while default answers are on.
Only a ruling's question tells its case: a question that shares words with its choice or reason alone does not fit it.

A question about a defect, a change beyond the brief, spending money or credits, or production or what cannot be undone, such as a merge, a push or deleting something, always waits for the CEO, and so does one whose task has a gate run, on its worktree or an extra one, that failed or is parked on a defect.
No ruling settles one.
A ruling's kind is read from its question's words, so a ruling kept from a question that names such a kind never matches, and `--ruling` on a question that names one is refused.
The supervisor checks the question that names a ruling again, from its words and its own task's gate run, before it answers.

`goblins rulings --all` lists every ruling, the newest answer first, a retired one and one that never settles a question included.

`goblins rulings --retire <ruling-id> --reason "<why>"` is the CEO's alone: the ruling then settles no question, and keeps when and why it was retired.
A goblin and a gate agent are refused.

Read the [applicable decisions procedure](../contract/decisions.md) before acting.
