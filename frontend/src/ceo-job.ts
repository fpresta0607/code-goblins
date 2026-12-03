import type { CeoJob } from "./types";
import { ago } from "./browser-logins.ts";
import { elapsed } from "./claude-transcript.ts";

// How a job ended whose runner did not say how its command ended, by the exit
// package ceojob gives it: lost, stopped with goblins job stop, or ended by
// the supervisor past its limit.
const UNSAID_ENDS: Record<number, string> = { [-1]: "ended without saying how", [-2]: "was stopped", [-3]: "was ended at its limit" };

// What a CEO job's card says: the command the CEO ran, an argument that is
// empty or holds a space or a quote quoted as ceojob's Command quotes it, how
// long it has run or when and how it ended, and, while it runs, the command
// that ends it.
export function ceoJobWords(job: CeoJob, now: number): { command: string; age: string; stop: string } {
  const command = ["goblins", ...job.args.map((arg) => (arg === "" || /[\s"]/.test(arg) ? JSON.stringify(arg) : arg))].join(" ");
  if (job.state === "running") return { command, age: "Running for " + elapsed(job.started, now), stop: "goblins job stop " + job.id };
  const how = UNSAID_ENDS[job.exit] ?? "ended with exit " + job.exit;
  return { command, age: how[0].toUpperCase() + how.slice(1) + ", " + ago(job.ended, now), stop: "" };
}
