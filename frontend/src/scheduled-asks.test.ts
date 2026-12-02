import assert from "node:assert/strict";
import test from "node:test";
import { parseSnapshot } from "./types.ts";

test("scheduled asks keep each rule, its next run and its last", () => {
  const asks = [
    { name: "pull-requests", project: "code-goblins", ask: "Summarize open pull requests", schedule: "mon at 08:00", paused: false, next: "2026-12-07T13:00:00Z",
      last: { planned: "2026-11-30T13:00:00Z", count: 3, at: "2026-11-30T13:01:00Z", result: "asked the CEO" } },
    { name: "weekly-audit", project: "code-goblins", ask: "Audit the backlog", schedule: "every 60 minutes", paused: true, next: "" },
  ];
  assert.deepEqual(parseSnapshot({ healthy: true, scheduled_asks: asks }).scheduled_asks, asks);
});

test("a board with no scheduled asks lists none", () => {
  assert.deepEqual(parseSnapshot({ healthy: true }).scheduled_asks, []);
});
