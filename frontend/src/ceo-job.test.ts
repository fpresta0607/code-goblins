import assert from "node:assert/strict";
import test from "node:test";
import { ceoJobWords } from "./ceo-job.ts";
import { parseSnapshot } from "./types.ts";
import type { CeoJob } from "./types.ts";

const NOW = Date.parse("2026-12-02T23:30:00Z");
const job = (overrides: Partial<CeoJob>): CeoJob => ({
  id: "20261202T232000Z-abcdef", args: ["pr", "train", "code-goblins"], subject: "", limit_seconds: 21600,
  started: "2026-12-02T23:20:00Z", state: "running", ended: "", exit: 0, outcome: "", ...overrides,
});

test("a running job says its command, how long it has run and how to end it", () => {
  assert.deepEqual(ceoJobWords(job({}), NOW), { command: "goblins pr train code-goblins", age: "Running for 10m 0s", stop: "goblins job stop 20261202T232000Z-abcdef" });
});

test("a job's command quotes an argument that is empty or holds a space or a quote", () => {
  const args = ["pipeline", "respond", "T", "--instructions", "drop the retry loop", "--reason", "", "say \"no\""];
  assert.equal(ceoJobWords(job({ args }), NOW).command, "goblins pipeline respond T --instructions \"drop the retry loop\" --reason \"\" \"say \\\"no\\\"\"");
});

test("an ended job says how and when it ended and offers no end", () => {
  const cases: [string, Partial<CeoJob>, string][] = [
    ["with its exit", { state: "ended", ended: "2026-12-02T23:25:00Z", exit: 0 }, "Ended with exit 0, 5 minutes ago"],
    ["lost", { state: "ended", ended: "2026-12-02T23:29:30Z", exit: -1 }, "Ended without saying how, just now"],
    ["stopped", { state: "ended", ended: "2026-12-02T23:25:00Z", exit: -2 }, "Was stopped, 5 minutes ago"],
    ["ended at its limit", { state: "ended", ended: "2026-12-02T23:25:00Z", exit: -3 }, "Was ended at its limit, 5 minutes ago"],
  ];
  for (const [name, overrides, age] of cases) {
    assert.deepEqual(ceoJobWords(job(overrides), NOW), { command: "goblins pr train code-goblins", age, stop: "" }, name);
  }
});

test("the snapshot reads the CEO's jobs, a running one without an end", () => {
  const snapshot = parseSnapshot({ healthy: true, ceo_jobs: [{ id: "20261202T232000Z-abcdef", args: ["memory", "sync"], limit_seconds: 1800, started: "2026-12-02T23:20:00Z", runner: { pid: 7 }, state: "running", exit: 0 }] });
  assert.deepEqual(snapshot.ceo_jobs, [job({ args: ["memory", "sync"], limit_seconds: 1800 })]);
});
