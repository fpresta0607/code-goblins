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

// The quick choices, each the words it reads, as Todoist offers Tomorrow and
// Next week beside its own field.
const QUICK = [["In 1 hour", "in 1 hour"], ["Tomorrow 9 AM", "tomorrow 9am"], ["Next Monday 9 AM", "next monday 9am"]] as const;

// A goblin paused until a time opens to its schedule rather than its chat
// (the Overlord, 2026-12-04: "when you click on a scheduled task it should a
// task panel with controls for task and edit of time when it runs", #3427),
// laid out as a scheduled email waits in HubSpot: its goblin's picture, when
// it runs in his time zone and how long until then, what it is, and why it
// waits, in its own words when it paused. Change time takes a time in his
// words or a quick choice and reads it back before it saves, as a reminder
// set by asking is confirmed, and saving pauses the goblin again until then,
// the same goblins pause --until the CEO runs. Run now resumes it, Keep
// waiting with no time leaves it paused until his Resume, and Stop ends it.
// Its last conversation is one press away, and nothing here moves.
export function ScheduledTaskPanel({ task, snapshot, now, onOpenChat }: { task: Task; snapshot: Snapshot; now: number; onOpenChat: () => void }) {
  const [isEditing, setEditing] = useState(false);
  const [words, setWords] = useState("");
  const [reading, setReading] = useState<TimeReading | null>(null);
  const [isStopAsked, setStopAsked] = useState(false);
  const field = useId();
  const isChanging = !!task.starting || !!task.switching || ["pausing", "stopping", "resuming"].includes(task.phase);
  const send = useTaskAction(task, snapshot, isChanging);
  const runs = new Date(startTime(task));
  const why = reportSaid(task.last_report || "").sentence || "It said nothing more when it paused.";
  const name = taskName(task);
  const read = (typed: string) => {
    setWords(typed);
    setReading(readTime(typed, new Date()));
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (words.trim()) read(words);
  };
  const close = () => {
    setEditing(false);
    setWords("");
    setReading(null);
  };
  // The words are read again as he saves, so a time that passed while he
  // looked is refused here rather than sent.
  const save = () => {
    const fresh = readTime(words, new Date());
    if (!("at" in fresh)) {
      setReading(fresh);
      return;
    }
    void send("pause", fresh.at.toISOString());
    close();
  };
  return <section className="scheduled-task" aria-label="Schedule">
    <div className="scheduled-hero">
      <Avatar persona={personaFor(task)} small />
      <div className="scheduled-runs">
        <p className="scheduled-label">Runs</p>
        <time className="scheduled-when" dateTime={runs.toISOString()}>{runsAt(runs)}</time>
        <p className="scheduled-until">{timeUntil(runs, new Date(now))}</p>
      </div>
    </div>
    <dl className="scheduled-facts">
      <div><dt>Goblin</dt><dd>{task.goblin_title || goblinName(task)}</dd></div>
      <div><dt>Project</dt><dd>{task.project}</dd></div>
      <div><dt>Goal</dt><dd>{name}</dd></div>
      <div><dt>Why it waits</dt><dd>{why}</dd></div>
    </dl>
    <div className="task-controls" role="group" aria-label={"Controls for " + name}>
      <button className="labelled-button" aria-expanded={isEditing} disabled={isChanging} onClick={() => isEditing ? close() : setEditing(true)}><Icon name="clock" /><span>Change time</span></button>
      <button className="labelled-button" disabled={isChanging} onClick={() => void send("resume")}><Icon name="play" /><span>Run now</span></button>
      <button className="labelled-button" disabled={isChanging} onClick={() => void send("pause")}><Icon name="pause" /><span>Keep waiting with no time</span></button>
      <button className="labelled-button danger" aria-label={"Stop " + name} disabled={isChanging} onClick={() => setStopAsked(true)}><Icon name="trash" /><span>Stop</span></button>
    </div>
    {isEditing && <form className="scheduled-change" onSubmit={submit}>
      <div className="scheduled-quick" role="group" aria-label="Quick choices">
        {QUICK.map(([label, said]) => <button key={label} type="button" className="scheduled-chip" onClick={() => read(said)}>{label}</button>)}
      </div>
      <label htmlFor={field}>When should it run?</label>
      <div className="scheduled-ask">
        <input id={field} type="text" autoComplete="off" spellCheck={false} placeholder="tomorrow 9am, Friday at 8, Dec 6 2pm" value={words} onChange={(event) => { setWords(event.target.value); setReading(null); }} autoFocus />
        <button type="submit" className="labelled-button" disabled={!words.trim()}><span>Read it</span></button>
      </div>
      <p className={"scheduled-reading" + (reading && "problem" in reading ? " problem" : "")} role="status">{reading ? "at" in reading ? "Runs " + runsAt(reading.at) : reading.problem : ""}</p>
      <div className="scheduled-confirm">
        {reading && "at" in reading && <button type="button" className="labelled-button primary" onClick={save}><Icon name="check" /><span>Save</span></button>}
        <button type="button" className="labelled-button" onClick={close}><span>Cancel</span></button>
      </div>
    </form>}
    <button className="text-button scheduled-chat" onClick={onOpenChat}><Icon name="comment" /><span>Open its last conversation</span></button>
    {isStopAsked && <StopTaskDialog task={task} canPause={false} onPause={() => setStopAsked(false)} onStop={() => { setStopAsked(false); void send("stop"); }} onClose={() => setStopAsked(false)} />}
  </section>;
}
