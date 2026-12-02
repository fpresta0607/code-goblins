import { useState } from "react";
import { createPortal } from "react-dom";
import type { Snapshot, Task } from "./types";
import { ScheduledAsksPanel } from "./scheduled-asks";
import { scheduleRows, startsAt } from "./task-placement";
import "./schedule-list.css";

// Scheduled work as one list, laid out as Infinitary lays out its automations
// and reminders (#3119): each task held until a time and each scheduled ask
// (#3038), a row each with its name and its next run, soonest first, and the
// paused asks last. A task's row opens its panel and an ask's row the window
// of the scheduled asks. Nothing shows while nothing is scheduled.
export function ScheduleList({ snapshot, now, selected, onSelect }: {
  snapshot: Snapshot; now: number; selected?: string;
  onSelect: (task: Task, source: HTMLElement) => void;
}) {
  const [isOpen, setIsOpen] = useState(false);
  const rows = scheduleRows(snapshot, now);
  if (!rows.length) return null;
  const paused = rows.filter((row) => row.when === "Paused").length;
  return <section className="task-group schedule-list" aria-label="Scheduled">
    <h3 className="column-divider">Scheduled<span className="column-count">{rows.length}</span>{paused > 0 && <span className="task-group-note">{rows.length - paused} on · {paused} paused</span>}</h3>
    <ul>
      {rows.map((row) => <li key={row.key}>
        <button className={"schedule-row" + (row.task && row.task.id === selected ? " selected" : "")} onClick={(event) => row.task ? onSelect(row.task, event.currentTarget) : setIsOpen(true)}>
          <span className={"schedule-dot " + (row.when === "Paused" ? "paused" : row.kind === "Task" ? "task" : "ask")} aria-hidden="true" />
          <span className="schedule-name">{row.name}</span>
          <span className={"schedule-when" + (row.when === "Paused" ? " paused" : "")}>{row.kind === "Task" ? "Starts " + row.when : row.when === "Paused" ? "Paused" : "Next " + row.when}</span>
          <span className="schedule-sub"><span className="schedule-kind">{row.kind}</span>{row.task ? row.task.project : row.ask?.last ? `Last: ${row.ask.last.result}, ${startsAt(row.ask.last.at, now)}` : "Not run yet"}</span>
        </button>
      </li>)}
    </ul>
    {isOpen && createPortal(<ScheduledAsksPanel asks={snapshot.scheduled_asks ?? []} onClose={() => setIsOpen(false)} />, document.body)}
  </section>;
}
