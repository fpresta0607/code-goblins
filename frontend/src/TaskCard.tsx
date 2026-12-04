import { memo, useRef, useState, type ButtonHTMLAttributes, type SyntheticEvent } from "react";
import type { BoardActivity, Snapshot, Task } from "./types";
import { Avatar } from "./Avatar";
import { HarnessMark } from "./harness-mark";
import type { NextUp } from "./start";
import { cardActivity, harnessTip, personaFor, pullRequestIcon } from "./workflow";
import { goblinName, taskName } from "./task-words";
import { taskStatus } from "./task-status";
import { TicketLink } from "./ticket-link";
import { SameAreaAvatars } from "./same-area-avatars";
import { CardClock } from "./card-clock";
import { CardPullRequest } from "./card-pull-request";
import { BrandGlyph } from "./brand-glyph";
import { safeGitHubLink } from "./people";
import { BrowserActive } from "./browser-active";
import { ceoJobLook, ceoJobOnTask } from "./ceo-job";
import { CeoJobDetails } from "./ceo-job-details";
import { Icon } from "./Icon";
import { presentedPage } from "./activity";

// A task's card on the board is one row, like a conversation in a list (the
// Overlord, 2026-10-17: "minimal cards are better like an imessage history
// with name status of whether working time working or last worked tickets pr
// icons etc and harness icon"): its portrait, its name with a quiet clock of
// how long it has run or waited, or when it paused or finished, beside it,
// and under them its status in at most two lines and its project on a quiet
// line of its own (the Overlord, 2026-10-17: "please include project repo
// below status line in board"), with GitHub's mark beside it opening its
// repository when its origin is on GitHub, with only its ticket and pull request as
// icons that open them, each saying in its tip what it is (the Overlord,
// 2026-10-17: "for now, we just want to know the pull request and the
// issue"), then the mark of the harness it runs, whose tip names the model
// and effort. A goblin leads with its name, a finished one too, which wraps
// rather than ending in an ellipsis, and shows its task in the name's tip
// (the CEO's decision 1008011). Its checks and deploy, the goblin it helps,
// what runs under it and a waiting update are in its panel. rank, when the
// card sits in an ordered list, is read out with it; nextText and nextTone
// mark the one card the order for a free slot takes first. The goblin it waits on is named in
// its status line only. A goblin gone quiet, and windows still closing, are
// the CEO's to hear, never warnings on the card.
//
// A card is given what it shows as plain values (cardFacts) and is drawn
// again only when one of them changed, so a snapshot that changed another
// goblin, or only the meters, leaves it as it is (#1599). While the goblin
// uses its own browser or presents a page, its Browser active is a button of
// its own beside the card's, which opens what is active: onOpenScreen selects
// the card on its panel's Screen view (#2930), and a presented page opens in
// a new tab. A list of queued tasks, which run no browser, gives none.
export const TaskCard = memo(function TaskCard({ task, status, phase, isVerification, jobTitle, jobCommand, jobStop, jobOutcome, repository, page, selected, now, rank, nextText, nextTone, onSelect, onOpenScreen, buttonProps }: CardFacts & {
  task: Task; selected: boolean; now: number; rank?: string;
  nextText?: string; nextTone?: NextUp["tone"];
  onSelect: (task: Task, source: HTMLElement) => void;
  onOpenScreen?: (task: Task, source: HTMLElement) => void;
  buttonProps?: Pick<ButtonHTMLAttributes<HTMLButtonElement>, "onPointerDown" | "onPointerMove" | "onPointerUp" | "onPointerCancel" | "onKeyDown" | "onKeyUp" | "aria-describedby">;
}) {
  // A task with no goblin yet goes by its title, which shows in full in its
  // tip while it is shortened: that card carries data-tip only then.
  const [clipped, setClipped] = useState(false);
  const card = useRef<HTMLButtonElement>(null);
  const measure = (event: SyntheticEvent<HTMLElement>) => {
    const title = event.currentTarget.querySelector<HTMLElement>(".card-title");
    setClipped(!!title && (title.scrollWidth > title.clientWidth + 1 || title.scrollHeight > title.clientHeight + 1));
  };
  const isNamed = task.goblin_name !== "";
  const name = isNamed ? goblinName(task) : taskName(task);
  const tip = isNamed ? { "data-tip": taskName(task) } : clipped ? { "data-tip": name } : {};
  const icon = pullRequestIcon(task);
  const repositoryLink = repository ? safeGitHubLink("https://github.com/" + repository) : "";
  const line = cardActivity(task);
  const content = <>
    <Avatar persona={personaFor(task)} />
    <span className="card-copy"><span className="card-head">{nextText && <span className={"next-chip" + (nextTone ? " " + nextTone : "")}>{nextText}</span>}<strong className={"card-title" + (isNamed ? "" : " card-task-title")}>{name}</strong></span>
      {rank && <span className="sr-only">, {rank}</span>}
      <span className={"plain-status phase-" + phase + (task.archived && task.phase !== "stopped" ? " pr-" + icon : "")}>{isVerification ? <span className="ceo-job-mark"><Icon name="shield" /></span> : <span className="status-dot" />}<span className="card-status-text">{status}</span></span>
      {line && <span className="card-activity">{line}</span>}
    </span>
  </>;
  return <div className={"task-card-shell" + (selected ? " selected" : "")}>
    <button {...buttonProps} ref={card} className="task-card"
      aria-pressed={selected} onClick={(event) => onSelect(task, event.currentTarget)} onPointerEnter={measure} onFocus={measure} {...tip}>{content}</button>
    {task.project && <span className="card-repo">{task.project}{repositoryLink && <a className="card-repo-link" href={repositoryLink} target="_blank" rel="noreferrer" aria-label={"Open " + repository + " on GitHub"} data-tip={repository}><BrandGlyph brand="github" /></a>}</span>}
    <CardClock task={task} now={now} />
    <div className="card-icons">
      <BrowserActive name={name} page={page} onScreen={task.browser_in_use && onOpenScreen ? () => onOpenScreen(task, card.current!) : undefined} />
      {task.ticket && <TicketLink ticket={task.ticket} className="card-ticket" isIconOnly />}
      <CardPullRequest task={task} isIconOnly />
      <SameAreaAvatars overlaps={task.overlaps} />
      {task.harness && <span className="card-harness" onClick={() => onSelect(task, card.current!)}><HarnessMark harness={task.harness} label={harnessTip(task.harness, task.model, task.effort)} /></span>}
    </div>
    {jobCommand && <CeoJobDetails name={jobTitle} command={jobCommand} stop={jobStop} outcome={jobOutcome} />}
  </div>;
});

// CardFacts are what a card shows that it reads beyond its own task, page
// the address of the page its goblin presents. isVerification draws its
// status, the CEO's verification, under a shield in place of its dot, and
// while the CEO runs a job on its task, or a short while after, jobTitle,
// jobCommand, jobStop and jobOutcome are what that job does, its command, the
// command that ends it and how it ended, for its
// Details, whatever its status says (#3383).
export interface CardFacts { status: string; phase: string; isVerification: boolean; jobTitle: string; jobCommand: string; jobStop: string; jobOutcome: string; repository: string; page: string }

// cardFacts reads them from the snapshot for task, once a render of the list
// that holds its card.
export function cardFacts(task: Task, snapshot: Snapshot, presentations: BoardActivity[]): CardFacts {
  const { text: status, phase, isVerification = false } = taskStatus(task, snapshot);
  const now = Date.parse(snapshot.at), job = ceoJobOnTask(task, snapshot.ceo_jobs ?? [], now), look = job && ceoJobLook(job, now);
  return { status, phase, isVerification, jobTitle: look?.title ?? "", jobCommand: look?.command ?? "", jobStop: look?.stop ?? "", jobOutcome: job?.outcome ?? "", repository: snapshot.projects.find((project) => project.name === task.project)?.repository || "", page: presentedPage(presentations, (event) => event.task_id === task.id) };
}
