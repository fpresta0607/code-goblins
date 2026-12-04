import type { Snapshot, Task } from "./types.ts";
import { hasItemWaitingOnHim } from "./commandQueue.ts";
import { turnStatus } from "./start.ts";
import { pausedWithParent, pauseStatus } from "./task-words.ts";
import { asksOverlord, isAtWork, liveCeoSession, nodeStatus, statusPhase } from "./workflow.ts";
import { isRunShown, runStatus, type RunLine } from "./run-status.ts";
import { ceoJobOnTask, ceoVerification } from "./ceo-job.ts";
import { trainStatus } from "./pull-request-test.ts";

// A task's status: the words it reads and the phase its dot is drawn in.
// isRun says they are its run's, which its session's header shows too, and
// run is the line at the end of its session while that run runs.
// isVerification says the run is the CEO's verification of its work.
export interface TaskStatus { text: string; phase: string; isRun?: boolean; run?: RunLine; isVerification?: boolean }

// How long after its session starts a goblin the supervisor has no evidence
// of yet still reads as starting. goblins spawn ends once its goblin took its
// brief, and its first native activity followed 9 seconds later on a scratch
// board on 2026-10-08: past this, no evidence is worth saying.
const STARTUP_MS = 2 * 60_000;

// isLiveWork says a goblin's status may be the CEO's verification or its merge
// train's: it is at work in In progress and started, it is not stopping and
// no action of its failed, and its pull request has not merged.
const isLiveWork = (task: Task) =>
  isAtWork(task) && !task.starting && !task.merged && !["stopping", "stopped"].includes(task.phase) && task.lifecycle?.phase !== "failed";

// isStartingUp says a goblin is in its first minutes, as of the snapshot's
// own time, with no evidence yet of what it does.
const isStartingUp = (task: Task, snapshot: Snapshot) =>
  !!task.generation && ["unknown", "unavailable"].includes(task.phase) && Date.parse(snapshot.at) - Date.parse(task.since) < STARTUP_MS;

// taskStatus is the one status a task reads, on its card, its panel, its
// terminal pane and its canvas node, all from the same snapshot, so they
// change together and never disagree (the Overlord, 2026-10-08: "status dots
// need to be better synched across pane and panels and boards"). A Start or
// Resume he clicked that waits for memory or disk has not begun and says
// when it runs, a goblin reads Starting from its start until the supervisor
// has evidence of what it does, and a paused goblin says what resumes it, or
// In the cloud once it is handed off to a cloud session with its packet out. A
// goblin whose wait on the Overlord is in his Command Center reads as that
// list's heading does.
// A task placed on another machine reads as the board words it: waiting for
// its machine, starting, running or not started there.
export function taskStatus(task: Task, snapshot: Snapshot): TaskStatus {
  if (task.machine) return { text: task.reason, phase: task.phase };
  const trains = snapshot.merge_trains ?? [], phase = statusPhase(task, trains);
  const waits = turnStatus(task, snapshot.memory, snapshot.disk);
  if (waits) return { text: waits, phase: task.phase };
  if (phase === task.phase && isStartingUp(task, snapshot)) return { text: "Starting", phase: "started" };
  if (phase === "paused" && task.phase === "paused") return { text: task.cloud_handoff ? "In the cloud" : pauseStatus(task.lifecycle?.pause, snapshot.tasks, snapshot.ci_usual, pausedWithParent(task, snapshot.tasks)), phase };
  const isWaitingOnYou = asksOverlord(snapshot, task.id) && hasItemWaitingOnHim(snapshot, task.id);
  // A job the CEO runs on the task, such as an approval of its gate step, is
  // what the goblin's work waits on, so its CEO verification is the run its
  // status says while it runs and a short while after it ended. Else a merge
  // train that carries its pull request says where it stands there, as the
  // train's card does. A wait on him, and a state that ends or holds its
  // work, come first, and the goblin's own run after (#3383).
  if (!isWaitingOnYou && isLiveWork(task)) {
    const now = Date.parse(snapshot.at), job = ceoJobOnTask(task, snapshot.ceo_jobs ?? [], now);
    if (job) {
      const verification = ceoVerification(job, task, now);
      return { text: verification.text, phase: "pr-" + verification.tone, isRun: true, isVerification: true, ...(verification.run ? { run: verification.run } : {}) };
    }
    const onTrain = trainStatus(task, trains);
    if (onTrain) return { text: onTrain.text, phase: "pr-" + onTrain.tone };
  }
  const run = !isWaitingOnYou && [task.phase, "working"].includes(phase) && isRunShown(task) ? runStatus(task, Date.parse(snapshot.at)) : undefined;
  if (run) return { text: run.text, phase: run.phase, isRun: true, ...(run.run ? { run: run.run } : {}) };
  return { text: nodeStatus({ id: task.id, title: task.title, task, relation: "" }, isWaitingOnYou, snapshot.tasks, trains), phase };
}

// ceoStatus is the one status the CEO reads, its session's, in its panel and
// under its picture on Home.
export function ceoStatus(snapshot: Snapshot): TaskStatus {
  if (snapshot.ceo_opening) return { text: "Starting", phase: "started" };
  if (!snapshot.ceo_runs || snapshot.ceo_closed) return { text: "Not running", phase: "ended" };
  const session = liveCeoSession(snapshot);
  return {
    text: nodeStatus({ id: "ceo", title: "CEO", session, relation: "", status: snapshot.registration ? "Registration stale" : session ? undefined : "Supervising" }),
    phase: snapshot.registration ? "stale" : session?.runtime?.state || session?.phase || "working",
  };
}
