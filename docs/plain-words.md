# Plain words on the board

The board speaks to the Supreme Overlord in plain words.
Each inside word below is never shown on the board, and the plain word beside it is shown instead.
The fleet's own names stay as they are: goblin, CEO, Command Center, Scrawl and Supreme Overlord.
Harness stays too, since he uses it as his own word for Claude Code, Codex and Pi.

`frontend/src/plain-words.test.ts` reads this table and fails when a listed word, or its plural, appears in a string the board shows: text between tags, a label, a tip, or a string with a space in it or a capital at its start.
A goblin's or the CEO's own words reach the board as data, so they are never held to the list, and neither is a text the board only compares against or a report it sends the CEO.
The test reads the board's own source, so text the supervisor writes for the board, such as the Dev Drive's line and status, is not held by it and is kept to this table by hand.
To add a word, add its row here and replace it in the board's strings in the same change.

| Inside word | Shown instead |
| --- | --- |
| worktree | working copy |
| kernel | Windows |
| snapshot | saved copy, or update for one the board receives |
| awaiting | waiting for |
| detached HEAD | no branch |
| hook | check |
| repo | project |
| stdout | output |
| stderr | error output |
| PID | process number |
