import test from "node:test";
import assert from "node:assert/strict";
import { asItems, asksHim, closedElsewhere, openKeys, settledItems, settledLabel, waitingItems } from "./commandQueue.ts";
import { boardAlerts } from "./alertRules.ts";
import { holdClosed } from "./item-state.ts";
import { parseClosedItems, parseSnapshot } from "./types.ts";

const question = (id: string, task: string, created_at: string) => ({ id, identity: "i-" + id, task, created_at, status: "pending", options: ["A", "B"] });
const shipped = (id: string, created_at: string, state = "open", extra: Record<string, unknown> = {}) => ({
  id, identity: "n-" + id, repository: "owner/code-goblins", project: "Code Goblins", kind: "on-merge", live: "merged", title: "Two changes merged into Code Goblins", status: "Merged", tone: "off",
  changes: [{ line: "The window opens inside your screen.", behind: false, number: 7, url: "https://github.com/owner/code-goblins/pull/7" }], state, created_at, updated_at: created_at, ...extra,
});
const board = (parts: Record<string, unknown>) => parseSnapshot({ healthy: true, at: "2026-12-04T02:00:00Z", tasks: [], attention: [], questions: [], ...parts });

test("a shipped card is open while its state is open, and comes after every question however old it is", () => {
  const snapshot = board({
    questions: [question("later", "", "2026-12-04T01:50:00Z"), question("goblins-own", "billing", "2026-12-04T01:58:00Z")],
    shipped: [shipped("train:a", "2026-12-03T08:00:00Z"), shipped("train:b", "2026-12-03T09:00:00Z", "seen")],
  });

  const keys = waitingItems(snapshot).map((item) => item.key);

  assert.deepEqual(keys, ["question:later", "shipped:train:a"]);
  assert.deepEqual(settledItems(snapshot).map((item) => item.key), ["shipped:train:b"]);
});

test("shipped cards sort among themselves by their time, after every other kind", () => {
  const snapshot = board({
    questions: [question("ask", "", "2026-12-04T01:50:00Z")],
    reviews: [{ id: "page", identity: "r", task: "", title: "Look", created_at: "2026-12-04T01:55:00Z", updated_at: "2026-12-04T01:55:00Z", state: "open" }],
    shipped: [shipped("train:newer", "2026-12-03T09:00:00Z"), shipped("train:older", "2026-12-03T08:00:00Z")],
  });

  assert.deepEqual(waitingItems(snapshot).map((item) => item.key), ["question:ask", "review:page", "shipped:train:older", "shipped:train:newer"]);
});

test("a shipped card asks him nothing", () => {
  const snapshot = board({ questions: [question("ask", "", "2026-12-04T01:50:00Z")], shipped: [shipped("train:a", "2026-12-03T08:00:00Z")] });

  assert.deepEqual(waitingItems(snapshot).map(asksHim), [true, false]);
});

test("a shipped card raises no alert and is not among the items announced", () => {
  const before = board({});
  const after = board({ shipped: [shipped("train:a", "2026-12-03T08:00:00Z")] });

  assert.deepEqual(boardAlerts(before, after), []);
  assert.deepEqual([...openKeys(after)], []);
});

test("his Got it closes a shipped card as seen in the frame he sends it, and a snapshot that still shows it open brings nothing back", () => {
  const open = board({ shipped: [shipped("train:a", "2026-12-03T08:00:00Z")] });
  const sent = new Map([["shipped:train:a", { kind: "shipped_clear", id: "request-1", text: "", answer_kind: "", created_at: "2026-12-03T08:00:00Z" }]]);

  const held = holdClosed(open, new Map(), sent);

  assert.equal(held.shipped?.[0].state, "seen");
  assert.deepEqual(waitingItems(held), []);
  assert.deepEqual(settledItems(held).map((item) => item.key), ["shipped:train:a"]);
});

test("a seen shipped card shows in History as its pill, and History reads the ones closed earlier", () => {
  const read = parseClosedItems({ shipped: [shipped("train:old", "2026-11-01T08:00:00Z", "seen", { status: "Live at precisiondocs.ai" })] });

  const items = settledItems(board({ shipped: read.shipped }));

  assert.equal(settledLabel(items[0], []), "Live at precisiondocs.ai");
});

test("a shipped card he closed on another board finishes on this one as closed", () => {
  const [open, seen] = asItems(board({ shipped: [shipped("train:a", "2026-12-03T08:00:00Z"), shipped("train:b", "2026-12-03T09:00:00Z", "seen")] }));

  assert.equal(closedElsewhere(open, []), "");
  assert.equal(closedElsewhere(seen, []), "Closed");
});
