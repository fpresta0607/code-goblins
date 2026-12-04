import { useId, useState, type FormEvent } from "react";
import type { Snapshot, Task } from "./types";
import { Avatar } from "./Avatar";
import { Icon } from "./Icon";
import { StopTaskDialog } from "./stop-task-dialog";
import { readTime, runsAt, timeUntil, type TimeReading } from "./schedule-words";
import { startTime } from "./task-placement";
import { goblinName, reportSaid, taskName } from "./task-words";
import { useTaskAction } from "./use-task-action";
import { personaFor } from "./workflow";
import "./scheduled-task-panel.css";

// The choices for when it runs, each a time's words, a time he types, or what
// to do instead, as Todoist offers Tomorrow and Next week beside its own field.
const CHOICES = [["", "Keep this time"], ["now", "Run now"], ["in 1 hour", "In 1 hour"], ["tomorrow 9am", "Tomorrow 9 AM"], ["next monday 9am", "Next Monday 9 AM"], ["other", "Another time"], ["none", "Wait with no time"], ["stop", "Stop it"]] as const;
const ACTIONS = new Set(["", "now", "other", "none", "stop"]);

// A goblin paused until a time opens to its schedule rather than its chat
// (the Overlord, 2026-12-04: "when you click on a scheduled task it should a
// task panel with controls for task and edit of time when it runs", #3427),
// laid out as a scheduled email waits in HubSpot: its goblin's picture, when
// it runs in his time zone and how long until then, what it is, and why it
// waits, in its own words when it paused. On his review he asked for one
// choice in place of many buttons, Run now among its options: a quick time or
// one typed in his words is read back before it saves, as a reminder set by
// asking is confirmed, and saving pauses the goblin again until then, the same
// goblins pause --until the CEO runs. Run now resumes it, Wait with no time
// leaves it paused until his Resume, and Stop it asks first. One button
// applies the choice. Its last conversation is one press away, and nothing
// here moves.
export function ScheduledTaskPanel({ task, snapshot, now, onOpenChat }: { task: Task; snapshot: Snapshot; now: number; onOpenChat: () => void }) {
  const [picked, setPicked] = useState("");
  const [words, setWords] = useState("");
  const [reading, setReading] = useState<TimeReading | null>(null);
  const [isStopAsked, setStopAsked] = useState(false);
  const field = useId();
  const isChanging = !!task.starting || !!task.switching || ["pausing", "stopping", "resuming"].includes(task.phase);
  const send = useTaskAction(task, snapshot, isChanging);
  const runs = new Date(startTime(task));
  const why = reportSaid(task.last_report || "").sentence || "It said nothing more when it paused.";
  const name = taskName(task);
  const pick = (value: string) => {
    setPicked(value);
    setWords("");
    setReading(ACTIONS.has(value) ? null : readTime(value, new Date()));
  };
  // A time he types reads back as he types, and says what it could not read
  // only once he asks.
  const type = (typed: string) => {
    setWords(typed);
    const read = readTime(typed, new Date());
    setReading("at" in read ? read : null);
  };
  const ask = (event: FormEvent) => {
    event.preventDefault();
    if (words.trim()) setReading(readTime(words, new Date()));
  };
  // A time is read again as he applies it, so one that passed while he looked
  // is refused here rather than sent.
  const apply = () => {
    if (picked === "now") void send("resume");
    else if (picked === "none") void send("pause");
    else if (picked === "stop") {
      setStopAsked(true);
      return;
    } else {
      const fresh = readTime(picked === "other" ? words : picked, new Date());
      if (!("at" in fresh)) {
        setReading(fresh);
        return;
      }
      void send("pause", fresh.at.toISOString());
    }
    pick("");
  };
  const close = () => {
    setStopAsked(false);
    pick("");
  };
  return <section className="scheduled-task" aria-label="Schedule">
    <div className="scheduled-hero">
      <Avatar persona={personaFor(task)} small />
      <div className="scheduled-runs">
        <p className="scheduled-label">Runs</p>
        <time className="scheduled-when" dateTime={runs.toISOString()}>{runsAt(runs)}</time>
        <p className="scheduled-until">{timeUntil(runs, new Date(now))}</p>
      </div>
      <form className="scheduled-change" onSubmit={ask}>
        <select aria-label="Change when it runs" value={picked} disabled={isChanging} onChange={(event) => pick(event.target.value)}>
          {CHOICES.map(([value, label]) => <option key={label} value={value}>{label}</option>)}
        </select>
        {picked === "other" && <>
          <label htmlFor={field}>When should it run?</label>
          <input id={field} type="text" autoComplete="off" spellCheck={false} placeholder="tomorrow 9am, Friday at 8, Dec 6 2pm" value={words} onChange={(event) => type(event.target.value)} autoFocus />
        </>}
        {reading && <p className={"scheduled-reading" + ("problem" in reading ? " problem" : "")} role="status">{"at" in reading ? "Runs " + runsAt(reading.at) : reading.problem}</p>}
        {picked && <button type="button" className={"labelled-button " + (picked === "stop" ? "danger" : "primary")} disabled={isChanging} onClick={apply}>{picked === "now" ? <><Icon name="play" /><span>Run now</span></> : picked === "stop" ? <><Icon name="trash" /><span>Stop</span></> : <><Icon name="check" /><span>Save</span></>}</button>}
      </form>
    </div>
    <dl className="scheduled-facts">
      <div><dt>Goblin</dt><dd>{task.goblin_title || goblinName(task)}</dd></div>
      <div><dt>Project</dt><dd>{task.project}</dd></div>
      <div><dt>Goal</dt><dd>{name}</dd></div>
      <div><dt>Why it waits</dt><dd>{why}</dd></div>
    </dl>
    <button className="text-button scheduled-chat" onClick={onOpenChat}><Icon name="comment" /><span>Open its last conversation</span></button>
    {isStopAsked && <StopTaskDialog task={task} canPause={false} onPause={close} onStop={() => { close(); void send("stop"); }} onClose={close} />}
  </section>;
}
