# goblins link

`goblins link | goblins link add <address> [--new-host-key] | goblins link leave <machine> | goblins link restart <machine> | goblins link remove <machine> | goblins link runs-on <project> [this-pc|automatic|cloud|claude-cloud|codex-cloud|github-runner|<machine>] | goblins link cancel <task>`

Pairs another machine of the owner's with this board, so it works for this board.
`link` prints a one-use link that pairs one machine within ten minutes, for `goblins join` on that machine.
Both it and `link add` need remote access on and ready and Code Goblins running on this PC, since the other machine reaches the board through its private route.
The owner's Tailscale login and the link let a machine in, once.
The name the machine gives must be one of the owner's own machines online on his tailnet, untagged: that names the machine, but does not prove which one connected.
`link add <address>` adds a machine with no visit there, by the address he signs in to it with over SSH, such as `you@desk`, and pairs it with a link it makes and never prints, by running `goblins join` there.
The address must name one of his own machines online on his tailnet, untagged, so every call stays on the tailnet.
It uses this PC's own OpenSSH client with his own key or agent and never asks for a password, so the machine must let his key in.
The first call pins the machine's SSH host key in this home, and once the machine shows another key every call stops before anything runs there, until `--new-host-key` takes the new key he accepted.
On a Windows machine that runs another build of Code Goblins, or none, it copies this home's build there and runs that build's install, which starts Code Goblins there at sign-in, then takes the copy away.
It tells builds apart by the SHA-256 of the program, which `goblins version --sha256` prints there, since every source build prints one version.
A Linux machine is added only once it runs this home's build, until Code Goblins for Linux has its installer.
The board keeps the address a machine was added by, which is how `link leave` and `link restart` reach it again.
`link leave <machine>` makes a machine added by its address leave, over the same SSH: its own [goblins leave](leave.md) turns Start at login off there, forgets the board and quits, saving each goblin's place, and then the board drops it.
A machine paired by a link left the board no address, so it leaves by `goblins leave` there, then `link remove` here.
A machine that does not leave, such as one out of reach, stays paired, and `link remove` cuts it off without it.
`link restart <machine>` restarts Code Goblins on a Windows machine added by its address, over the same SSH: its own [goblins restart](restart.md) saves each goblin's place for at most a minute, ends what is stuck by its pid, and starts Code Goblins again in his signed-in session there, and the machine stays paired.
A machine paired by a link restarts by `goblins restart` there.
`link remove <machine>` cuts a paired machine off: the board refuses its next call.
The board's Settings lists each paired machine under Devices, connected, with its goblins and free memory, or out of reach.
On the board on this PC, the Add field under that list runs `link add` with the address typed there, in a terminal of its own under the field.
`link runs-on <project>` says where the project's new tasks run, and with a third word sets it: `this-pc`, the default, `automatic`, or the name of a paired machine.
`automatic` starts each new task on the machine with the most free memory, this PC or one in reach.
`cloud`, `claude-cloud`, `codex-cloud` and `github-runner` send the project's new tasks to the cloud places (#3400): a Claude Code cloud session, a Codex cloud task or a GitHub-hosted runner, and `cloud` picks among them task by task, which [goblins route](route.md) previews.
Until a cloud place can start a task, its new tasks start on this PC, and the command says so.
Those six words name places, so pairing refuses a machine that goes by one.
A task already placed or started stays where it is.
`link cancel <task>` takes back a task still waiting for its machine, or one whose start failed there, so `goblins spawn` can start it again where its project runs now.
A task its machine took is refused: started work never moves by itself.
Once that machine is removed, its tasks can be taken back too.
All of them are refused in a goblin's or a gate agent's terminal.
See [another machine works for this board](../remote-access.md#another-machine-works-for-this-board).
