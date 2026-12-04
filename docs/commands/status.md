# goblins status

`goblins status`

whether the supervisor runs: its board, what the fleet is doing, naming each task handed off to a cloud session with the pull request its packet is in, and its pid; exits 1 when none runs

When a task is at a cloud place, a `cloud` line follows the pid.
It counts the tasks at cloud places that have not finished, by place, in the order Claude cloud, Codex cloud and GitHub runner, and one line below it names each with its state and the pull request it opened.
A task that failed or was stopped is named with its state for a day after it ended, and a finished task brings nothing.
A record that cannot be read is named on a `cloud   unreadable:` line, and the exit code stays as it was.

Read the [applicable supervision procedure](../contract/supervision.md) before acting.
