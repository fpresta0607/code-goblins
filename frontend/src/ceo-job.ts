import type { CeoJob, MergeTrain, Task } from "./types";
import type { IconName } from "./Icon";
import type { Tone } from "./merge-train.ts";
import { ago } from "./browser-logins.ts";
import { elapsed } from "./claude-transcript.ts";
import { GATE_STEPS } from "./workflow.ts";

// CeoJobLook is how a CEO job shows: what the job does, as a verb, with its
// icon, the project it is for, where it stands in its tone, the same as one
// line on its merge train's card, the command the CEO ran and, while it runs,
// the command that ends it, which stay in a Details fold.
export interface CeoJobLook { title: string; icon: IconName; project: string; status: string; tone: Tone; line: string; command: string; stop: string }

// How long a job that ended still says so on the card of the work it acted
// on, before that card is the work's alone again.
export const ENDED_SHOWN_MS = 10 * 60_000;

// What each kind of job does, by its command's leading words, and what it
// did once it finished: ceoJobOf in cmd/goblins/ceo_job.go names the commands
// that run as jobs.
interface Kind { title: string; done: string; icon: IconName }
const KINDS: (Kind & { words: string[] })[] = [
  { words: ["pipeline", "run"], title: "Starting the checks", done: "Started the checks", icon: "shield" },
  { words: ["pipeline", "validate-authored"], title: "Checking the work again", done: "Checked the work again", icon: "refresh" },
  { words: ["pipeline", "validate-terminal"], title: "Checking the work again", done: "Checked the work again", icon: "refresh" },
  { words: ["pr", "train"], title: "Landing the merge train", done: "Landed the merge train", icon: "merge" },
  { words: ["memory", "sync"], title: "Syncing memory", done: "Synced memory", icon: "database" },
  { words: ["memory", "lesson", "accept"], title: "Saving a lesson", done: "Saved a lesson", icon: "database" },
  { words: ["memory", "scope"], title: "Sorting memory", done: "Sorted memory", icon: "database" },
];

// A respond's kind is its action's.
function respondKind(args: string[]): Kind {
  const at = args.findIndex((arg) => /^--?action(=|$)/.test(arg));
  const action = at < 0 ? "" : args[at].includes("=") ? args[at].slice(args[at].indexOf("=") + 1) : args[at + 1] ?? "";
  if (action === "approve") return { title: "Approving a step", done: "Approved a step", icon: "check" };
  if (action === "fix") return { title: "Sending it back for fixes", done: "Sent it back for fixes", icon: "wrench" };
  return { title: "Answering the checks", done: "Answered the checks", icon: "comment" };
}

// How a job ended whose runner did not say how its command ended, by the exit
// package ceojob gives it: lost, stopped with goblins job stop, or ended by
// the supervisor past its limit.
const UNSAID_ENDS: Record<number, { text: string; tone: Tone }> = {
  [-1]: { text: "Ended unexpectedly", tone: "failed" },
  [-2]: { text: "Stopped", tone: "cancelled" },
  [-3]: { text: "Stopped at its time limit", tone: "failed" },
};

const inSentence = (text: string) => text.charAt(0).toLowerCase() + text.slice(1);

// How long a job has run, as a work card's line says it: under 1 min, 12 min,
// 1 h 15 min.
function jobClock(from: number, to: number): string {
  const minutes = Math.max(0, Math.floor((to - from) / 60_000));
  if (minutes < 1) return "under 1 min";
  if (minutes < 60) return minutes + " min";
  const hours = Math.floor(minutes / 60), rest = minutes % 60;
  return hours + " h" + (rest ? " " + rest + " min" : "");
}

// The project a merge train's job lands, the last part of the project or path
// it names, empty for any other job.
function trainProject(job: CeoJob): string {
  if (job.args[0] !== "pr" || job.args[1] !== "train") return "";
  return (job.args[2] ?? "").split(/[\\/]/).filter(Boolean).at(-1) ?? "";
}

// How a job ended, or "Running for" how long it has run.
function jobEnd(job: CeoJob, now: number): { status: string; tone: Tone } {
  if (job.state === "running") return { status: "Running for " + elapsed(job.started, now), tone: "pending" };
  const end = UNSAID_ENDS[job.exit] ?? (job.exit === 0 ? { text: "Finished", tone: "passed" } : { text: "Failed", tone: "failed" });
  return { status: [end.text, ago(job.ended, now)].filter(Boolean).join(" "), tone: end.tone };
}

// ceoJobLook says in plain words what a CEO job does and for whom, and where
// it stands, its line on a train's card saying what the CEO did once it
// finished, or how what it was doing ended. Its command quotes an argument that is empty or holds a space or
// a quote, as ceojob's Command quotes it.
export function ceoJobLook(job: CeoJob, now: number): CeoJobLook {
  const command = ["goblins", ...job.args.map((arg) => (arg === "" || /[\s"]/.test(arg) ? JSON.stringify(arg) : arg))].join(" ");
  const kind = job.args[0] === "pipeline" && job.args[1] === "respond" ? respondKind(job.args)
    : KINDS.find((known) => known.words.every((word, index) => job.args[index] === word)) ?? { title: "Running a command", done: "Ran a command", icon: "terminal" as const };
  const { status, tone } = jobEnd(job, now), doing = "CEO " + inSentence(kind.title);
  const look = { title: kind.title, icon: kind.icon, project: trainProject(job), status, tone, command };
  if (job.state === "running") return { ...look, line: doing + ", " + jobClock(Date.parse(job.started), now), stop: "goblins job stop " + job.id };
  if (job.exit === 0) return { ...look, line: ["CEO " + inSentence(kind.done), ago(job.ended, now)].filter(Boolean).join(" "), stop: "" };
  return { ...look, line: kind.title + " " + inSentence(status), stop: "" };
}

// ceoVerification is a goblin's one status while the CEO's job on its task
// runs and a short while after: CEO verification, saying what it verifies,
// the gate step its task waits at, and for how long, or how it ended (#3383).
export function ceoVerification(job: CeoJob, task: Pick<Task, "gate_step">, now: number): { text: string; tone: Tone } {
  const step = GATE_STEPS[task.gate_step];
  if (job.state === "running") return { text: "CEO verifying " + (step || "the work") + ", " + jobClock(Date.parse(job.started), now), tone: "pending" };
  const { status, tone } = jobEnd(job, now);
  return { text: "CEO verification " + inSentence(status), tone };
}

// The work a job acts on, whose card shows it: the goblin's task it names
// while the board holds it, or the merge train of the project it lands, by
// that project's repository, else by a repository of its name: the one
// testing now, else the first that started while the job ran. A job on
// neither keeps a card of its own.
export function ceoJobWork(job: CeoJob, tasks: Task[], trains: MergeTrain[], projects: { name: string; repository: string }[]): { task?: Task; train?: MergeTrain } {
  const task = job.subject ? tasks.find((each) => each.id === job.subject) : undefined;
  if (task) return { task };
  const project = trainProject(job).toLowerCase();
  if (!project) return {};
  const repository = projects.find((each) => each.name.toLowerCase() === project)?.repository.toLowerCase();
  const ours = trains.filter((train) => repository ? train.repository.toLowerCase() === repository : train.repository.split("/").at(-1)?.toLowerCase() === project);
  const ended = job.state === "running" ? Infinity : Date.parse(job.ended);
  const during = ours.filter((each) => Date.parse(each.started) >= Date.parse(job.started) && Date.parse(each.started) <= ended).sort((one, other) => Date.parse(one.started) - Date.parse(other.started));
  const train = ours.find((each) => each.state === "testing") ?? during[0];
  return train ? { train } : {};
}

// isOnWorkCard says a job on a goblin's task or a train still shows on its
// card: while it runs, and for a short while once it ended.
export function isOnWorkCard(job: CeoJob, now: number): boolean {
  return job.state === "running" || now - Date.parse(job.ended) < ENDED_SHOWN_MS;
}

// The job a goblin's card shows on its status line: of those on its task, the
// newest that runs, or else the newest that ended a short while ago.
export function ceoJobOnTask(task: Pick<Task, "id">, jobs: CeoJob[], now: number): CeoJob | undefined {
  const on = jobs.filter((job) => job.subject === task.id && isOnWorkCard(job, now)).sort((one, other) => Date.parse(other.started) - Date.parse(one.started));
  return on.find((job) => job.state === "running") ?? on[0];
}
