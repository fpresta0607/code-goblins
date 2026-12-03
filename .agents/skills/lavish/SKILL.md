---
name: lavish
description: Review surface for the CEO. Build a brief HTML page and open it with the third-party `lavish-axi` CLI so the Supreme Overlord reads, annotates and answers it in the browser, and his feedback reaches the CEO through the supervisor's poll. Use when several options, a structured report, a plan, a comparison, or a review of architecture, a flow or how parts connect is easier to judge visually than as prose. Not for a yes-or-no decision, and never a blocker: when lavish-axi is unavailable, deliver the same content as plain text.
argument-hint: <what the artifact should show>
---

# lavish

`lavish-axi` is a presentation-only dependency: only a page named by its HTML file, a goblin's page wait or a page review uses it, and nonvisual work never waits for it.
`goblins doctor` reports it against its floor and the Code Goblins build it names, and stays healthy without it, printing `PRESENTATION_UNAVAILABLE`.

## Request

$ARGUMENTS

If the request above is non-empty, the Supreme Overlord invoked `/lavish` explicitly - build the artifact for that request now.
If it is empty, infer what to show from the conversation.

## When to use it

- **Plain chat** for a yes-or-no decision, a single recommendation, a status answer, or anything one paragraph carries.
- **A Scrawl page** when options, trade-offs, a report, a plan, a comparison, a diagram or a fleet-wide table justify a surface he can annotate.
  Scrawl is his name for the page `lavish-axi` serves, so call it Scrawl to him.
- **Neither, and say so** when lavish-axi is missing, below its floor, or the upstream package: say once that visual review is unavailable, deliver the content as text, and carry on.
  Never wait on a surface that cannot open or hold other work for an install; when he wants the visual version, ask consent to install the Code Goblins build with the command `goblins doctor` prints, then confirm with `goblins doctor`.

## Write it brief

He reads the page to decide, not to learn how you got there.

- Title the page with the decision or the conclusion, and follow it with one sentence on what to do.
- Put the choices and your recommendation next, then the figure, then the evidence.
- One line per point, one fact per line: no paragraphs, no history of the work, no restating what a figure, table or link already shows.
- Evidence goes below the decision as a table or a link to the file, pull request or issue, never written out.
- Quote his words in a line, not a block.
- Keep the text above the evidence, figure labels aside, under 300 words; cut a point before you shorten every point.

## Draw what connects

A review of architecture, a flow, or how parts connect carries a figure, drawn the way an infrastructure diagram tool such as TerraVision renders a system from its Terraform code: from the source, never from memory.

- Read the code or configuration first, and draw only what it shows: every node a real part under the name the code gives it, every edge a real call, read, write or message found there.
- Group parts inside their boundary, such as a machine, a process, a network or a service, with a Mermaid `subgraph`.
- Label each edge with what moves along it and how, such as `status line, named pipe` or `HTTPS :443`.
- Mark a proposed or changed part with `class <node ids> new` and draw a new edge dashed (`-.->`); say in the caption what the marking means.
- Label a connection you could not confirm as a question, never as fact.
- Under the figure, list the file each part and edge was read from.
- Draw a flow as `flowchart TD` of its real steps, with each branch the code takes.
- Keep a figure to about ten nodes; split a bigger system into an overview and a figure per part.

Follow `lavish-axi playbook diagram`, except that the brief-page rules above win over its explain-from-zero sections, and render every Mermaid figure with the theme-aware snippet `lavish-axi design` prints, never with your own `mermaid.initialize`, `%%{init}%%` line or `classDef` colours.

## Workflow

1. Write the page as HTML under `.lavish/` in the working directory, after reading `lavish-axi playbook <id>` for each playbook `lavish-axi playbook` lists that matches, and `lavish-axi design` for the board look and its pattern markup.
   Keep other assets beside the HTML under relative paths; only the two board stylesheets take a root-absolute path.
2. Check it with `goblins page check <file>`, never in your own browser: it draws the page hidden at a desktop and a phone width, saves a picture of each to read as a file, and lists the layout issues he would see, exiting 1 while there are any; fix them and check again before publishing.
3. Publish it with `goblins review --id <stable-id> --title "<what to look at>" --lavish <file>`, adding `--task <your id>` from a goblin's terminal: the page opens without a browser and its link goes in the Command Center.
4. Keep working: the supervisor polls the page, and what he sends reaches the CEO as a `review` wake, saved whole under `state/reviews/feedback/`.
   Never run `lavish-axi poll` yourself.
5. Apply every queued prompt, refresh the page, and publish it again under a new ID.
6. Run `lavish-axi end <file>` when the review is done, or `lavish-axi export <file> [--out <path>]` for a single-file copy.

## The page

A Scrawl page wears the board's look, so it reads as part of Code Goblins; this needs the Code Goblins build at its floor (`lavish-axi --version`), else deliver text.
Put these two lines in the `<head>` and write plain semantic HTML from the patterns `lavish-axi design` prints under `board_look.patterns`:

```html
<link rel="stylesheet" href="/design/board-tokens.css" />
<link rel="stylesheet" href="/design/board-page.css" />
```

Add CSS only for what the patterns lack, with every colour from the tokens (`var(--accent-green)`, `var(--mint)`, `var(--muted)`, `var(--glass-border)`, `var(--amber)`, `var(--red)`).
A page that shows another product's UI wears that product's design.

### Choices

When the page asks him to pick, declare the question as data inside the section it asks about, above that section's evidence, never all at the end; Scrawl draws who asks, a radio list with the recommended option first and marked, Other for his own words, and Send decision.

```html
<script type="application/json" data-lavish-choices>
  {
    "id": "poll-timeout",
    "asker": "your task id",
    "question": "Fix the poll timeout next, or keep 300 s?",
    "options": ["Fix it next", "Keep 300 s"],
    "recommended": "Fix it next"
  }
</script>
```

When the page lays out the options as cards of its own, mark them instead of letting Scrawl draw them a second time: `data-lavish-choices-for` with the question's `id` on the element that holds them, and `data-lavish-choice` with each option exactly as declared on its card, every option once.
Those cards become the answer, one radio group he picks from by click, tap or keyboard, with Send, End and Other right after them, and Scrawl draws no separate question card for it.
A group that misses an option, names one twice or names one the question does not declare is left as it is, and Scrawl draws the question card as above.

```html
<script type="application/json" data-lavish-choices>
  { "id": "poll-timeout", "asker": "your task id", "question": "Fix the poll timeout next, or keep 300 s?",
    "options": ["Fix it next", "Keep 300 s"], "recommended": "Fix it next" }
</script>
<section class="compare" data-lavish-choices-for="poll-timeout">
  <article class="card option recommended" data-lavish-choice="Fix it next">
    <h3>Fix it next <span class="recommendation">Recommended</span></h3>
    <p>Polls stop timing out on slow links.</p>
  </article>
  <article class="card option" data-lavish-choice="Keep 300 s"><h3>Keep 300 s</h3><p>No change.</p></article>
</section>
```

- Two to four options, each the answer itself as a short phrase, never a bare letter, with `recommended` equal to one; several questions are several declarations, each in its own section with its own `id`.
- His pick reaches the CEO as the exact option text, or his words for Other; relay it to the goblin unchanged.
- Never build your own answer form, notes box, dropdown or send button, and never ask the same thing again with `goblins question`: the page is the one place he answers, and anything else he wants to say goes in Scrawl's conversation box or a comment on the page.

## A goblin's page

Nobody polls a page themselves: a poll takes his feedback where only the poller sees it.
A goblin that needs his answer on a page opens it with `lavish-axi <file> --no-open` and waits with `goblins notify <id> --waiting-on overlord "<why>" --lavish <file>`.
The page's link goes on the wait's Command Center item, the supervisor polls it, and his reply reaches the CEO as a `review` wake; relay it with `goblins send`.
While AFK mode is on, the same wait is the goblin's question to the CEO, with the page's link and its declared choices, answered with `goblins answer`.
A goblin's page that needs no answer is reported with `goblins present`.

## The supervisor's poll

- `goblins serve` runs one bounded `lavish-axi poll` at a time for each open item that names a page, and stops it when the item closes.
- A poll's feedback is delivered once, so a second poll would take his answer where no wake reaches it.
- Send & End ends the session and its feedback arrives the same way; reopen it with `--reopen` only when he asks for another look.

## Sharing

`lavish-axi share` publishes the page to a third-party host (ht-ml.app), **public by default**.
Share only when he asks, and confirm public or `--private` first; a private share's password is a shared secret, so hand it over with the URL.

## Ownership

This repository owns this skill: it carries the CEO's rules around the tool, and `lavish-axi --help` holds the tool's command reference.
