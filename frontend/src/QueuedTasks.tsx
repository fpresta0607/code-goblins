import type { BoardActivity, Snapshot, Task } from "./types";
import { DiskMeter } from "./DiskMeter";
import { MemoryMeter } from "./MemoryMeter";
import { RankedCards } from "./RankedCards";
import { RenderBoundary } from "./render-boundary";
import { ResourceMeter } from "./resource-meter";
import { cardFacts, TaskCard } from "./TaskCard";
import { nextInOrder, startOrder } from "./start";
import { queueOrder, taskGroup } from "./task-placement";
import { queuedTasks } from "./workflow";

// The queue in the order the supervisor starts it, top first, as the Tasks
// column and the CEO's Task tab both show it: each queued task with its rank
// and its drag; its Start is in its panel. hasMeters puts the machine meters
// over it, free memory against the mark at which the CEO starts the next task
// and free disk against its floor: the Tasks column has them, and the CEO's
// Task tab only where no Tasks column shows them, so they are on screen once
// (#1598). The subscription dials are on the CEO's bar, not here. An empty
// queue shows its meters and no words: its count already says it is empty. A
// task held until a time is in the schedule list instead (#3119), and keeps
// its place in the queue when a drop saves the queue's order. isGrouped heads
// the queue Up next, as the Tasks column does while it shows other groups.
export function QueuedTasks({ snapshot, selected, now, presentations, hasMeters, isGrouped = false, onSelect }: {
  snapshot: Snapshot; selected?: string; now: number; presentations: BoardActivity[]; hasMeters: boolean; isGrouped?: boolean;
  onSelect: (task: Task, source: HTMLElement) => void;
}) {
  const memory = snapshot.memory;
  const tasks = startOrder(snapshot).filter((task) => taskGroup(task, now) === "Up next");
  const next = nextInOrder(snapshot, now);
  return <>
    {hasMeters && (memory || snapshot.disk) && <div className="task-meters">
      {memory && <MemoryMeter memory={memory} disk={snapshot.disk ?? null} processors={snapshot.processors ?? null} gpu={snapshot.gpu ?? null} resources={snapshot.resources ?? null} />}
      {!memory && snapshot.disk && <div className="memory"><DiskMeter disk={snapshot.disk} />{snapshot.resources && <ResourceMeter watch={snapshot.resources} />}</div>}
    </div>}
    {isGrouped && tasks.length > 0 && <h3 className="column-divider task-queue-heading">Up next<span className="column-count">{tasks.length}</span></h3>}
    <RenderBoundary scope="list"><RankedCards list="queued" tasks={tasks} instance={snapshot.instance} revision={snapshot.revision} empty={null} saves={(order) => queueOrder(queuedTasks(snapshot).map((task) => task.id), order)}
      renderCard={(task, rank) => <TaskCard task={task} {...cardFacts(task, snapshot, presentations)} selected={selected === task.id} now={now} rank={rank}
        {...(task.id === next?.id ? { nextText: next.text, nextTone: next.tone } : {})} onSelect={onSelect} />} /></RenderBoundary>
  </>;
}
