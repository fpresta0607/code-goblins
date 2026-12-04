# goblins restart

`goblins restart`

Starts Code Goblins on this Windows machine again, as the board's Restart on its row does over SSH.
It asks the supervisor to quit, as `goblins quit` does, which saves each working goblin's place first, and prints what the quit did.
A quit that has not ended after a minute, or a pipe that gives no answer to the quit while its supervisor runs, is stuck: it ends the supervisor by its pid, checked by when it started as the lock it holds records, which ends every process the fleet started with it.
A board that is only slow to answer is not stuck while its pipe takes the quit, and a board record whose supervisor ended, whose pid another program may hold since, ends nothing.
A supervisor that answers and refuses the quit, such as one whose PC is restarting, is not stuck: it keeps running, and the restart says why and starts nothing, unless that supervisor's own quit is under way, which it waits for as for its own.
It then starts Code Goblins in his signed-in session, as Start at login does, through a one-time scheduled task it removes, so Code Goblins comes back with his desktop and his saved sign-ins.
With nobody signed in, Code Goblins starts at the next sign-in through Start at login, and with that off too it says so and fails.
It does not change Start at login or the board this machine works for.
The board's `goblins link restart <machine>` runs it over SSH.
On Linux it is refused for now.
It is refused in a goblin's or a gate agent's terminal.
See [another machine works for this board](../remote-access.md#another-machine-works-for-this-board).
