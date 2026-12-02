import type { Task } from "./types";
import { Icon } from "./Icon";
import { cardDate, clockText, fullDate } from "./cards";
import { isAwaitingComeback, taskColumn } from "./workflow";

// A goblin's quiet clock, the same on its board card and its canvas card: how
// long its session has run or how long it has waited, or when it paused or
// finished, short as cardDate gives it with the whole date in its tip. A
// queued task the supervisor is starting has waited, and has not run yet.
export function CardClock({ task, now }: { task: Task; now: number }) {
  const column = taskColumn(task), waiting = task.phase === "queued", isPaused = ["paused", "pausing", "resuming"].includes(task.phase);
  const clock = column === "Completed" || isPaused || isAwaitingComeback(task) || waiting && column !== "Tasks" ? "" : clockText(task.since, now, waiting ? "waiting" : "running");
  if (clock) return <span className="card-clock"><Icon name="clock" /><span className="sr-only">{waiting ? "Waiting for" : "Running for"} </span>{clock}</span>;
  const ended = (isPaused || column === "Completed") && task.at ? new Date(task.at) : null;
  if (!ended || !Number.isFinite(ended.getTime())) return null;
  return <span className="card-clock"><Icon name="clock" /><time dateTime={task.at} data-tip={fullDate(ended)}>{cardDate(ended, now)}</time></span>;
}
