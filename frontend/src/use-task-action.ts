import { useRef } from "react";
import { object, type Snapshot, type Task } from "./types";
import { message, reportToCeo, request } from "./api";
import type { TaskAction } from "./task-clicks";
import { isOnItsWay, recordClick } from "./use-task-clicks";

// useTaskAction sends a Pause, Hand off, Resume or Stop of task to the
// supervisor, a Pause with until pausing it until that time (#3427). A retry
// of the same click is the same operation. The click shows on the task in the
// frame he clicks, and one the supervisor refuses goes to the CEO, never to a
// line on the board (the Overlord, 2026-10-08, "i hate yellow text line
// display"). isChanging says the task is changing already, so nothing is sent.
export function useTaskAction(task: Task, snapshot: Snapshot, isChanging: boolean): (action: Exclude<TaskAction, "start">, until?: string) => Promise<void> {
  const attempt = useRef<{ payload: string; operation: string } | null>(null);
  return async (action, until) => {
    if (isChanging || isOnItsWay(task.id)) return;
    const fields = { task: task.id, generation: task.generation, revision: task.queue_revision, action, ...until ? { until } : {} };
    const payload = JSON.stringify(fields);
    if (attempt.current?.payload !== payload) attempt.current = { payload, operation: crypto.randomUUID() };
    recordClick(task.id, { action, revision: null, until });
    try {
      const response = object(await request("/api/tasks/lifecycle", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance }, body: JSON.stringify({ ...fields, operation: attempt.current.operation }) }));
      if (typeof response.revision !== "number") throw new Error("The board did not confirm this action.");
      recordClick(task.id, { action, revision: response.revision, until });
      attempt.current = null;
    } catch (error: unknown) {
      recordClick(task.id, null);
      reportToCeo("the " + action + " of " + task.id, message(error));
    }
  };
}
