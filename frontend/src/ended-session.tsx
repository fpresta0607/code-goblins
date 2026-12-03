import { Icon } from "./Icon";
import type { Task } from "./types";
import type { sessionEnd } from "./session-end";
import "./ended-session.css";
import { reportSaid } from "./task-words";
import { RawDetails } from "./raw-details";
import { linkedSentence } from "./messageText";

// A paused session's terminal is still: it says why it paused, its status as
// its card reads it, and, unless it went on in the cloud, that there is no
// screen until it resumes (#3235).
export function EndedSession({ task, kind, status }: { task: Task; kind: NonNullable<ReturnType<typeof sessionEnd>>; status?: string }) {
  const at = kind === "retired" ? task.retired_at || "" : task.at;
  const date = new Date(at);
  const hasTime = Number.isFinite(date.getTime()) && date.getUTCFullYear() > 1;
  const label = kind[0].toUpperCase() + kind.slice(1);
  const report = reportSaid(task.last_report || "");
  return <section className="ended-session" aria-label={"Session " + kind}>
    <div className="ended-session-content">
      <span className="ended-session-icon"><Icon name={kind === "retired" ? "terminal" : kind === "paused" ? "pause-circle" : "stop-circle"} /></span>
      <h2>{"Session " + kind}</h2>
      {status && <p className="ended-session-status">{status}</p>}
      {hasTime && <p className="ended-session-time">{label} <time dateTime={at}>{date.toLocaleDateString(undefined, { month: "short", day: "numeric" })} at {date.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hour12: false })}</time></p>}
      {kind === "paused" && !task.cloud_handoff && <p className="ended-session-why">Its terminal closed when it paused, so there is no screen to show. Resume starts it again.</p>}
      {report.sentence && <div className="ended-session-report"><p><Icon name="task" />Last report</p><p>{linkedSentence(report.sentence, report.links)}</p><RawDetails lines={report.details} links={report.links} /></div>}
      {task.handoff && <a className="ended-session-handoff" href={"/api/tasks/" + encodeURIComponent(task.id.replace(/^finished:/, "")) + "/handoff"} target="_blank" rel="noreferrer"><Icon name="file" />Open handoff</a>}
    </div>
  </section>;
}
