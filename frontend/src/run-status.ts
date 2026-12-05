import type { HostedChecks, Task, TreeNode, VerifyRun } from "./types.ts";
import { hostedChecksLook } from "./hosted-checks.ts";
import { GATE_RUN, GATE_STEPS, isInLine, taskColumn } from "./workflow.ts";

// RunLine is the line at the end of a goblin's session while a run of its
// runs: what runs, and how far it got.
export interface RunLine { head: string; progress: string }

// RunStatus is what a goblin's status says of its run: the words, the phase
// they are drawn in, and the session's run line while it runs.
export interface RunStatus { text: string; phase: string; run?: RunLine }

// What each tier of goblins verify tests, in his words.
const TIERS: Record<string, string> = { fast: "quick tests", full: "full tests", deep: "deep tests" };
const tierWords = (tier: string) => TIERS[tier] || tier + " tests";

// runClock is how long a run has run, or ran, in the board's plain words:
// under 1 min, 12 min, 1 h 15 min.
export function runClock(from: number, to: number): string {
  const minutes = Math.max(0, Math.floor((to - from) / 60_000));
  if (minutes < 1) return "under 1 min";
  if (minutes < 60) return minutes + " min";
  const hours = Math.floor(minutes / 60), rest = minutes % 60;
  return hours + " h" + (rest ? " " + rest + " min" : "");
}

// moment is a timestamp's milliseconds, 0 when it names none.
const moment = (at: string) => {
  const parsed = at && !at.startsWith("0001") ? Date.parse(at) : NaN;
  return Number.isFinite(parsed) ? parsed : 0;
};

// since is how long a run has run at now, empty when its start is unknown.
const since = (at: string, now: number) => moment(at) ? runClock(moment(at), now) : "";

// isRunShown says a live goblin's status may say what its run does: it works,
// its session is quiet, its gate reviews it, or it waits on CI, its gate or
// memory past the machine's line. A question, a wait on him or another
// goblin, a pause, a start or a place in the machine's line says that instead
// (#3368).
export function isRunShown(task: Task): boolean {
  if (task.starting || task.archived || taskColumn(task) !== "In progress" || isInLine(task)) return false;
  if (["working", "active", "idle", "review"].includes(task.phase)) return true;
  return task.phase === "waiting" && (task.waiting_on === "ci" || task.waiting_on === "memory" || GATE_RUN.test(task.waiting_on));
}

const ciRunning = (checks: HostedChecks, now: number): RunStatus => {
  if (checks.state === "waiting") return { text: "CI waiting for runners", phase: "pr-pending", run: { head: "CI waiting for runners", progress: "" } };
  if (checks.state === "incomplete") return { text: "CI checks incomplete", phase: "pr-pending" };
  const done = checks.done + " of " + checks.checks + " checks";
  return { text: "CI running, " + done, phase: "pr-pending", run: { head: "CI running", progress: [done + " done", since(checks.started, now)].filter(Boolean).join(" · ") } };
};

const gateEnded = (gate: TreeNode): RunStatus => {
  const step = gate.label.startsWith("Gate: ") ? gate.label.slice("Gate: ".length) : "";
  if (gate.state === "done") return { text: gate.label, phase: "pr-passed" };
  return { text: step ? "Gate failed at " + (GATE_STEPS[step] || step) : gate.label, phase: "pr-failed" };
};

const verifyEnded = (verify: VerifyRun): RunStatus => {
  const tests = tierWords(verify.tier), words = tests[0].toUpperCase() + tests.slice(1);
  const started = moment(verify.started), ended = moment(verify.ended);
  const took = started && ended ? runClock(started, ended) : "";
  if (verify.status === "passed") return { text: words + " passed" + (took ? " in " + took : ""), phase: "pr-passed" };
  if (verify.status === "not_run") return { text: words + " did not run", phase: "pr-cancelled" };
  return { text: words + " failed" + (took ? " after " + took : ""), phase: "pr-failed" };
};

// runStatus is what a goblin's run says at now: its gate run, its goblins
// verify tier or the CI on its pull request while one runs, the gate first,
// and its CI in place of its gate's CI step. Once none runs, how the newest
// of them ended, when that was after the goblin last reported, and else
// nothing, so the goblin's own status stands.
export function runStatus(task: Task, now: number): RunStatus | undefined {
  const gate = task.tree?.children.find((node) => node.kind === "gate");
  const verify = task.tree?.verify;
  const checks = task.pr ? task.hosted_checks : undefined;
  const isCiRunning = checks?.state === "pending" || checks?.state === "waiting" || checks?.state === "incomplete";
  if (gate?.state === "working") {
    const step = gate.label.replace(/^Gate: /, "");
    if (step === "ci" && checks && isCiRunning) return ciRunning(checks, now);
    const head = "In review gate: " + (GATE_STEPS[step] || step), clock = since(gate.started, now);
    return { text: [head, clock].filter(Boolean).join(", "), phase: "pr-pending", run: { head, progress: [clock && clock + " so far", gate.last_line].filter(Boolean).join(" · ") } };
  }
  if (verify?.status === "running") {
    const head = "Verifying, " + tierWords(verify.tier), clock = since(verify.started, now);
    return { text: [head, clock].filter(Boolean).join(", "), phase: "pr-pending", run: { head, progress: clock && clock + " so far" } };
  }
  if (checks && isCiRunning) return ciRunning(checks, now);
  const ended: { at: number; status: RunStatus }[] = [];
  if (gate && (gate.state === "done" || gate.state === "failed")) ended.push({ at: moment(gate.finished), status: gateEnded(gate) });
  if (verify) ended.push({ at: moment(verify.ended), status: verifyEnded(verify) });
  if (checks && ["passed", "failed", "cancelled"].includes(checks.state)) {
    const look = hostedChecksLook(checks, task.pr);
    ended.push({ at: moment(checks.ended), status: { text: look.text, phase: "pr-" + look.tone } });
  }
  const reported = moment(task.reported_at ?? "");
  return ended.filter((run) => run.at > reported).sort((one, other) => other.at - one.at)[0]?.status;
}
