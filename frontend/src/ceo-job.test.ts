import assert from "node:assert/strict";
import test from "node:test";
import { ceoJobLook, ceoJobOnTask, ceoJobWork, ceoVerification, ENDED_SHOWN_MS, isOnWorkCard } from "./ceo-job.ts";
import { parseSnapshot } from "./types.ts";
import type { CeoJob, MergeTrain, Task } from "./types.ts";

const NOW = Date.parse("2026-12-02T23:30:00Z");
const job = (overrides: Partial<CeoJob>): CeoJob => ({
  id: "20261202T232000Z-abcdef", args: ["pr", "train", "code-goblins"], subject: "", limit_seconds: 21600,
  started: "2026-12-02T23:20:00Z", state: "running", ended: "", exit: 0, outcome: "", ...overrides,
});
const APPROVAL = ["pipeline", "respond", "root-pocketpiggies-222", "--run", "01M8YW38NK49NGMG5QRD27VAH1", "--action", "approve", "--accept", "docs-name,agents-md", "--accept-reason", "older doc drift"];

test("a running job on a goblin's task is one CEO verification, of the step its task waits at, and for how long", () => {
  const approval = job({ args: APPROVAL, subject: "root-pocketpiggies-222" });
  assert.deepEqual(ceoVerification(approval, { gate_step: "review" }, NOW), { text: "CEO verifying code review, 10 min", tone: "pending", run: { head: "CEO verifying code review", progress: "10 min so far" } });
  assert.deepEqual(ceoVerification(approval, { gate_step: "test" }, NOW), { text: "CEO verifying tests, 10 min", tone: "pending", run: { head: "CEO verifying tests", progress: "10 min so far" } });
  assert.deepEqual(ceoVerification(approval, { gate_step: "" }, NOW), { text: "CEO verifying the work, 10 min", tone: "pending", run: { head: "CEO verifying the work", progress: "10 min so far" } });
  assert.equal(ceoVerification(approval, { gate_step: "" }, Date.parse("2026-12-02T23:20:30Z")).text, "CEO verifying the work, under 1 min");
  assert.equal(ceoVerification(approval, { gate_step: "" }, Date.parse("2026-12-03T00:35:00Z")).text, "CEO verifying the work, 1 h 15 min");
  const look = ceoJobLook(approval, NOW);
  assert.deepEqual([look.title, look.icon, look.status, look.tone], ["Approving a step", "check", "Running for 10m 0s", "pending"]);
  assert.equal(look.stop, "goblins job stop 20261202T232000Z-abcdef");
});

test("a CEO verification that ended says how, in plain words", () => {
  const cases: [Partial<CeoJob>, string, string][] = [
    [{ exit: 0 }, "CEO verification finished 5 minutes ago", "passed"],
    [{ exit: 1 }, "CEO verification failed 5 minutes ago", "failed"],
    [{ exit: -2 }, "CEO verification stopped 5 minutes ago", "cancelled"],
  ];
  for (const [overrides, text, tone] of cases) {
    assert.deepEqual(ceoVerification(job({ args: APPROVAL, state: "ended", ended: "2026-12-02T23:25:00Z", ...overrides }), { gate_step: "review" }, NOW), { text, tone });
  }
});

test("each kind of job has its own title and icon, and any other command a plain one", () => {
  const cases: [string[], string, string][] = [
    [["pipeline", "run", "cg-a", "--intent-file", "intent.md"], "Starting the checks", "shield"],
    [["pipeline", "respond", "cg-a", "--action", "fix", "--findings", "a,b"], "Sending it back for fixes", "wrench"],
    [["pipeline", "respond", "cg-a", "--action=approve"], "Approving a step", "check"],
    [["pipeline", "respond", "cg-a", "-action", "approve"], "Approving a step", "check"],
    [["pipeline", "respond", "cg-a"], "Answering the checks", "comment"],
    [["pipeline", "validate-authored", "cg-a", "--admission-file", "a.json"], "Checking the work again", "refresh"],
    [["pipeline", "validate-terminal", "cg-a", "--admission-file", "a.json"], "Checking the work again", "refresh"],
    [["pr", "train", "code-goblins"], "Landing the merge train", "merge"],
    [["memory", "sync"], "Syncing memory", "database"],
    [["memory", "lesson", "accept", "3"], "Saving a lesson", "database"],
    [["memory", "scope", "--as-ceo"], "Sorting memory", "database"],
    [["doctor", "--json"], "Running a command", "terminal"],
    [[], "Running a command", "terminal"],
  ];
  for (const [args, title, icon] of cases) {
    const look = ceoJobLook(job({ args }), NOW);
    assert.deepEqual([look.title, look.icon], [title, icon], args.join(" "));
  }
  assert.equal(ceoJobLook(job({}), NOW).line, "CEO landing the merge train, 10 min");
});

test("a merge train's job is for the project it lands", () => {
  assert.equal(ceoJobLook(job({}), NOW).project, "code-goblins");
  assert.equal(ceoJobLook(job({ args: ["pr", "train", "C:/dev/PocketPiggies"] }), NOW).project, "PocketPiggies");
  assert.equal(ceoJobLook(job({ args: ["memory", "sync"] }), NOW).project, "");
});

test("a job's command quotes an argument that is empty or holds a space or a quote", () => {
  const args = ["pipeline", "respond", "T", "--instructions", "drop the retry loop", "--reason", "", "say \"no\""];
  assert.equal(ceoJobLook(job({ args }), NOW).command, "goblins pipeline respond T --instructions \"drop the retry loop\" --reason \"\" \"say \\\"no\\\"\"");
});

test("an ended job says in plain words how and when it ended and offers no end", () => {
  const cases: [string, Partial<CeoJob>, string, string][] = [
    ["finished", { exit: 0, ended: "2026-12-02T23:25:00Z" }, "Finished 5 minutes ago", "passed"],
    ["failed", { exit: 3, ended: "2026-12-02T23:25:00Z" }, "Failed 5 minutes ago", "failed"],
    ["lost", { exit: -1, ended: "2026-12-02T23:29:30Z" }, "Ended unexpectedly just now", "failed"],
    ["stopped", { exit: -2, ended: "2026-12-02T23:25:00Z" }, "Stopped 5 minutes ago", "cancelled"],
    ["ended at its limit", { exit: -3, ended: "2026-12-02T23:25:00Z" }, "Stopped at its time limit 5 minutes ago", "failed"],
  ];
  for (const [name, overrides, status, tone] of cases) {
    const look = ceoJobLook(job({ state: "ended", ...overrides }), NOW);
    assert.deepEqual([look.status, look.tone, look.stop], [status, tone, ""], name);
  }
  assert.equal(ceoJobLook(job({ state: "ended", exit: 0, ended: "2026-12-02T23:25:00Z" }), NOW).line, "CEO landed the merge train 5 minutes ago");
  assert.equal(ceoJobLook(job({ state: "ended", exit: 1, ended: "2026-12-02T23:25:00Z" }), NOW).line, "Landing the merge train failed 5 minutes ago");
  assert.equal(ceoJobLook(job({ args: ["future", "kind"], state: "ended", exit: 0, ended: "2026-12-02T23:25:00Z" }), NOW).line, "CEO ran a command 5 minutes ago");
});

const task = (id: string) => ({ id, project: "PocketPiggies", gate_step: "" }) as Task;
const train = (id: string, repository: string, state: string, started: string) => ({ id, repository, state, started }) as MergeTrain;

test("a job shows on the goblin's card it acts on, a train's on its train card, and any other on a card of its own", () => {
  const tasks = [task("root-pocketpiggies-222")];
  const trains = [train("old", "o/PocketPiggies", "landed", "2026-12-02T20:00:00Z"), train("now", "o/PocketPiggies", "testing", "2026-12-02T23:21:00Z"), train("other", "o/code-goblins", "testing", "2026-12-02T23:21:00Z")];
  const cases: [string, Partial<CeoJob>, string][] = [
    ["a goblin's task", { args: APPROVAL, subject: "root-pocketpiggies-222" }, "task root-pocketpiggies-222"],
    ["a task the board no longer holds", { args: APPROVAL, subject: "gone" }, "own"],
    ["a train testing now, by its project's path", { args: ["pr", "train", "C:/dev/PocketPiggies"] }, "train now"],
    ["a project with no train yet", { args: ["pr", "train", "star"] }, "own"],
    ["memory", { args: ["memory", "sync"] }, "own"],
  ];
  for (const [name, overrides, place] of cases) {
    const work = ceoJobWork(job(overrides), tasks, trains, []);
    assert.equal(work.task ? "task " + work.task.id : work.train ? "train " + work.train.id : "own", place, name);
  }
  // Trains come newest first: an ended job's is the first that started while it ran.
  const landed = [train("later", "o/PocketPiggies", "landed", "2026-12-02T23:45:00Z"), train("ran", "o/PocketPiggies", "landed", "2026-12-02T23:21:00Z"), train("old", "o/PocketPiggies", "landed", "2026-12-02T20:00:00Z")];
  assert.equal(ceoJobWork(job({ args: ["pr", "train", "PocketPiggies"], state: "ended", ended: "2026-12-02T23:40:00Z" }), [], landed, []).train?.id, "ran");
  // A project named otherwise than its repository finds the train by its repository.
  const projects = [{ name: "piggies", repository: "o/PocketPiggies" }, { name: "PocketPiggies", repository: "other/PocketPiggies" }];
  assert.equal(ceoJobWork(job({ args: ["pr", "train", "piggies"] }), [], trains, projects).train?.id, "now");
  assert.equal(ceoJobWork(job({ args: ["pr", "train", "C:/dev/PocketPiggies"] }), [], trains, projects).train, undefined);
});

test("a job stays on the card of its work while it runs and a short while after it ended", () => {
  assert.equal(isOnWorkCard(job({}), NOW), true);
  assert.equal(isOnWorkCard(job({ state: "ended", ended: new Date(NOW - ENDED_SHOWN_MS + 1000).toISOString() }), NOW), true);
  assert.equal(isOnWorkCard(job({ state: "ended", ended: new Date(NOW - ENDED_SHOWN_MS).toISOString() }), NOW), false);
});

test("a goblin's card shows the newest job on its task that runs, else the newest that ended a short while ago", () => {
  const on = (id: string, overrides: Partial<CeoJob>) => job({ id, subject: "cg-a", args: ["pipeline", "run", "cg-a"], ...overrides });
  const older = on("older", { started: "2026-12-02T23:00:00Z" }), newer = on("newer", { started: "2026-12-02T23:10:00Z", state: "ended", ended: "2026-12-02T23:28:00Z" });
  const stale = on("stale", { started: "2026-12-02T22:00:00Z", state: "ended", ended: "2026-12-02T22:10:00Z" });
  assert.equal(ceoJobOnTask({ id: "cg-a" }, [newer, older, stale], NOW)?.id, "older");
  assert.equal(ceoJobOnTask({ id: "cg-a" }, [newer, stale], NOW)?.id, "newer");
  assert.equal(ceoJobOnTask({ id: "cg-a" }, [stale, job({})], NOW), undefined);
});

test("the snapshot reads the CEO's jobs, a running one without an end", () => {
  const snapshot = parseSnapshot({ healthy: true, ceo_jobs: [{ id: "20261202T232000Z-abcdef", args: ["memory", "sync"], limit_seconds: 1800, started: "2026-12-02T23:20:00Z", runner: { pid: 7 }, state: "running", exit: 0 }] });
  assert.deepEqual(snapshot.ceo_jobs, [job({ args: ["memory", "sync"], limit_seconds: 1800 })]);
});
