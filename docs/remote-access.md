# Use the board from your phone

Code Goblins runs locally by default. Remote access is optional for every
installation: the desktop app discovers that PC's Tailscale name and signed-in
owner account. No personal hostname, account or key is included in the build.

## Set up once

1. Install and connect [Tailscale](https://tailscale.com/download) on the Windows
   PC and phone, using the same personal Tailscale account. A tagged PC cannot
   use owner-only access. Tailnet access rules must allow the phone to reach the
   PC on TCP port 4311.
2. Open Code Goblins on the PC. Open **Settings** with the cog in the top bar,
   open its **Devices** tab to **Remote access**, and turn the **Tailscale** switch on. The board finds
   Tailscale by itself and offers the switch once Tailscale is installed and
   signed in on the PC; until then a few words under it say what is missing,
   such as Not installed or Signed out. It reads Tailscale again whenever
   you come back to the board, and every five seconds while the board shows,
   so Tailscale stopping or starting, `goblins remote on` or `off` and a restart
   show on the switch within seconds.
3. Copy the private HTTPS link shown there. On the phone, connect Tailscale and
   open the link in its browser. Open the CEO terminal to control the existing
   session: on the phone a terminal fills the screen, with the top bar put
   away while it does, and stays above the keyboard while you type, and
   **Back** returns to the board.
   Swipe a terminal to scroll its history. Beside its microphone, **Paste**
   types your phone's clipboard or adds its picture, **Add a picture** adds
   one from your photos, and **Copy text** shows the terminal's text to select
   and copy.
   Under the terminal, a row of keys your phone's keyboard lacks starts with
   **Esc**, then Tab, Shift+Tab, Ctrl+C and the arrows.
   To keep the board beside your apps, use Safari's **Share → Add to
   Home Screen** on an iPhone, or Chrome's menu **→ Add to Home screen** on
   Android: it becomes a Code Goblins app with the goblin icon. In that app,
   open **Settings**, turn **App badge** on in its **General** tab and allow its notifications: while
   the app is closed each new item shows as a notification and adds to the count
   on its icon, which the app corrects when you open it.

The panel checks the signed-in owner and reads back the exact private proxy
before calling it ready, which a green check beside the switch says; an amber
triangle says something is wrong, and muted words under the switch say what.
The section has no other explanatory text: the private link to copy while it
is on and, on the PC, the
command that mends what is missing under the switch it is for, to copy or to run
with its play button. Play runs that command, only while it is still the one the
switch shows, in a PowerShell terminal drawn in the section, as a Command Center
run card runs its command; that terminal opens only on the PC, it never becomes
a Command Center item, and the section reads the switch again when it ends. It
does not connect the phone's VPN; Tailscale handles that on each device. No
developer checkout, Go installation or account-specific configuration is needed
with a released build carrying this feature.

With Code Goblins on more than one PC of yours, the private board on your phone
lists them under the Tailscale switch: the machines in your tailnet under your
own account, online and untagged, whose board answers over remote access, this
one selected. Picking another opens that machine's private board, and Scrawl
reviews opened there come from that machine. In a Home Screen app another
machine's board opens over the app, as a link to another site does; add it to
the Home Screen too to keep it beside your apps. The PC that lists them asks
each one for its board on port 4311 at most twice a minute, so your Tailscale
access rules must let it reach them, as they must let the phone. The board on a
PC lists none: another machine's gate refuses a page that comes from it, so open
that machine's private link in a browser instead.

Tailscale may require one-time administrator permission or HTTPS approval; the
switch then says HTTPS not approved, and under it the board shows the exact
`tailscale serve --bg --https=4311 http://127.0.0.1:4310` command (the port
follows your actual running board). Press its play button, or run it in a
PowerShell on the PC, as Administrator if Tailscale asks; follow Tailscale's
approval link, then turn the switch on: it takes the route that command made as
its own. The same command shows after a turn-on that waited on approval. Code
Goblins never follows an approval link for you, and turning remote access on
never logs it; a command run with play keeps the end of what its terminal
showed, as a run card does, which can hold that link. Existing services on port
4311 are left unchanged; free that port in Tailscale before enabling this
feature. Without Tailscale the command under the switch installs it with winget.

Tailscale for [Windows](https://tailscale.com/download/windows),
[iPhone](https://tailscale.com/download/ios) and
[Android](https://tailscale.com/download/android) comes from Tailscale's own
downloads, and [HTTPS setup](https://tailscale.com/docs/how-to/set-up-https-certificates)
needs the tailnet's DNS settings and permissions; the first Serve command can
print the exact approval link in your terminal. Turning remote access on times
out that command instead of waiting forever; run with play, it waits in its
terminal until you approve it or press Stop.

## Another machine works for this board

Another PC of yours, or a server, can work for this board, so its goblins run there and show here.
Sign its Tailscale in to your account, untagged, and turn remote access on on this PC.
Then add it from here by the address you sign in to it with over SSH: type it under Devices in Settings, such as `you@desk`, and press **Add machine**, or run `goblins link add you@desk`.
The board on this PC offers Add, and a phone does not, since this PC's SSH reaches the machine.
Add runs `goblins link add` in a terminal of its own under the field, so you see each step it takes, and a refused or failed add says why beside it for a moment.
The board reaches it with your own SSH key and never asks for a password, so that machine must let your key in.
On a Windows PC that runs another build of Code Goblins, or none, the board puts its own build there first, whose install starts Code Goblins there at sign-in.
It then pairs the machine with a link it makes and never shows, so you carry nothing there.
It pins the machine's SSH host key the first time, and stops if that key changes, until you accept the new one with `goblins link add you@desk --new-host-key`, or on the board by ticking **I changed its host key myself, so take its new one** under the failed add and adding it again.
A Linux machine must run this board's build already, until Code Goblins for Linux has its installer.
Where SSH is off, install Code Goblins there and run `goblins link` here.
It prints a link that pairs one machine, once, within ten minutes.
Run `goblins join <link>` on the other machine.

Each machine makes a key of its own, and the two trade only the public halves.
The other machine keeps the board's key only when it matches the one the link names.
From then on each signs what it sends, so the board hears only machines it paired.
The other machine always calls the board through the board's private route on port 4311, and opens nothing itself.
Nothing crosses the internet outside your tailnet.

Settings lists each paired machine under Devices, below Remote access.
It says Connected while the machine checked in within the last 35 seconds, with its goblins and free memory, and Out of reach otherwise.
`goblins link remove <machine>` cuts a machine off.

A machine added by its address can leave from here: press **Leave** on its row under Devices and say yes, or run `goblins link leave desk`.
Leave stops Code Goblins there, saving each goblin's place, keeps it from starting there again, then drops the machine from this board.
It runs in a terminal of its own under the row, and a refused or failed leave says why beside it for a moment, with the machine still paired.
The board on this PC offers Leave, and a phone does not, since this PC's SSH reaches the machine.
A machine paired by a link left the board no address, so run `goblins leave` there, then `goblins link remove <machine>` here.

A Windows PC added by its address can restart from here too: press **Restart** on its row and say yes, or run `goblins link restart desk`.
Restart saves each goblin's place there for at most a minute, ends Code Goblins there by its pid if it is stuck, and starts it again in your signed-in session there, so it comes back with your desktop and your saved sign-ins.
With nobody signed in there, it starts at your next sign-in, while Start at login is on there.
The machine stays paired, and its terminal and any refusal or failure show under its row as Leave's do.
A machine paired by a link restarts by `goblins restart` there.
A Linux machine does not restart this way yet.

Each project runs on this PC unless you say otherwise.
`goblins link runs-on <project> <machine>` runs its new tasks on that machine, and `automatic` on the machine with the most free memory, this PC or one in reach.
It also takes the cloud places, `cloud`, `claude-cloud`, `codex-cloud` and `github-runner` ([goblins link](commands/link.md)).
`goblins spawn` then sends the task's brief to that machine and starts nothing here.
The supervisor sends a queued task of such a project the same way, from its queue or the board's Start, choosing the machine once as it sends it, and at once: it waits for none of this PC's room, disk, processors or test slots, though nothing goes while this PC is under its memory floor.
The machine takes one task at a time at its next check-in, once its own start check finds room for a goblin, and starts it with its own `goblins spawn`, in its own checkout of the project, with its own gate and its own sign-ins.
While the machine has no room, the task waits for it there.
So the machine needs its own checkout of the project under its projects root, and its own credentials for it.
Automatic does not know which projects a machine holds, so set a project to automatic only when every machine has its checkout and its sign-ins.
While the machine is out of reach the task waits for it, and never starts on this PC instead.
The board shows the task waiting for that machine or for room on it, starting, running, or not started there with what its start said.
`goblins link cancel <task>` takes back a task still waiting, or one that did not start.
A task the machine took stays there, until you remove that machine.

Once the task runs, the machine tells the board at each check-in how it stands, as that machine's own board reads it.
The board shows its goblin, what it is doing, its last report and its pull request, and says which machine it is on.
The machine leaves out its folders, terminals and sessions, and hides anything that looks like a key.
When the task finishes there, it moves to Completed here, with its closed cards in History.
Whether its pull request merged is always what the board itself reads from GitHub.
A week later the board puts it away.
If you later join that machine to another board, it tells that board nothing of the tasks it took for this one.

The questions and reviews the goblin raises there show here as cards too.
Your answer here goes to that machine at its next check-in, which takes it as if you had pressed it on its own board.
If that machine refuses it, the card closes here and says why, and the question still waits for you on that machine.
A change of your answer that it refuses leaves the answer it keeps, and says why.
An answer it cannot save for a moment goes again at its next check-in.
A card's choices are not checked for keys, since that machine matches the one you pick against its own list.
Its choices show here without their pictures, which open on that machine.
While AFK mode is on, such a card waits for you: this board's CEO does not answer it, and it is not recorded with what was held for you.
A review's Scrawl page opens here only when that machine has Scrawl reviews on.
Otherwise its card shows without a link, and the page opens on that machine.
A command to run, a sign-in or a key that a goblin there asks for stays a card on that machine's own board: commands run there, and secrets never cross machines.

## Scrawl reviews

Once Tailscale is on, **Scrawl reviews** shows under it, indented, as a switch
of its own; turn it on on the PC. It is separate so the board and CEO terminal
work even if Scrawl needs setup, and a phone can turn it off but not on. Beside
it a green check says reviews reach your phone, or an amber triangle and a word
or two say what is wrong: Direct route when a Tailscale route of your own
already serves Scrawl to your tailnet without the owner check, Not private,
Other server, Update Scrawl or Needs setup. A stopped Scrawl counts as on: the
next review a phone opens starts it. On the PC, the command that removes a
direct route of your own shows under the switch, to copy or to run with its
play button. Turning it off removes
only Scrawl's own route on port 4312 and keeps the board's; the phone's open
views reconnect, as they do when it turns on. Turning it on uses the bundled
Scrawl protocol (lavish-axi v0.1.79-codegoblins.16 or a compatible newer build),
discovers the configured local port and state directory, and verifies the actual
installation.

Setup restarts a non-private Scrawl server with its supported `stop` command,
preserving saved review sessions and queued feedback. Open review pages
reconnect; active CLI polls may need to retry. It then serves Scrawl through
its own owner-authenticated HTTPS origin on port **4312**. Tailnet access rules
must allow that port too. Other services on that port are left unchanged.
Review links on the phone are validated and redirected there, keeping the
session, query and fragment. Local board links stay local. Other websites
are never proxied.

Existing numeric loopback and this PC's discovered Tailscale-IP review links
are accepted at the configured Scrawl port too. A previous custom HTTPS link
needs the review reopened on the PC to refresh its saved address. Setup refuses
an existing Serve route (including raw TCP forwarding) that points directly at
Scrawl, because it would bypass the owner gate. Remove that route in Tailscale
first; Code Goblins never removes another service's route for you.

New CEO and goblin terminals and Code Goblins' own Scrawl calls start Scrawl
on loopback. No global environment settings are changed. **One-time upgrade
step:** restart or resume CEO and goblin terminal sessions created before this
update through Code Goblins' existing controls when their work is safe. Their
work and saved sessions remain; setup never restarts those terminals for you.
An older terminal keeps its old environment and can start Scrawl's automatic
tailnet listener after idle shutdown, a crash or an upgrade, even if it never
explicitly set a network address. A healthy current server does not prove those
future launches are private. Use `goblins review` from an external shell, or set
`$env:LAVISH_AXI_HOST = '127.0.0.1'` before directly running `lavish-axi` there.
If another process starts a network listener, remote Scrawl refuses requests
and its status asks for setup again.
The gate checks both bound and requested listeners, since Scrawl may retry a
temporarily unavailable address. A different installation or older server
without its identity is never adopted or stopped. Upgrade or resolve the
port conflict on the PC, then retry. An idle Scrawl server is safely started
again when an authorized owner opens a review.

Scrawl has a separate origin because review HTML must not gain the board's API
or terminal access. Its existing artifact sandbox headers and WebSockets are
preserved. Turning Tailscale off, and uninstall, revoke and remove both owned
routes.

A review whose session has ended opens from the phone as its last version, read-only and sandboxed, which the board reads from the Scrawl server on this PC.

## Staying connected

Turning Tailscale on also turns on Code Goblins' existing **Start at login**
setting. Tailscale's background proxy and the saved owner setting survive
restarts; the board and its sessions return after Windows sign-in. A board
that comes back at another local address, as one does when its usual address
is taken, moves this feature's own routes to it, Scrawl's with the board's,
once Tailscale answers, and looks again every 15 seconds until it does. The
PC must be awake, online, signed in, and connected to Tailscale. This does not change
power settings, Windows sign-in policy, router ports or the firewall, and cannot
wake a powered off PC. Closing the phone's browser or disconnecting the phone
leaves the CEO and workers running.

Turning the **Tailscale** switch off revokes remote requests immediately
and closes existing remote streams within one second. It detaches their views;
it never stops a terminal, worker or local board. Only this feature's exact
proxy is removed, and other Tailscale Serve routes stay untouched. Uninstall
performs the same cleanup before removing its ownership record. If cleanup
fails, the record remains and uninstall reports how to finish.

## Terminal commands

```powershell
goblins remote on
goblins remote status
goblins remote off
```

`on` requires this build's board to be running and prints the same phone link.
`status` verifies the owner, device name, board address and Serve route, and
reports whether the board and Start at login are running; while access is off
it says what this PC's Tailscale lacks and the command that mends it, as the
board's switch does. If the PC's Tailscale name or account changes, or a
board that moved could not take its route with it, turn remote access off and
on again on the PC. `off` revokes
access even when Tailscale is stopped, then reports any remaining proxy cleanup.
`on` and `off` are refused in a goblin's or a gate agent's terminal: only you,
or the CEO on your word, turn remote access on or off. `goblins doctor` reports it
in one `remote access:` line, off, ready or what it needs, without naming your
tailnet or account.

A board started before Tailscale was installed finds Tailscale where its
installer puts it. Without Tailscale, the switch says Not installed; with
Tailscale stopped, signed out or disconnected, it says which. The board and
Scrawl keep working on this PC either way.

## Security boundary

The board keeps its numeric loopback listener. Tailscale Serve provides HTTPS on
port 4311 inside the tailnet, and Code Goblins accepts only the exact saved
HTTPS host and the signed-in owner's identity supplied by that local proxy.
Other tailnet users, shared-node guests, tagged devices, missing identities and
public Funnel requests are refused. A Tailscale ACL still governs which of the
owner's devices may reach the PC. Under `/link/` the gate takes only a call
with the owner's identity and no browser's Origin or fetch metadata, and hands
it to the link, never to the board. The link pairs a machine with a one-use
link and then hears only calls signed with that machine's own key. To list the machines to pick from, the board
asks each of the owner's own machines in the tailnet, online and untagged, for
its web app manifest over HTTPS on port 4311, through that machine's own gate,
and reads only whether it names Code Goblins; it never proxies another machine's
board. With the App badge on, the supervisor also sends each new Command Center
item and the count to the browser's push service, encrypted so only the
subscribed app reads them, and to no other server. The board on a PC turns no
app's badge on, and turning remote access off forgets every app at once; as
everywhere, a program already running on the PC is inside this boundary.

The gate checks browser Origin before translating it to the local board and
retains the existing mutation and terminal WebSocket token checks. Forwarding
headers remain attached, so credential entry and other existing PC-only
actions remain PC-only. AFK mode turns on and off from the private board, and
a service grant card grants from it, as the owner decided on 2026-10-29
knowing those headers can be forged on the PC
([native board guide](native-board.md#afk-mode)). Take control of a goblin's
browser, on a step card or its Screen view, is taken from it too, since the
owner takes sign-in steps from his phone (CEO decision 1028736), and a take
from there is recorded for the CEO; typing a card's values and opening a
browser sign-in window stay on the PC. A terminal on another of his machines
on Home (#3208), the board's ssh to it, is opened, shown and ended from the
private board too, and listed, opened or shown to no other page reached
through a proxy; a process on the PC that forges the headers gains no more
than running ssh itself, which it already can. The local process trust
boundary is unchanged: this does not authenticate against a process already
running on the PC. Do not point a different reverse proxy or Funnel at the
board.

Tailscale's [Serve documentation](https://tailscale.com/docs/features/tailscale-serve)
describes the identity headers and loopback trust boundary; its
[CLI reference](https://tailscale.com/docs/reference/tailscale-cli/serve)
documents persistent `--bg` setup.
