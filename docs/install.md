# Installing Code Goblins

Starting with the first release after v0.5.4, `CodeGoblinsSetup.exe` installs the newest release, whichever release made the setup.
The one-line PowerShell install does the same, and you can rerun either at any time to update.
Setups already published with v0.4.0 through v0.5.4 still install their own release.
Delete any older `CodeGoblinsSetup.exe` you kept and download the setup again from the latest release.
For the common install choices and what they add, see [Install](../README.md#install).
Use the setup if you want a window, the one line if you live in a terminal.
macOS/Linux is one choice, coming soon: one line will install Code Goblins on either, the archive for your machine on Linux and the signed and notarized app on a Mac.
[#2366](https://github.com/fpresta0607/code-goblins/issues/2366) follows it.

## To use it

Download [`CodeGoblinsSetup.exe`](https://github.com/fpresta0607/code-goblins/releases/latest/download/CodeGoblinsSetup.exe) from the latest release and open it, or run this in any PowerShell window:

```powershell
irm https://github.com/fpresta0607/code-goblins/releases/latest/download/install.ps1 | iex
```

It needs no clone and no Go, and `goblins` works in the same window as soon as it finishes.

The setup first says what it will install, where, and what it changes, and starts when you press **Install** (or **Update**, where Code Goblins is already there).
The setup downloads the newest release's install script and runs it out of sight.
Its window and its log name the release that script installs, as in **Installing Code Goblins v0.5.20**.
The one-line install runs that script in your window.
Either way you see the same four steps, `[1/4] Download Code Goblins`, `[2/4] Check the download`, `[3/4] Install Code Goblins and its tools` and `[4/4] Open Code Goblins`, with a line under the third saying which tool it is installing and when it is setting up dictation, a `Note:` line for anything to know, and nothing else.
Every other detail goes to the install's log, `CodeGoblinsInstall.log` in your temp folder.
When something stops the install, it says in one sentence what happened and what to do, and names the log; the setup offers **Show details**, **Open the log** and **Try again**.
Closing the setup ends the install, and running it again finishes it.
The install asks nothing: the app's first-run page starts the CEO and records [your projects folder](#your-projects-folder).

The setup draws at your display's own scale, so its text is sharp at 100, 125, 150 or 200 percent.
Every page fits its window at each of those scales, with Cancel and Install at the bottom and nothing to scroll.

### Which home it installs

The install never stops to ask you to run anything first; it decides by what it finds.

| On your PC | What the install does |
| --- | --- |
| Nothing yet | Installs into `%LOCALAPPDATA%\CodeGoblins`. |
| An earlier install | Updates it in place and keeps your settings, policy and fleet. |
| The command line only | Updates it and adds the app, with the shortcuts described below. |
| `GOBLINS_HOME` naming another folder that holds a fleet, such as a clone an older build made the home | Keeps using that folder and says so in one line: the programs go into its `bin`, those at its root are brought up to date too, and in a clone the files git tracks are left as they are, while the clone gets the `.ceo-home` marker, which git ignores, that makes it the home in use. Moving it to the standard folder is [`goblins home move`](#where-your-data-lives), whenever you choose. |
| The board, the CEO or goblins running | Restarts only the board on the new build, on the address it served; no goblin's or the CEO's terminal is touched, and a build that does not start gives the board back to the one before. |
| An install that stopped part way | Finishes it: every step is safe to run again. |

The install never moves, deletes or rewrites a fleet's state, data or worktrees.

Either way the steps are the script's.
In order, it:

1. Stops before changing anything when git or gh is missing and winget, which installs them, is missing too; the fix is App Installer from the Microsoft Store.
2. Downloads `goblins.exe`, and the desktop window `goblins-window.exe` and the hook program `goblins-hook.exe` when the release lists them, from the release this `install.ps1` was published with, so the script and the programs are always one release's, and refuses each unless it matches the release's `SHA256SUMS`.
3. Sets up the CEO home it picked, as [the table above](#which-home-it-installs) says, normally `%LOCALAPPDATA%\CodeGoblins`: the CEO's contract, the default policy, the program as `bin\goblins.exe`, and the desktop window beside them as `goblins-window.exe` and the hook program as `goblins-hook.exe` where the release ships them, with the `state`, `data`, `worktrees`, `scratch` and `caches` folders beside `bin`.
   The skills Code Goblins ships go once into `~\.agents\skills`, which Codex and Pi read, with a junction to each from Claude Code's skills folder, and `state\harnesses.json` records where each harness keeps its configuration; nothing in a harness folder that Code Goblins did not put there is changed.
   `GOBLINS_HOME` and the home's `bin` on your PATH are set for your user.
   The CEO's hooks go into no settings file of yours: [the CEO's own session](contract/supervision-session.md#the-ceos-own-session), the one `goblins` starts in native terminal `ceo`, starts with them, so a Claude Code session you open yourself, in the desktop app or a terminal, runs none of them and never holds the fleet.
   Where an older build merged them into your `~/.claude/settings.json`, the install takes them out, backing the file up first and keeping your own hooks.
   The same write adds allow rules for the commands that only put an item in front of you in the Command Center (`goblins question`, `goblins run-request`, `goblins review`, `goblins present`, `goblins deliver` and `goblins auth request`), so Claude Code's auto mode approves them without its classifier unless `autoMode.classifyAllShell` is on ([Safety model](../README.md#safety-model) says why these and no others); `settings.json.ceo-install.rules` beside the file records which ones it added, for the uninstall.
   Windows then starts Code Goblins at login, in the tray, which brings back what a restart ended, unless Start at login was turned off: the setup's box, `-NoStartAtLogin` given to `install.ps1` run as a file, or `goblins install --start-at-login off`; `-StartAtLogin` and `--start-at-login on` turn it back on.
   The home keeps the choice in `state\start-at-login`, so an update keeps it, and the board's switch and the tray's item change the same setting.
   The same `goblins install` then sets up the [crawler connector](crawler.md) every goblin carries, as [`goblins crawler setup`](commands/crawler/setup.md) does: it writes the build's connector into the home's `caches\crawler` and installs the packages its lockfile pins with `npm ci`, which needs Node.js, leaving one the build already installed as it is.
   A failure never fails the install and leaves goblins without `goblin-crawl` and nothing else: a note says so, `goblins doctor` says how to set it up, and on a machine without Node.js the closing note names `crawler`.
4. Installs each missing tool the fleet drives: git and gh with winget, for you alone, so neither asks for administrator rights, Claude Code with its own installer, no-mistakes from the release the install script came with, and Codex, pi and the axi tools with npm, which needs Node.js.
   Each npm package is installed at the exact version `install.ps1` pins, so a new release upstream reaches an install only once it is pinned there.
   chrome-devtools-axi and lavish-axi come from a release file of the Code Goblins fork of each, which the install downloads and hands to npm only when it matches the SHA-256 `install.ps1` pins beside it.
   A build of either that is already there is kept only when it is that release's build or a later one of the fork's, the builds `goblins doctor` passes; the upstream package, an older build and one that reports no version or does not run are replaced with the release, and a replacement adds nothing to the install's record, so the uninstall can remove the command only when an earlier install fetched it.
   A gh-axi that is already there is kept only when it is the release `install.ps1` pins or a later one, the floor `goblins doctor` passes, since an older gh-axi fails a `--body-file` over about 32 KB on Windows; an older release and one that reports no version or does not run are replaced with the pinned release the same way.
   npm replaces only the copy in its own folder, so a copy in a folder ahead of it on PATH goes on answering: the install then names that folder in its log and lists the tool among those it could not install.
   no-mistakes is the gate every goblin's work passes, so every machine runs the one build `install.ps1` pins: a commit of the fork whose `axi run` takes a gate's intent from a file and the launch selection every gate gives it ([What v6 needs](pipeline.md#what-v6-needs)).
   Each release builds that commit with `tools\build-no-mistakes.ps1`, signs it as it signs its own programs, and publishes it as `no-mistakes.exe`, with the licences of what it compiles in as `no-mistakes-NOTICES`, so the install downloads no unsigned program for it, and never asks GitHub's API, whose limit for anonymous callers failed installs on shared machines.
   It installs no-mistakes only when the program matches the release's `SHA256SUMS` and, for a signed release, carries its publisher's signature, puts it in `%LOCALAPPDATA%\no-mistakes`, where no-mistakes' own installer puts it, adds that folder to your PATH, starts the no-mistakes daemon, and checks that its `axi run` has `--intent-file` and `--launch-assertion`.
   `install.cmd -Dev`, in a clone, which has no release, builds the pinned commit with `tools\build-no-mistakes.ps1` instead.
   A download that fails is tried twice more, a few seconds apart; if all three attempts fail, the install says why, goes on with the rest, and names no-mistakes among the installs that did not complete.
   Claude Code is the native build, `claude.exe`, because a native terminal starts it with no shell; a `claude` that is only a script, such as npm's `claude.cmd`, counts as missing, and the install adds `~\.local\bin`, where the native build lives, to your PATH.
   When npm's copy still comes first on your PATH, the closing note names claude, and the log has the command that removes it, `npm.cmd uninstall -g @anthropic-ai/claude-code`.
   Neither Herdr nor Kimi is installed or checked: every goblin and the CEO run in native terminals, and the fleet runs no Kimi for now.
5. Installs the skills of gh-axi, chrome-devtools-axi and no-mistakes at user scope, for Claude Code, Codex and pi, through the version of the skills CLI `install.ps1` pins.
   A skill whose install fails is tried once more; one that fails again is named in the closing note, and the rest of the install goes on.
6. Installs pi's native lifecycle hooks, its extension, when pi is installed.
   The fleet's Claude Code and Codex sessions carry theirs in their own launches, so the install writes none into the settings every Claude Code or Codex session on the machine loads.
7. Sets up dictation, saying "Setting up dictation": the home's own build, with `goblins dictation setup`, downloads the speech engine and model it pins in `config\voice.json`, 483 MB, keeps each only when it matches its pinned SHA-256 and no program in it links a networking library, and puts them in the home's `caches\voice`, where the board's dictation looks, so the first dictation works at once.
   The model is Parakeet TDT 0.6B v2 by NVIDIA ([nvidia/parakeet-tdt-0.6b-v2](https://huggingface.co/nvidia/parakeet-tdt-0.6b-v2)), licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/), converted to ONNX and quantized to int8 by the [sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx) project, whose release the install downloads unchanged.
   One already there is not downloaded again, and one an earlier build pinned is removed once the new one is in place, so a machine never keeps two models.
   It needs none of the tools, so it runs out of sight from the start of step 4, beside them, and the install waits for it once they are in: on a GitHub runner it took 76 s of a fresh install's 298.
   A failure never fails the install: it notes that dictation finishes setting itself up the first time you dictate, and the log says why.
8. Adds matching **Code Goblins** shortcuts to your Start menu and your desktop.
   The desktop shortcut follows Windows' desktop folder, including OneDrive redirection.
   Every install recreates either shortcut if it was removed.
   If either shortcut cannot be created, the install continues, records a `WARN` with the reason in its log, and names the failed shortcut in its closing note.
   Where this install put the desktop window in the home, both shortcuts start `goblins-window.exe` alone with no terminal.
   [The desktop window](native-board.md#the-desktop-window) describes how it finds its board.
   Where the home only kept a window it already held, as an install from a release that ships none leaves it, both shortcuts run `goblins --window`, with the console minimized: a window from before this may not open the app when started alone.
   In a home with no window, both shortcuts run `goblins`, the quick start, in a window of its own.
9. Runs `goblins doctor` into the log, names any tool it could not install in one line, and opens the app; a home with no app runs the [quick start](#the-quick-start) in a window of its own.
   The desktop shell opens the window, as a double-click does, so Explorer remains its parent and the board can prove that AFK mode and **Update** are yours.
   If the window is not a Windows program or the desktop shell cannot open it, the install logs why and tries starting it directly; if it cannot open, the existing note points you to Code Goblins in the Start menu.

Rerun it to update: it brings the home's contract, skills and program up to date, and keeps your projects folder and any policy you tuned.
A running program cannot be replaced, only renamed, so the previous build moves aside and the new one takes its name; a supervisor that runs is then restarted on the new build, as `goblins update` restarts it.
A desktop window in the tray moves onto the new one by itself, and one you have open stays as it is until you close it.

An install that delivers its desktop window into the home takes the place of a copy that was installed on its own, in `%LOCALAPPDATA%\CodeGoblinsWindow` with **Code Goblins Window** in the Start menu.
That entry is removed only after this install saves its Code Goblins Start-menu shortcut, since Code Goblins opens the window now.
Start at login starts this home where it started that copy.
The copy itself, the program and the picture of its notifications, is removed once no window runs from it: one that is open is named and left, and the next install removes it.
Anything else in that folder is left where it is, and so is the window's WebView2 profile, `%APPDATA%\goblins-window.exe`, which both copies use, so the board keeps its layout.
An install that only retains the home's existing window keeps the standalone program, picture, folder and Start-menu entry unchanged.
When it adopts the standalone copy's existing Start at login entry, that entry runs the home's `goblins --window --background`.

### What it leaves in your temp folder

The install keeps one file in your temp folder, its log, `CodeGoblinsInstall.log`, which its last line names.
Everything else it makes there it removes: the release it downloads, the no-mistakes download, each installer it saves to a file, and the folder the setup downloads the install script to.
A virus scanner can still be reading a file it just saw, and Windows keeps a program for a moment after it ran, so a removal that fails at first is tried again as the install ends, for up to ten seconds.
A folder that is still held then never fails the install.
One `Note:` line names it, and it is safe to delete.
The setup says the same of its own folder in the log.
The setup's window keeps one more folder there, `CodeGoblinsSetup`, the profile its WebView2 needs.
It stays until the temp folder is cleared, and it is safe to delete once the setup has closed.

## The quick start

`goblins` with no command is the quick start, from any folder, and it waits on you one step at a time: each shows its default marked, Enter continues, the arrows choose and Esc goes back.
A step you have answered takes its screen with it and leaves one line, a tick, the step's name and its answer, so the window holds what is done and the one step that waits, never the screens before it.
Going back to the choice of agent takes the lines after it with it.
The tick and each agent's mark are drawn in Unicode where the console says it can, as Windows Terminal does, and in marks every console font has elsewhere.

1. It finds the supervisor, or starts it in the background, and prints the board's link; it never opens the board on its own.
   Its first line says which: `Supervisor already running`, or `Supervisor started`.
2. When no CEO runs, it asks Claude Code, Codex and pi, each with its own read-only status command, whether it is installed and signed in, and shows them as one row of tabs, each with the agent's own mark, moved with Left and Right.
   Under the row is the marked agent's state: Ready, Not installed, Sign-in needed, or Sign-in could not be verified.
   Claude Code's tab is marked as recommended, for the best experience, and Codex's and pi's notes say what a CEO in them gets: woken by a typed line, with no digest or guards.
3. When the agent you choose is missing, Enter installs it the way the install script does: Claude Code's native build from <https://claude.ai/install.ps1>, Codex and pi with `npm install -g`, which needs Node.js.
   When npm's `claude.cmd` comes before Claude Code's native build on PATH, which a native terminal cannot start, it shows the uninstall command to run instead, on a line of its own, and Enter checks again once you have run it.
4. When nobody is signed in, Enter opens the agent's own sign-in in the same window (`claude auth login`, `codex login`, or pi itself, where `/login` signs in and `/model` picks the provider), and the quick start checks again when it ends.
   You sign in there yourself; nothing is typed for you.
   An installer and a sign-in run on the console's other screen, under a line that says what is running, so what they print leaves with them; one that fails keeps that screen until you have read why.
5. It remembers the agent and starts the CEO in the CEO home, in a native terminal of its own, and says so in one line: `CEO started as Claude Code in` the home, or `CEO already running` and where.
   In a native terminal it answers the CEO's startup dialogs whose answers are known and safe, as a goblin's spawn does: Claude Code's trust in the home, Codex's directory or folder trust and update prompt, and Codex's hook review without trusting the hooks, which stay your decision.
   Codex's optional Daybreak security setup offer is no startup dialog: it is drawn above the composer, and the first wake or board message typed into the CEO dismisses a live one with Escape and never chooses it, so account security setup stays your decision.
   It reads a dialog's focus by the mark the agent draws, Claude Code's `❯` or the plain `>` it draws in a console that does not announce Unicode.
   It types nothing at a screen it does not know, such as Claude Code's own first-run questions.
   For a dialog it has not answered, in Herdr or after those questions, it says what to choose: Yes at Claude Code's trust dialog, whose first choice, No, exits, and Continue without trusting at Codex's hook review.
6. It ends on one screen with the home and the board's link, which Ctrl+click opens: **Open the CEO terminal**, which Enter takes, or **Open the board**, which B takes, in the desktop window where `goblins-window.exe` sits beside `goblins` and in the browser otherwise.
   Esc there leaves both running and exits.

A CEO that ran in a native terminal and was closed comes back in it on its conversation, and the line reads `CEO back as Claude Code on its conversation`, its id and the terminal; the README's [Everyday commands](../README.md#everyday-commands) say when it starts a new conversation instead.
Later runs skip what is already set up: with the remembered agent ready they go straight to the last screen, and with a CEO running they start nothing.
`goblins setup` shows the choice of agent again, and `goblins --harness codex|claude|pi` names it instead of asking.
`goblins resume` restarts a running CEO in its native terminal on its conversation, for a screen that froze, and with none running there does what `goblins` does; then, as after a reboot, it brings back every goblin whose terminal ended, except one paused or stopped on purpose or whose latest report is `done` with a pull request, or with the issue it closed or the report it kept in place of one, and that took no prompt since, which waits on its merge or on nothing, and lists which came back and which need a hand.
A screen nobody can answer, as in a script or the install's own CI run, accepts nothing and says to run `goblins` in a terminal.

A no-mistakes that cannot gate as the pinned build does is replaced with it the same way: one older than the build `install.ps1` pins, and one whose `axi run` has no `--intent-file` or no `--launch-assertion`, as no upstream release has.
A later build of the same fork is kept.
The install downloads and verifies the pinned build first, then stops the no-mistakes daemon, replaces the program and starts the daemon again.
no-mistakes refuses to stop its daemon while a gate runs; the install then leaves the older no-mistakes as it is and says to rerun it once no gate runs.
The install only ever replaces the no-mistakes in `%LOCALAPPDATA%\no-mistakes`: one that comes first on PATH from anywhere else and cannot gate is left alone, and the install names its path and why, and says to remove it or put `%LOCALAPPDATA%\no-mistakes` before it.
So when a Code Goblins release moves the pin forward, rerunning the install is how a machine moves to the no-mistakes it names.

## Updating

The board looks for a newer release when it starts and every six hours, and brings one to you as its own item in the Command Center, **Update Code Goblins**: the version you run and the new one, what is new, what the update checks, and one **Update** button.
The Command Center is its one signal: no banner points to it.
It reads the newest release from GitHub's `/releases/latest`, which never names a pre-release or a draft, so neither is ever offered.
**Update** runs `goblins update` for that release out of sight, and the card shows each of the steps below as it goes, then how it ended in one sentence.
The board is away for under a minute and reloads on the new version.
An update that did not install offers one **Try again**, which starts the next update at once, and that update puts right whatever the last one left: the card never asks you to paste or run anything.
Only you press it, from a board of your own; `"check_for_updates": false` in the home's `config\fleet.json` turns the look off.
[Update Code Goblins](native-board.md#update-code-goblins) says all it does.

`goblins update`, run in a terminal of your own, does the same: it updates the home to the newest published release without touching your goblins or the CEO.
It runs only as the home's own `goblins`, and it says four steps as it goes:

1. `[1/4] Download Code Goblins <version>`: it reads the newest release from GitHub's `/releases/latest`, refuses a pre-release or a draft, and downloads its `goblins.exe`, its desktop window `goblins-window.exe` and its hook program `goblins-hook.exe` where the release ships them, its `SHA256SUMS` and its `install.ps1` into the home's `state\update`.
2. `[2/4] Check the download`: it keeps a program only when it matches the release's `SHA256SUMS`, and, for a release whose `install.ps1` names a publisher, only when Windows reports it validly signed by that publisher, the same checks the one-line install makes.
   It names each program's SHA-256, and says when the release is unsigned, which every release is until Code Goblins has a signing identity.
   A program that fails a check is never run, and nothing in the home changes.
3. `[3/4] Install Code Goblins <version>`: the downloaded build installs itself with its own [`update`](../README.md#core-commands), which swaps `goblins.exe` where the home keeps it, in `bin` or, in a home a build before `bin` set up, at its root, restarts only the board on the address it served, and puts the previous build back when the new one does not serve.
   It first waits up to 15 seconds for a goblin's start, pause, resume or clean-up in flight, and refuses a new one while it installs, with one sentence.
   It holds the supervisor's lock from the supervisor it stopped to the one it starts, so opening Code Goblins meanwhile waits for the board instead of starting a second supervisor.
   It is bounded: past a minute with the board away it is stopped where it is and the previous build put back, and past a minute before it changed anything it is stopped with nothing changed.
   The desktop window follows beside `goblins.exe`, and a window in the tray moves onto it by itself, while one you have open stays as it is until you close it.
4. `[4/4] Bring the home up to date`: the new build's `install` brings the home's contract, skills and hooks up to date, where this machine's install names this home; the board, already on the new build, is not restarted again.

A new build that pins a different speech model than the one the home holds downloads it as its board starts, and removes the earlier one once the new one is in place; one that pins the same model keeps it.

It ends on one line, a plain sentence: `Updated:`, `Rolled back:` when the new build was not installed and the previous one serves again, or `Failed:` when nothing was changed or the board did not come back.
The lines above it say why, and how long each step took.
Whatever an update left unfinished, the next one puts right first, and opening Code Goblins again starts the board when an update left it down, so there is nothing to paste.
To recover by hand, when nothing else can, run the copy the update kept, with the home and its state named: set `GOBLINS_HOME` to the home and `GOBLINS_STATE_OVERRIDE` to its `state` folder, then run `state\update\candidate.exe update --recover` from any folder.
When the new build serves but its install cannot refresh the home, or the machine's installed home cannot be read, it keeps that build, ends on `Updated:` saying what remains to do, and exits 6; run `goblins install` to finish.
Updating another home deliberately skips that refresh and exits 0.
The download is removed afterwards.
`goblins update --check` says how your build stands against the newest release and what is new in it, and changes nothing.
A build that already runs the newest release, or one newer than it, such as a pre-release, is told so, and neither command changes anything until a newer release is published.
A build made from a clone has no release version, so it says to run `git pull` and then `.\install.cmd -Dev` in the clone instead.
The update is yours alone: it refuses to run under the CEO, in a goblin's or a gate's terminal, under an agent harness, and where its parents cannot be followed to the desktop, as in Git Bash; run it in PowerShell or cmd.
Rerunning the install still updates the tools it pins, such as no-mistakes, which an update leaves as they are.

### Updating from a release before the rename

Code Goblins v0.5.18 and earlier named its command differently and began its settings with another prefix.
Its **Update** item, and the one-line install or `CodeGoblinsSetup.exe` run over such a home, update it to `goblins` with nothing to do by hand.
Each release ships copies of `goblins.exe` and `goblins-hook.exe` under the names those releases download, the same build, listed in `SHA256SUMS` and signed like the rest.
Within the update's own window, the new build moves the home to goblins' names, as [`goblins cutover`](commands/cutover.md) does, and keeps everything its undo needs in `state\backups\cutover-<time>`: your settings, projects, credentials, skills, hooks, scheduled job and the goblins' work stay as they were, under the new names.
An update that does not serve puts the move back with the previous build.
The board then says once what changed, which terminals restart under the new names, and the way back.
A goblin's terminal and the CEO's that started before the update hold the old settings, so each restarts on its own conversation, harness, model and effort, but only once it is idle with nothing typed on its prompt line, and never on the board's first look, so the notice comes first.
A terminal you opened yourself before the update needs opening again.
The copies under the old names are removed once no terminal from before the update runs and nothing runs them.
The GitHub labels of the goblins' tickets take the new names once the updated board starts, as part of the same undo.
The way back is the command the board and the update name, `goblins cutover --undo '<folder>'`, run with the fleet paused.

A home outside `%LOCALAPPDATA%\CodeGoblins`, which such a release names by its own home setting, updates the same way, with nothing set by hand.
The new build proves the running board that home's own by the home and state settings the board was started with, under the old names or goblins', and still stops only that home's board.
The move then names the home by `GOBLINS_HOME` at user scope and removes the old setting, as it does every setting of yours; where both names were set, `GOBLINS_HOME` takes the old setting's value.
The board starts again from the same home, and Start at login stays as it was.
The release's own last step still reads its own home setting, which the move has just renamed, so it notes that this machine's install names `%LOCALAPPDATA%\CodeGoblins`, not this home, and leaves the contract, skills and hooks as the move wrote them.
Run `goblins install` once in a new terminal afterwards to bring them up to date; it also sets Start at login to this home's window where the entry named a window that is gone, such as one left by a home that moved.

### What an update keeps

An update replaces the programs and brings the home's contract, skills and hooks up to date, and keeps everything else as it was, apart from the move of a home from a release before the rename, [above](#updating-from-a-release-before-the-rename):

- Your home, `%LOCALAPPDATA%\CodeGoblins` or the folder `GOBLINS_HOME` names, with its state, data and worktrees, which it never moves, deletes or rewrites.
- Your settings: the policy files in the home's `config` folder stay as you tuned them, and Start at login stays as you set it.
  The one exception is a setting this build no longer reads, such as `max_live_goblins` in `config\fleet.json`, which it takes out and says so.
- Your projects folder, `GOBLINS_PROJECTS_ROOT`.
- The dictation model, unless the new build pins a different one, which then replaces it.
- Your running goblins and the CEO: only the board restarts, and no goblin's or the CEO's terminal is touched.

A build whose board does not start is rolled back: the previous build is put back and serves the board again, and the update ends on `Rolled back:`.

## On a fresh PC

A release says at the top of its notes whether its programs are code-signed, and by whom.
Every release from v0.5.2 on is signed by SIQstack LLC, through Azure Artifact Signing, with a timestamp; v0.4.0 to v0.5.1 are not.
A release that publishes no-mistakes signs it the same way.
A signed release signs its `install.ps1` too, with the same certificate.
The one-line install runs the script as text, where the signature is a block of comment lines at its end and changes nothing the script does.
An unsigned release says so, lists the SHA-256 of each file, and its `install.ps1` names no publisher and checks the sums alone.
A signed release's `install.ps1` names its publisher, and refuses a download that publisher did not sign.
Windows knows an unsigned program only as an unknown program from an unknown publisher.
Each program's file properties (right-click, Properties, Details) name the product Code Goblins and its version, and none asks for administrator rights.
The setup's say its product version is "the newest release", since it carries nothing of the release that built it.

- **The one-line install** runs nothing unless the downloaded `goblins.exe` matches the release's `SHA256SUMS`.
  Windows PowerShell does not mark that download as coming from the internet, so SmartScreen does not prompt.
- **`CodeGoblinsSetup.exe`** is saved with a browser, which marks it.
  A signed setup names SIQstack LLC as its publisher, but Windows still judges a program few people have run yet by its reputation, which builds over weeks of downloads: until then the browser can say it "isn't commonly downloaded", and SmartScreen can stop it once with "Windows protected your PC", as it does an unsigned one with an Unknown publisher.
  So a release whose setup has the last release's code publishes the last release's signed setup again, and every download adds to the reputation of one file rather than starting a new one.
  The setup links only a few small packages of this repository, and a test fails when it links another, since each package it links is a way its file changes.
  It builds with the Go release that `go.mod`'s `go` line names, always a full release such as `go 1.26.5`, while every other program builds with the newest Go release and its security fixes.
  Bumping that line is the one way the setup moves to a new Go release, and it makes a new setup file once.
  Check it first: `(Get-FileHash .\CodeGoblinsSetup.exe -Algorithm SHA256).Hash` must equal the first field of the `CodeGoblinsSetup.exe` line in the `SHA256SUMS` of the release you downloaded the setup from, in any letter case.
  Then **More info**, **Run anyway** runs it.
  The install script checks the programs it installs against the newest release's `SHA256SUMS`.
- **A `goblins.exe` saved from a browser** is marked, and SmartScreen stops it with "Windows protected your PC" and an Unknown publisher.
  Check it first: `(Get-FileHash .\goblins.exe -Algorithm SHA256).Hash` must equal the first field of the release's `SHA256SUMS` line for `goblins.exe`, in any letter case.
  Then **More info**, **Run anyway** runs it.
- **Smart App Control**, where it is on (Windows Security, App & browser control), blocks unsigned programs that Microsoft does not already know, with no way to run them; a signed release is the fix.
- **Microsoft Defender** can send a new build to Microsoft for cloud analysis, which is on by default, and a machine-learning false positive then quarantines it hours after it installed cleanly; `Trojan:Script/Wacatac.C!ml` is the one seen so far.
  Do not add an exclusion or turn protection off.
  Check the file's SHA256 as above, report it to Microsoft as a false positive at <https://www.microsoft.com/wdsi/filesubmission>, and rerun the install once Microsoft clears it or a newer release is out.

## To work on it

```powershell
git clone https://github.com/fpresta0607/code-goblins.git
cd code-goblins
.\install.cmd -Dev
```

It needs Go and Node.js: `winget install -e --id GoLang.Go` and `winget install -e --id OpenJS.NodeJS.LTS`.
A source build runs `npm ci` and `npm run build` in `frontend` before `go build`, because `goblins.exe` embeds the board they build, and `-Dev` does both for you.
`install.cmd` runs `install.ps1` with PowerShell's execution policy bypassed, so it works whatever execution policy is set locally.
An execution policy set by Group Policy still applies, and can refuse it.
Type it in full: in PowerShell, `.\install -Dev` runs `install.ps1` itself, which the default execution policy refuses.

`-Dev` does everything the one-line install does, with the clone in place of the download:

- It builds the board in the clone, then `goblins.exe`, the hook program `goblins-hook.exe` and the desktop window, `goblins-window.exe`, into a temporary folder of its own, runs that build's `goblins install`, which picks the home as the one-line install does, and removes the folder.
  Its steps are `[1/3] Build Code Goblins from this clone`, then installing and opening as the one-line install's.
  The clone keeps only what git ignores: the board, which `goblins.exe` embeds from there, and the frontend's `node_modules`.
  A copy in the home still running, such as a supervisor, a terminal's host or an open window, cannot be overwritten, so it moves aside to a `goblins.exe.<id>.old`, `goblins-hook.exe.<id>.old` or `goblins-window.exe.<id>.old` of its own and is removed once nothing runs it, on this run or a later one.
- It says that the three programs are unsigned: they were built on this PC, and Windows runs a program built here without asking.
  A copy taken to another PC is unsigned there too, and [On a fresh PC](#on-a-fresh-pc) says what Windows shows for one.
- The home's `bin` goes on your PATH; open a new terminal to use it, since `install.cmd` runs in a PowerShell of its own.
  While `GOBLINS_HOME` names another folder that holds a fleet's state, such as a clone an older build made its home, it keeps that home, as [the table above](#which-home-it-installs) says; `goblins home move` brings that fleet into the per-user home whenever you choose.
- It installs this repository's skills the same way, once in `~\.agents\skills` with a junction from Claude Code's skills folder; [load-map.md](load-map.md) shows where each harness looks for skills.

Rerun it after you pull, to rebuild.

## Where your data lives

The [data overview](../README.md#your-data) describes where the fleet keeps its files for release and source builds.
[The CEO home](contract/home.md#the-ceo-home) describes each folder and the janitor's cleanup rules.
The board and `goblins runtime` show what it holds.
It all stays on your machine: Code Goblins needs no backup repository, account or service for it.
Backing the home up, for example its `data` folder to a private git repository, is only your own choice.
`goblins uninstall`, or Uninstall on Code Goblins in Windows' Installed apps, which both installs add it to, removes everything Code Goblins made and leaves your PC as the install found it.
It shows its whole plan first, and `goblins uninstall --dry-run` prints every item of it and changes nothing.
It keeps the goblins' work that has not landed and your fleet data, the home's `data` and `config`, in `Code Goblins kept` in your user folder, unless you choose to remove them too.
It leaves the tools the install fetched, which the install records in the home's `state\fetched.json`, unless you choose to remove them too.
[Uninstall](../README.md#uninstall) says exactly what it removes, keeps and leaves.

## Your projects folder

The app's first-run page offers the folder that holds your checkouts, wherever you keep them; the install itself asks nothing.
It is recorded on your machine as `GOBLINS_PROJECTS_ROOT`, beside `GOBLINS_HOME`, and never in this repository, so every adopter's layout stays their own.
With it set, `--project` takes a bare name as well as a path: `--project my-project` is `<dir>\my-project`, matched without regard to case, and the fleet works in that one checkout instead of cloning a second copy.
It is optional: without it every command still takes a path, and `goblins doctor` tells you it is unset.
To record or change it from a terminal, run `goblins install --projects-root <dir>`; a rerun of either install keeps the folder already recorded.
