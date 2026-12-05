import assert from "node:assert/strict";
import test from "node:test";
import { taskStatus } from "./task-status.ts";
import { parseSnapshot } from "./types.ts";

// The Overlord, 2026-12-03 (#3368), of Merle's card reading Working while her
// full tests ran and her chat sat quiet: "if a CI is running or if a
// verification is running, shouldn't my status show?" While a goblin's verify,
// gate run or CI runs, its status says so with how long it has run, and once
// the run ends, how it went, until the goblin reports again. A question, a
// wait on him, a pause or a start says that instead.
const NOW = "2026-12-03T20:00:00Z";
const ago = (minutes: number) => new Date(Date.parse(NOW) - minutes * 60_000).toISOString();
const REPORTED = ago(30);
const PR = "https://github.com/o/code-goblins/pull/700";
const merle = (fields: Record<string, unknown> = {}) => ({
  id: "cg-merle", title: "Brand builder", goblin_name: "Merle", goblin_title: "Brand Builder", project: "code-goblins", phase: "working", report: "working",
  generation: "cg-merle-1", since: ago(400), reported_at: REPORTED, verified: false, ...fields,
});
const tree = (fields: Record<string, unknown> = {}, children: object[] = []) => ({ tree: { task_id: "cg-merle", generation: "cg-merle-1", harness: "claude", children, ...fields } });
const gate = (state: string, label: string, minutes: number, fields: Record<string, unknown> = {}) => ({ id: "gate:01RUN", kind: "gate", label, state, started: ago(minutes), ...fields });
const checks = (state: string, fields: Record<string, unknown> = {}) => ({ pr: PR, hosted_checks: { head: "a".repeat(40), state, checks: 24, ...fields } });
const read = (task: Record<string, unknown>) => {
  const snapshot = parseSnapshot({ healthy: true, at: NOW, tasks: [task] });
  return taskStatus(snapshot.tasks[0], snapshot);
};

test("a goblin whose verify, gate run or CI runs says which and for how long, in blue", () => {
  for (const [name, task, text] of [
    ["its full tests", merle(tree({ verify: { tier: "full", status: "running", started: ago(12) } })), "Verifying, full tests, 12 min"],
    ["its quick tests just started", merle(tree({ verify: { tier: "fast", status: "running", started: ago(0.5) } })), "Verifying, quick tests, under 1 min"],
    ["its tests for over an hour", merle(tree({ verify: { tier: "deep", status: "running", started: ago(75) } })), "Verifying, deep tests, 1 h 15 min"],
    ["its gate's tests", merle({ phase: "review", gate_step: "test", ...tree({}, [gate("working", "Gate: test", 8)]) }), "In review gate: tests, 8 min"],
    ["its gate's review while the session is quiet", merle({ phase: "idle", ...tree({}, [gate("working", "Gate: review", 3)]) }), "In review gate: code review, 3 min"],
    ["CI on its pull request", merle(checks("pending", { done: 18, started: ago(6) })), "CI running, 18 of 24 checks"],
    ["CI it waits on", merle({ phase: "waiting", waiting_on: "ci", ...checks("pending", { done: 2 }) }), "CI running, 2 of 24 checks"],
    ["CI that waits for runners", merle(checks("waiting")), "CI waiting for runners"],
    ["CI with an incomplete check list", merle(checks("incomplete")), "CI checks incomplete"],
    ["its gate's CI step", merle({ phase: "review", gate_step: "ci", ...checks("pending", { done: 18 }), ...tree({}, [gate("working", "Gate: ci", 9)]) }), "CI running, 18 of 24 checks"],
  ] as const) {
    assert.deepEqual([read(task).text, read(task).phase], [text, "pr-pending"], name);
  }
});

test("the session's run line says what runs and how far it got, and only while it runs", () => {
  assert.deepEqual(read(merle(tree({ verify: { tier: "full", status: "running", started: ago(12) } }))).run, { head: "Verifying, full tests", progress: "12 min so far" });
  assert.deepEqual(read(merle(checks("pending", { done: 18, started: ago(6) }))).run, { head: "CI running", progress: "18 of 24 checks done · 6 min" });
  assert.deepEqual(read(merle(tree({}, [gate("working", "Gate: test", 8, { last_line: "ok internal/supervisor 41.2s" })]))).run, { head: "In review gate: tests", progress: "8 min so far · ok internal/supervisor 41.2s" });
  assert.equal(read(merle(tree({ verify: { tier: "full", status: "passed", started: ago(25), ended: ago(6) } }))).run, undefined);
});

test("a run that ended after the goblin's last report says how it went, in its colour", () => {
  for (const [name, task, text, phase] of [
    ["full tests passed", merle(tree({ verify: { tier: "full", status: "passed", started: ago(25), ended: ago(6) } })), "Full tests passed in 19 min", "pr-passed"],
    ["quick tests failed", merle(tree({ verify: { tier: "fast", status: "failed", started: ago(15), ended: ago(6) } })), "Quick tests failed after 9 min", "pr-failed"],
    ["tests that took an earlier pass", merle(tree({ verify: { tier: "full", status: "passed", ended: ago(6) } })), "Full tests passed", "pr-passed"],
    ["tests that never got a turn", merle(tree({ verify: { tier: "full", status: "not_run", started: ago(8), ended: ago(6) } })), "Full tests did not run", "pr-cancelled"],
    ["its gate passed", merle(tree({}, [gate("done", "Gate passed", 40, { finished: ago(5) })])), "Gate passed", "pr-passed"],
    ["its gate failed at its tests", merle(tree({}, [gate("failed", "Gate: test", 40, { finished: ago(5) })])), "Gate failed at tests", "pr-failed"],
    ["its gate failed", merle(tree({}, [gate("failed", "Gate failed", 40, { finished: ago(5) })])), "Gate failed", "pr-failed"],
    ["its CI failed", merle(checks("failed", { failed: ["test"], ended: ago(4) })), "Checks failed", "pr-failed"],
    ["its CI passed", merle(checks("passed", { ended: ago(4) })), "Checks passed", "pr-passed"],
    ["the newest of two", merle({ ...checks("failed", { ended: ago(10) }), ...tree({ verify: { tier: "full", status: "passed", started: ago(20), ended: ago(4) } }) }), "Full tests passed in 16 min", "pr-passed"],
  ] as const) {
    assert.deepEqual([read(task).text, read(task).phase], [text, phase], name);
  }
});

test("a goblin with nothing running, or whose run ended before its last report, keeps today's status", () => {
  for (const [name, task] of [
    ["nothing ran", merle()],
    ["its tests ended before it reported", merle(tree({ verify: { tier: "full", status: "passed", started: ago(60), ended: ago(40) } }))],
    ["its CI ended before it reported", merle(checks("passed", { ended: ago(45) }))],
    ["its CI says no end", merle(checks("passed"))],
  ] as const) {
    assert.deepEqual([read(task).text, read(task).phase, read(task).run], ["Working", "working", undefined], name);
  }
});

test("a question, a wait on him, a pause, a start or a place in the machine's line wins over a run", () => {
  const running = tree({ verify: { tier: "full", status: "running", started: ago(12) } });
  for (const [name, task, text] of [
    ["a question to the CEO", merle({ phase: "blocked", report: "blocked", reason: "Which key?", ...running }), "Waiting on the CEO"],
    ["a wait on him", merle({ phase: "waiting", waiting_on: "overlord", ...running }), "Waiting on the CEO"],
    ["a wait on another goblin", merle({ phase: "waiting", waiting_on: "cg-other", ...running }), "Waiting on cg-other"],
    ["a pause", merle({ phase: "paused", ...running }), "Paused until you resume it"],
    ["a start", merle({ starting: true, ...running }), "Starting"],
    ["its run waits in the machine's line", merle({ phase: "waiting", waiting_on: "memory", ...tree({ line_place: 2, verify: { tier: "full", status: "running", started: ago(12) } }) }), "2nd in line for the machine"],
    ["its done report", merle({ phase: "done", report: "done", pr: PR, ...running }), "Landing, waits to merge"],
  ] as const) {
    assert.equal(read(task).text, text, name);
    assert.equal(read(task).run, undefined, name);
  }
});
