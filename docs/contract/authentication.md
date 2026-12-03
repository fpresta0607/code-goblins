## Project authentication

This contract continues in [Credentials by need](authentication-credentials.md) (`goblins help contract authentication-credentials`) and [The credential gate and the sandbox](authentication-sandbox.md) (`goblins help contract authentication-sandbox`).

Every project declares what it needs to authenticate in `data/projects/<name>/auth.json`.
The manifest holds names, probes, and links - never a credential.

```json
{
  "project": "acme-api",
  "services": [
    {
      "name": "neon",
      "method": "cli",
      "env": ["DATABASE_URL"],
      "probe": ["neonctl", "projects", "list"],
      "identity": {
        "var": "DATABASE_URL",
        "expect": "ep-acme-api",
        "note": "DATABASE_URL points at this project's Neon branch"
      },
      "login": ["neonctl", "auth"],
      "url": "https://console.neon.tech",
      "optional": false,
      "note": "serverless Postgres"
    },
    {
      "name": "github",
      "method": "cli",
      "env": ["GITHUB_TOKEN"],
      "shared": true,
      "probe": ["gh", "auth", "status"]
    }
  ]
}
```

- `method` is `env` (the variable *is* the credential), `cli` (the tool holds its own login and the variable is what makes direct API access possible), or `oauth` (a browser handshake).
- `env` names are credential names, resolved inside this project's scope.
- `shared: true` lets a service fall back to the store's shared scope.
  It is opt-in, so a credential that differs per project can never be answered from a scope that cannot say whose it is.
- `aliases` maps a declared name to the stored names that may satisfy it, tried after the declared name: `"aliases": {"FLY_API_TOKEN": ["FLY_PROD_API_TOKEN"]}`.
  Nothing is ever matched by resemblance.
- `probe` is a cheap command that exits zero only when the service genuinely answers.
  A `$NAME` in it is substituted from the resolved credential.
  A probe proves the transport, never the target.
- `identity` proves the target.
  Declare exactly one of `var` (a resolved variable whose value must contain `expect`, which needs no tool installed) or `command` (a command whose output must contain `expect`).
  A service with no `identity` stays liveness-only and the report says so.
- `login` is a non-interactive command `--fix` may run; `url` and `confirm` are what the browser fallback and the sign-in request use.
- `optional: true` keeps a service a project can run without out of the blocking column.
- `default: true` marks a service for [default credential selection](authentication-credentials.md#credentials-by-need).
  Mark only a service nearly every task of the project needs and none can spend with.
- A service's `name` is what a brief writes to ask for it, so it holds no comma, starts and ends with no space, and is not `none`.
- `formats`, beside `services`, is an optional list of hints for what credential values look like, which a credential request's card warns with and never refuses a value for (see [Credential requests](../native-board.md#credential-requests)).
- `logins`, beside `services`, names the browser logins the project's goblins fetch keys with, at most one for each provider: `{"provider": "stripe", "account": "PrecisionDocs", "account_id": "acct_1ABC"}`.
  Projects that name the same provider and account share one login, so the Overlord signs in once for them all, and `account_id` is the account a fetch reads keys on.
  A project that names none uses a login of its own (see [Browser key fetching](../native-board.md#browser-key-fetching)).
- Unknown fields are refused.
  `"shared": true` sat in two manifests doing nothing for as long as there was no field to receive it, so a manifest that does not mean what it says now fails to load instead of failing at the incident it causes.

### The credential store

Credentials are namespaced on `(project, NAME)`.
`northwind/DATABASE_URL` and `acme-api/DATABASE_URL` are different credentials that cannot alias.
The shared scope is the fallback for a value that genuinely is one value everywhere, and it is where every credential stored before namespacing already lives.

Resolution order, printed under every service by `goblins auth <project> --check`:

1. the process environment, so an operator can override for one command
2.
`store/<project>`
3.
`store/shared`, only for a service the manifest declares `shared`
4. each declared alias, in order, through the same three steps

A shared value the manifest does not claim is reported rather than used, with the `goblins auth copy` command that would claim it.

A bare credential stored before namespacing migrates into the scope that now looks for it, on the ordinary read path rather than as a one-off command, so a goblin dispatched mid-migration still resolves.
The bare value is left where it is until nothing references it.
Migration only claims a name exactly one project's manifest declares: a bare `DATABASE_URL` that two projects declare cannot say whose database it names, so it stays put and the report prints the `goblins auth copy` that would claim it deliberately.

A project's own gitignored `.env` is the one origin allowed to overwrite.
The Supreme Overlord editing that file is how a credential is rotated, so a value that has changed since the last scan read it refreshes the store and the dispatch line names what changed, by name and origin, never by value.
A value that only differs from the store is not a rotation: the store keeps a fingerprint of what each file last offered for each key (its Seen record, beside the credential, never the value and never listed), so a credential stored afterwards with `goblins auth store`, a credential card or a run item stays until that `.env` line is edited.
A file value read for the first time has no history, so it never replaces a stored one either: the dispatch line and `goblins auth --fix` report it as kept, and editing that line rotates it.
Comparing values alone put PrecisionDocs' older `.env` Fly token back over a freshly stored org token on the next dispatch, so the token read unauthorized an hour after it read green.
When more than one env file carries a name, dotenv's own layering decides which one may rotate it: `.env.local` beats `.env.development` beats `.env`, and at equal filename the file nearer the project root beats a nested package's.
When one env file carries both a declared name and a declared alias for the same credential, the manifest breaks that tie: the declared name first, then the alias targets in declared order.
The two rules are not peers - the file decides first, and the manifest's order only settles a tie inside one file - so a dev default in `.env` never outranks a rotation written to `.env.local` under an alias.
Either way one store key is written at most once per run.
A goblin's own worktree is never an origin at all, adoption or refresh: it lives in the home, outside every project, and the scan skips an older build's under a project's `.worktrees/`, because a running agent writes there and only the Supreme Overlord rotates a credential.
Tool-derived origins keep the never-overwrite rule: a token `gh` or `flyctl` happens to hold is not a decision about this project, and letting one rotate under a deliberately stored value is how a stored credential disappears without anyone choosing it.

Worktree provisioning gives a goblin's worktree an env file only when the project's worktree manifest names it in `link`, and then as the worktree's own read-only copy, so nothing written in the worktree reaches the project's own file, and that file stays an origin the store follows while goblins work.
A worktree a build before this one provisioned shares the file as a hard link instead, one file under two names, so a goblin that edits `.env` there edits the Supreme Overlord's real file in place.
A resume or a switch of its task ends each such link and says so: a file the manifest names becomes the worktree's own copy, and one no manifest names is removed from the worktree, with the project's file left where it is.
While such a link lasts, the file is one a live goblin can write, so it is not an origin the store follows at all: adoption and refresh skip any local file whose hard link count is above one, which is the only thing that distinguishes a shared file from a private one when the inode is the same.
The count drops back to one when the link becomes a copy or `goblins cleanup <id>` returns the worktree, so adoption resumes by itself with no command and no state of its own.
While it is paused the dispatch line says so and names the files, because a credential that never rotates would otherwise look exactly like one that had nothing to rotate.
A count that cannot be read at all is skipped the same way and reported as its own cause, since returning a worktree will not fix a file the CEO could not inspect.

Credentials live in Windows Credential Manager, or in `~/.ceo/credentials/` with owner-only ACLs when the vault is unavailable (`GOBLINS_CREDENTIAL_DIR` overrides the location).
They are never written into a repository and never printed - reports show provenance and a redacted shape only.

### Fetching keys with the browser

When a credential request's link is a page a reviewed recipe in `config/key-pages.json` reads, such as Stripe's test key page, the fleet can fetch the keys instead of the Supreme Overlord pasting them.
A goblin runs `goblins auth fetch <request> --task <its id>`, or he presses **Fetch it for me** on the request's card.
The supervisor reads the keys from the page in its own code and stores them straight into the vault, and the goblin hears the names stored and nothing else.
When the page asks for a sign-in, his sign-in card comes to the Command Center, he signs in himself in a window that opens only on his click, and the fetch carries on by itself.
Never sign in to his accounts, never type or read his passwords or codes, and never reveal or read a key in a browser a goblin drives: a key in a transcript is a key to roll.
A goblin's own hooks refuse its browser commands while a fetch reads in its browser, and a Claude Code goblin's wake you when any of its tool output holds something shaped like a secret key, which a Codex or pi goblin's do not yet (#1366).
That wake names the goblin, the tool and the kind of key, and the key is to be rolled if it is real.
A provider with no recipe gets one by pull request: its hosts, key page and signed-in pattern first, then the keys it reads, which a Claude Code goblin finds by borrowing the signed-in browser while they are masked.
His first real fetch is his own, after the install.

### A browser step only he can take

When a goblin's browser or computer-use work reaches a step only the Supreme Overlord can take, such as creating an account, a sign-in, a CAPTCHA, accepting terms, an identity check or a token to copy, it sends him one Command Center card and waits on it.
It never takes such a step itself, and never sends it as a chat message, a notify or a Scrawl walkthrough.
The card is `goblins auth request --project <p> --task <its id> --why "<what it is for>" --link <the exact https page> [--step "<a click he makes>"]... [--plain NAME --label NAME="<a few words>"]... [SECRET_NAME]... --wait`.

- Its link opens the exact screen he must act on, in his own browser.
- It asks only for what he must enter, each input labeled in a few words.
  A secret goes straight into the vault and never to the goblin, and a `--plain` value, such as an account's email, comes back to the goblin as `NAME=value`.
  A plain field refuses a secret key every time, whatever the field is named, and the refusal offers no way past it.
  A secret key is a key of a kind the key alarm names, such as `sk_live_`, `sb_secret_` or a private key, or a JSON Web Token whose role is not `anon`.
  The check reads the whole value, so a line from an env file, a JSON value, and a secret run straight onto a public key are refused too.
  A Google API key is not refused that way, because a key for browsers and a key for servers look alike: its refusal says a server key belongs in a secret field, and the card offers "It is not a secret: send it anyway".
  A plain field also refuses anything else shaped like a key, on a `NAME=value` line too, with two exceptions.
  A value of at most 20 letters and digits in a field named as an ID (`NAME_ID`), such as an OAuth client ID, is sent.
  A key made for browsers is sent on the first try when the field is named as public, such as `NEXT_PUBLIC_*`, `VITE_*`, `*_PUBLISHABLE_KEY` or `*_ANON_KEY`, and the whole value says so too: `sb_publishable_`, `pk_`, `pk.`, or a token whose role is `anon`.
  For the rest the card offers "It is not a secret: send it anyway".
- A step that is a click is a `--step`, as few as the step needs.
  A card that asks for nothing has a Done button.
- A message he sends himself, such as an email, goes in a file named with `--message-file`, never as a step that points at the file.
  His card shows its body, and its subject when it has one, each with a copy icon.
- When the step must happen inside the goblin's own browser, such as a sign-in its session keeps, `--window` gives the card Take control, which opens the link in that browser and shows its screen on the card, where he takes the step and hands the browser back with a few words, which the wait prints.
  The browser runs on a profile in the task's folder, so it keeps what he did there.

The goblin runs the command in the background, so it goes on the moment the card closes: when every input is in, when he presses Done, or when the goblin sees the step done itself and runs `goblins auth request --done <card> --task <its id>`.
Exit 3 means he skipped the card, and the goblin goes on without it.
Exit 4 means he answered in his own words instead, printed as `he answered instead: <his words>`, which the goblin acts on as his word.
A goblin takes back a card it no longer needs with `goblins auth request --withdraw <card> --task <its id> --reason "<why>"`, you take back any card with `--withdraw` and no `--task`, and a goblin's open cards are withdrawn once it is gone, replaced, or reports done or failed.
`--wait-on <card>` waits on a card again after its wait was cut short.
Every local file or folder path a card's text names, such as a notes file in a step, is a link.
In the desktop window it opens File Explorer at that folder, with the file selected, through the supervisor, which opens only an existing path on a drive of this PC that the card's own text names.
In a plain browser, where that cannot work, the link copies the path instead, and its folder turns into a check once it has.
Every Command Center card has a way out beside its decision buttons.
A question, a review with an answer box, or a Scrawl review card, which has no box for words since he answers on its page, has Skip.
Every other card, a command, a wait with no page, or a credential or step card, has Skip, which tells its goblin to go on without it and wakes you, and a pencil, Something else?, that opens a small window whose green Send gives whoever asked his written or dictated answer, with the path of each file he added on a line of its own; a long answer arrives as `My whole answer is in <path>. It begins: ...`, so read that file whole (see [Deliberate CEO questions](../native-board.md#deliberate-ceo-questions)).
The card's place then shows one line with the command to give its secret later, `goblins auth store --project <p> <NAME>`, or, for a card with no secret left, `goblins auth request --reopen <card>`, which you or its goblin run to bring it back: the goblin is told to wait on it again.
