import { test } from "node:test";
import assert from "node:assert/strict";
import { needsLook } from "./diagnostics.ts";
import { parseSnapshot, type TreeNode } from "./types.ts";

const MINUTE = 60_000;
const now = Date.parse("2026-12-02T12:00:00Z");
const ago = (minutes: number) => new Date(now - minutes * MINUTE).toISOString();

const child = (fields: Partial<TreeNode>): Partial<TreeNode> => ({
  id: "x", kind: "gate", group: "", parent: "", label: "", detail: "", task: "", state: "working", started: ago(30), last_activity: ago(20),
  finished: "", last_line: "", memory: 0, source_updated_at: ago(0), fetched_at: ago(0), ...fields,
});
const goblin = (id: string, name: string, children: Partial<TreeNode>[]) => ({
  id, title: name + "'s work", goblin_name: name, phase: "working", verified: false,
  tree: { task_id: id, generation: id + "-1", harness: "claude", memory: 0, own_memory: 0, conversation_at: "", children, line_place: 0, unread: [], source_updated_at: ago(0), fetched_at: ago(0) },
});

test("needsLook lists each goblin's failed or silent helper, job and gate run, with what it was and how long ago", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, tasks: [
    goblin("g1", "Zeke", [child({ id: "gate", kind: "gate", state: "failed", finished: ago(5) }), child({ id: "fine", kind: "gate", state: "done", finished: ago(1) })]),
    goblin("g2", "Ivy", [child({ id: "helper", kind: "helper", state: "silent", last_activity: ago(12) }), child({ id: "tests", kind: "job", group: "test", state: "failed", finished: ago(90) })]),
  ] });

  // Act
  const looks = needsLook(snapshot, now);

  // Assert
  assert.deepEqual(looks.map((look) => [look.task.id, look.node.id, look.what, look.when]), [
    ["g1", "gate", "Gate run", "failed 5m ago"],
    ["g2", "helper", "Helper goblin", "silent for 12m"],
    ["g2", "tests", "Test run", "failed 1h 30m ago"],
  ]);
});

test("needsLook leaves out sub-agents, background shells and monitors, and anything still working or done", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, tasks: [goblin("g1", "Zeke", [
    child({ id: "agent", kind: "subagent", state: "failed", finished: ago(2) }),
    child({ id: "shell", kind: "shell", state: "failed", finished: ago(2) }),
    child({ id: "monitor", kind: "monitor", state: "silent" }),
    child({ id: "working", kind: "gate", state: "working" }),
    child({ id: "waiting", kind: "gate", state: "waiting" }),
  ])] });

  // Act
  const looks = needsLook(snapshot, now);

  // Assert
  assert.deepEqual(looks, []);
});

test("needsLook says just now for a run that went silent or failed under a minute ago", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, tasks: [goblin("g1", "Zeke", [
    child({ id: "quiet", kind: "helper", state: "silent", last_activity: ago(0) }),
    child({ id: "broke", kind: "gate", state: "failed", finished: ago(0) }),
  ])] });

  // Act
  const looks = needsLook(snapshot, now);

  // Assert
  assert.deepEqual(looks.map((look) => look.when), ["silent just now", "failed just now"]);
});

test("needsLook is empty for goblins with no tree", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, tasks: [{ id: "g1", title: "Plain", phase: "working", verified: false }] });

  // Act
  const looks = needsLook(snapshot, now);

  // Assert
  assert.deepEqual(looks, []);
});
