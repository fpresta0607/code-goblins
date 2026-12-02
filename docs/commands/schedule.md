# goblins schedule

`goblins schedule add <name> --project <name|path> --ask "<words>" (--every <minutes>m | --at <HH:MM> [--days mon,thu])`

`goblins schedule list [--json]`

`goblins schedule pause|resume|remove <name>`

Keep asks the CEO gets on a schedule, such as "Every Monday at 08:00, summarize open pull requests" (issue 3038).
A rule has a name, lowercase letters, digits and dashes, a project, the ask, and when it runs: every so many minutes, 15 or more, or at a time of day, every day or only on the days `--days` names.
A time of day is in the owner's time zone, the one this PC is set to.
The rules live in one file in the home, `config/schedules.json`.

A new rule starts paused and asks nothing until `goblins schedule resume <name>`.
A rule resumed asks nothing for the time it was paused, and `pause` and `remove` stop it at once.

Once a minute the supervisor wakes the CEO once for each running rule that has a run due, as a `check` wake keyed `schedule:<name>`, starting `scheduled_ask:`, naming the rule, when it runs, its project and its run due.
The wake leaves the ask out and says to read it with `goblins schedule list`.
Runs missed while the PC was off or the supervisor was stopped come as one wake on return, which says how many were missed.
The wake is the queue's once-only notice of the rule and its newest run due, so no run is dropped and none is asked twice as its own, even by a supervisor that stops and starts again.
After the supervisor's record is lost, a wake's count of missed runs may include a run already asked.
A scheduled ask carries no authority to merge or deliver, and its wake says so: anything it leads to that merges or delivers needs the same word it always does.

`list` prints each rule, whether it is running or paused, its ask, its next run and its last run as the supervisor kept it: when it asked the CEO, how many runs that wake covered, or why it could not ask.
A run it could not ask stays the rule's next run until the supervisor asks it.
The board shows each rule in Tasks' Scheduled list, beside the tasks held until a time, and a rule's row opens the same list in full ([Board and orchestration](../native-board.md#board-and-orchestration)).
