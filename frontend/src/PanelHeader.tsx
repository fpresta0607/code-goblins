import { useState, type ReactNode } from "react";
import { message, request } from "./api";
import { type Session, type Snapshot, type Task } from "./types";
import { Avatar } from "./Avatar";
import { PanelStyleMenu, type StyleChoice } from "./panel-style-menu";
import { TerminalPicker, type TerminalEntry } from "./terminal-picker";
import { BRAND_MARKS } from "./brandMarks";
import { Icon } from "./Icon";
import { Notice } from "./notice";
import { ownsTaskSession, sessionTitle } from "./lineageTree";
import { ALREADY_FINISHED, harnessName, harnessTip, nodeStatus, personaFor, pullRequestBadge, pullRequestLabel, safePullRequest, waitingTarget } from "./workflow";
import { reviewLine, waitingItems, type Item } from "./commandQueue";
import { credentialAsk } from "./credentials";
import { signInHeading } from "./browser-signins";
import { linkedSentence, plainMessage } from "./messageText";
import { OPEN_AFK_REPORT } from "./afk";
import { PanelRow, type PanelControl } from "./panel-row";
import { CeoUpdate } from "./ceo-update";
import { QuitButton } from "./quit-button";
import { RestartPcButton } from "./restart-pc-button";
import { UpdateCheckButton } from "./update-check-button";
import { finishedEvidence, goblinName, taskSummary } from "./task-words";
import { RawDetails } from "./raw-details";
import { ceoStatus, taskStatus, type TaskStatus } from "./task-status";
import { PeopleRow } from "./people-row";
import { TicketLink } from "./ticket-link";
import { PullRequestTestLink } from "./pull-request-test-link";
import { pullRequestTest } from "./pull-request-test";
import { DeploymentLink } from "./deployment-link";
import { LocalChecksLink } from "./local-checks-link";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { TaskAdjustment } from "./task-adjustment";
import type { ChatState } from "./messages-view";
import vscodeLogo from "/assets/vscode.svg";

// Who the goblin is, what it is doing now and what the Overlord can do about
// it. The header is one short row, so the conversation gets the room (the
// Overlord, 2026-10-29: "Minimize height and maximize the space"): the
// session's small picture and its name, cut short only when the row is narrow,
// then switcher, the panel's Chat and Task icons, centred between them and the
// row's end, then row, the panel's controls with Close or Back. The CEO's rare
// states take a line of their own under the row, at its end, only while one
// shows: Restart PC while the kernel's pools are past their line and Update
// while an update of the CEO's harness waits, so the row keeps its room.
// Retry update takes that line too, the CEO's or a goblin's, while the
// conversation's terminal says its harness's update failed (failedUpdate,
// #2956). So does why the Chat view's conversation is stale, its stream
// cannot be kept or its CEO is away, or for a moment that it picked its
// session up again (chatState, #3188), and a dropped connection is a quiet dot on the
// picture, which takes no room, so nothing moves while it reconnects
// (2026-10-28): neither is ever a notice over the conversation (#2438).
// While a goblin's verify, gate run or CI runs, and once it ended until the
// goblin reports again, its status, the one its card reads, takes a line
// there too (#3368).
// While the Chat view shows a conversation both styles can draw, the picture,
// the CEO's and every goblin's, opens the choice of chat style, styleChoice,
// with the style shown chosen (PanelStyleMenu); Close or Back goes back to
// the board, as the CEO's picture did before (#1987).
// Everything else is the details, isDetails, at the top of the Task view: the
// goblin's whole name and task id, its harness with the model and effort it
// runs, which the Terminal style shows nowhere else (#1987), though not the
// CEO's, which its Harness section names (#2438), its status, the
// one place the panel says the task's state, with one plain sentence under it
// and the words that sentence leaves out behind Details, where a failure links
// to the task's log, the task's buttons, and on the CEO's panel the last AFK
// report and what a press of Update waits for.
// The terminals a panel's name lists on a touch screen (see TerminalPicker):
// every one in the switch order, the one shown and what a pick does.
export interface Terminals { entries: TerminalEntry[]; current: string; onPick: (key: string) => void }

export function PanelHeader({ task, node, snapshot, isDetails = false, switcher, row, styleChoice, terminals, chatState, failedUpdate, onAnswer, onOpenTask, onOpenLog }: { task?: Task; node?: Session; snapshot: Snapshot; isDetails?: boolean; switcher?: ReactNode; row?: { controls: PanelControl[]; corner: ReactNode; notice?: ReactNode }; styleChoice?: StyleChoice; terminals?: Terminals; chatState?: ChatState; failedUpdate?: { harness: string; notice: string }; onAnswer: (key: string) => void; onOpenTask: (task: Task) => void; onOpenLog: () => void }) {
  const [opening, setOpening] = useState(false);
  const [feedback, showFeedback] = useClickFeedback();
  const ceo = !task && !node;
  const owner = !!task && ownsTaskSession(node, task);
  // A queued task's title is its task line under the heading, so one with no
  // goblin named yet is headed by its id, never by its title twice (#1600).
  const title = ceo ? "CEO" : node ? sessionTitle(node, task) : task?.phase === "queued" && !task.goblin_name ? task.id : task ? goblinName(task) : "";
  const trains = snapshot.merge_trains ?? [];
  // A goblin's own panel reads its task's one status, as its card does; the
  // CEO and a child session read their sessions'.
  const { text: status, phase, isRun }: TaskStatus = owner ? taskStatus(task, snapshot)
    : ceo ? ceoStatus(snapshot)
      : { text: nodeStatus({ id: title, title, task, session: node, relation: "" }, false, snapshot.tasks, trains), phase: node?.runtime?.state || node?.phase || "" };
  const harness = task?.harness || node?.harness || "";
  const engine = harness ? harnessTip(harness, task?.model || node?.model || "", task?.effort || "") : "";
  const goblinTask = owner && task.phase !== "queued" && task.goblin_name ? task.id : "";
  // A helper names the goblin it helps here, since its card on the board is
  // one row with no room for it.
  const helped = owner && task.parent ? snapshot.tasks.find((other) => other.id === task.parent) : undefined;
  const helps = owner && task.parent ? (helped ? goblinName(helped) : task.parent) : "";
  const said = owner ? taskSummary(task, snapshot.tasks, status) : undefined;
  // What says a queued task already finished is what a person needs before
  // removing it or queueing it again, so it shows under its status, muted.
  const evidence = owner && status === ALREADY_FINISHED ? finishedEvidence(task.finished) : "";
  const pr = owner ? safePullRequest(task.pr) : "";
  const test = owner ? pullRequestTest(task, trains) : undefined;
  const badge = pullRequestBadge(pr);
  const awaited = owner ? waitingTarget(snapshot, task) : undefined;
  // What this goblin waits on the Overlord for: a question, a review item or
  // a credential request.
  // Runs are the CEO's own and never wait on a goblin's panel.
  const waiting = owner ? waitingItems(snapshot).find((item): item is Exclude<Item, { kind: "run" | "shipped" }> => item.kind !== "run" && item.kind !== "shipped" && (item.kind === "question" ? item.question.for_task || item.question.task : item.kind === "credential" ? item.request.task : item.kind === "browser-signin" ? item.signin.task : item.review.task) === task.id) : undefined;
  const open = async (target: "vscode" | "folder") => {
    if (!task || opening) return;
    setOpening(true);
    showFeedback("");
    try {
      await request("/api/workspace/open", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance }, body: JSON.stringify({ task: task.id, generation: task.generation, target }) });
    } catch (error: unknown) { showFeedback(message(error)); }
    finally { setOpening(false); }
  };
  // What the details show at the top of the Task view.
  const projectLine = task?.project && <div className="project-line"><p className="project-label">{task.project}</p><PeopleRow snapshot={snapshot} task={task} /></div>;
  const helper = helps && <p className="muted">Helper of {helps}</p>;
  const partOf = !owner && node && task && <p className="muted">Part of {goblinName(task)}</p>;
  const activity = said?.sentence && <p className="panel-activity">{linkedSentence(said.sentence, said.links || [])}</p>;
  const detailsRow = said && (said.details.length > 0 || said.isFailure) && <div className="panel-details-row">
      <RawDetails lines={said.details} isPlain={said.isPlain} links={said.links} />
      {owner && said.isFailure && !task.archived && <button className="text-button" onClick={onOpenLog}>Open the log</button>}
    </div>;
  const actions = owner && (!!task.generation || task.ticket || pr || task.local_checks || task.deployment) && <div className="panel-actions">
      {!!task.generation && <>
        <button className="icon-button raised opens-on-pc" disabled={opening || !snapshot.instance} aria-label="Open in VS Code" onClick={() => void open("vscode")}><img className="brand-icon" src={vscodeLogo} alt="" /></button>
        <button className="icon-button raised opens-on-pc" disabled={opening || !snapshot.instance} aria-label="Open folder" onClick={() => void open("folder")}><Icon name="folder" /></button>
      </>}
      {waiting && <button className="icon-button raised pill-link answer" aria-label={"Answer: " + (waiting.kind === "question" ? plainMessage(waiting.question.text) : waiting.kind === "credential" ? credentialAsk(waiting.request) : waiting.kind === "browser-signin" ? signInHeading(waiting.signin) : reviewLine(waiting.review))} onClick={() => onAnswer(waiting.key)}><Icon name="command-center" /><span>Answer</span></button>}
      {task.ticket && <TicketLink ticket={task.ticket} className="icon-button raised pill-link" />}
      {pr && <a className="icon-button raised pill-link" href={pr} target="_blank" rel="noreferrer" aria-label={"Open pull request " + pullRequestLabel(pr)}>{badge.github ? <svg className="icon brand-glyph" viewBox="0 0 24 24" aria-hidden="true" focusable="false"><path d={BRAND_MARKS.github.path} /></svg> : <Icon name="pull-request" />}<span>{badge.label}</span></a>}
      {owner && task.local_checks && <LocalChecksLink checks={task.local_checks} taskId={task.id} className="icon-button raised pill-link" />}
      {pr && test && <PullRequestTestLink test={test} approved={!!task.hosted_checks?.approved} className="icon-button raised pill-link" />}
      {owner && task.deployment && <DeploymentLink deployment={task.deployment} className="icon-button raised pill-link" />}
      <ClickFeedback text={feedback} />
    </div>;
  const awaitedLink = awaited && <button className="status-link" aria-label={"Open " + goblinName(awaited) + ", which this goblin is waiting on"} onClick={() => onOpenTask(awaited)}><Icon name="next" /></button>;
  if (isDetails) return <div className="panel-header-details">
    {owner && task.phase === "queued" && <TaskAdjustment key={task.id} task={task} snapshot={snapshot} />}
    {goblinTask && <p className="panel-whole-name">{title} · {goblinTask}</p>}
    {engine && <p className="muted">{engine}</p>}
    {owner && task.route_reason && <p className="muted">Why this model: {task.route_reason}</p>}
    {projectLine}{helper}{partOf}
    {!ceo && <p className={"panel-status plain-status phase-" + phase}><span className="status-dot" />{status}{awaitedLink}</p>}
    {evidence && <p className="muted">{evidence}</p>}
    {activity}{detailsRow}{actions}
    {ceo && snapshot.afk.state === "off" && snapshot.afk.page && <div className="panel-actions"><button className="labelled-button" onClick={() => window.dispatchEvent(new Event(OPEN_AFK_REPORT))}><Icon name="file" /><span>Open your last AFK report</span></button></div>}
    {ceo && snapshot.ceo_update?.pending && <Notice tone="warning" icon="clock">Restarts onto the {harnessName(snapshot.ceo_update.harness)} update when its turn ends.</Notice>}
  </div>;
  const picture = <Avatar persona={ceo ? "ceo" : personaFor(task, node)} small />;
  const updateCheck = failedUpdate && <UpdateCheckButton snapshot={snapshot} harness={failedUpdate.harness} notice={failedUpdate.notice} />;
  return <>
    <header className={"panel-header one-row" + (ceo ? " is-ceo" : "")}>
      <div className={"panel-identity" + (chatState?.isReconnecting ? " is-reconnecting" : "")}>
        {styleChoice ? <PanelStyleMenu picture={picture} {...styleChoice} /> : picture}
        {terminals ? <TerminalPicker title={title} {...terminals} /> : <h2 id="panel-title">{title}</h2>}
        {chatState?.isReconnecting && <span className="panel-reconnecting sr-only" role="status">Reconnecting</span>}
      </div>
      {switcher}
      {row && <PanelRow {...row} isShared />}
    </header>
    {ceo ? <div className="ceo-header-line">
      <RestartPcButton snapshot={snapshot} />
      <CeoUpdate snapshot={snapshot} />
      <QuitButton snapshot={snapshot} />
      {updateCheck}
    </div> : updateCheck && <div className="panel-header-line">{updateCheck}</div>}
    {isRun && <p className={"panel-run plain-status phase-" + phase} role="status" aria-label="Run"><span className="status-dot" />{status}</p>}
    {(chatState?.trouble || chatState?.note) && <p className={"panel-chat-state" + (chatState.trouble ? "" : " is-note")} role="status">{chatState.trouble || chatState.note}</p>}
  </>;
}
