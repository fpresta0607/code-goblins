import type { CIUsual, PauseCondition, Task, Wait } from "./types.ts";
import { cardDate } from "./cards.ts";
import { webAddresses } from "./messageText.ts";

// What the board says about a task, in words a person reads: the goblins and
// the supervisor write for the fleet, with state words, semicolon chains,
// hashes, paths and links, and those records stay as they are. The board
// translates them as it shows them, and keeps the words it changed one click
// away behind Details.

// A backlog row's title, and the note on what it waits for, can end with the
// harness it runs in, as "; Claude Code", which the card's harness mark
// already shows.
const HARNESS_SUFFIX = /;\s*(?:Claude Code|Codex|Pi|Kimi)\s*$/i;

export function withoutHarness(text: string): string {
  return text.replace(HARNESS_SUFFIX, "").trim();
}

// taskName is what a task works on: its title, else its id.
export function taskName(task: Pick<Task, "id" | "title">): string {
  return withoutHarness(task.title) || task.id;
}

// goblinName is how the board calls a goblin: its name and title, as "Jerry -
// Code Designer", once it has one, else what it works on.
export function goblinName(task: Pick<Task, "id" | "title" | "goblin_name" | "goblin_title">): string {
  return task.goblin_name ? [task.goblin_name, task.goblin_title].filter(Boolean).join(" - ") : taskName(task);
}

// terminalOf names a goblin's terminal to the CEO: by the goblin and its task,
// since a report that says only "a goblin's terminal" names none of them.
export function terminalOf(task: Pick<Task, "id" | "title" | "goblin_name" | "goblin_title">): string {
  return "the terminal of " + goblinName(task) + " (" + task.id + ")";
}

// A goblin's report starts with its state, which the status above it says.
const STATE_WORD = /^(?:(?:working|blocked|failed|done|lifecycle-[a-z]+):|waiting on [^\s:]+:|Waiting on the CEO:)\s*/;

export function reportBody(report: string): string {
  const body = report.replace(STATE_WORD, "").trim();
  // A done report names only its pull request, which its badge links.
  return /^PR https:\/\/\S+$/.test(body) ? "" : body;
}

const HEX = "(?=[0-9a-f]*\\d)(?=[0-9a-f]*[a-f])[0-9a-f]{7,40}";
// A commit hash goes with the word that points at it, and one alone in
// brackets with its brackets; one inside a file name stays in the name.
const HASH = new RegExp(`(?:\\s+(?:at|to|from|as|of))?\\s+${HEX}(?![\\w-]|\\.\\w)|\\s*\\(${HEX}\\)`, "g");
// A pull request's link reads as PR and its number, said once where the
// words before the link already say PR.
const PULL_REQUEST = /(?:\bPR\s+)?https:\/\/github\.com\/[^\s/]+\/[^\s/]+\/pull\/(\d+)[^\s)]*/g;
const ISSUE = /(?:\b[Ii]ssue\s+)?https:\/\/github\.com\/[^\s/]+\/[^\s/]+\/issues\/(\d+)[^\s)]*/g;
const RUN = /https:\/\/github\.com\/[^\s/]+\/[^\s/]+\/actions\/runs\/[^\s)]*/g;
const LINK = /https?:\/\/([^\s/)]+)[^\s)]*/g;
// A Windows path, or a path of at least two slashes or one ending in a file
// name; a date or a branch name is neither.
const WINDOWS_PATH = /\b[A-Za-z]:\\[^\s;,)"']*/g;
const SLASH_PATH = /(?<![\w:/.-])(?:\.{1,2}\/|\/)?(?:[\w.-]+\/){2,}[\w.-]*|(?<![\w:/.-])[\w.-]+\/[\w-]+\.[A-Za-z]\w{0,4}\b/g;

// lastName is the name a path ends with, keeping a sentence's full stop out
// of it; a date written with slashes has no letter and stays as it is.
function lastName(path: string): string {
  if (!/[A-Za-z]/.test(path)) return path;
  const stop = /\.$/.test(path) ? "." : "";
  const name = path.slice(0, path.length - stop.length).split(/[\\/]/).filter(Boolean).at(-1) || "";
  return name + stop;
}

// A question's options, which a report's plain sentence leaves out.
const OPTIONS = /\s+options:\s[\s\S]*$/;

function tidy(text: string): string {
  return text.replace(OPTIONS, "")
    .replace(PULL_REQUEST, "PR #$1").replace(ISSUE, "issue #$1").replace(RUN, "a CI run").replace(LINK, "$1")
    .replace(WINDOWS_PATH, lastName).replace(SLASH_PATH, lastName)
    .replace(HASH, "")
    .replace(/\s+/g, " ").replace(/\(\s*\)/g, "").replace(/\(\s+/g, "(").replace(/\s+\)/g, ")").replace(/\s+([,.;:!?])/g, "$1").trim();
}

// A sentence starts with a capital unless its first word is a name, such as
// a task id or a file name, and ends with its punctuation.
function sentence(text: string): string {
  const trimmed = text.trim().replace(/[,;:]$/, "");
  if (!trimmed) return "";
  const cased = /^[a-z]+(?:\s|$)/.test(trimmed) ? trimmed[0].toUpperCase() + trimmed.slice(1) : trimmed;
  return /[.!?…]$/.test(cased) ? cased : cased + ".";
}

// plainText is raw text in sentence case, one sentence where a semicolon
// chained two, with no hash, path or link in its prose.
export function plainText(raw: string): string {
  return tidy(raw).split(/;\s+/).map(sentence).filter(Boolean).join(" ");
}

// A link a plain sentence says by a word or two: the words plainText put in
// place of an address, and the address, which the panel links them to.
export interface SaidLink { label: string; address: string }

// saidLinks are raw text's addresses, each with the words plainText says it
// by, in the order the text names them. Each address ends where the board's
// links end one (webAddresses), and its words are what tidy puts in its place.
export function saidLinks(raw: string): SaidLink[] {
  return [...raw.replace(OPTIONS, "").matchAll(LINK)].flatMap((match) => {
    const address = webAddresses(match[0])[0]?.address;
    return address ? [{ label: match[0].replace(PULL_REQUEST, "PR #$1").replace(ISSUE, "issue #$1").replace(RUN, "a CI run").replace(LINK, "$1"), address }] : [];
  });
}

// finishedEvidence is what says a queued task already finished, as one plain
// sentence under its status. The supervisor writes it for the CEO,
// as "Already finished: its pull request merged (...); it never starts again
// by itself. Move its row to ## Done, or queue new work under a new id": the
// status says the first of that and the last is the CEO's next step, so the
// line says the evidence between them.
export function finishedEvidence(finished: string): string {
  return plainText(finished.replace(/^Already finished:\s*/, "").replace(/;\s*it never starts again by itself\.[\s\S]*$/, ""));
}

// summary is a text's whole sentences up to limit characters, and at least
// its first, which a runaway one has cut at a word.
export function summary(text: string, limit = 280): string {
  let kept = "";
  for (const part of text.split(/(?<=[.!?])\s+/)) {
    const next = kept ? kept + " " + part : part;
    if (next.length > limit) {
      if (kept) break;
      return part.slice(0, part.lastIndexOf(" ", limit - 1)).replace(/[,;:]$/, "") + "…";
    }
    kept = next;
  }
  return kept;
}

// A list item is a short label: a path, a hash, a process id and anything
// after a semicolon are left to Details.
export function listItem(item: string): string {
  const label = item.split(";")[0].replace(WINDOWS_PATH, "").replace(SLASH_PATH, "").replace(/\bpid \d+\b/g, "");
  return sentence(tidy(label)).replace(/\.$/, "");
}

// Windows can take a while to end a stopped goblin's programs; the sentence
// names them, never their process ids.
export function teardownSentence(labels: string[]): string {
  const names = [...new Set(labels.map((label) => label.replace(/\s+pid \d+$/, "")))];
  if (!names.length) return "";
  return "Windows is still closing " + (names.length === 1 ? names[0] : names.slice(0, -1).join(", ") + " and " + names.at(-1)) + ".";
}

// A title read inside a sentence starts with a small article.
const inSentence = (title: string) => title.replace(/^(?:A|An|The)\b/, (article) => article.toLowerCase());

// A resume or start time reads as a card's date does.
function when(at: string): string {
  const date = new Date(at);
  return Number.isFinite(date.getTime()) ? cardDate(date, Date.now()) : "its set time";
}

// A resume time inside a sentence: at a time today, on a weekday or a date.
const atOrOn = (at: string) => (new Date(at).toDateString() === new Date().toDateString() ? "at " : "on ") + when(at);

// pausedWithParent is the parent a helper was paused with, which resumes the
// helper once it runs again, or nothing for any other task.
export function pausedWithParent(task: Task, tasks: Task[]): Task | undefined {
  return task.lifecycle?.with_parent ? tasks.find((other) => other.id === task.parent) : undefined;
}


// What a paused goblin waits for and that it resumes by itself, from its
// pause's condition, or for a helper the Overlord paused with its parent,
// from that parent.
function resumes(pause: PauseCondition | undefined, tasks: Task[], parent?: Task): string {
  const byItself = "It resumes by itself ";
  const [kind, target] = pause?.until.split(/:(.*)/s) || [];
  if (parent && pause?.reason === "overlord") return byItself + "when " + inSentence(goblinName(parent)) + " runs again.";
  switch (pause?.reason) {
    case "memory": return byItself + "once 5 GB of memory is free.";
    case "allowance": return byItself + "when the allowance resets " + atOrOn(pause.until) + ".";
    case "restart": return byItself + "after the PC restarts.";
    case "quit": return byItself + "once Code Goblins opens again.";
    case "handoff": return "Its handoff did not finish, and Resume brings it back without one.";
    case "question": return byItself + "when you answer its question.";
    case "ci": return byItself + "when its CI run finishes.";
    case "deploy": return byItself + "when its deploy finishes.";
    case "dependency": {
      if (kind === "pr") return byItself + "when " + plainText(target).replace(/\.$/, "") + " merges.";
      if (kind === "date") return byItself + atOrOn(target) + ".";
      const awaited = tasks.find((candidate) => candidate.id === target);
      return byItself + "when " + (awaited ? inSentence(goblinName(awaited)) : "the task it waits on") + " finishes.";
    }
  }
  return "It stays paused until you resume it.";
}

// What a paused goblin says on its card and its panel:
// Paused and what resumes it, in a few words, once; the panel says it in a
// sentence behind Details. A pause is on the bench, never a wait, so it
// never reads Waiting (the Overlord, 2026-10-16), and it names what brings
// the goblin back, never only why it stopped, so a goblin the memory reaper
// stopped never reads like a live one waiting its turn for the machine
// (#1924). A CI or deploy pause names how long the repository's runs usually
// take. A pause on a goblin names the goblin alone, as Paused until Benny
// delivers, without its title (the CEO's decision 1008011, 2026-10-17). A
// handoff pause reads as one only while nothing is published: once its
// packet is out the goblin reads In the cloud (see taskStatus).
export function pauseStatus(pause: PauseCondition | undefined, tasks: Task[], usual: CIUsual[], parent?: Task): string {
  const [kind, target] = pause?.until.split(/:(.*)/s) || [];
  switch (pause?.reason) {
    case "memory": return "Paused until memory frees";
    case "allowance": return "Paused until the allowance resets";
    case "restart": return "Paused until after the restart";
    case "quit": return "Paused until Code Goblins opens again";
    case "handoff": return "Paused for a cloud handoff";
    case "overlord": return parent ? "Paused until " + (parent.goblin_name || goblinName(parent)) + " resumes" : "Paused until you resume it";
    case "question": return "Paused until you answer";
    case "ci": case "deploy": {
      const minutes = usualMinutes(usual, repositoryOf(target.split("@")[0]), pause.reason);
      return "Paused until " + (pause.reason === "ci" ? "CI" : "its deploy") + " finishes" + (minutes ? `, usually ${minutes} min` : "");
    }
    case "dependency": {
      if (kind === "pr") return "Paused until " + plainText(target).replace(/\.$/, "") + " merges";
      if (kind === "date") return "Paused until " + when(target);
      const awaited = tasks.find((candidate) => candidate.id === target);
      return "Paused until " + (awaited ? awaited.goblin_name || goblinName(awaited) : "another task") + " delivers";
    }
  }
  return "Paused until you resume it";
}

// What a queued row says in place of Queued while it waits, on its card, its
// panel and its Start, in a few words: the first thing it waits for, a task by
// its goblin's name, and how many more there are.
export function waitStatus(task: Task, tasks: Task[] = []): string {
  const [first, ...rest] = task.waits;
  if (!first) return "";
  return waitWords(first, tasks) + (rest.length ? `, and ${rest.length} more` : "");
}

function waitWords(wait: Wait, tasks: Task[]): string {
  if (wait.problem) return wait.problem;
  switch (wait.kind) {
    case "time": return "Starts " + when(wait.until);
    case "memory": return `Waits for ${Number((wait.bytes / 2 ** 30).toFixed(1))} GB free`;
    case "pr": return "Waits for " + plainText(wait.target).replace(/\.$/, "") + " to merge";
    case "hold": return "Held: " + wait.target;
  }
  const awaited = tasks.find((candidate) => candidate.id === wait.target);
  return "Waits for " + (awaited ? goblinName(awaited) : wait.target);
}

// The owner/name of a GitHub pull request or run URL, as CI durations name it.
function repositoryOf(url: string): string {
  const [, owner, name] = url.match(/^https:\/\/github\.com\/([^/]+)\/([^/]+)\//) || [];
  return owner ? owner + "/" + name : "";
}

// The minutes a repository's runs of one kind usually take, or 0 when none is
// measured.
function usualMinutes(usual: CIUsual[], repository: string, kind: string): number {
  const measured = usual.find((each) => each.repository === repository && each.kind === kind);
  return measured ? Math.max(1, Math.round(measured.seconds / 60)) : 0;
}

const FAILED_ACTION: Record<string, string> = {
  pause: "The pause did not finish, so the goblin is not paused. Its work is kept. Try Pause again.",
  resume: "The goblin did not start again. Its work is kept. Try Resume again.",
  stop: "The stop did not finish. Its work is kept. Try Stop again.",
};

// The same words, give or take a capital and a full stop.
const same = (one: string, other: string) => {
  const bare = (text: string) => text.replace(/\s+/g, " ").replace(/[.!?]$/, "").trim().toLowerCase();
  return bare(one) === bare(other);
};

// reportSaid is a goblin's report as the panel says it, and the report as
// written when the sentence leaves anything out.
export function reportSaid(report: string): { sentence: string; details: string[]; links: SaidLink[] } {
  const body = reportBody(report);
  const sentence = summary(plainText(body));
  return { sentence, details: same(sentence, body) ? [] : [report], links: saidLinks(body) };
}

export interface Summary {
  // sentence is what the panel says under the task's status.
  sentence: string;
  // links are the addresses of the report the sentence says, which it links
  // by the words it says them with.
  links?: SaidLink[];
  // details are the raw words behind Details, empty when the sentence
  // already says them.
  details: string[];
  // isFailure marks a failure, which links to its log.
  isFailure: boolean;
  // isPlain says details is a description written for a person, as a paused
  // goblin's is, which reads as the panel's prose and not as a record.
  isPlain?: boolean;
}

// linksOf gives a summary the links of the report it says, when it has any.
const linksOf = (said: { links: SaidLink[] }) => said.links.length ? { links: said.links } : {};

// taskSummary is the one sentence the panel says under a task's status, which
// never repeats the status: why it failed and what to do, or its goblin's
// latest report. A paused goblin has none, and says what it did behind
// Details.
export function taskSummary(task: Task, tasks: Task[], status = ""): Summary {
  const said = summaryOf(task, tasks);
  const isQuiet = QUIET_STATUSES.has(status) || said.isFailure || task.phase === "failed" || task.lifecycle?.phase === "failed";
  return isQuiet && said.sentence ? { ...said, sentence: "", details: [said.sentence, ...said.details] } : said;
}

// The Overlord, 2026-10-05, on the review of these screens: "dont need text
// under working" and "dont need text under pause fialed". Under Working the
// panel says nothing; what it would say is the first thing behind Details. A
// failure, and a pause, resume or stop that did not finish, says nothing
// either: its error is the CEO's to hear (2026-10-08, "everything error wise
// goes to cfo"), and the panel keeps it behind Details.
const QUIET_STATUSES = new Set(["Working"]);

function summaryOf(task: Task, tasks: Task[]): Summary {
  const record = task.lifecycle;
  const teardown = teardownSentence(task.teardown);
  const join = (...sentences: string[]) => sentences.filter(Boolean).join(" ");
  // A pause or stop someone asked for that did not finish is no failure of
  // the goblin's; a goblin that did not start again is.
  if (record?.phase === "failed" && FAILED_ACTION[record.action]) return { sentence: join(FAILED_ACTION[record.action], teardown), details: [...record.problems, ...task.teardown], isFailure: record.action === "resume" };
  // A paused goblin's status already says why it waits and what resumes it,
  // so no line under it does (the Overlord, 2026-10-09: "in paused goblin
  // panels the highlight line, it's not needed to be presented"). Its Details
  // is one description for a person: what it last reported itself, what it
  // waits for, and what Windows still closes ("a well written, proper case,
  // human readable little description about what that agent did or is
  // doing"). What its pause could not do is the CEO's to hear, in the
  // pause's own report, and never the panel's to show.
  if (task.phase === "paused") {
    const waits = task.cloud_handoff ? "It comes back when you bring back its cloud work from the Command Center, and Resume goes on without that work." : resumes(record?.pause, tasks, pausedWithParent(task, tasks));
    const report = reportSaid(task.last_report || "");
    const description = join(report.sentence, waits, teardown);
    return { sentence: "", details: description ? [description] : [], isFailure: false, isPlain: true, ...linksOf(report) };
  }
  if (["pausing", "resuming", "stopping", "stopped"].includes(task.phase)) return { sentence: "", details: task.teardown, isFailure: false };
  // A task placed on another machine has no log on this PC: its status says
  // where it stands there, and Details what its start there said.
  if (task.machine) return { sentence: "", details: task.start_error ? [task.start_error] : [], isFailure: false };
  // A queued task's status says it all; the Overlord wants no wait line. Why
  // its last start failed is behind Details, and the CEO was told.
  if (task.phase === "queued") return { sentence: "", details: task.start_error && !task.starting ? [task.start_error] : [], isFailure: false };
  // A failed or blocked task with no report of its own says its evidence.
  const said = reportSaid(reportBody(task.activity) || !["failed", "blocked"].includes(task.phase) ? task.activity : task.reason);
  return { sentence: join(said.sentence, teardown), details: [...said.details, ...task.teardown], isFailure: task.phase === "failed", ...linksOf(said) };
}
