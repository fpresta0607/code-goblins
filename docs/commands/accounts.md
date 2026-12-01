# goblins accounts

`goblins accounts [add <name> | sign-in <name>]`

Say each Claude account the home's `config/fleet.json` names in `claude_accounts`, with its Claude Code folder and whether that folder holds a sign-in, or add one, or ask the Overlord to sign one in again.
`add` readies the account's folder, `~/.claude-<name>`, for a name of lowercase letters, digits and dashes, and records the account only once the folder is ready.
A folder that already holds Claude Code's own folders where the owner's belong is refused, and nothing is recorded.
Any other folder can be named by hand in `config/fleet.json`.
The folder shares the owner's conversations, skills, commands, agents, plugins, hooks and rules through junctions to his own Claude Code folder, and keeps a copy of his `settings.json` and `CLAUDE.md` that every launch on the account brings up to date.
It never holds his sign-in: no sign-in is ever copied from one account's folder to another's.
`add` then raises a run card on the Command Center that signs the account in, in its own folder, which is the Overlord's step, and `sign-in` raises that card again once Claude asks to sign in anew.
Once accounts are named, a Claude goblin starts on the account with the most week left above its floor, and records it, and quota-axi reads each account's week from its own folder with a cache of its own; with none named, Claude goblins run on the sign-in their environment names, as they always did.
`goblins switch <id> --account <name>` moves a goblin to another account, where it goes on from a handoff.
The board's dial shows each account a goblin runs on.
The accounts are the Supreme Overlord's, which you add on his word, and a goblin's or a gate agent's terminal can read them but never change them.
