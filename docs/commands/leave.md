# goblins leave

`goblins leave`

Makes this machine leave the board it works for, the one `goblins join` or `goblins link add` paired it with.
It turns Start at login off, so Code Goblins does not start here again, forgets the board, so this machine tells it nothing more, and quits as `goblins quit` does, which saves each working goblin's place first.
A machine that works for no board still turns Start at login off and quits, so a leave that did not finish runs again.
The board's `goblins link leave <machine>` runs it over SSH, and drops the machine once it ends.
It is refused in a goblin's or a gate agent's terminal.
See [another machine works for this board](../remote-access.md#another-machine-works-for-this-board).
