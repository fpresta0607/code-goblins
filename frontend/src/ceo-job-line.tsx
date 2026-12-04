import type { CeoJob } from "./types";
import { ceoJobLook } from "./ceo-job";
import { CeoJobDetails } from "./ceo-job-details";
import { Icon } from "./Icon";
import "./merge-train.css";

// A CEO job on the card of the work it acts on, a merge train's (#3383): one
// quiet line under its kind's icon, red when the job failed, as the train's
// own status says how the rest went, that says what the CEO does
// there and for how long, or how it ended, with its command, how to end it
// and its exit in its Details.
export function CeoJobLine({ job, now }: { job: CeoJob; now: number }) {
  const look = ceoJobLook(job, now);
  return <div className="ceo-job-line">
    <span className="ceo-job-line-text"><span className={"ceo-job-line-mark" + (look.tone === "failed" ? " train-failed" : "")}><Icon name={look.icon} /></span>{look.line}</span>
    <CeoJobDetails name={look.title} command={look.command} stop={look.stop} outcome={job.outcome} />
  </div>;
}
