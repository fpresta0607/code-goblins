import type { ScheduledAsk, Snapshot, Task } from "./types.ts";
import { cardDate } from "./cards.ts";
import { resumeOrder } from "./start.ts";
import { taskName } from "./task-words.ts";
import { taskColumn } from "./workflow.ts";

export type TaskGroup = "Up next" | "Waiting" | "Scheduled" | "";

// A task's row names its goblin and the goblin's title apart, so the title
// takes a line of its own (#3341), and a task with no goblin yet by what it
// works on.
export interface ScheduleRow { key: string; kind: "Task" | "Ask"; name: string; title: string; when: string; task?: Task; ask?: ScheduledAsk }

// Where a task sits in Tasks (#3119): Scheduled while it is held until a time
// still ahead, Up next while it is queued, in the order the supervisor starts
// the queue, a task held by what it waits on last, and Waiting while its
// goblin is paused, whatever it waits for. A goblin paused until a time that
// is resuming, or whose Resume waits its turn, is Waiting, on top as it
// resumes first. A task outside Tasks has no group.
export function taskGroup(task: Task, now: number): TaskGroup {
  if (taskColumn(task) !== "Tasks") return "";
  if (task.phase === "queued") return startTime(task) > now ? "Scheduled" : "Up next";
  return startTime(task) > now && task.phase !== "resuming" && !task.asked ? "Scheduled" : "Waiting";
}

// The paused goblins Waiting shows, top first as they resume.
export function waiting(snapshot: Snapshot, now: number): Task[] {
  return resumeOrder(snapshot.tasks.filter((task) => taskGroup(task, now) === "Waiting"), snapshot.tasks, now);
}

// A goblin paused until a time still ahead, which opens to its schedule
// rather than its chat (#3427).
export function isTimedPause(task: Task, now: number): boolean {
  return taskGroup(task, now) === "Scheduled" && task.phase !== "queued";
}

// The goblins paused until a time, which the In progress order keeps after
// the waiting goblins, so a drop in In progress or Waiting keeps them.
export function timedPaused(snapshot: Snapshot, now: number): Task[] {
  return snapshot.tasks.filter((task) => isTimedPause(task, now));
}

// The whole queue's order once Up next is dropped in a new order: each place
// an Up next task held takes the next of reordered, and a scheduled task
// keeps its place, since the backlog saves the order of every queued task.
export function queueOrder(queue: string[], reordered: string[]): string[] {
  const next = reordered[Symbol.iterator]();
  return queue.map((id) => reordered.includes(id) ? next.next().value ?? id : id);
}

// When a task held only by time starts: a goblin paused until a date, or a
// queued task whose every wait is a time, at the latest of them. NaN for any
// other task.
export function startTime(task: Task): number {
  if (task.phase === "queued") {
    return task.waits.length && task.waits.every((wait) => wait.kind === "time") ? Math.max(...task.waits.map((wait) => Date.parse(wait.until))) : NaN;
  }
  const pause = task.lifecycle?.pause;
  const [kind, target] = pause?.until.split(/:(.*)/s) || [];
  return pause?.reason === "dependency" && kind === "date" ? Date.parse(target) : NaN;
}

// A start time in the owner's own time zone: the time today, the weekday and
// time within the week, else the date and time, such as "Fri 11:00 PM".
export function startsAt(at: string, now: number): string {
  const date = new Date(at);
  const time = date.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  const day = cardDate(date, now);
  if (day === time) return time;
  return day + (/\d/.test(day) ? ", " : " ") + time;
}

// The one schedule list, laid out as Infinitary lays out its automations:
// each task held until a time and each scheduled ask, with its next run, the
// soonest first and the paused asks last.
export function scheduleRows(snapshot: Snapshot, now: number): ScheduleRow[] {
  const tasks = snapshot.tasks.filter((task) => taskGroup(task, now) === "Scheduled")
    .map((task) => ({ at: startTime(task), row: { key: "task:" + task.id, kind: "Task" as const, name: task.goblin_name || taskName(task), title: task.goblin_name ? task.goblin_title ?? "" : "", when: startsAt(new Date(startTime(task)).toISOString(), now), task } }));
  const asks = (snapshot.scheduled_asks ?? []).map((ask) => ({ at: ask.paused ? NaN : Date.parse(ask.next), row: { key: "ask:" + ask.name, kind: "Ask" as const, name: ask.name, title: "", when: ask.paused || !ask.next ? "Paused" : startsAt(ask.next, now), ask } }));
  const timed = [...tasks, ...asks].filter((entry) => Number.isFinite(entry.at)).sort((left, right) => left.at - right.at);
  return [...timed, ...asks.filter((entry) => !Number.isFinite(entry.at))].map((entry) => entry.row);
}
