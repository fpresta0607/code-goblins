## Helper goblins

A goblin may ask the supervisor for one helper goblin of its own, as the Supreme Overlord answered on 2026-09-28: "Allow it through the supervisor, with memory caps".
It writes the helper's brief to a file and runs `goblins helper start <its-id> --brief <file> --title "<short title>"` from its own terminal; the request rides the supervisor's pipe, and only a process inside that goblin's terminal can ask in its name.
The supervisor alone starts helpers, through `goblins spawn <id>-h<n> --parent <id>`, and only within the caps: one helper per goblin at a time, a paused helper included; no helpers of helpers; a parent that is live, native, at work and on a branch; and the memory, commit and disk marks every Start holds (free memory and commit less the helper's start cost at or above the memory floor).
A helper also waits, as everything the supervisor starts by itself does, while memory and commit, less the about 1 GB its session takes, are short of the floor the machine's heavy line keeps for its next test run: the refusal names what is free and that floor and says to ask again in ten minutes, and a line that cannot be read holds no helper and is said on the board.
A refusal says why and when to ask again, and one goblin starts at a time, so a helper waits behind the board's Start or a Resume, and they wait behind it.
The board's Start and Resume are one click: one clicked while another goblin starts or resumes, or while memory or disk is short, waits its turn on the supervisor rather than being refused, and one that fails reaches you as `start failed:` or `resume failed:`.
A message the Overlord types to a paused, resuming or starting goblin is queued and delivered once, and one its goblin cannot take within ten minutes reaches you as `message not delivered:` with his words, yours to relay.
A start that meets a `goblins spawn` you run by hand, which holds the home's spawn lock until its terminal runs, waits for its turn, and one that gives up after waiting 10 minutes tries once more as soon as the lock frees, as Start, Resume and the scheduler's own starts and resumes do.
The helper is a local-only ship task named `<parent>-h<n>`, a number no earlier helper of that parent had, in a worktree of its own on `<parent-branch>-h<n>`, cut from the parent's last commit.
Its brief is kept at `data/<helper>/brief.md`, and its own task determines its routing independently of the parent's harness, model and effort.
Explicit engine settings in the helper's brief override routing, while a mode other than local-only is refused before the start is recorded.
Its project comes from its parent; its Authentication choices follow the [helper credential limits](authentication-credentials.md#credentials-by-need).
Its spawn checks the helper contract instead of brief readiness: a nonempty brief without generated TASK, ACCEPTANCE or CONSTRAINTS placeholders whose Authentication section has one explicit `credentials:` and one explicit `mcp:` line, with no Acceptance criteria, Constraints, Delivery mode or `ready: true` required and no `goblins brief ready` to run.
It reports to its parent, not to you: its `goblins notify <helper> --done`, which needs no pull request, its `--blocked` and its `--failed` are typed into the parent's terminal, and wake you only when that terminal cannot take them.
You are told once when each helper starts or fails to start, and `goblins fleet-view` names each helper's parent.
The parent answers its helper with `goblins send <helper> "<answer>"`, reports `goblins notify <parent> --waiting-on <helper> "<why>"` while it only waits, which makes the helper's progress count as its own, and once the helper reports done runs `goblins helper merge <parent>`: a merge commit of the helper's branch in the parent's own worktree, then the helper retired through Stop.
A conflict is left for the parent to resolve and commit, and asked again the command only retires the helper; a parent that opens a pull request stays the one who opens it.
A helper its parent no longer needs is stopped with `goblins kill <helper> --reason "<why>"`, which keeps its unmerged work.

## Goblin names

Every goblin gets a fun first name and title, such as Jerry - Code Designer, from a list in the binary, as soon as its task is queued.
The supervisor names each queued task the board shows and keeps the pair in `state/.goblin-names-queued.json`, and `goblins spawn` gives the task that same pair, so its name is the same in Tasks and In progress.
A task spawned without being queued first gets its pair at spawn.
The name is one no live goblin or queued task holds and none of the last 300 spawns used, from a pool of 452, so recent History never shows one name on two tasks.
Give the title yourself when you know the task best: a `goblin title: <title>` line in the brief's Delivery section, one to three words and at most 20 characters, such as `goblin title: Estimate Elf`, is the goblin's title as written, and `goblins brief ready` refuses one past that rule.
A queued task keeps its name when its brief gives a title later, and its card takes that title.
Without the line, the title names the subject of the work in the task's own words with a fun role, such as Estimate Elf for a cost estimate fix, Corpus Curator for reloading legal corpora or Voice Whisperer for long dictation.
The subject is the word the task's title leans on most, the last word of a phrase counting most, so "cost estimate" is about an estimate; a label before a colon, words in brackets and the id count less, the project the id names never counts, and the brief's Task section is read only when the title and id give no word.
The role's old name from before the rename to CEO reads as CEO, so a title fitted to a task written before the rename never says the old name.
A subject word another live or queued goblin's title already names is passed over while the task names another, so two goblins on different work read apart on the board.
A task that gives no word a title can use gets a generic title, such as Code Designer.
A helper goblin, `<parent>-h<n>`, is named after its parent with its number as the board numbers a goblin's baby goblins, Jerry Jr. for h1, then Jerry II and on, so a parent's builder reads as one goblin round after round (the Overlord, 2026-11-26: "Why do goblins names keep changing?"; #2959).
Its title is the one its brief gives, or else the first its work's subject takes, whatever other goblins hold, so a parent's helpers of one role keep one title.
A helper takes nothing from the pool and adds nothing to the last 300; one whose id is not `<parent>-h<n>`, or whose parent has no name, is named as any other goblin.
`goblins spawn` prints the pair on a `goblin:` line, the task's record keeps it, and the supervisor gives one to any live goblin that has none, the pair it was queued with where it has one.
The board, the merge train and the orchestration canvas show the name, title and harness icon in place of the task id, a queued task's card included, and the task sits in the panel and the hover tooltip.
`goblins fleet-view` names each goblin as `Name - Title (id)`, and the wake queue and a merge train's pull request as `Name (id)`.
`goblins fleet-view --name <name>` finds the task the board calls by a name.
Call goblins by name when you tell the Supreme Overlord about them.
The id stays the handle every `goblins` command takes.

## Naming a project

Every command that takes a project takes a path or a bare name.
A path wins and is used exactly as written: anything with a separator, a drive, or a dot segment is a path, so `.\acme-api` is a directory and `acme-api` is a name.
A bare name is looked up among the folders of the projects root, the one machine setting `goblins install --projects-root <dir>` records.
The first rule with a match decides: the name as written, then the name ignoring case, then the name as the leading words of a folder, so `northwind` finds `Northwind-AI` and `acme` finds `Acme.com`.
The last rule stops at a word boundary (`-`, `_`, `.`, or a space), so `tail` names nothing even with `Tailspin` beside it.
A whole-name match beats a longer sibling: `tailspin` is `Tailspin`, never `Tailspin-staging`.

- The matched folder must hold a `.git`; one that does not is refused.
- A name that matches more than one folder is refused with the folders it matched.
- A name that matches nothing is refused with the projects root and the checkouts it holds.
- With no projects root recorded, a bare name is refused with the `goblins install --projects-root <dir>` that fixes it; a path keeps working.

There is no registry and no mapping file: the folder is the project, and its name is the credential scope on every machine.
`goblins auth store`, `goblins auth list` and `goblins auth copy` name a scope rather than a checkout, so they resolve a bare name the same way when it is one of your checkouts and otherwise keep it as the scope you typed, which is how a scope with no checkout on this machine is still addressed; the `stored <scope>/<NAME>` line always prints the scope that was written.
A folder that matches the name but holds no `.git` is not one of your checkouts, so the store commands keep the name as typed there as well, while every command that needs a checkout still refuses it.
An ambiguous name is refused there too, and so is a projects root that is recorded but cannot be read: whether the name is a checkout is then unknowable, and writing a credential into a guessed scope is the silent failure this refusal exists to prevent.
To reach a scope whose name would now resolve to a checkout, such as one stored under `northwind` before this, write it as a path: `--from projects/northwind`.

## Switching a running goblin

`goblins switch` is how a goblin changes harness, model, or effort without losing its place.
It is the one-step replacement for quitting, WIP-committing, cleaning up, and respawning under a new id.

- Nothing is torn down: the task id, worktree, branch, and any open PR all survive, which is why it is safe on work in progress; the new harness starts in a new native terminal under the same id.
- A dirty worktree is refused, except when a goblin whose terminal has ended is resumed in place (see docs/native-board.md).
  Commit first, or pass `--force-dirty` when the mess is deliberate - the handoff then tells the new harness so, and not to tidy it.
- Same harness, new model or effort: Claude Code, Codex and pi resume the task's own conversation by its id (`claude --resume <id>`, `codex resume <id>`, `pi --session <id>`), only when the board's record shows that conversation was this task's goblin of its current generation, or when the goblin's harness proved it is in it: the board reads that proof from the harness's own record while it runs (Claude Code's record of its process, Codex's rollout of the goblin's worktree, pi's session of it) and keeps it for the task's generation, so a pause, a resume and the comeback after a restart still find it once the harness has ended, with no native session hooks installed; without that proof the new harness starts cold with the handoff below.
  A resumed conversation that comes back mid-turn is left to finish it, with nothing typed into it.
- Harness update: `goblins switch <id> --restart` starts the goblin's own harness, model and effort again in place, on its conversation, onto an update of its harness installed since it started.
  The board offers it as **Update** on the goblin's card, and on the CEO's header for the CEO itself, only while one waits and only at the Overlord's press, at the end of the turn (see docs/native-board.md#harness-updates); you never press it, and AFK mode never does.
- Different harness, or another Claude account with `--account`: context cannot cross, so a handoff note is written into the task's tasktmp with the brief path, branch, commits, uncommitted state, and the previous goblin's last status lines.
  The new harness is told to read it first.
- `goblins send` follows the new harness immediately: the switch records it before the new harness starts, and a send reaches the task's terminal through that record.

When a goblin's harness starts being refused by its provider, `goblins fleet-view` shows it as `harness-erroring` and the watcher wakes the CEO with the fault and what to do about it.
A fault in the output of a command the goblin ran, under Claude Code's tool call or Codex's `• Ran`, is the command's, never the harness's.
A warning that a limit nears, such as Claude Code's "You've used 76% of your weekly limit · resets Oct 13, 10am", is no refusal: the harness works on, so it raises nothing.
The standing answers live in `data/routing.json`, as rules of this shape:

```json
{
  "rules": [
    {
      "harness": "codex",
      "fault": "rate-limit",
      "switch": { "harness": "claude", "model": "opus", "effort": "xhigh" },
      "auto": true,
      "force_dirty": true,
      "note": "why this rule stands"
    }
  ]
}
```

`fault` is `rate-limit`, `auth`, or `provider`.
A git-platform (GitHub and friends) rate limit or outage is detected separately as `third-party`: it is the platform's own problem, never a harness-switch case, so no `data/routing.json` rule can answer it and the watcher tells you to wait and retry rather than switch.
A rule with `auto` is a decision already made: run its `goblins switch` the moment you are woken with it, without asking.
Without `auto` it is a recommendation to weigh.
`force_dirty` renders `--force-dirty` in the rule's `goblins switch`, because a goblin that hits a quota refusal mid-work is overwhelmingly likely to have uncommitted changes; without it the delivered command is refused on a dirty worktree and the wake names that.
The watcher never switches a harness itself - it holds the triage singleton, and stalling the whole fleet behind one goblin's relaunch would cost more than the churn it saves.
`goblins doctor` prints the active rules.
The same file holds the execution lanes `goblins spawn` routes through (`lanes`, `default_lane`, `escalate_to`); a project manifest's `routing` block overrides them for that project.
