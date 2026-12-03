# goblins answer

`goblins answer <question-id|wake-seq> --option <choice> [--note "<text>"]`

The registered primary CEO answers a goblin's blocked question with `CEO: decision <seq>: <choice>. <note>`.
The notify reads answered so an ordinary `goblins drain` retires it without `--ack-blocking`, and the board records the choice, note, author and time even if the CEO drains the notify first.
For a native goblin paused in the same task generation, the answer is retained in its existing resume note even after its host has ended; normal resume carries it once, preserving earlier retained messages.
The retained answer settles the board decision as the CEO's answer without creating an in-turn delivery record.
Otherwise delivery follows [goblins send](send.md): an answer submitted during a turn waits for the next tool call, or the turn's end if it calls no tool first, and stays on its way on the board until the harness's conversation record shows it taken.

Both a retained answer and an answer submitted during a turn print `queued answer <ref>: <choice>`, with a reminder not to send it again; only completed delivery prints `answered <ref>: <choice>`.
The accepted decision is already recorded, and duplicate submissions are refused.
A missing host is an error unless the current native task generation is paused; a restarted task, unsupported backend or invalid choice is refused.

A question the supervisor answered by default, or by the ruling it named, can still be changed with this command, before or after the drain retires its notify, naming it by its ID `notify-<task>-<seq>`, once the board shows that answer landed.
The goblin hears the CEO's answer as any answer, told that it replaces the one taken by default or by that ruling, and the CEO's own answer is final.
Every answer is kept as a ruling the next goblin with the same case may name, as [goblins rulings](rulings.md) says.
An argument shape the command cannot act on, such as a task ID where the wake sequence belongs or a choice given without `--option`, exits 2 with the reason and its usage.

`goblins answer <question-id> --option <choice> [--note "<text>"] --record-only [--in <where>]`

registered CEO records on the board a choice already given another way, for a goblin's notify already acknowledged or answered, and sends nothing; --in names where the Overlord gave it, such as chat, which the CEO's own question needs, and the card reads as his answer there

Read the [applicable decisions procedure](../contract/decisions.md) before acting.
