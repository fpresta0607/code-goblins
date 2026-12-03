import { useState } from "react";
import { createPortal } from "react-dom";
import { Avatar } from "./Avatar";
import type { Snapshot, Task } from "./types";
import { ScheduledAsksPanel } from "./scheduled-asks";
import { scheduleRows, startsAt } from "./task-placement";
import { personaFor } from "./workflow";
import "./schedule-list.css";

// Scheduled work as one list, laid out as Infinitary lays out its automations
// and reminders (#3119): each task held until a time and each scheduled ask
// (#3038), a row each with its name and its next run, soonest first, and the
// paused asks last. A task's row shows its goblin's picture, and its name on a
// line of its own beside when it starts, with its title under it (#3341). A
// task's row opens its panel and an ask's row the window of the scheduled
// asks. Nothing shows while nothing is scheduled.
export function ScheduleList({ snapshot, now, selected, onSelect }: {
  snapshot: Snapshot; now: number; selected?: string;
  onSelect: (task: Task, source: HTMLElement) => void;
}) {
  const [isOpen, setIsOpen] = useState(false);
  const rows = scheduleRows(snapshot, now);
  if (!rows.length) return null;
  return <section className="task-group schedule-list" aria-label="Scheduled">
    <h3 className="column-divider">Scheduled<span className="column-count">{rows.length}</span></h3>
    <ul>
      {rows.map((row) => {
        const title = row.task?.goblin_name ? row.task.goblin_title : "";
        return <li key={row.key}>
          <button className={"schedule-row" + (row.task && row.task.id === selected ? " selected" : "")} onClick={(event) => row.task ? onSelect(row.task, event.currentTarget) : setIsOpen(true)}>
            {row.task ? <Avatar persona={personaFor(row.task)} /> : <span className="schedule-mark" aria-hidden="true"><span className={"schedule-dot " + (row.when === "Paused" ? "paused" : "ask")} /></span>}
            <span className="schedule-copy">
              <span className="schedule-head">
                <span className="schedule-name">{row.task?.goblin_name || row.name}</span>
                <span className={"schedule-when" + (row.when === "Paused" ? " paused" : "")}>{row.kind === "Task" ? "Starts " + row.when : row.when === "Paused" ? "Paused" : "Next " + row.when}</span>
              </span>
              {title && <span className="schedule-title">{title}</span>}
              <span className="schedule-sub"><span className="schedule-kind">{row.kind}</span>{row.task ? row.task.project : row.ask?.last ? `Last: ${row.ask.last.result}, ${startsAt(row.ask.last.at, now)}` : "Not run yet"}</span>
            </span>
          </button>
        </li>;
      })}
    </ul>
    {isOpen && createPortal(<ScheduledAsksPanel asks={snapshot.scheduled_asks ?? []} onClose={() => setIsOpen(false)} />, document.body)}
  </section>;
}
