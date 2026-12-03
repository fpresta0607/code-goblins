import assert from "node:assert/strict";
import test from "node:test";
import { queueOrder, scheduleRows, startsAt, taskGroup, waiting } from "./task-placement.ts";
import { taskStatus } from "./task-status.ts";
import { parseSnapshot, type Snapshot } from "./types.ts";
import { taskColumn } from "./workflow.ts";

// The Overlord, 2026-12-02, of a build held for a later night that sat under
// Paused in In progress for days: "in progress shouldn't have a paused section
// it should either go back to tasks" (#3119). In progress holds only work
// running now. A task that waits shows in Tasks with what it waits for, and a
// task held until a time shows in one schedule list with the scheduled asks,
// when it starts in the owner's own time zone.
const NOW = new Date(2026, 11, 2, 9, 0).getTime();
const FRIDAY_NIGHT = new Date(2026, 11, 4, 23, 0);
const MONDAY_MORNING = new Date(2026, 11, 7, 8, 0);
const PR = "https://github.com/o/code-goblins/pull/512";
const lifecycle = (phase: string, pause: Record<string, unknown>) => ({ phase, action: "pause", at: "2026-12-01T18:00:00Z", kept: [], stopped: [], problems: [], handoff_saved: true, validation_kept: false, pause: { at: "2026-12-01T18:00:00Z", ...pause } });
const goblin = (id: string, fields: Record<string, unknown> = {}) => ({ id, title: "Work of " + id, goblin_name: id, project: "code-goblins", phase: "idle", report: "working", generation: id + "-1", verified: false, ...fields });
const paused = (id: string, pause: Record<string, unknown>, phase = "paused") => goblin(id, { phase, lifecycle: lifecycle(phase, pause) });
const queued = (id: string, waits: object[] = []) => ({ id, title: "Work of " + id, project: "code-goblins", phase: "queued", generation: "", verified: false, waits });
const timeWait = (until: Date) => ({ kind: "time", target: "", until: until.toISOString(), bytes: 0, problem: "" });
const snapshotOf = (tasks: object[], asks: object[] = []): Snapshot => parseSnapshot({ healthy: true, tasks, scheduled_asks: asks });
const placeOf = (task: object) => {
  const snapshot = snapshotOf([task]);
  return { column: taskColumn(snapshot.tasks[0]), group: taskGroup(snapshot.tasks[0], NOW) };
};

test("only work running now is In progress, and no task is ever placed in a Paused column", () => {
  for (const [name, task, column] of [
    ["a working goblin", goblin("ana"), "In progress"],
    ["a goblin waiting on its gate while its terminal runs", goblin("ben", { report: "waiting" }), "In progress"],
    ["a goblin resuming, until it runs", paused("cal", { reason: "memory", until: "" }, "resuming"), "Tasks"],
    ["a goblin pausing", paused("dee", { reason: "overlord", until: "" }, "pausing"), "Tasks"],
    ["a goblin paused for memory", paused("eve", { reason: "memory", until: "" }), "Tasks"],
    ["a goblin paused until a time", paused("fay", { reason: "dependency", until: "date:" + FRIDAY_NIGHT.toISOString() }), "Tasks"],
    ["a queued task", queued("gus"), "Tasks"],
  ] as const) {
    // Act
    const place = placeOf(task);

    // Assert
    assert.equal(place.column, column, name);
    assert.notEqual(place.column as string, "Paused", name);
  }
});

test("a task in Tasks is up next in the queue, a paused goblin waiting, or scheduled for a time", () => {
  for (const [name, task, group] of [
    ["a queued task nothing holds", queued("ana"), "Up next"],
    ["a queued task held until a time ahead", queued("ben", [timeWait(FRIDAY_NIGHT)]), "Scheduled"],
    ["a queued task waiting on a pull request, last in the queue with its wait", queued("cal", [{ kind: "pr", target: PR, until: "", bytes: 0, problem: "" }]), "Up next"],
    ["a queued task waiting for memory, last in the queue with its wait", queued("dee", [{ kind: "memory", target: "", until: "", bytes: 6 * 2 ** 30, problem: "" }]), "Up next"],
    ["a goblin paused until a time ahead", paused("eve", { reason: "dependency", until: "date:" + FRIDAY_NIGHT.toISOString() }), "Scheduled"],
    ["a goblin whose time has come", paused("fay", { reason: "dependency", until: "date:" + new Date(NOW - 60_000).toISOString() }), "Waiting"],
    ["a goblin paused until a pull request merges", paused("gus", { reason: "dependency", until: "pr:" + PR }), "Waiting"],
    ["a goblin paused for an answer", paused("hal", { reason: "question", until: "q-1" }), "Waiting"],
    ["a goblin paused for memory", paused("ida", { reason: "memory", until: "" }), "Waiting"],
    ["a goblin paused by the owner", paused("jon", { reason: "overlord", until: "" }), "Waiting"],
    ["a goblin pausing", paused("kim", { reason: "overlord", until: "" }, "pausing"), "Waiting"],
    ["a goblin resuming", paused("lee", { reason: "overlord", until: "" }, "resuming"), "Waiting"],
    ["a goblin paused until a time ahead that the owner resumed early", paused("nia", { reason: "dependency", until: "date:" + FRIDAY_NIGHT.toISOString() }, "resuming"), "Waiting"],
    ["a goblin paused until a time ahead whose Resume waits its turn", { ...paused("oli", { reason: "dependency", until: "date:" + FRIDAY_NIGHT.toISOString() }), asked: true }, "Waiting"],
  ] as const) {
    assert.equal(placeOf(task).group, group, name);
  }
  assert.equal(placeOf(goblin("max")).group, "", "a task outside Tasks has no group");
});

test("a goblin paused until a time that is resuming, or whose Resume waits its turn, leaves the schedule and is on top of Waiting", () => {
  for (const [name, task] of [
    ["resuming", paused("build", { reason: "dependency", until: "date:" + FRIDAY_NIGHT.toISOString() }, "resuming")],
    ["asked to resume", { ...paused("build", { reason: "dependency", until: "date:" + FRIDAY_NIGHT.toISOString() }), asked: true }],
  ] as const) {
    // Arrange
    const snapshot = snapshotOf([paused("memory", { reason: "memory", until: "" }), task]);

    // Act
    const shown = waiting(snapshot, NOW);

    // Assert
    assert.deepEqual(shown.map((item) => item.id), ["build", "memory"], name);
    assert.deepEqual(scheduleRows(snapshot, NOW), [], name);
  }
});

test("a waiting task says what it waits on", () => {
  for (const [name, task, words] of [
    ["a pull request", paused("ana", { reason: "dependency", until: "pr:" + PR }), "Paused until PR #512 merges"],
    ["an answer", paused("ben", { reason: "question", until: "q-1" }), "Paused until you answer"],
    ["memory", paused("cal", { reason: "memory", until: "" }), "Paused until memory frees"],
  ] as const) {
    const snapshot = snapshotOf([task]);
    assert.equal(taskStatus(snapshot.tasks[0], snapshot).text, words, name);
  }
});

test("a start time reads in the owner's time zone: the time today, the weekday and time this week, else the date and time", () => {
  assert.equal(startsAt(new Date(2026, 11, 2, 23, 0).toISOString(), NOW), "11:00 PM");
  assert.equal(startsAt(FRIDAY_NIGHT.toISOString(), NOW), "Fri 11:00 PM");
  assert.equal(startsAt(new Date(2026, 11, 20, 7, 30).toISOString(), NOW), "Dec 20, 7:30 AM");
});

test("the schedule lists tasks held until a time and the scheduled asks as one list, soonest first and paused asks last, each task named as its card names it", () => {
  // Arrange
  const snapshot = snapshotOf([
    { ...paused("build", { reason: "dependency", until: "date:" + FRIDAY_NIGHT.toISOString() }), goblin_title: "Night Builder" },
    queued("audit-task", [timeWait(MONDAY_MORNING)]),
    queued("plain"),
    paused("waiting", { reason: "dependency", until: "pr:" + PR }),
  ], [
    { name: "Weekly audit", project: "code-goblins", ask: "Audit", schedule: "Mondays at 9:00", paused: true, next: "" },
    { name: "Morning summary", project: "code-goblins", ask: "Sum up", schedule: "Daily at 8:00", paused: false, next: new Date(2026, 11, 3, 8, 0).toISOString(), last: { planned: "", count: 1, at: new Date(2026, 11, 2, 8, 0).toISOString(), result: "Asked" } },
  ]);

  // Act
  const rows = scheduleRows(snapshot, NOW);

  // Assert
  assert.deepEqual(rows.map((row) => [row.kind, row.name, row.title, row.when]), [
    ["Ask", "Morning summary", "", "Thu 8:00 AM"],
    ["Task", "build", "Night Builder", "Fri 11:00 PM"],
    ["Task", "Work of audit-task", "", "Mon 8:00 AM"],
    ["Ask", "Weekly audit", "", "Paused"],
  ]);
});

test("an empty schedule has no rows", () => {
  assert.deepEqual(scheduleRows(snapshotOf([queued("plain")]), NOW), []);
});

test("a drop in Up next saves the whole queue, each scheduled task kept in its place", () => {
  assert.deepEqual(queueOrder(["ana", "held", "ben", "cal"], ["cal", "ana", "ben"]), ["cal", "held", "ana", "ben"]);
  assert.deepEqual(queueOrder(["ana", "ben"], ["ben", "ana"]), ["ben", "ana"]);
});
