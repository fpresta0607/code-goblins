import { test } from "node:test";
import assert from "node:assert/strict";
import { pastTheirLine, resourceScale, resourceTip, resourceValue } from "./resource-watch.ts";
import { parseSnapshot, type ResourceMeasure } from "./types.ts";

const since = "2026-12-02T22:37:00Z";
const stalled: ResourceMeasure = { key: "file-access:C:", name: "File access on C:", unit: "ms", value: 130_400, line: 1000, is_floor: false, is_over: true, since, worst: 130_400,
  holds: "every goblin's and the gate's file work on it", unread: "" };
const memory: ResourceMeasure = { key: "memory", name: "Free memory and commit", unit: "GB", value: 9.1, line: 6, is_floor: true, is_over: false, since: "", worst: 0, holds: "", unread: "" };

test("a measure's value reads in its unit as the supervisor says it", () => {
  for (const [value, unit, want] of [
    [0.031, "ms", "0.0 ms"], [850, "ms", "850 ms"], [1000, "ms", "1.0 s"], [12_400, "ms", "12.4 s"],
    [130_400, "ms", "2m10s"], [3_725_000, "ms", "1h2m5s"], [91.6, "%", "92%"], [6, "GB", "6.0 GB"], [30, "min", "30 min"],
  ] as const) assert.equal(resourceValue(value, unit), want, `${value} ${unit}`);
});

test("only a measure past its line shows, and a board that does not watch shows none", () => {
  assert.deepEqual(pastTheirLine({ at: since, measures: [memory, stalled] }), [stalled]);
  assert.deepEqual(pastTheirLine(null), []);
});

test("a crossed measure's bar puts its line at the middle and fills to its value", () => {
  assert.deepEqual(resourceScale(stalled), { fill: 100, line: 50 });
  assert.deepEqual(resourceScale({ ...memory, value: 3, is_over: true }), { fill: 25, line: 50 });
});

test("the tip says since when, the worst, what the measure holds up and what the mark means", () => {
  const at = new Date(since).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
  assert.equal(resourceTip(stalled), `Past its 1.0 s line since ${at}, at worst 2m10s. It holds up every goblin's and the gate's file work on it. White mark: the 1.0 s line.`);
  assert.match(resourceTip({ ...stalled, unread: "the gate daemon's endpoint cannot be reached" }), /Its last sample was not read: the gate daemon's endpoint cannot be reached\./);
});

test("the snapshot carries the watch, and a board without one has none", () => {
  const snapshot = parseSnapshot({ healthy: true, instance: "fixture", resources: { at: since, measures: [{ key: "memory", name: "Free memory and commit", unit: "GB", value: 9.1, line: 6, is_floor: true }, { ...stalled }] } });
  assert.deepEqual(snapshot.resources, { at: since, measures: [memory, stalled] });
  assert.equal(parseSnapshot({ healthy: true, instance: "fixture" }).resources, null);
});
