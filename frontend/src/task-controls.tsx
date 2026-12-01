import { useRef, useState } from "react";
import { object, type Snapshot, type Task } from "./types";
import type { CardStart } from "./useStart";
import { message, reportToCeo, request } from "./api";
import { queueBlock } from "./start";
import { Icon } from "./Icon";
import { StopTaskDialog } from "./stop-task-dialog";
import { withoutHarness } from "./task-words";
import { taskColumn } from "./workflow";
import { isOnItsWay, recordClick } from "./use-task-clicks";

// A task's controls, the labelled buttons of its panel's action row, where
// start starts a queued task. A queued task has not started, so it is
// removed rather than stopped. While an update of a live goblin's harness
// waits, Update restarts it onto it, on its own conversation, at the end of
// its turn; pressed again before then it takes the press back. Update looks
// like the other controls and shows only while an update waits.
// Hand off sends a running goblin that is no helper to a cloud session
// through goblins handoff, and Resume on a handed-off one goes on without the
// cloud's work through goblins handoff cancel, which the supervisor runs for
// it.
// One click does it: the task's status says Pausing, Resuming or Stopping in
// the frame he clicks, a Resume waits its turn on the supervisor rather than
// being refused, and a click the supervisor refuses goes to the CEO, never
// to a line on the board (the Overlord, 2026-10-08, "i hate yellow text line
// display").
export function TaskControls({ task, snapshot, start }: { task: Task; snapshot: Snapshot; start?: CardStart }) {
  const [confirmation, setConfirmation] = useState<{ generation: string; revision: string } | null>(null);
  const attempt = useRef<{ payload: string; operation: string } | null>(null);
  if (confirmation && (confirmation.generation !== task.generation || confirmation.revision !== task.queue_revision)) setConfirmation(null);
  const isChanging = task.starting || task.switching || ["pausing", "stopping", "resuming"].includes(task.phase);
  const isQueued = task.phase === "queued";
  // A queued task the supervisor is starting has left Tasks: nothing is left
  // to start.
  const isWaiting = isQueued && taskColumn(task) === "Tasks";
  const isResumeRetry = task.lifecycle?.action === "resume" && ["failed", "resuming"].includes(task.lifecycle.phase);
  const canResume = task.phase === "paused" || isResumeRetry;
  const canPause = !!task.generation && !canResume && !task.archived;
  const canHandOff = canPause && !isQueued && !task.parent;
  const isUpdatePending = task.pending_engine?.when === "update";
  const canUpdate = isUpdatePending || !!task.harness_update && !canResume && !task.archived && !isQueued;
  const update = async () => {
    if (isChanging) return;
    try {
      await request("/api/tasks/engine", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance }, body: JSON.stringify({ task: task.id, generation: task.generation, when: isUpdatePending ? "cancel" : "update" }) });
    } catch (error: unknown) { reportToCeo("the harness update of " + task.id, message(error)); }
  };
  const act = async (action: "pause" | "handoff" | "resume" | "stop") => {
    if (isChanging || isOnItsWay(task.id)) return;
    setConfirmation(null);
    const payload = JSON.stringify({ task: task.id, generation: task.generation, revision: task.queue_revision, action });
    if (attempt.current?.payload !== payload) attempt.current = { payload, operation: crypto.randomUUID() };
    recordClick(task.id, { action, revision: null });
    try {
      const response = object(await request("/api/tasks/lifecycle", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance }, body: JSON.stringify({ task: task.id, generation: task.generation, revision: task.queue_revision, action, operation: attempt.current.operation }) }));
      if (typeof response.revision !== "number") throw new Error("The board did not confirm this action.");
      recordClick(task.id, { action, revision: response.revision });
      attempt.current = null;
    } catch (error: unknown) {
      recordClick(task.id, null);
      reportToCeo("the " + action + " of " + task.id, message(error));
    }
  };
  // A card in Completed has nothing running to pause or stop, whatever
  // session its goblin left before cleanup retires it, and a task placed on
  // another machine is that machine's to change.
  if (taskColumn(task) === "Completed" || task.machine) return null;
  const name = withoutHarness(task.title) || task.id;
  const end = isQueued ? "Remove" : "Stop";
  const face = (action: string, tone = "") => ({
    className: "labelled-button" + tone,
    "aria-label": action + " " + name,
  });
  return <>
    <div className="task-controls" role="group" aria-label={"Controls for " + name}>
      {isWaiting && start && !queueBlock(task) && <button {...face("Start")} aria-disabled={!!start.blocked || isChanging} onClick={() => { if (!isChanging) start.onStart(); }}><Icon name="play" /><span>Start</span></button>}
      {canUpdate && <button className="labelled-button" aria-label={(isUpdatePending ? "Cancel the update of " : "Update ") + name} disabled={isChanging} onClick={() => void update()}><Icon name={isUpdatePending ? "clock" : "download"} /><span>{isUpdatePending ? "Cancel update" : "Update"}</span></button>}
      {canPause && <button {...face("Pause")} disabled={isChanging} onClick={() => void act("pause")}><Icon name="pause" /><span>Pause</span></button>}
      {canHandOff && <button {...face("Hand off")} disabled={isChanging} onClick={() => void act("handoff")}><Icon name="cloud" /><span>Hand off</span></button>}
      {canResume && <button {...face("Resume")} {...task.cloud_handoff ? { "data-tip": "Goes on without the cloud's work" } : {}} aria-disabled={isChanging} onClick={() => { if (!isChanging) void act("resume"); }}><Icon name="play" /><span>Resume</span></button>}
      <button {...face(end, " danger")} disabled={isChanging} onClick={() => setConfirmation({ generation: task.generation, revision: task.queue_revision })}><Icon name="trash" /><span>{end}</span></button>
    </div>
    {confirmation && <StopTaskDialog task={task} canPause={canPause} onPause={() => void act("pause")} onStop={() => void act("stop")} onClose={() => setConfirmation(null)} />}
  </>;
}
