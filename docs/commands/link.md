# goblins link

`goblins link | goblins link remove <machine>`

Pairs another machine of the owner's with this board, so it works for this board.
`link` prints a one-use link that pairs one machine within ten minutes, for `goblins join` on that machine.
It needs remote access on and ready and Code Goblins running on this PC, since the other machine reaches the board through its private route.
The owner's Tailscale login and the link let a machine in, once.
The name the machine gives must be one of the owner's own machines online on his tailnet, untagged: that names the machine, but does not prove which one connected.
`link remove <machine>` cuts a paired machine off: the board refuses its next call.
The board's CEO Task panel lists each paired machine under Remote access, connected, with its goblins and free memory, or out of reach.
Both are refused in a goblin's or a gate agent's terminal.
See [another machine works for this board](../remote-access.md#another-machine-works-for-this-board).
