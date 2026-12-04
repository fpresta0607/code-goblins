import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import type { BoardActivity, Session, Snapshot, Task, TreeNode } from "./types";
import { PanelHeader, type Terminals } from "./PanelHeader";
import { TaskView } from "./Details";
import { WorkspaceDetails } from "./WorkspaceDetails";
import { ownsTaskSession } from "./lineageTree";
import type { ReviewControls } from "./review";
import { QueuedTasks } from "./QueuedTasks";
import { ScheduleList } from "./schedule-list";
import type { CardStarter } from "./useStart";
import { isTimedPause, taskGroup } from "./task-placement";
import { ScheduledTaskPanel } from "./scheduled-task-panel";
import { TaskControls } from "./task-controls";
import { CloudHandoffDetails } from "./cloud-handoff-details";
import { LifecycleDetails } from "./lifecycle-details";
import { PanelRow, type PanelControl } from "./panel-row";
import { BabyHeader } from "./baby-header";
import { PanelViewSwitch } from "./panel-view-switch";
import type { StyleChoice } from "./panel-style-menu";
import type { ChatState } from "./messages-view";
import { linkedText } from "./messageText";
import { ScreenView } from "./screen-view";
import { goblinName } from "./task-words";

export type PanelView = "terminal" | "task" | "screen";

// One panel for a goblin, the same from Board and Orchestration: its
// conversation, or its task panel, chosen by the selector in its header. The
// terminals themselves live in the terminal deck below the panel, which keeps
// each one live while the board is open, so switching goblins never
// reconnects, and the messages lie in the deck's box, so they never resize a
// terminal. The Overlord asked for that selector back on 2026-10-26: a
// segmented control, never the fold that read as a dropdown. On a maximized
// panel both are visible at once and the selector goes, unless the goblin's
// own browser runs: then it switches the stage between the conversation and
// the Screen view of that browser, which streams only while it shows, and
// takes the keyboard as it opens when a chat row opened it (shouldFocusScreen).
// A queued task's panel has the same Start as its card, the board's one
// Start (the Overlord, 2026-10-08: "why no run button when it says play in
// panel"). The CEO's Task view also lists every queued task, as the Tasks column does, with the schedule list while no board shows it (#3119),
// and says which conversation it could not resume when it came back; its
// Restart is in its header. isBoardShown says the board's Tasks column is on
// screen beside the panel, which then holds the machine meters, so the list
// draws them only otherwise, and under no heading of that column (#1598). A
// goblin's baby goblin (child) has the same panel, with its name and its task
// above its terminal, which is all it shows. A goblin paused until a time
// shows its schedule in place of its header's details and controls (#3427).
export function GoblinPanel({ task, node, child, snapshot, connected, reviews, view, views, onView, shouldFocusScreen, maximized, side, isBoardShown, now, presentations, cardStart, onAnswer, onOpenTask, onConnectors, onOpenChat, row, styleChoice, terminals, chatState, failedUpdate }: {
  task?: Task; node?: Session; child?: TreeNode; snapshot: Snapshot; connected: boolean; reviews: ReviewControls;
  view: PanelView; views: PanelView[]; onView: (view: PanelView) => void; shouldFocusScreen: boolean; maximized: boolean; side: HTMLElement | null; isBoardShown: boolean;
  now: number; presentations: BoardActivity[]; onAnswer: (key: string) => void; onOpenTask: (task: Task) => void; onConnectors: () => void;
  // onOpenChat opens a scheduled goblin's last conversation, which its
  // schedule stands in for until he asks for it (#3427).
  onOpenChat: () => void;
  // row is the top row's controls, corner button and notice (see PanelRow),
  // styleChoice the chat style its picture offers, chatState what keeps its
  // conversation from being the session's own now and failedUpdate the update
  // its terminal says failed, and terminals what its name lists to pick from
  // on a touch screen (see PanelHeader).
  cardStart: CardStarter; row: { controls: PanelControl[]; corner: ReactNode; notice?: ReactNode }; styleChoice?: StyleChoice; terminals?: Terminals; chatState: ChatState; failedUpdate?: { harness: string; notice: string };
}) {
  const owner = !!task && ownsTaskSession(node, task);
  // A failure's Open the log opens the Activity section and brings it into view.
  const [isLogOpen, setLogOpen] = useState(false);
  const [taskHost] = useState(() => document.createElement("section"));
  const taskMount = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (child) return;
    const destination = maximized ? side : taskMount.current;
    taskHost.setAttribute("class", maximized ? "panel-task panel-side-task" : "panel-task");
    taskHost.setAttribute("aria-label", "Task");
    destination?.appendChild(taskHost);
    return () => taskHost.remove();
  }, [child, maximized, side, taskHost]);
  const openLog = () => {
    setLogOpen(true);
    requestAnimationFrame(() => document.getElementById("task-activity")?.scrollIntoView({ block: "start", behavior: "smooth" }));
  };
  const isSchedule = !child && !!task && owner && isTimedPause(task, now);
  const taskList = <>
    {!child && !isSchedule && <PanelHeader task={task} node={node} snapshot={snapshot} isDetails onAnswer={onAnswer} onOpenTask={onOpenTask} onOpenLog={openLog} />}
    {task && isSchedule ? <div className="panel-content lifecycle-panel">
      <ScheduledTaskPanel task={task} snapshot={snapshot} now={now} onOpenChat={onOpenChat} />
    </div> : task && <div className="panel-content lifecycle-panel">
      <TaskControls task={task} snapshot={snapshot} start={cardStart(task)} />
      <LifecycleDetails task={task} />
      <CloudHandoffDetails task={task} />
    </div>}
    {!task?.archived && owner ? <TaskView task={task} snapshot={snapshot} connected={connected} reviews={reviews} log={{ open: isLogOpen, onOpenChange: setLogOpen }} now={now} onConnectors={onConnectors} /> : <div className="panel-content">
      {!task && !node && snapshot.ceo_conversation_left && <p className="ceo-conversation-left">{linkedText(snapshot.ceo_conversation_left)}</p>}
      {(task || node) && <WorkspaceDetails task={task} node={node} snapshot={snapshot} onConnectors={onConnectors} />}
      {!task && !node && (!isBoardShown || snapshot.tasks.some((queued) => taskGroup(queued, now) === "Up next")) && <section className="ceo-queue" aria-label="Queued tasks">
        <QueuedTasks snapshot={snapshot} now={now} presentations={presentations} hasMeters={!isBoardShown} onSelect={onOpenTask} />
        {!isBoardShown && <ScheduleList snapshot={snapshot} now={now} onSelect={onOpenTask} />}
      </section>}
    </div>}
  </>;
  // A baby goblin's panel is its terminal alone. A maximized panel draws its
  // task list in the column beside the stage instead, so both are visible.
  const list = child ? null : <>
    {!maximized && <div ref={taskMount} className="panel-task" hidden={view !== "task"} />}
    {createPortal(taskList, taskHost)}
  </>;
  return <section className={"goblin-panel" + ((child ? task : view === "terminal") ? " showing-terminal" : "")} aria-labelledby="panel-title">
    {child && task ? <><PanelRow {...row} /><BabyHeader goblin={task} child={child} now={now} /></> : <PanelHeader task={task} node={node} snapshot={snapshot} row={row} switcher={<PanelViewSwitch view={view} views={maximized ? views.filter((each) => each !== "task") : views} onView={onView} />} onAnswer={onAnswer} onOpenTask={onOpenTask} onOpenLog={openLog} styleChoice={styleChoice} terminals={terminals} chatState={chatState} failedUpdate={failedUpdate} />}
    {list}
    {task?.browser && view === "screen" && <div className="panel-screen">
      <ScreenView key={task.generation} task={task.id} generation={task.generation} name={goblinName(task)} instance={snapshot.instance} connected={connected} shouldFocus={shouldFocusScreen} />
    </div>}
  </section>;
}
