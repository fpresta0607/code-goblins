import type { CeoJob } from "./types";
import { ceoJobLook } from "./ceo-job";
import { CeoJobDetails } from "./ceo-job-details";
import { Icon } from "./Icon";
import "./merge-train.css";

// A long command the CEO ran that acts on no goblin's task and no merge
// train, such as a memory sync, as the job it runs as outside the CEO's
// session, in plain words (#3383): what it does under its kind's icon, that
// it is the CEO's and the project it is for, and where it stands in the train
// card's words and tones. Its command, how to end it and its exit wait in its
// Details. A job on a goblin's task or a train shows on that card instead.
export function CeoJobCard({ job, now }: { job: CeoJob; now: number }) {
  const look = ceoJobLook(job, now);
  return <section className="train-card ceo-job-card" aria-label={"CEO job: " + look.title + ", " + look.status}>
    <span className="train-head">
      <span className="train-mark"><Icon name={look.icon} /></span>
      <span className="train-title"><strong>{look.title}</strong><span className="card-repo">{["CEO job", look.project].filter(Boolean).join(", ")}</span></span>
    </span>
    <span className={"train-status train-" + look.tone}><span className="status-dot" />{look.status}</span>
    <CeoJobDetails name={look.title} command={look.command} stop={look.stop} outcome={job.outcome} />
  </section>;
}
