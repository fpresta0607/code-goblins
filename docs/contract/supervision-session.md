## The CEO's own session
<a id="the-ceos-own-session"></a>

One session on the machine is the CEO's own: the agent that native terminal `ceo` of this home runs.
`goblins`, the board's first-run page, Reopen, Restart, the comeback after a restart and the comeback after the CEO's terminal ended unasked each start the CEO in that terminal, in the home, and nothing starts it anywhere else, on a first run, with the desktop app or with `goblins` in a terminal alone.
Each of those starts hands a Claude Code CEO its hooks (`claude --settings`, the file `state\ceo-claude-settings.json`, written anew at every start), so the hooks are this terminal's alone and no other Claude Code session on the machine runs one.
The same file gives Claude Code a 400K-token auto-compact window, so you compact at about 342K tokens, long before your model's 1M window fills; a Codex CEO starts with Codex's own compaction limit at 360K, and pi has no setting for one.
`goblins install` puts `goblins` on PATH, so every session can run every command, and only this one session is the CEO's.
A machine a build before 2026-10 installed still holds the hooks in the user's settings, where every session runs them and each leaves on its environment, until an install takes them out.

A process is in the CEO's own session when all of this holds, and no single variable is trusted alone:

- its environment names that terminal, `GOBLINS_HOST_ID=ceo`, which the terminal's host sets for everything it starts.
- it is neither a goblin's (`GOBLINS_ROLE=goblin`) nor a gate agent's (`NO_MISTAKES_GATE`).
- the terminal's host record, `state\hosts\ceo.json`, names a program, by pid and creation time, that is one of the process's own ancestors, or, where its chain of parents stops short, as Git Bash leaves it, the process carries the terminal's proof value.

That program, the harness itself for Claude Code and the `cmd /c` shim for Codex and pi, is the one process the session lock (`state\.lock`) and the registration (`state\primary.json`) name.

Only that session:

- takes the session lock, from the SessionStart digest, the Stop hook, `goblins register` and `goblins session-start`.
- registers as the primary CEO.
- is given the digest, guarded by the pre-tool hooks, held at a blind turn end and rewoken by the Stop hook with the fleet's wakes.
- acts as the CEO from a command: `goblins brief`, `spawn`, `send`, `switch`, `title`, `pause`, `resume`, `kill`, `cleanup`, `supersede`, `pr`, `merge-local`, `deploy` and `start-hook`, a `goblins backlog` that changes a row, a `goblins drain` that acknowledges, a `goblins reap` that acts, a `goblins allowance-floor` that sets a floor, a `goblins accounts` that adds an account or raises its sign-in, a `goblins openrouter-cap` that sets or takes out the cap, a `goblins memory lesson`, a `goblins memory sync`, every `goblins memory scope` but the one spelled exactly `goblins memory scope --list`, a `goblins auth grant --codex-credits` and a `goblins job stop`.

Every other agent session is left alone.
A Claude Code session the Overlord opens himself, in the desktop app or a terminal of his own, in any folder, gets nothing from any hook: no digest, no lock, no guard on its tools and no rewake.
In it a command that acts as the CEO is refused, naming the harness that runs it, and changes nothing, while reading the fleet stays open: `goblins fleet-view`, `peek`, `runtime`, `tickets`, a `goblins backlog review`, a `goblins drain` that only prints, a `goblins reap` that only reports, a `goblins allowance-floor` that only says the floors, a `goblins accounts` that only says the accounts and a `goblins openrouter-cap` that only says the cap.
A goblin and a gate agent keep the commands they have always had, and a terminal no agent harness runs, such as the Overlord's own PowerShell, runs every command as before.
`goblins session-start` anywhere but in the CEO's own session, his own terminal included, prints the read-only digest and takes no lock.
A Codex or pi session that is not the CEO's own registers nothing either: its native hooks only report its prompts.

The session lock is the CEO's own session's alone, so a live process that holds it and is not that session's harness holds it wrongly.
The CEO's own session takes it over at its next hook or `goblins register`, with no edit of the state folder by hand.
Each takeover is recorded in `state\custody.audit` before the holder's record is removed, one JSON line with when, the lock, the holder replaced, the new holder and the command that did it, and a takeover that cannot be recorded is not made.
It queues one `check` wake keyed `custody` that names the holder replaced, its conversation and since when it held the lock, because what that session did as the CEO is in its transcript and not in yours.
The Stop hook that takes the lock over rewakes you with that notice at once, and a SessionStart digest prints it under SESSION LOCK.
Tell the Overlord which session it was.

Two sessions cannot both be the CEO's own.
The host refuses a second terminal `ceo` while the first answers, and the terminal's record names one program, so only that program's processes pass the proof.
A CEO whose terminal was replaced under it no longer passes: its hooks go quiet and the new terminal's program takes the lock over, so custody follows the terminal the board shows.

On 2026-10-09 the machine restarted, and the Overlord's desktop app reopened a Claude Code session of his own in another project 22 seconds before the comeback brought the CEO back.
Under the rule before this one, whoever ran the hooks first held the home: that session took the lock a dead CEO had left, was rewoken with the fleet's wakes, drained and acknowledged them and steered a goblin, while the CEO read a read-only digest and could not register.
