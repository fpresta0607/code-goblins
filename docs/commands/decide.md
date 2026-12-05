# goblins decide

`goblins decide kind --brief <file>`

`goblins decide triage <owner>/<repository>#<issue>`

`goblins decide score kind|triage|overlap --set <file> --model <id> --key-env <variable> --record <file> --budget-usd <dollars> --worst-usd <dollars> [--api chat|system-one] [--floor <certainty>] [--base-url <address>]`

Ask a small model one closed-set question and get back one of the question's own answers with the model's certainty, or none.
`kind` asks which kind of task a brief asks for, from the classes the routing table's keyword rules choose from, about the same words of the brief those rules read.
An answer below the floor, 0.6 unless the settings name another, is none, and so is any failure: no key, a rejected key, no credit, a rate limit, no answer within 10 seconds, an unreachable server, a reply too long, or a reply outside the question's answers.
It prints the answer, the model that gave it and its certainty, or `none` and why, and exits 0 for an answer and 3 for none.
While it and its `kind` switch are on, a routed [spawn](spawn.md), [goblins route](route.md) and a resume's reroute ask the same question first and route by its answer, with the keyword rules as the fall-back, as the [dispatch procedure](../contract/dispatch-routing.md#model-routing) says.

`triage` reads one open issue from GitHub, with the merged pull requests of its repository that mention it and the open issues GitHub's search finds by the words of its title, and asks whether it is `already_fixed`, a `duplicate` or still `open`.
A closing keyword in a pull request's body is removed before the model reads it, since an open issue's merged pull requests never closed it.
Its answer needs a certainty of 0.8, or the settings' floor when that is higher, and an `already_fixed` or `duplicate` answer is a proposal only: it names the pull requests or issues to read against the issue before closing it, and nothing is closed, labelled or commented on.

It is off until the home's `data/routing.json` names a model and the environment variable that holds the user's own key under `decide`, such as `"decide": {"model": "<model id>", "key_env": "OPENROUTER_API_KEY", "key_project": "<project>", "uses": {"kind": true}}`.
The key is read from that environment variable, or, when the environment does not hold it and the block names a `key_project`, from that project's scope in the home's credential store (`goblins auth`), so every process that routes reads the user's own key without it being injected or written anywhere.
No key ships with the product and none is read from anywhere else, not the shared scope nor another project's.
A store that cannot be read fails the question as `key-store`.
Each use the fleet asks on its own has its own switch under `uses`, off until it is `true`: `kind` asks a brief's kind before a routed spawn, `goblins route` and a resume's reroute choose its lane.
`overlap` is the model's part of the goblin pair watcher.
Every CI poll, two minutes apart, the supervisor reads each live goblin's head from local git, rebuilds its footprint (the files its branch changes and the issues it names) only when its head moves, and measures each two live goblins of one repository whose footprints meet from their own merge base: the files both changed since it, and where `git merge-tree` finds conflicts.
Git alone tells the CEO of a conflict, with decide on or off: one `goblin_overlap:` wake, one status line on each task and one short note of facts to each goblin, which never says stop, wait or merge.
With `overlap` on, a pair that merges clean but changed the same files is also asked, once for its two heads: the model is sent the repository, each task's title, the issues it names with their titles and the file paths, never a diff or a brief body, and an answer other than `none` at its floor tells the CEO and both goblins the same way.
With decide off, `overlap` off or the project left out, or when the model answers `none`, abstains or fails, a pair that merges clean is not told.
It only tells; it never starts, pauses or stops a goblin.
A `projects` list names the projects whose text may be sent, such as `"projects": ["code-goblins"]`: a brief of any other project is routed by the keyword rules without asking, and with no list every project's may be sent.
`kind` and `triage` ask when run by hand whatever the switches and the `projects` list say, and `score` reads its key only from the variable `--key-env` names.
A `decide` block no question could be asked with, such as one that names a model but no `key_env`, fails every question as `settings`, and `goblins decide` says what is wrong without asking, while the rest of the routing table still loads.
`api` is `chat`, the default, which asks a chat model through OpenRouter's chat completions with a strict JSON schema whose answer field is the question's answers, or `system-one`, which asks a decision model through TypeSafe's System One protocol at OpenRouter's `/systemone`.
`floor` raises or lowers the certainty below which an answer is none, and `base_url` names another address serving the same protocol, over https or on this machine.

Each question is recorded as one JSON line in the home's `state/decide/calls.jsonl`: when, the question, the task a spawn or a resume's reroute asked it for or the issue `triage` read as `<owner>/<repository>#<issue>`, the SHA-256 of what was sent and never the text itself, the answer, the certainty, the tokens and the cost the reply reported.
The key goes only in the request's authorization header and is never recorded or printed.

`score` asks the question of every item of a labelled set with one model, so a model and its floor are chosen by measurement.
The set is JSON lines of `id`, `input` and `label`, the answer the item's real outcome says is right, and a label the question does not allow is refused before any call.
A `kind` item's input is a brief, and a `triage` item's is a string holding the case `triage` reads as JSON: `repository`, `number`, `title`, `body`, `merged_pull_requests` with each one's `number`, `title`, `merged_at`, `body` and `files`, and `similar_issues` with each one's `number`, `title` and `state`.
An `overlap` item's input is a string holding a pair as JSON: `repository`, and `new` and `running`, each with its `task`, `summary`, `files` and `issues` with each one's `number` and `title`; its labels are `none`, `same_files`, `same_feature`, `same_issue` and `duplicate`, at a floor of 0.8.
An input that is no case, such as a `triage` case without its repository, number or title, an `overlap` case without its repository or either task's id, or one with a key a case does not hold, is refused before any call.
Each call is added to `--record`, and a later run with the same record asks only what that model has not answered or abstained on yet in the question's present words, so a run stopped at the budget continues where it stopped, and an item that failed, or a question reworded since, is asked again.
A reused answer is judged again against this run's floor.
`--worst-usd` is what one call may cost at most and has no default, so each run states its own bound.
Every call the record holds, of any model, counts against `--budget-usd` at the cost its reply reported, or at `--worst-usd` when it reported none, and no call is made that could cross it.
It prints how many items were answered, abstained and failed, how many answers were right, how often the model's choice was right below the floor too, its Brier score over those choices, what the record has spent, and the median and 90th percentile time of a call, and exits 3 when the budget stopped it.
