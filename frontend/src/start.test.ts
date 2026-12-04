import { test } from "node:test";
import assert from "node:assert/strict";
import { commitLine, coreCount, diskBlock, diskMarks, diskScale, diskState, fillStyle, freeCores, freeGigabytes, gpuFill, gpuFreeMemory, gpuMarks, gpuShown, holdersLine, isPastPoolLine, memoryBlock, memoryLabel, memoryMarks, meterScale, meterState, nextChip, nextInOrder, poolMarks, poolScale, poolState, processorMarks, processorScale, processorState, queueBlock, resumeOrder, startBlock, startOrder, startOutcome, tighter, turnStatus } from "./start.ts";
import { nodeStatus } from "./workflow.ts";
import { parseSnapshot, type Disk, type Gpu, type Memory, type Processors, type Snapshot, type Task } from "./types.ts";

const GB = 2 ** 30;
// memory is a machine with available GB of memory and, unless given, ample
// commit and healthy kernel pools under their 7.5 GB line.
const memory = (available: number, commit = 40): Memory => ({ available: available * GB, total: 32 * GB, commit_available: commit * GB, commit_limit: 48 * GB, paged_pool: 0.5 * GB, nonpaged_pool: 0.3 * GB, pool_line: 7.5 * GB, pool_growth: [], floor: 4 * GB, next: 5 * GB, slot_hold: "", holders: [], guard: null });
const task = (changes: Partial<Task> = {}) => parseSnapshot({ healthy: true, tasks: [{ id: "next-task", phase: "queued", brief: true, starting: false, start_error: "", verified: false, ...changes }] }).tasks[0];

test("the meter says when the next task starts", () => {
  assert.deepEqual(meterState(memory(5.2)), { tone: "ready", text: "Enough memory for the next task" });
  assert.deepEqual(meterState(memory(4)), { tone: "waiting", text: "The next task starts at 5 GB free." });
  assert.deepEqual(meterState(memory(4.99)), { tone: "waiting", text: "The next task starts at 5 GB free." });
  assert.deepEqual(meterState(memory(5)), { tone: "ready", text: "Enough memory for the next task" });
  assert.deepEqual(meterState(memory(3.99)), { tone: "under", text: "Under the 4 GB floor: nothing starts until memory frees." });
});

// The Overlord's rule of 2026-11-02 (#1926): the supervisor starts or resumes
// a goblin by itself only while memory, less the about 1 GB a new session
// takes, still meets the floor the machine's heavy line keeps for its next
// test run. Over the mark but short of that, the meter waits and its tip says
// why; under the mark it says where the next task starts, as before.
test("the meter waits and its tip says why while the heavy line keeps the memory a new goblin would take", () => {
  // Arrange
  const hold = "6.0 GB of memory and commit is free; the next test run needs 8.0 GB and a new goblin 1 GB";
  const held = { ...memory(6), slot_hold: hold };
  const marks = "Red mark: the 4 GB floor. Nothing starts under it. White mark: 5 GB, where the next task starts.";
  const why = `Nothing starts by itself, keeping the test slots open: ${hold}.`;

  // Act and assert
  assert.deepEqual(meterState(held), { tone: "waiting", text: why });
  assert.equal(memoryMarks(held), `${marks} ${why}`);
  assert.deepEqual(meterState({ ...memory(4.5), slot_hold: hold }), { tone: "waiting", text: "The next task starts at 5 GB free." }, "under the mark the mark is what it waits for");
  assert.equal(memoryMarks({ ...memory(4.5), slot_hold: hold }), marks);
  assert.deepEqual(meterState(memory(6)), { tone: "ready", text: "Enough memory for the next task" }, "no hold, room for the next task");
  assert.equal(memoryMarks(memory(6)), marks);
});

// The memory guard pauses a goblin on one reading under the floor, and the
// meter's tip and screen-reader text say what it did last, when and with how
// much free; nothing is added before it has acted.
test("the memory meter's tip names the reading the guard last acted on", () => {
  // Arrange
  const at = new Date(2026, 10, 19, 7, 5, 9);
  const marks = "Red mark: the 4 GB floor. Nothing starts under it. White mark: 5 GB, where the next task starts.";
  const acted = (action: string) => ({ ...memory(3.46, 8), guard: { at: at.toISOString(), available: 3.46 * GB, commit_available: 8 * GB, floor: 4 * GB, action } });

  // Act and assert
  assert.equal(memoryMarks(memory(3.46, 8)), marks);
  assert.equal(memoryMarks(acted("paused newer-task: the lowest goblin in the In progress order not pushing or merging")), `${marks} The memory guard last acted at 07:05 with 3.4 GB free: paused newer-task: the lowest goblin in the In progress order not pushing or merging.`);
  assert.equal(memoryMarks({ ...acted("nothing to pause: every goblin it could pause is pushing or merging"), guard: { at: at.toISOString(), available: 9 * GB, commit_available: 3.9 * GB, floor: 4 * GB, action: "nothing to pause: no live goblin may be paused" } }), `${marks} The memory guard last acted at 07:05 with 3.9 GB free: nothing to pause: no live goblin may be paused.`);
});

// The Overlord, 2026-10-08: "below memory disk remove the text please not
// needed", and 2026-10-09 on the scheduler's line: "dont display nothing
// starts text too much text". The board reads nothing the scheduler says:
// why nothing starts reaches the CEO as a wake.
test("the board keeps nothing of what the scheduler said", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, scheduling: { at: "2026-10-09T16:05:00Z", text: "nothing starts: next-task: its last start failed: refused", waiting: [{ id: "next-task", why: "its last start failed: refused" }] } });

  // Act and assert
  assert.equal("scheduling" in snapshot, false);
});

// The Overlord, 2026-12-03: "memory free meters not accurate as far as dial
// visual compared to total ... 3.8 is literally a full bar all pill should be
// scaleld visually absed on range of resoruce".
test("the memory bar spans the machine's memory, so its fill is the share free", () => {
  for (const [available, fill] of [[0, 0], [3.8, 11.875], [16, 50], [32, 100]] as const) {
    // Act
    const scale = meterScale(memory(available, 48));

    // Assert
    assert.deepEqual(scale, { fill, floor: 12.5, next: 15.625 }, `${available} GB free of 32 GB`);
  }
});

test("the memory bar of a machine that did not report its memory shows no fill and says why", () => {
  // Arrange
  const unread = { ...memory(3.8), total: 0, commit_available: 0, commit_limit: 0 };

  // Act and assert
  assert.equal(meterScale(unread), null);
  assert.equal(memoryMarks(unread), "Total memory was not read, so the bar shows no fill.");
});

test("commit the machine does not report is unknown, not zero, so the meter shows memory", () => {
  const unreported = { ...memory(7.5), commit_available: 0, commit_limit: 0 };
  assert.deepEqual(tighter(unreported), { isCommit: false, free: 7.5 * GB, total: 32 * GB });
  assert.deepEqual(meterScale(unreported), { fill: 23.4375, floor: 12.5, next: 15.625 });
  assert.deepEqual(meterState(unreported), { tone: "ready", text: "Enough memory for the next task" });
  assert.equal(memoryBlock(unreported), "");
  assert.equal(tighter(memory(7.5, 0)).isCommit, true, "commit that is reported and used up is still the tighter");
});

// The Overlord, 2026-10-08: "it took multiple clicks". One click starts a
// queued task: a Start clicked while another goblin starts or resumes, or
// while memory or disk is short, waits its turn on the supervisor, so only
// what the task itself waits on, or its own start under way, holds it.
test("Start is one click whatever else starts and whatever memory or disk is free", () => {
  assert.equal(startBlock(task()), "");
  assert.equal(startBlock(task({ brief: false })), "");
  assert.equal(startBlock(task({ starting: true })), "Starting", "its own start under way");
  assert.equal(startBlock(task({ waits: [{ kind: "task", target: "other", until: "", bytes: 0, problem: "" }] })), "Waits for other");
});

test("a Start or Resume that waits its turn says what it waits for on its card", () => {
  // Arrange
  const asked = task({ starting: true, asked: true });
  const resuming = task({ phase: "resuming", generation: "s1", asked: true });

  // Act and assert
  assert.equal(turnStatus(asked, memory(4.2), disk(30)), "Starts at 5 GB free");
  assert.equal(turnStatus(resuming, memory(16, 4.2), disk(30)), "Resumes at 5 GB free");
  assert.equal(turnStatus(asked, memory(8), disk(13)), "Starts once disk frees");
  assert.equal(turnStatus(asked, memory(8), disk(30)), "", "behind another start it says Starting");
  assert.equal(turnStatus(task({ starting: true }), memory(4.2), disk(30)), "", "a start under way needs no wait");
});

// A snapshot whose free disk cannot be read still carries the drives beside an
// empty reading, as the supervisor sends it. The supervisor refuses that start
// rather than holding it for disk, so its card names no wait for disk.
test("a Start that waits its turn while free disk cannot be read does not say it waits for disk", () => {
  // Arrange
  const asked = task({ starting: true, asked: true });
  const unreadable: Disk = { drive: "", free: 0, total: 0, floor: 15 * GB, wake: 10 * GB, drives: [{ drive: "D:", free: 0, total: 0, dev_drive: true, error: "the device is not ready" }] };

  // Act and assert
  assert.equal(diskBlock(unreadable), "");
  assert.equal(turnStatus(asked, memory(8), unreadable), "");
});

test("a queued task that already finished offers no Start, and its card says so and why", () => {
  // Arrange
  const why = "Already finished: its last report was done (2026-10-06 11:59Z: done: PR 9); it never starts again by itself. Move its row to ## Done, or queue new work under a new id";
  const finished = task({ finished: why });

  // Act and assert
  assert.equal(queueBlock(finished), why);
  assert.equal(startBlock(finished), why);
  assert.equal(nodeStatus({ id: finished.id, title: finished.id, task: finished, relation: "" }), "Already finished");
  assert.equal(queueBlock(task()), "", "work nothing says finished still starts");
});

test("free memory rounds down, so just under the floor or start mark never reads as ready", () => {
  assert.equal(freeGigabytes(3.97 * GB), "3.9");
  assert.equal(freeGigabytes(4 * GB), "4.0");
  assert.equal(freeGigabytes(4.99 * GB), "4.9");
  assert.equal(freeGigabytes(5.26 * GB), "5.2");
});

test("the next eligible task waits for 5 GB when memory is short", () => {
  assert.equal(nextChip(memory(5)), "Next up");
  assert.equal(nextChip(memory(4.2)), "Next at 5 GB");
  assert.equal(nextChip(null), "Next up");
});

test("the meter shows commit instead of memory only while commit is the tighter", () => {
  assert.deepEqual(tighter(memory(7.3, 20)), { isCommit: false, free: 7.3 * GB, total: 32 * GB });
  assert.deepEqual(tighter(memory(3.4, 2.5)), { isCommit: true, free: 2.5 * GB, total: 48 * GB });
  assert.deepEqual(tighter(memory(5, 5)), { isCommit: false, free: 5 * GB, total: 32 * GB }, "a tie shows memory, as the meter always has");
  assert.deepEqual(meterState(memory(16, 3.5)), { tone: "under", text: "Under the 4 GB floor: nothing starts until commit frees." });
  assert.equal(meterState(memory(16, 4.5)).tone, "waiting");
  for (const [commit, fill] of [[0, 0], [24, 50], [48, 100]] as const) {
    assert.deepEqual(meterScale({ ...memory(60, commit), total: 64 * GB }), { fill, floor: 4 / 48 * 100, next: 5 / 48 * 100 }, `commit is shown on a bar that spans the commit limit, at ${commit} GB free of 48 GB`);
  }
});

test("the next task names commit when it is the one short, and clears once both reach 5 GB", () => {
  assert.equal(memoryBlock(memory(16, 2.5)), "5 GB of commit free to keep the 4 GB floor");
  assert.equal(memoryBlock(memory(4.9, 2.5)), "5 GB of commit free to keep the 4 GB floor", "both short names the tighter");
  assert.equal(memoryBlock(memory(5, 5)), "");
  assert.equal(memoryBlock(null), "");
  assert.equal(nextChip(memory(16, 4.2)), "Next at 5 GB");
  assert.equal(nextChip(memory(5, 5)), "Next up");
});

test("the meter names the apps holding the most commit only while commit is the tighter", () => {
  const holders = [{ name: "ChatGPT", commit: 11.2 * GB }, { name: "claude", commit: 5.7 * GB }, { name: "ceo", commit: 4.3 * GB }];
  assert.equal(holdersLine({ ...memory(3.4, 2.5), holders }), "Most commit: ChatGPT 11.2 GB, claude 5.7 GB, ceo 4.3 GB");
  assert.equal(holdersLine({ ...memory(3.4, 20), holders }), "", "memory is the tighter");
  assert.equal(holdersLine(memory(3.4, 2.5)), "", "no holders read, no line");
});

// The Overlord, 2026-12-03: "Memory diagnostic not smooth? ... Also memory
// "commit free" print shows cause jitter" (#3393). The label names memory or
// commit in words of one length, keeping room for the other, so the line
// never changes size as the tighter changes; the tip says what commit is.
test("the memory label keeps room for the other word, and the tip says what commit is", () => {
  assert.deepEqual(memoryLabel(memory(3.4, 20)), { shown: "Memory free", other: "Commit free" });
  assert.deepEqual(memoryLabel(memory(3.4, 2.5)), { shown: "Commit free", other: "Memory free" });
  assert.equal(commitLine(memory(3.4, 2.5)), "Commit is memory plus page file, the tighter of the two now.");
  assert.equal(commitLine(memory(3.4, 20)), "", "memory is the tighter");
});

test("a bar fills by whole percents rounded down, at least one for any reading, so a change too small to see redraws nothing", () => {
  for (const [percent, scale] of [[0, "scaleX(0)"], [0.4, "scaleX(0.01)"], [29.375, "scaleX(0.29)"], [29.99, "scaleX(0.29)"], [100, "scaleX(1)"], [100 * (0.3 / 0.1) / 3, "scaleX(1)"]] as const) {
    assert.equal(fillStyle(percent).transform, scale, `${percent}%`);
  }
});

test("a scaled fill's ends stay as round as the bar's, 4 px across, at any share", () => {
  for (const [percent, radius] of [[0, undefined], [0.4, "400px / 4px"], [7, "57.14px / 4px"], [29.375, "13.79px / 4px"], [100, "4px / 4px"]] as const) {
    assert.equal(fillStyle(percent).borderRadius, radius, `${percent}%`);
  }
});

// The Overlord, 2026-10-18, after the pools held 11 GB four days into a
// boot: "the header shows the restart button in terminal cfo for safe pc
// restart". Both pools together meet the line measured on this PC, and past
// it the meter turns red and Restart PC shows.
test("the kernel's pools are past their line once both together reach it", () => {
  for (const [paged, nonpaged, line, isPast] of [
    [7.61, 3.35, 7.5, true],
    [5, 2.5, 7.5, true],
    [5, 2.49, 7.5, false],
    [0.68, 1.15, 7.5, false],
    [15.6, 0, 0, false],
  ] as const) {
    const pools = { ...memory(7), paged_pool: paged * GB, nonpaged_pool: nonpaged * GB, pool_line: line * GB };
    assert.equal(isPastPoolLine(pools), isPast, `${paged} + ${nonpaged} GB against a ${line} GB line`);
    if (line) assert.equal(poolState(pools).tone, isPast ? "under" : "ready");
  }
  assert.equal(isPastPoolLine(null), false, "no reading is never past the line");
});

test("the pools' bar spans the machine's memory and its tip names each pool and the tags that grew", () => {
  // Arrange
  const pools = { ...memory(7), paged_pool: 7.61 * GB, nonpaged_pool: 3.35 * GB, pool_growth: [{ tag: "Toke", pool: "paged", grown: 3.2 * GB, holds: 3.5 * GB }, { tag: "Mdl ", pool: "nonpaged", grown: 40 * 2 ** 20, holds: 60 * 2 ** 20 }] };

  // Act
  const scale = poolScale(pools), tip = poolMarks(pools);

  // Assert
  assert.deepEqual(scale, { fill: 10.96 / 32 * 100, line: 7.5 / 32 * 100 });
  for (const [held, fill] of [[0, 0], [16, 50], [32, 100], [40, 100]] as const) {
    assert.equal(poolScale({ ...pools, paged_pool: held * GB, nonpaged_pool: 0 })?.fill, fill, `pools holding ${held} GB of 32 GB`);
  }
  assert.equal(tip, "Paged 7.6 GB, nonpaged 3.4 GB. Red mark: 7.5 GB, past which free memory cannot hold the fleet and the CEO's panel offers Restart PC. Grew most since sign-in: Toke 3.2 GB paged, Mdl 40 MB nonpaged.");
  assert.equal(poolState(pools).text, "Windows holds 11.0 GB of memory for itself, past the 7.5 GB line: Restart PC in the CEO's panel frees it.");
  assert.doesNotMatch(poolMarks(memory(7)), /Grew most/, "nothing grew, nothing named");
});

test("the pools' bar of a machine that did not report its memory shows no fill and says why", () => {
  // Arrange
  const unread = { ...memory(7), total: 0, paged_pool: 7.61 * GB, nonpaged_pool: 3.35 * GB };

  // Act and assert
  assert.equal(poolScale(unread), null);
  assert.equal(poolMarks(unread), "Total memory was not read, so the bar shows no fill. Paged 7.6 GB, nonpaged 3.4 GB.");
});

test("the snapshot's memory carries commit, the kernel pools and the apps holding the most commit", () => {
  // Arrange
  const wire = { available: 1, total: 2, commit_available: 3, commit_limit: 4, paged_pool: 5, nonpaged_pool: 6, pool_line: 10, floor: 7, next: 8, slot_hold: "0.0 GB of memory and commit is free; the next test run needs 4.0 GB and a new goblin 1 GB" };
  const growth = [{ tag: "Toke", pool: "paged", grown: 11, holds: 12 }];

  // Act
  const guard = { at: "2026-11-19T07:05:09Z", available: 13, commit_available: 14, floor: 7, action: "paused newer-task: the lowest goblin in the In progress order not pushing or merging" };
  const withHolders = parseSnapshot({ healthy: true, memory: { ...wire, pool_growth: growth, holders: [{ name: "ChatGPT", commit: 9 }], guard } }).memory;
  const withoutHolders = parseSnapshot({ healthy: true, memory: wire }).memory;

  // Assert
  assert.deepEqual(withHolders, { ...wire, pool_growth: growth, holders: [{ name: "ChatGPT", commit: 9 }], guard });
  assert.deepEqual(withoutHolders, { ...wire, pool_growth: [], holders: [], guard: null });
});

// The board shows the restart his Restart PC began until the PC restarts,
// and why it stopped short when it did.
test("the snapshot carries the restart of the PC, and none until one began", () => {
  // Arrange
  const stopped = { state: "stopped", problem: "not every working goblin paused: second-goblin (failed)", at: "2026-10-18T22:30:00Z" };

  // Act
  const parsed = parseSnapshot({ healthy: true, pc_restart: stopped }).pc_restart;
  const none = parseSnapshot({ healthy: true }).pc_restart;

  // Assert
  assert.deepEqual(parsed, stopped);
  assert.equal(none, null);
  assert.throws(() => parseSnapshot({ healthy: true, pc_restart: { state: "rebooting" } }), /Invalid restart state/);
});

// The board shows the quit his Quit began, and what it did once it ended,
// and offers Quit only on a board that owns a fleet.
test("the snapshot carries the quit and whether the board can quit, and neither until there is one", () => {
  // Arrange
  const ended = { state: "ended", at: "2026-12-01T17:30:00Z", report: "Ended 3 processes: 2 goblins.exe and 1 claude.exe. Free memory went from 3.0 GB to 19.6 GB, so 16.6 GB came back." };

  // Act
  const parsed = parseSnapshot({ healthy: true, quit: ended, quittable: true });
  const none = parseSnapshot({ healthy: true });

  // Assert
  assert.deepEqual(parsed.quit, ended);
  assert.equal(parsed.quittable, true);
  assert.equal(none.quit, null);
  assert.equal(none.quittable, false);
  assert.throws(() => parseSnapshot({ healthy: true, quit: { state: "leaving" } }), /Invalid quit state/);
});

test("an accepted Start opens its goblin once its session is up, stops on a failure of this start, and otherwise waits", () => {
  // Arrange
  const snapshot = (revision: number, changes: Partial<Task>) => ({ revision, tasks: [task({ generation: "", ...changes })] }) as Snapshot;
  const accepted = { id: "next-task", revision: 12 };
  const cases: [string, Snapshot, "open" | "failed" | "wait"][] = [
    ["its session is up", snapshot(13, { phase: "running", generation: "gen-1" }), "open"],
    ["this start failed", snapshot(13, { start_error: "GITHUB_TOKEN is red" }), "failed"],
    ["this start failed, in the snapshot the start answered", snapshot(12, { start_error: "GITHUB_TOKEN is red" }), "failed"],
    ["a retry, where the older snapshot still shows the last start's failure", snapshot(11, { start_error: "GITHUB_TOKEN is red" }), "wait"],
    ["it is still starting", snapshot(13, { starting: true }), "wait"],
    ["the snapshot does not list it", { revision: 13, tasks: [] as Task[] } as Snapshot, "wait"],
  ];

  for (const [name, shown, want] of cases) {
    // Act
    const outcome = startOutcome(accepted, shown);

    // Assert
    assert.equal(outcome, want, name);
  }
});

test("Next sits on the card the supervisor's order for a free slot takes first", () => {
  // Arrange
  const now = Date.parse("2026-10-06T12:00:00Z");
  const paused = (id: string, reason: string, until: string, at: string) => ({ id, phase: "paused", generation: id + "-1", verified: false,
    lifecycle: { phase: "paused", action: "pause", at, kept: [], stopped: [], problems: [], handoff_saved: true, validation_kept: false, pause: { reason, until, at } } });
  const queued = (id: string, fields: Record<string, unknown> = {}) => ({ id, phase: "queued", brief: true, verified: false, ...fields });
  const board = (machine: Memory, tasks: Record<string, unknown>[]) => parseSnapshot({ healthy: true, memory: machine, tasks });
  const cases: [string, Snapshot, ReturnType<typeof nextInOrder>][] = [
    ["only the queue", board(memory(9), [queued("first"), queued("second")]), { id: "first", text: "Next up", tone: "" }],
    ["the queue while memory is short", board(memory(4.2), [queued("first")]), { id: "first", text: "Next at 5 GB", tone: "waiting" }],
    ["a queued task waiting on another goblin is passed over", board(memory(9), [queued("held", { waits: [{ kind: "task", target: "other" }] }), queued("free")]), { id: "free", text: "Next up", tone: "" }],
    ["a queued task that already finished is passed over", board(memory(9), [queued("done", { finished: "Already finished: its last report was done" }), queued("free")]), { id: "free", text: "Next up", tone: "" }],
    ["a queued task whose last start failed waits for its Start and is passed over", board(memory(9), [queued("failed", { start_error: "spawn: project missing" }), queued("free")]), { id: "free", text: "Next up", tone: "" }],
    ["a goblin paused for memory resumes before the queue, the highest in his In progress order first", board(memory(4.2), [queued("first"), paused("later", "memory", "", "2026-10-06T11:00:00Z"), paused("older", "memory", "", "2026-10-06T10:00:00Z")]), { id: "later", text: "Next up", tone: "waiting" }],
    ["an allowance whose reset passed counts as cleared", board(memory(9), [queued("first"), paused("reset", "allowance", "2026-10-06T11:59:00Z", "2026-10-05T10:00:00Z")]), { id: "reset", text: "Next up", tone: "" }],
    ["an allowance not yet reset holds no slot", board(memory(9), [queued("first"), paused("later", "allowance", "2026-10-06T13:00:00Z", "2026-10-05T10:00:00Z")]), { id: "first", text: "Next up", tone: "" }],
    ["a goblin blocked on a date does not stop the queue", board(memory(9), [queued("first"), paused("dated", "dependency", "date:2026-10-07T09:00:00Z", "2026-10-05T10:00:00Z")]), { id: "first", text: "Next up", tone: "" }],
    ["a goblin waiting on the Overlord never holds Next", board(memory(9), [queued("first"), paused("his", "overlord", "", "2026-10-05T10:00:00Z"), paused("asks", "question", "q-1", "2026-10-05T10:00:00Z")]), { id: "first", text: "Next up", tone: "" }],
    ["a reported production defect jumps paused goblins and the queue", board(memory(9), [queued("first"), queued("urgent", { priority: "production-defect" }), paused("older", "memory", "", "2026-10-06T10:00:00Z")]), { id: "urgent", text: "Production defect: jumps the queue", tone: "defect" }],
    ["a helper paused with its parent resumes once its parent runs again", board(memory(9), [queued("first"), { id: "parent", phase: "working", generation: "parent-1", verified: false }, { ...paused("helper", "overlord", "", "2026-10-05T10:00:00Z"), parent: "parent", lifecycle: { ...paused("helper", "overlord", "", "2026-10-05T10:00:00Z").lifecycle, with_parent: true } }]), { id: "helper", text: "Next up", tone: "" }],
    ["a helper paused with its parent waits while its parent is paused", board(memory(9), [queued("first"), paused("parent", "overlord", "", "2026-10-05T10:00:00Z"), { ...paused("helper", "overlord", "", "2026-10-05T10:00:00Z"), parent: "parent", lifecycle: { ...paused("helper", "overlord", "", "2026-10-05T10:00:00Z").lifecycle, with_parent: true } }]), { id: "first", text: "Next up", tone: "" }],
    ["nothing to start", board(memory(9), []), null],
  ];

  for (const [name, snapshot, want] of cases) {
    // Act
    const next = nextInOrder(snapshot, now);

    // Assert
    assert.deepEqual(next, want, name);
  }
});

// The Overlord, 2026-10-17: "make sure that the next up one is the top
// priority of what will unpause", with the board he looked at, a goblin paused
// until tomorrow on top and Next up near the bottom.
test("the Paused group runs in resume order: Next up first, then by time, then what waits on others", () => {
  // Arrange
  const now = Date.parse("2026-10-17T18:00:00Z");
  const paused = (id: string, reason: string, until: string, fields: Record<string, unknown> = {}) => ({ id, phase: "paused", generation: id + "-1", verified: false, ...fields,
    lifecycle: { phase: "paused", action: "pause", at: "2026-10-17T12:00:00Z", kept: [], stopped: [], problems: [], handoff_saved: true, validation_kept: false, pause: { reason, until, at: "2026-10-17T12:00:00Z" } } });
  const order = (tasks: Record<string, unknown>[], machine = memory(4.2)) => {
    const snapshot = parseSnapshot({ healthy: true, memory: machine, tasks });
    const group = snapshot.tasks.filter((task) => task.phase !== "working");
    return { ids: resumeOrder(group, snapshot.tasks, now).map((task) => task.id), next: nextInOrder(snapshot, now)?.id };
  };
  const cases: [string, Record<string, unknown>[], string[]][] = [
    ["the board he looked at", [
      paused("wanda", "dependency", "date:2026-10-18T13:00:00Z"), paused("murray", "dependency", "task:wanda"),
      paused("pearl", "dependency", "date:2026-10-17T19:30:00Z"), paused("duke", "dependency", "date:2026-10-17T19:30:00Z"),
      paused("oona", "dependency", "date:2026-10-17T18:45:00Z"), paused("greta", "memory", ""), paused("dex", "memory", ""),
    ], ["greta", "dex", "oona", "pearl", "duke", "wanda", "murray"]],
    ["an allowance resets at its time", [paused("his", "overlord", ""), paused("late", "allowance", "2026-10-17T22:00:00Z"), paused("soon", "allowance", "2026-10-17T19:00:00Z")], ["soon", "late", "his"]],
    ["a time that passed resumes with memory, in his order", [paused("memory", "memory", ""), paused("passed", "dependency", "date:2026-10-17T17:00:00Z")], ["memory", "passed"]],
    ["pull requests, CI, his answer and his own Pause keep his order", [paused("pull", "dependency", "pr:https://github.com/o/r/pull/1"), paused("ci", "ci", "run:x"), paused("asks", "question", "q-1"), paused("yours", "overlord", "")], ["pull", "ci", "asks", "yours"]],
    ["a goblin resuming and one he resumed come before Next up", [paused("greta", "memory", ""), paused("clicked", "overlord", "", { asked: true }), { id: "back", phase: "resuming", generation: "back-1", verified: false }], ["clicked", "back", "greta"]],
    ["a helper whose parent runs again resumes with memory", [{ id: "parent", phase: "working", generation: "parent-1", verified: false }, paused("dated", "dependency", "date:2026-10-17T19:00:00Z"), { ...paused("helper", "overlord", ""), parent: "parent", lifecycle: { ...paused("helper", "overlord", "").lifecycle, with_parent: true } }], ["helper", "dated"]],
    ["nothing paused", [], []],
  ];

  for (const [name, tasks, want] of cases) {
    // Act
    const { ids, next } = order(tasks);

    // Assert
    assert.deepEqual(ids, want, name);
    if (ids[0] === "greta") assert.equal(next, "greta", name + ": Next up is the first paused card");
  }
});

// The Overlord, 2026-10-07: "for priority next up should be at the top of
// the column the positional should align with priority".
test("the Tasks column runs in start order: Next up first, then what can start, then what is held", () => {
  // Arrange
  const queued = (id: string, fields: Record<string, unknown> = {}) => ({ id, phase: "queued", brief: true, verified: false, ...fields });
  const board = (tasks: Record<string, unknown>[]) => parseSnapshot({ healthy: true, memory: memory(9), tasks });
  const cases: [string, Snapshot, string[]][] = [
    ["the queue's order when everything can start", board([queued("a"), queued("b"), queued("c")]), ["a", "b", "c"]],
    ["a row blocked by time sits under every row that can start", board([queued("timed", { waits: [{ kind: "time", target: "until 2026-10-10T00:00Z", until: "2026-10-10T00:00:00Z" }], reason: "after the reset" }), queued("free"), queued("also-free")]), ["free", "also-free", "timed"]],
    ["a row that already finished and one whose start failed sit under the rest", board([queued("done", { finished: "Already finished" }), queued("failed", { start_error: "spawn: project missing" }), queued("free")]), ["free", "done", "failed"]],
    ["a reported production defect is first", board([queued("first"), queued("urgent", { priority: "production-defect" })]), ["urgent", "first"]],
    ["a held production defect stays with the held", board([queued("first"), queued("urgent", { priority: "production-defect", waits: [{ kind: "task", target: "other" }] })]), ["first", "urgent"]],
    ["nothing queued", board([]), []],
  ];

  for (const [name, snapshot, want] of cases) {
    // Act
    const order = startOrder(snapshot).map((task) => task.id);

    // Assert
    assert.deepEqual(order, want, name);
    const next = nextInOrder(snapshot, Date.parse("2026-10-06T12:00:00Z"));
    if (next) assert.equal(next.id, order[0], name + ": Next up is the first row");
  }
});

// disk is a drive with free GB of 900 free, the fleet's 15 GB floor and 10 GB mark.
const disk = (free: number): Disk => ({ drive: "C:", free: free * GB, total: 900 * GB, floor: 15 * GB, wake: 10 * GB, drives: [] });

test("the disk meter says when no goblin starts and when the CEO is woken", () => {
  assert.equal(diskState(disk(48)).tone, "ready");
  assert.deepEqual(diskState(disk(14.9)), { tone: "waiting", text: "Under the 15 GB floor: no goblin or gate test run starts until disk frees." });
  assert.equal(diskState(disk(15)).tone, "ready");
  assert.deepEqual(diskState(disk(9.9)), { tone: "under", text: "Under the 10 GB mark: the CEO is woken, and nothing starts until disk frees." });
});

test("the disk bar spans the whole drive, so its fill is the share free", () => {
  for (const [free, fill] of [[0, 0], [450, 50], [900, 100]] as const) {
    assert.deepEqual(diskScale(disk(free)), { fill, wake: 10 / 900 * 100, floor: 15 / 900 * 100 }, `${free} GB free of 900 GB`);
  }
  assert.deepEqual(diskScale({ ...disk(5), total: 20 * GB }), { fill: 25, wake: 50, floor: 75 });
});

test("the disk bar of a drive whose size was not read shows no fill and says why", () => {
  // Arrange
  const unread = { ...disk(12), total: 0 };

  // Act and assert
  assert.equal(diskScale(unread), null);
  assert.equal(diskMarks(unread), "The drive's size was not read, so the bar shows no fill.");
});

test("a start under the disk floor names the floor and the free disk", () => {
  assert.equal(diskBlock(null), "");
  assert.equal(diskBlock(disk(20)), "");
  assert.equal(diskBlock(disk(13.85)), "15 GB of free disk (13.8 GB free)");
});

test("a snapshot carries the disk reading, and none when the board cannot read it", () => {
  const drives = [{ drive: "C:", free: 1, total: 2 }, { drive: "D:", free: 0, total: 0, dev_drive: true, error: "the device is not ready" }];
  assert.deepEqual(parseSnapshot({ healthy: true, disk: { drive: "C:", free: 1, total: 2, floor: 3, wake: 4, drives } }).disk, { drive: "C:", free: 1, total: 2, floor: 3, wake: 4, drives: [{ drive: "C:", free: 1, total: 2, dev_drive: false, error: "" }, { drive: "D:", free: 0, total: 0, dev_drive: true, error: "the device is not ready" }] });
  assert.equal(parseSnapshot({ healthy: true }).disk, null);
});

// The Overlord, 2026-10-09: "in tasks should we see a meter bar for CPU and GPU
// as well if so make them clean no extra text below matching styling and
// layout of memory free and disk space in same container", and on 2026-12-03:
// "Can we measure cpu and gpu in cores not percentages" (#3385). processors is
// his processor with free of its performance cores idle and its efficiency
// cores full.
const processors = (free: number, changes: Partial<Processors> = {}): Processors => ({ performance_cores: 6, efficiency_cores: 4, free, efficiency_free: 0, next: 0.25, busiest: [{ name: "WmiPrvSE", cores: 1.3 }, { name: "MsMpEng", cores: 0.85 }], ...changes });

test("the CPU meter reads the free cores it counts, rounded down, and a core count reads as a person counts", () => {
  assert.equal(freeCores(processors(0.55)), "3.3 of 6 P-cores");
  assert.equal(freeCores(processors(0.2499)), "1.4 of 6 P-cores", "cores just under the mark never read as the mark");
  assert.equal(freeCores(processors(0.24999999999)), "1.4 of 6 P-cores", "nor do cores a hair under it");
  assert.equal(freeCores(processors(0.57, { performance_cores: 10, efficiency_cores: 0 })), "5.7 of 10 cores");
  assert.equal(freeCores(processors(1)), "6 of 6 P-cores");
  assert.equal(freeCores(processors(-0.1)), "0 of 6 P-cores");
  for (const [cores, shown] of [[1, "1 core"], [2.5, "2.5 cores"], [0.25, "0.3 cores"], [3, "3 cores"], [0.04, "0 cores"]] as const) assert.equal(coreCount(cores), shown, `${cores} cores`);
});

test("the CPU meter says in cores when the supervisor starts no goblin by itself", () => {
  assert.equal(processorState(processors(0.55)).tone, "ready");
  assert.equal(processorState(processors(0.25)).tone, "ready");
  assert.deepEqual(processorState(processors(0.249)), { tone: "waiting", text: "Under 1.5 of the 6 performance cores free: the supervisor starts no goblin by itself until they free." });
  assert.deepEqual(processorState(processors(0.1, { performance_cores: 8, efficiency_cores: 0 })), { tone: "waiting", text: "Under 2 of the 8 cores free: the supervisor starts no goblin by itself until they free." });
});

test("the CPU bar still fills by the free share and holds its mark", () => {
  for (const [free, fill] of [[0, 0], [0.55, 55], [1, 100], [1.2, 100]] as const) {
    assert.deepEqual(processorScale(processors(free)), { fill, next: 25 }, `${free} of the cores free`);
  }
});

test("the CPU bar's tip names in cores the cores by kind, who uses them most and the mark", () => {
  assert.equal(processorMarks(processors(0.55)), "6 performance cores, 2.7 busy. 4 efficiency cores, 4 busy. Most used by WmiPrvSE (1.3 cores) and MsMpEng (0.9 cores). White mark: 1.5 cores free, where the next task starts by itself.");
  assert.equal(processorMarks(processors(0.9, { performance_cores: 8, efficiency_cores: 0, busiest: [{ name: "goblins", cores: 3 }] })), "8 cores, 0.8 busy. Most used by goblins (3 cores). White mark: 2 cores free, where the next task starts by itself.");
  assert.equal(processorMarks(processors(1, { efficiency_free: 1, busiest: [] })), "6 performance cores, 0 busy. 4 efficiency cores, 0 busy. White mark: 1.5 cores free, where the next task starts by itself.");
});

// His graphics adapters on 2026-12-03: the Intel one borrows the system's
// memory beside its own 128 MB, and the NVIDIA one has 7.7 GB of its own, of
// which an app of his holds 0.75 GB.
const intel = { name: "Intel(R) Graphics", memory: 128 * 2 ** 20, memory_used: 0, busiest: "", busiest_memory: 0 };
const nvidia = { name: "NVIDIA GeForce RTX 5060 Laptop GPU", memory: 8_282_701_824, memory_used: GB, busiest: "siqshift-desktop", busiest_memory: 0.75 * GB };
const adapters: Gpu = { adapters: [intel, nvidia] };

test("the GPU meter shows the adapter with the most memory of its own, its free memory rounded down", () => {
  assert.equal(gpuShown(adapters), nvidia);
  assert.equal(gpuFreeMemory(nvidia), "6.7 of 7.7 GB");
  assert.equal(gpuFreeMemory({ ...nvidia, memory_used: nvidia.memory }), "0.0 of 7.7 GB");
  assert.equal(gpuFill(nvidia), (nvidia.memory - GB) / nvidia.memory * 100);
  assert.equal(gpuFreeMemory({ ...nvidia, memory: 8 * GB, memory_used: 2 * GB }), "6.0 of 8.0 GB", "free and all of it read alike");
  assert.equal(gpuShown({ adapters: [intel] }), intel, "an adapter with only a little memory of its own still shows it");
  assert.equal(gpuShown({ adapters: [{ ...intel, memory: 0 }] }), null, "an adapter with no memory of its own has nothing to show in gigabytes");
});

test("the GPU bar's tip names each adapter's own memory free and who holds most of it", () => {
  assert.equal(gpuMarks(adapters), "Intel(R) Graphics: 0.1 of 0.1 GB free. NVIDIA GeForce RTX 5060 Laptop GPU: 6.7 of 7.7 GB free, most held by siqshift-desktop (0.8 GB).");
  assert.equal(gpuMarks({ adapters: [{ ...intel, memory: 0 }, nvidia] }), "Intel(R) Graphics has no memory of its own. NVIDIA GeForce RTX 5060 Laptop GPU: 6.7 of 7.7 GB free, most held by siqshift-desktop (0.8 GB).");
  assert.equal(gpuMarks({ adapters: [{ ...intel, busiest: "msedgewebview2", busiest_memory: 48 * 2 ** 20 }] }), "Intel(R) Graphics: 0.1 of 0.1 GB free, most held by msedgewebview2 (under 0.1 GB).", "a holder of a few megabytes reads as such, never as none");
});

test("a snapshot carries the processors and the graphics adapters, and neither when the board cannot read them", () => {
  const read = parseSnapshot({
    healthy: true, tasks: [],
    processors: { performance_cores: 6, efficiency_cores: 4, free: 0.55, efficiency_free: 0.125, next: 0.25, busiest: [{ name: "WmiPrvSE", cores: 1.3 }, { name: "MsMpEng", cores: 0.85 }] },
    gpu: { adapters: [{ name: "Intel(R) Graphics", memory: 134217728, memory_used: 0 }, { name: "NVIDIA GeForce RTX 5060 Laptop GPU", memory: 8282701824, memory_used: 1073741824, busiest: "siqshift-desktop", busiest_memory: 805306368 }] },
  });
  assert.deepEqual(read.processors, { performance_cores: 6, efficiency_cores: 4, free: 0.55, efficiency_free: 0.125, next: 0.25, busiest: [{ name: "WmiPrvSE", cores: 1.3 }, { name: "MsMpEng", cores: 0.85 }] });
  assert.deepEqual(read.gpu, { adapters: [{ name: "Intel(R) Graphics", memory: 134217728, memory_used: 0, busiest: "", busiest_memory: 0 }, { name: "NVIDIA GeForce RTX 5060 Laptop GPU", memory: 8282701824, memory_used: 1073741824, busiest: "siqshift-desktop", busiest_memory: 805306368 }] });
  const none = parseSnapshot({ healthy: true, tasks: [] });
  assert.equal(none.processors, null);
  assert.equal(none.gpu, null);
  assert.deepEqual(parseSnapshot({ healthy: true, tasks: [], processors: { performance_cores: 8, efficiency_cores: 0, free: 1, efficiency_free: 0, next: 0.25 } }).processors?.busiest, [], "a reading that names nobody has an empty list");
});
