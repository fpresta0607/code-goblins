import type { CeoJob } from "./types";
import { ceoJobWords } from "./ceo-job";
import { Icon } from "./Icon";
import "./merge-train.css";

// A long command the CEO ran, as the job it runs as outside the CEO's
// session: the command, how long it has run or how it ended, and while it
// runs the command that ends it, which a tip says in full.
export function CeoJobCard({ job, now }: { job: CeoJob; now: number }) {
  const words = ceoJobWords(job, now);
  return <section className="train-card ceo-job-card" aria-label={"CEO job " + job.id}>
    <span className="train-head">
      <span className="train-mark"><Icon name="clock" /></span>
      <span className="train-title"><strong>CEO job</strong><span className="card-repo">{words.command}</span></span>
    </span>
    <span className={"train-status train-" + (job.state === "running" ? "pending" : job.exit === 0 ? "passed" : "failed")} {...(job.outcome ? { "data-tip": job.outcome } : {})}><span className="status-dot" />{words.age}</span>
    {words.stop && <p className="train-note">End it: <code>{words.stop}</code></p>}
  </section>;
}
