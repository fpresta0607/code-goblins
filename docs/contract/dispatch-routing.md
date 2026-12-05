## Model routing

Load `smart-routing` before dispatch, a routing policy adjustment or an independent helper assignment; it supplies the task and evidence judgments for the lane table below.

`data/routing.json` is the fleet's editable policy for new starts and native helpers.
Installing a build preserves a home's existing table, so the CEO chooses when to adopt a new default.
`goblins doctor` prints the lanes and `goblins route` previews a brief's route.

Without `--harness`, spawn classifies the brief's task, complexity and risk.
Narrow or mechanical work uses `mechanical`, search and reading use `scout`, and ordinary implementation uses `default_lane`.
A lane named for another class takes that class.
High risk, architecture, migration, security, deep complexity and repeated attempts use `escalate_to`, even for a scout.
Constraints, verification, credentials and delivery boilerplate are excluded from the classifier.
The table's `decide` block names the small model [goblins decide](../commands/decide.md) asks which kind of task a brief asks for, and is off until it names a model and the environment variable of the user's own key, which a `key_project` lets it read from that project's scope in the home's credential store, and its `uses.kind` switch is on (its `uses.overlap` switch, on, lets it also judge two live goblins whose branches share files and merge clean, as [goblins decide](../commands/decide.md) says); a `projects` list keeps every project it leaves out on the rules.
While it is on, a routed spawn, `goblins route` and a resume's reroute ask it first, and its answer replaces the rules' class and the risk that goes with it, while the rules still read complexity and verification.
The brief's Delivery kind decides as it does for the rules: a kind of scout is scout without asking, and a brief of any other kind takes no scout answer.
An answer below its floor, or none, leaves the rules' class, and the route line's `class_by` ([goblins spawn](../commands/spawn.md)) says which chose it.
The first question it gives no answer to puts one notice in your queue, and the rules route until it answers again, however many spawns fall back meanwhile.
The supervisor's hold of a queued start at an allowance floor and the delivery mode's risk still read the rules alone, since they run on every fleet reading.
The shipped default and escalation use Codex `gpt-6-astra` at `xhigh`, with `gpt-6-luna` at `medium` for small work.
Pass `--harness`, `--model` or `--effort` only for the Supreme Overlord's stated preference.
Explicit choices are recorded as such.
An explicit model stays on the wanted lane's harness rather than being sent to another provider.

Each lane names `harness`, `model`, `effort` and a short `note` saying why it runs.
`fallbacks` maps a wanted lane to an ordered list of other lanes the CEO considers capable of its work.
An escalation lane tries only its declared fallbacks, never an unrelated lighter lane.
Other lanes try their declared fallbacks, then the default and escalation.
The shipped strong fallback is Claude Opus, and the small fallback is Haiku.
No usable candidate means no dispatch.
`last_resort` names a Pi lane over OpenRouter, `lane`, and the lanes it backs, `for`, and it is tried for those lanes only after every other candidate, so it takes their work once every Claude account is spent.
It takes work only while [goblins openrouter-cap](../commands/openrouter-cap.md) sets a monthly cap and the key's spend this month can be read and is under it: past it a spawn, a route and a resume are refused and a queued start waits.
A goblin counts as on that lane by the lane name its record carries, whatever model the table now gives that lane, or by the lane's harness and model under any lane name, so one a resume rerouted there is held to the cap too.
The shipped table names none, and a home adds one, such as `"last_resort": {"lane": "<its Pi lane>", "for": ["scout", "mechanical"]}`, listing a lane that holds build work only once the Overlord chose to send build work there.
Its lane is a Pi lead that implements its own work, so it never names an implement role.
`careful_lane` names the Pi lane, with a model, that [goblins careful](../commands/careful.md) runs read-only on work the Overlord marks careful, on another provider than the goblin's, and with none that review is off and careful work delivered direct-PR does not start.
Over OpenRouter it keeps to the cap the last resort lane keeps, and the shipped table names none, so a home adds one, such as `"careful_lane": "<its Pi lane>"`.

`start_floor_percent` is the remaining allowance reserved from new starts, 10 in the shipped policy and disabled at 0.
A fresh session, weekly or model window at that floor makes a candidate unavailable before it is exhausted.
Only windows that bound that model count.
Unknown, stale or reset windows do not establish a floor.
The existing weekly reserve still applies.
A fallback records the wanted lane and evidence, and puts a durable notice in the CEO's queue; the goblin's card names its model and effort only in its harness mark's tip.
This changes no running goblin: the separate `rules` array remains the CEO's authority for switching one.

`roles` splits a lane's work into five roles.
The lead plans, decomposes, integrates and decides: it is the lane itself, with that lane's own harness, model and effort and its `fallbacks`, so `roles` never names a lead.
`roles` maps a lane to `implement` (writes code from the lead's plan), `review`, `verify` (both independent of the lead) and `fix` (applies a finding), each an ordered array of lanes: the role's own first, then its fallbacks.
A role runs on its lead's harness and names lanes with explicit models, and a lane with roles names its own explicit model.
A role the lane does not name is its lead's own work, so a table without `roles` routes every role to the lead, as before roles existed.
Implementation and fixes fall back to the lead when none of the lanes they name can run.
Review and verification are kept off the lead's own model: while their lanes name another model, a lane on the lead's model is left out, so when no other is usable the role is refused rather than run on it; they take the lead's model only when every lane they name is that model.
The shipped table names, for Codex work led on Astra, ordinary or escalated, verification on `gpt-6-sol`, with implementation on `gpt-6.1-sol` for ordinary work, leaving review to the lead; for its Claude fallback led on Opus, it names implementation on Sonnet and review and verification on Fable.
A routed spawn chooses the implement role's first usable lane for the lead it starts, after the same quota check, and records it on the task, so a later table edit never changes it.
When that lane is not the lead's own, the goblin hands each bounded implementation slice to a native worker on it, in a fresh context: a Claude goblin's task-local `ceo-implement` agent, or a Codex `spawn_agent` call with that lane's model and effort and `fork_turns: none`.
The worker edits and runs the slice's tests but never stages, commits or pushes; the lead reads its `git diff` and runs those tests before it commits, and owns every commit on the branch.
`goblins spawn` names the lane on its route line as `implement=<lane>`.
A resume on the task's own engine keeps the worker, and an engine the CEO changes leaves the goblin implementing its own work, as an explicit `--harness`, `--model` or `--effort` at spawn does.
A Pi goblin has no native subagent to hand a slice to, so while a Pi lane names an implement role the whole lane table is refused, and every routed spawn, `goblins route` and `goblins doctor` table and every Claude or Codex spawn or switch with native helpers fails, until the role is removed and the Pi lead implements its own work.
The same spawn chooses the review, verify and fix roles' first usable lanes and records them on the task, and its route line names each that is not the lead's own as `review=<lane>`, `verify=<lane>` or `fix=<lane>`.
A review or verify role with no usable lane apart from the lead's model refuses the spawn and says why, rather than run on that model.
The goblin's gate then launches on those lanes (docs/pipeline.md): its reviewer on the review lane, its fixer on the fix lane, and its primary agent, which runs the Test step with document and lint, on the verify lane.
A role with no lane recorded runs on the goblin's own model, as does every role after the CEO changes the goblin's engine, and a resume on its own engine keeps the lanes.
`goblins route` previews each role's lane after the same quota check, or says why a role is refused, and `goblins doctor` prints each lane's roles.
A project's `routing` block carries no roles, so its lanes keep every role on the lead.

`tiers` orders each harness's lanes strongest first, one lane for each model, and every lane it names runs on that harness with an explicit model.
The shipped table orders Claude as Fable, Opus, Sonnet and Haiku, and Codex as Astra, `gpt-6.1-sol` and Luna; Pi has no tiers until a user orders the models of their own key.
A failed verification moves the role whose work it checked up one tier: when a run's Test step fails and the task's policy hands that failure back to its goblin, as version 7 does, the task's implement worker moves to the next stronger tier on its harness.
A worker whose next tier is its lead's own is retired, and so is one whose model the tiers do not rank, while a worker already on the top tier stays where it is.
The move is recorded on the task with the run that caused it, and as a `role-escalated:` status line naming both lanes, so reading the same run again moves it no further.
Every read of that run says where the role went, so the goblin learns it even when the CEO's respond read the run first.
The goblin implements that correction and every later slice itself, because its session's worker keeps its old model, and a later resume on the task's own engine gives the worker its new lane.
A Lint or CI failure moves no role, and a repeated attempt or newly found complexity still escalates the whole lane through `escalate_to`.
A gate run's start also moves its roles along the tiers by the size of its change's checks: one tier down from each role's own lane for a light change and to the top tier for a risky one, as docs/pipeline.md's Checks sized by risk describes.
`goblins doctor` prints each harness's tiers.

Every run records what each role spent, so a later routing change stands on measurements rather than guesses.
A run is a task's work from its previous `--done` or `--failed` report, or from its spawn, to the next, and that report appends the run's record as one line of `state/role-measurements.jsonl`.
The lead and its workers are read from the goblin's own transcripts: the lead is its conversation, the implement role is Claude's `ceo-implement` sub-agent or a Codex child on the task's implement lane's model and effort, and every other worker is a helper of its agent type.
Review, verification and fixes are read from the gate's record of each agent call in the runs of the task's branch, and each run's Test step counts as passed or failed for the model of its last test agent.
Each role's row names its harness, model and effort, its sessions or calls, its input tokens with the cache reads among them, its output tokens, its wall time, its review findings and its verification outcomes, and the record lists the run's gate runs and its `role-escalated:` lines.
Nothing is probed or estimated: a gate call that recorded no tokens is counted as untallied, and what cannot be read is named in the record as unmeasured, as the spend before a relaunch in the run is, since only the conversation the task holds now is read.
`goblins doctor` prints each role's totals over every recorded run.

`subagents` maps each harness to `search`, `review` and `verify`, each an ordered array of lane names on that harness.
Search includes reading and summaries, review uses a strong model, and verification prefers the first model different from the parent's recorded model, taking the configured one when the policy names no other.
The shipped Codex verifier uses `gpt-6-sol` at `high`, falling back to Astra when Sol is the parent.
Claude uses Sonnet for verification of Opus work and Opus for verification of Sonnet work.
A configured role without a usable model refuses launch, including an unknown parent model for verification.
A supervisor helper whose Task asks for verification also tries the parent's model last.

For example, these fields refer to lanes defined in the same file:

```json
{
  "default_lane": "build",
  "escalate_to": "deep",
  "start_floor_percent": 10,
  "fallbacks": {"deep": ["strong-claude"]},
  "subagents": {
    "codex": {
      "search": ["mechanical"],
      "review": ["deep"],
      "verify": ["verification", "deep"]
    },
    "claude": {
      "search": ["small-claude"],
      "review": ["strong-claude"],
      "verify": ["verify-claude", "strong-claude"]
    }
  },
  "lanes": {
    "build": {"harness": "codex", "model": "gpt-6-astra", "effort": "xhigh", "note": "ordinary implementation"}
  }
}
```

The example omits the other lane definitions for space.
Every referenced lane must exist in the complete policy.
A project's `routing` block can replace its spawn lanes, while native helper roles come from the fleet policy.
Claude receives task-local `ceo-search`, `ceo-review` and `ceo-verify` agent definitions through `--add-dir`, and `ceo-implement` when the task has an implement lane.
Codex receives its native default helper model and effort settings, plus instructions to use explicit `spawn_agent` model and effort arguments with `fork_turns: none` for each job.
A full conversation fork inherits its parent's model, so routed helpers use a fresh context.
Baby cards show the model in the child's own assistant message or turn context, never the requested model inferred from its parent.
A missing model record is displayed as unknown.
