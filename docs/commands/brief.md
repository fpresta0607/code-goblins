# goblins brief

`goblins brief <id> --project <p> [--kind <kind>] [--mode <m>] [--surface <s>] [--risk <r>] [--reason "<assessment>"] [--delivery-exception "<authority and reason>"]`

`goblins brief ready <id>`

Scaffold a task brief at `data/<id>/brief.md`.
`--surface internal|product|mixed|unknown`, `--risk low|<sensitive-surface>` and `--reason "<assessment>"` describe the concrete change for the project's delivery posture.
Omitted or uncertain inputs select no-mistakes; `--mode` can request stricter validation, and a narrower exception needs explicit Overlord authority, which the registered primary CEO gives with `--delivery-exception` and which is kept for every later start of the task, as [Delivery intake](../contract/delivery.md#delivery) says; from any other caller it is refused and no brief is written.
A narrower `--mode` with neither a qualifying assessment nor that exception writes no-mistakes and prints why on stderr.
The Delivery section records this assessment for the spawn's resolver; see [Delivery intake](../contract/delivery.md#delivery).
The brief records the resolved checkout, so a bare name and its path write the same brief.
Scaffolds created by `goblins brief <id>` start with `ready: false` in Delivery.
Replace every TASK, ACCEPTANCE and CONSTRAINTS placeholder, finish the credentials and launch settings, then run `goblins brief ready <id>`.
Keep it false while editing: neither the supervisor nor explicit spawn starts an unfinished brief.
Admission requires nonempty Task, Acceptance criteria and Constraints sections without generated placeholders, explicit Authentication `credentials:` and `mcp:` choices, exactly one valid Delivery `mode:` and one `ready: true` line.
Empty or missing requirements and unfinished or malformed choices refuse dispatch before routing or policy freezing.
An optional `connectors: none` line beside them leaves out the [crawler connector](../crawler.md) every goblin otherwise carries; any value but `none`, or a second line, refuses the brief.
An optional `sandbox: needed` line runs the task's commands in a container of its project's devcontainer image, as [Credentials by need](../contract/authentication-credentials.md#credentials-by-need) says; any other value, or a second line, refuses the brief.
An optional `goblin title: <title>` line in Delivery gives the task's goblin its title as written, such as `goblin title: Estimate Elf`, in place of one fitted to the task's own words, as [Goblin names](../contract/dispatch-workers.md#goblin-names) says; a title of more than three words or 20 characters, one with a semicolon or em dash, or a second line refuses the brief.
The scaffold's Delivery section holds `skills: none`, which the CEO replaces with the skills the task loads, as the `smart-routing` skill's table gives them for its task type, separated by commas, such as `skills: superpowers:systematic-debugging, superpowers:test-driven-development`.
The spawn, a helper's included, tells the task's goblin to load those before it starts and no other skill that repeats them, and every relaunch, a resume, a switch or the comeback after a restart, tells it again (#3067).
`skills: none`, or no such line, names none; a value that is no skill's name, or a second line, refuses the brief, a helper's at its spawn, and refuses a relaunch before its old harness stops.
A helper's spawn checks the [helper contract](../contract/dispatch-workers.md#helper-goblins) instead, so a helper's brief is never run through `goblins brief ready`.
Choose credentials and MCP servers under [Credentials by need](../contract/authentication-credentials.md#credentials-by-need).
Finalizing an unheld queued brief makes it eligible for automatic start; setting `ready: true` manually as the final edit uses the same admission contract.

Complete briefs generated from backlog rows or root issues already record `ready: true` and their launch choices.
Their credential selection follows [Credentials by need](../contract/authentication-credentials.md#credentials-by-need).

For an existing completed queued brief without a ready marker, review its requirements, Delivery mode and explicit Authentication choices, then run `goblins brief ready <id>`.
This is an explicit lifecycle transition: it validates the full brief before adding `ready: true` or replacing `ready: false`.
It preserves all other authored bytes, including mode, credentials and policy choices, and leaves queue holds and existing task metadata and policies untouched.
Already-ready valid briefs are unchanged.
When the brief's `mode:` line differs from the mode its project's posture and its finished Delivery assessment select, as when the assessment was recorded after the scaffold wrote the line, `goblins brief ready` still finalizes it and prints on stderr which mode they select and why, so the line is changed or kept on purpose, unless the delivery exception kept for the task approves the line.
Incomplete or malformed briefs, missing explicit choices, and tasks with execution state or archived history refuse finalization without changing the brief.
There is no automatic conversion of existing briefs and no missing-marker admission fallback.
