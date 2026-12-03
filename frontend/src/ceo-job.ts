import type { CeoJob } from "./types";
import { ago } from "./browser-logins.ts";
import { elapsed } from "./claude-transcript.ts";

// What a CEO job's card says: the command the CEO ran, how long it has run or
// when and how it ended, and, while it runs, the command that ends it.
export function ceoJobWords(job: CeoJob, now: number): { command: string; age: string; stop: string } {
  const command = "goblins " + job.args.join(" ");
  if (job.state === "running") return { command, age: "Running for " + elapsed(job.started, now), stop: "goblins job stop " + job.id };
  const how = job.exit === -1 ? "ended without saying how" : "ended with exit " + job.exit;
  return { command, age: how[0].toUpperCase() + how.slice(1) + ", " + ago(job.ended, now), stop: "" };
}
