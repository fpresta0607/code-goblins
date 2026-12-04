import { useRef } from "react";
import type { BoardActivity, MergeTrain, Snapshot, Task, TreeNode } from "./types";
import { CeoJobCard } from "./CeoJobCard";
import { ceoJobWork, isOnWorkCard } from "./ceo-job";
import { CeoPin } from "./CeoPin";
import { Disclosure } from "./Disclosure";
import { FitList } from "./FitList";
import { hasRunningChildren } from "./fleet-tree";
import { trainSection } from "./merge-train";
import { MergeTrainCard } from "./MergeTrainCard";
import { RankedCards } from "./RankedCards";
import { RenderBoundary } from "./render-boundary";
import { nextInOrder } from "./start";
import { timedPaused, waiting } from "./task-placement";
import { TasksPanel } from "./TasksPanel";
import { cardFacts, TaskCard } from "./TaskCard";
import { goblinName } from "./task-words";
import { TreeUnder } from "./TreeUnder";
import { completedCards, inProgressCards, taskColumn } from "./workflow";
import type { AfkToggleState } from "./useAfkToggle";

const COLUMNS = [
  { name: "Tasks", list: "queued" },
  { name: "In progress", list: "progress", empty: "No work in progress" },
  { name: "Completed", list: "", empty: "Nothing finished yet" },
] as const;

export type BoardLayout = "kanban" | "stacked";

// The board is a kanban by default, its columns side by side, or stacked,
// one under another. In progress holds only work running now. Tasks holds
// the rest of the work not done in three groups, each under a divider while
// another shows (the Overlord's pick on #3119, after Infinitary's automations
// and reminders): Up next, the queue as the supervisor starts it; Waiting,
// each paused goblin with what it waits for, top first as they resume; and
// Scheduled, one list of the tasks held until a time and the scheduled asks.
// In progress shows every goblin at once; Up next, Waiting and Completed page
// past ten cards. In progress and Waiting are one attention order to the
// supervisor, which resumes paused goblins by it, so a drop in either saves
// both, with the goblins paused until a time after them. A goblin's card shows its running baby goblins under it,
// as a count that opens a rail of them, each of which opens its panel, and
// selectedChild is the baby goblin whose panel shows. A merge train's card
// opens its panel, and selectedTrain is the train whose panel shows.
export function Board({ snapshot, layout, selected, selectedChild, selectedTrain, now, freshNow, afkToggle, onSelect, onChild, onOpenScreen, onSelectTrain, onOpenCeo, onOpenCommand, onStartCeo, presentations }: {
  presentations:BoardActivity[]; layout: BoardLayout;
  snapshot: Snapshot; selected?: string; selectedChild?: string; selectedTrain?: string; now: number; freshNow: number;
  onSelect: (task: Task, source: HTMLElement) => void;
  onChild: (task: Task, child: TreeNode, source: HTMLElement) => void;
  onOpenScreen: (task: Task, source: HTMLElement) => void;
  onSelectTrain: (train: MergeTrain, source: HTMLElement) => void;
  afkToggle: AfkToggleState;
  onOpenCeo: (source: HTMLElement) => void;
  onOpenCommand: () => void;
  onStartCeo: () => void;
}) {
  const next = nextInOrder(snapshot, now);
  const card = (task: Task, rank?: string) => <>
    <TaskCard task={task} {...cardFacts(task, snapshot, presentations)} selected={selected === task.id} now={now} rank={rank} {...(task.id === next?.id ? { nextText: next.text, nextTone: next.tone } : {})} onSelect={onSelect} onOpenScreen={onOpenScreen} />
    {task.tree && hasRunningChildren(task.tree) && <TreeUnder goblin={task} tree={task.tree} title={goblinName(task)} now={now} selected={selectedChild} onOpen={(child, source) => onChild(task, child, source)} />}
  </>;
  const working = inProgressCards(snapshot.tasks.filter((task) => taskColumn(task) === "In progress"));
  const ids = (tasks: Task[]) => tasks.map((task) => task.id);
  const workingShown = useRef<string[]>([]);
  const pausedShown = useRef<string[]>([]);
  const trainsIn = (name: string) => (snapshot.merge_trains ?? []).filter((train) => trainSection(train) === name);
  const history = trainsIn("Train history");
  // A CEO job shows on the card of the work it acts on, a goblin's or a
  // train's, while it runs and a short while after (#3383). One on neither
  // shows on a card of its own with the work in progress while it runs, and
  // with the completed work once it ended.
  const placed = (snapshot.ceo_jobs ?? []).map((job) => ({ job, ...ceoJobWork(job, snapshot.tasks, snapshot.merge_trains ?? [], snapshot.projects) }));
  const jobsOn = (train: MergeTrain) => placed.filter((each) => each.train?.id === train.id && isOnWorkCard(each.job, Date.parse(snapshot.at))).map((each) => each.job);
  const jobsIn = (name: string) => placed.filter((each) => !each.task && !each.train && name === (each.job.state === "running" ? "In progress" : "Completed")).map((each) => each.job);
  return <section className={"task-board" + (layout === "stacked" ? " stacked" : "")} aria-label="Task board">
    <CeoPin snapshot={snapshot} now={freshNow} afkToggle={afkToggle} onOpen={onOpenCeo} onCommand={onOpenCommand} onStart={onStartCeo} />
    {COLUMNS.map((column) => {
      const listed = snapshot.tasks.filter((task) => taskColumn(task) === column.name);
      const tasks = column.name === "In progress" ? working : column.name === "Completed" ? completedCards(listed) : listed;
      const trains = trainsIn(column.name);
      const jobs = jobsIn(column.name);
      const empty = column.list === "queued" || trains.length > 0 || jobs.length > 0 ? null : <p className="column-empty">{column.empty}</p>;
      return <section key={column.name} className="board-column" aria-label={column.name}>
        <h2>{column.name}<span className="column-count">{tasks.length}</span></h2>
        {trains.length > 0 && <div className="train-cards">{trains.map((train) => <MergeTrainCard key={train.id} train={train} tasks={snapshot.tasks} jobs={jobsOn(train)} now={now} selected={train.id === selectedTrain} onSelect={onSelectTrain} />)}</div>}
        {jobs.length > 0 && <div className="train-cards">{jobs.map((job) => <CeoJobCard key={job.id} job={job} now={now} />)}</div>}
        {column.list === "queued" ? <TasksPanel snapshot={snapshot} selected={selected} now={now} presentations={presentations} hasMeters renderCard={(task) => card(task)} workingOrder={() => workingShown.current.length ? workingShown.current : ids(working)} waitingShown={pausedShown} onSelect={onSelect} />
          : <RenderBoundary scope="list">{column.list ? <RankedCards list={column.list} tasks={tasks} instance={snapshot.instance} revision={snapshot.revision} empty={empty} renderCard={card} shownRef={workingShown} saves={(order) => [...order, ...(pausedShown.current.length ? pausedShown.current : ids(waiting(snapshot, now))), ...ids(timedPaused(snapshot, now))]} />
            : <FitList items={tasks} keyOf={(task) => task.id} empty={empty} renderItem={(task) => card(task)} />}</RenderBoundary>}
      </section>;
    })}
    {history.length > 0 && <section className="train-history" aria-label="Train history">
      <Disclosure title={<>Train history<span className="column-count">{history.length}</span></>}>
        <div className="train-cards">{history.map((train) => <MergeTrainCard key={train.id} train={train} tasks={snapshot.tasks} jobs={jobsOn(train)} now={now} selected={train.id === selectedTrain} onSelect={onSelectTrain} />)}</div>
      </Disclosure>
    </section>}
  </section>;
}
