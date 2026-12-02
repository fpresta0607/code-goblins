import { useRef, type ReactNode, type RefObject } from "react";
import type { BoardActivity, Snapshot, Task } from "./types";
import { QueuedTasks } from "./QueuedTasks";
import { RankedCards } from "./RankedCards";
import { RenderBoundary } from "./render-boundary";
import { ScheduleList } from "./schedule-list";
import { nextInOrder, resumeOrder } from "./start";
import { cardFacts, TaskCard } from "./TaskCard";
import { scheduleRows, timedPaused, waiting as waitingTasks } from "./task-placement";
import { inProgressCards, taskColumn } from "./workflow";

const ids = (tasks: Task[]) => tasks.map((task) => task.id);

// The work not running now, as one panel that the board's Tasks column and
// any other view that shows Tasks embed alike (#3119): the queue Up next, as
// the supervisor starts it, with the machine meters over it when hasMeters;
// Waiting, each paused goblin with what it waits for, top first as they
// resume; and Scheduled, one list of the tasks held until a time and the
// scheduled asks. Each group shows under its divider while another shows. In
// progress and Waiting are one attention order, so a drop in Waiting saves
// workingOrder, the In progress order shown beside it, before its own, and
// waitingShown holds the order Waiting shows for a drop in In progress to
// save after its own. renderCard draws a Waiting card, the plain card unless
// the view draws more, such as a goblin's running helpers under it.
export function TasksPanel({ snapshot, now, selected, presentations, hasMeters, renderCard, workingOrder, waitingShown, onSelect }: {
  snapshot: Snapshot; now: number; selected?: string; presentations: BoardActivity[]; hasMeters: boolean;
  renderCard?: (task: Task) => ReactNode; workingOrder?: () => string[]; waitingShown?: RefObject<string[]>;
  onSelect: (task: Task, source: HTMLElement) => void;
}) {
  const ownShown = useRef<string[]>([]);
  const shown = waitingShown ?? ownShown;
  const next = nextInOrder(snapshot, now);
  const waiting = waitingTasks(snapshot, now);
  const working = () => workingOrder?.() ?? ids(inProgressCards(snapshot.tasks.filter((task) => taskColumn(task) === "In progress")));
  const card = renderCard ?? ((task: Task) => <TaskCard task={task} {...cardFacts(task, snapshot, presentations)} selected={selected === task.id} now={now} {...(task.id === next?.id ? { nextText: next.text, nextTone: next.tone } : {})} onSelect={onSelect} />);
  return <>
    <section className="task-queue" aria-label="Up next">
      <QueuedTasks snapshot={snapshot} selected={selected} now={now} presentations={presentations} hasMeters={hasMeters} isGrouped={waiting.length > 0 || scheduleRows(snapshot, now).length > 0} onSelect={onSelect} />
    </section>
    {waiting.length > 0 && <section className="task-group" aria-label="Waiting">
      <h3 className="column-divider">Waiting<span className="column-count">{waiting.length}</span></h3>
      <RenderBoundary scope="list"><RankedCards list="paused" tasks={waiting} instance={snapshot.instance} revision={snapshot.revision} empty={null} renderCard={card}
        shownRef={shown} saves={(order) => [...working(), ...order, ...ids(timedPaused(snapshot, now))]} arrange={(listed) => resumeOrder(listed, snapshot.tasks, now)} /></RenderBoundary>
    </section>}
    <ScheduleList snapshot={snapshot} now={now} selected={selected} onSelect={onSelect} />
  </>;
}
