import { writeFile } from "node:fs/promises";
import { CEO_DOOR, expect, openChat, openTaskList, test, type Page } from "./site";
import { GOBLIN, open as openSession, openGoblin, snapshot } from "./session-board";

// The board's render budget (#1599, #1580). The Overlord, 2026-10-27: "every
// UI change must load intelligently ... An update re-renders only what it
// changed, never every line. Animations run only while something is
// happening". Measured on main at fdc490f99 before this budget: an idle board
// redrew 220 components a second for its one-second clock, and a snapshot
// that changed nothing redrew 440. React's own devtools hook counts each
// commit and the function components that did work in it, each named by the
// class of the first element it draws, since the build shortens component
// names: a card is the component that draws .task-card-shell.
const since = "2026-10-27T09:00:00Z";
const memory = { next: 5368709120, floor: 4294967296, total: 34359738368, available: 6442450944, commit_limit: 51539607552, commit_available: 21474836480, paged_pool: 536870912, nonpaged_pool: 322122547 };
const task = (id: string, phase: string, fields: Record<string, unknown> = {}) => ({ id, title: id, project: "code-goblins", phase, verified: false, generation: id + "-1", since, ...fields });
const numbered = (count: number, make: (number: number) => Record<string, unknown>) => Array.from({ length: count }, (_, index) => make(index + 1));
const WORKING = numbered(7, (number) => task("working-" + number, "working", { harness: "claude", pr: "https://github.com/example/code-goblins/pull/" + (200 + number) }));
const RESTING = [
  ...numbered(8, (number) => task("queued-" + number, "queued", { generation: "", brief: true, queue_revision: "q1" })),
  ...numbered(4, (number) => task("paused-" + number, "paused", { at: since })),
  ...numbered(6, (number) => task("finished:done-" + number, "done", { archived: true, merged: true, verified: true, generation: "", branch: "fix/done-" + number, at: since })),
];
const fleet = (tasks: Record<string, unknown>[]) => ({ healthy: true, instance: "fixture", ceo_runs: true, revision: 1, at: since, attention: [], memory, tasks,
  actions_spend: { status: "available", month: "2026-10", total: { minutes: 700, used_usd: 12, billed_usd: 8.5 }, repositories: [{ name: "fern", minutes: 700, used_usd: 12, billed_usd: 8.5 }], read_at: since, checked_at: since, detail: "" } });

interface Counts { commits: number; rendered: Record<string, number>; frames: number }

// open loads the board on a stream the test pushes snapshots into, with the
// devtools hook counting what React draws and the page counting animation
// frames asked for.
async function open(page: Page, snapshot: Record<string, unknown>) {
  await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
  await page.addInitScript((first) => {
    const counts: Counts = { commits: 0, rendered: {}, frames: 0 };
    interface Fiber { tag: number; flags: number; child?: Fiber; sibling?: Fiber; stateNode?: unknown; alternate?: Fiber | null }
    // The class of the first element a component draws, its tag when it has
    // none, and "none" for one that draws no element.
    const drawn = (fiber: Fiber) => {
      let host = fiber.child;
      while (host && host.tag !== 5) host = host.child;
      const element = host?.stateNode instanceof Element ? host.stateNode : null;
      if (fiber.child?.tag === 5 && element?.classList.contains("goblin-avatar") && element.closest(".flow-node")) return "flow-avatar";
      if (fiber.child?.tag === 5 && element?.classList.contains("baby-goblin") && element.closest(".tree-branches")) return "flow-baby";
      return element ? element.getAttribute("class")?.split(" ")[0] || element.tagName.toLowerCase() : "none";
    };
    Object.assign(window, {
      counts,
      __REACT_DEVTOOLS_GLOBAL_HOOK__: {
        supportsFiber: true, renderers: new Map(), inject() { return 1; }, checkDCE() {}, onCommitFiberUnmount() {}, onPostCommitFiberRoot() {}, onScheduleFiberRoot() {},
        onCommitFiberRoot(_: number, root: { current: Fiber }) {
          counts.commits++;
          const stack = [root.current];
          while (stack.length) {
            const fiber = stack.pop()!;
            if (fiber.sibling) stack.push(fiber.sibling);
            // Children a bailout reused are the ones the commit before drew,
            // with their flags from then, so the walk stops there, as React's
            // own devtools does.
            if (fiber.child && fiber.child !== fiber.alternate?.child) stack.push(fiber.child);
            // A function, forwardRef or memo component that did work.
            if (fiber.flags & 1 && [0, 11, 14, 15].includes(fiber.tag)) {
              const name = drawn(fiber);
              counts.rendered[name] = (counts.rendered[name] || 0) + 1;
            }
          }
        },
      },
    });
    const frame = window.requestAnimationFrame.bind(window);
    window.requestAnimationFrame = (callback) => { counts.frames++; return frame(callback); };
    const streams: EventTarget[] = [];
    Object.assign(window, {
      push: (next: unknown) => streams.forEach((stream) => stream.dispatchEvent(new MessageEvent("snapshot", { data: JSON.stringify(next) }))),
      read: (readings: unknown) => streams.forEach((stream) => stream.dispatchEvent(new MessageEvent("meters", { data: JSON.stringify(readings) }))),
      beat: (meters: unknown) => streams.forEach((stream) => stream.dispatchEvent(new MessageEvent("live", { data: JSON.stringify(meters) }))),
    });
    class HeldStream extends EventTarget {
      onerror: (() => void) | null = null;
      constructor(address: string) {
        super();
        if (new URL(address, location.href).pathname === "/api/messages") {
          setTimeout(() => this.dispatchEvent(new MessageEvent("page", { data: JSON.stringify({ messages: [], conversation: "idle-conversation", more: false }) })));
          return;
        }
        streams.push(this);
        setTimeout(() => this.dispatchEvent(new MessageEvent("snapshot", { data: JSON.stringify(first) })));
      }
      close() {}
    }
    Object.defineProperty(window, "EventSource", { value: HeldStream });
  }, snapshot);
  await page.goto("/");
  await expect(page.locator(".task-card").first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
}

const reset = (page: Page) => page.evaluate(() => Object.assign((window as unknown as { counts: Counts }).counts, { commits: 0, rendered: {}, frames: 0 }));
const counted = (page: Page) => page.evaluate(() => (window as unknown as { counts: Counts }).counts);
const push = (page: Page, snapshot: unknown) => page.evaluate((next) => (window as unknown as { push: (next: unknown) => void }).push(next), snapshot);
const read = (page: Page, readings: unknown) => page.evaluate((next) => (window as unknown as { read: (next: unknown) => void }).read(next), readings);
const beat = (page: Page, meters: unknown) => page.evaluate((next) => (window as unknown as { beat: (next: unknown) => void }).beat(next), meters);
const total = (counts: Counts) => Object.values(counts.rendered).reduce((sum, count) => sum + count, 0);

test("orchestration helper content redraws only when its rendered values change", async ({ page }) => {
  // Arrange
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const child = { id: "helper", kind: "helper", label: "Review logs", model: "model-one", state: "working", memory: 1024 ** 2, started: since, last_activity: since, last_line: "" };
  const report = (revision: number, updated: typeof child) => ({ ...fleet(WORKING.map((task, index) => index < 2 ? { ...task,
    title: revision > 1 && index === 0 ? "Updated report" : task.title,
    tree: { task_id: task.id, generation: task.generation, harness: "claude", children: [{ ...(index === 0 ? updated : child), id: "helper-" + index }, ...(index === 0 ? [{ ...child, id: "steady-helper", label: "Keep branch active" }] : [])] },
  } : task)), revision });
  await open(page, report(1, child));
  await page.getByRole("button", { name: "Orchestration", exact: true }).click();
  await expect(page.locator(".tree-branches .tree-child")).toHaveCount(3);
  await reset(page);

  // Act: replace a helper's report and the click closure without changing its face.
  let updated = { ...child, last_line: "A new report with the same rendered values" };
  await push(page, report(2, updated));
  await expect(page.locator(".flow-node", { hasText: "Updated report" })).toHaveCount(1);

  // Assert
  expect((await counted(page)).rendered["flow-baby"] ?? 0).toBe(0);
  const changed = page.locator(".tree-branches .tree-child").first();
  for (const [index, { change, selector, text }] of [
    { change: { model: "model-two" }, selector: ".tree-child-model", text: "model-two" },
    { change: { state: "waiting" }, selector: ".state-chip-text", text: "Idle 3h 0m" },
    { change: { memory: 512 * 1024 ** 2 }, selector: ".tree-memory", text: "512 MB" },
    { change: { label: "Inspect queues" }, selector: "strong", text: "Inspect queues" },
    { change: { last_activity: "2026-10-27T11:59:00Z" }, selector: ".state-chip-text", text: "Idle 1m" },
  ].entries()) {
    await reset(page);
    updated = { ...updated, ...change };
    await push(page, report(index + 3, updated));
    await expect(changed.locator(selector)).toHaveText(text);
    expect((await counted(page)).rendered["flow-baby"] ?? 0, JSON.stringify(change)).toBe(1);
  }
});

test("orchestration redraws only the goblin whose report changed", async ({ page }) => {
  // Arrange
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const snapshot = fleet(WORKING);
  await open(page, snapshot);
  await page.getByRole("button", { name: "Orchestration", exact: true }).click();
  await expect(page.locator(".flow-node")).toHaveCount(8);
  await reset(page);

  // Act
  await push(page, { ...snapshot, revision: 2, tasks: [{ ...WORKING[0], title: "working-1 renamed" }, ...WORKING.slice(1)] });
  await expect(page.locator(".flow-node", { hasText: "working-1 renamed" })).toHaveCount(1);

  // Assert
  const counts = await counted(page);
  expect(counts.rendered["flow-avatar"] ?? 0, JSON.stringify(counts.rendered)).toBe(1);
  expect(counts.rendered["card-clock"] ?? 0, JSON.stringify(counts.rendered)).toBeLessThanOrEqual(2);
});

test("orchestration redraws no node for a meter reading", async ({ page }) => {
  // Arrange
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  await open(page, fleet(WORKING));
  await page.getByRole("button", { name: "Orchestration", exact: true }).click();
  await expect(page.locator(".flow-node")).toHaveCount(8);
  await openTaskList(page);
  const line = page.getByRole("group", { name: "Memory" }).locator(":scope > .memory-line");
  await expect(line).toHaveText("Memory free6.0 GB");
  await reset(page);

  // Act
  await read(page, { keys: { revision: { value: 2 }, memory: { keys: { available: { value: 5.5 * 2 ** 30 } } } } });

  // Assert
  await expect(line).toHaveText("Memory free5.5 GB");
  const counts = await counted(page);
  expect(counts.rendered["flow-avatar"] ?? 0, JSON.stringify(counts.rendered)).toBe(0);
  expect(counts.rendered["card-clock"] ?? 0, JSON.stringify(counts.rendered)).toBe(0);
});

test("orchestration with seven goblins and Chat stays within its idle budget", async ({ page }, testInfo) => {
  // Arrange
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  await page.routeWebSocket("**/api/terminal/native?*", () => {});
  await open(page, { ...fleet(WORKING), ceo_terminal: "fixture-terminal", ceo_harness: "claude" });
  await page.getByRole("button", { name: "Orchestration", exact: true }).click();
  await expect(page.locator(".messages-view")).toBeVisible();
  await page.waitForTimeout(1000);
  await page.evaluate(() => {
    let mutations = 0;
    const observer = new MutationObserver((records) => { mutations += records.length; });
    observer.observe(document.querySelector(".workspace")!, { childList: true, subtree: true, attributes: true, characterData: true });
    Object.assign(window, { idleMutations: () => { observer.disconnect(); return mutations; } });
  });
  await reset(page);

  // Act
  await page.clock.runFor(8000);

  // Assert
  const counts = await counted(page);
  const mutations = await page.evaluate(() => (window as unknown as { idleMutations: () => number }).idleMutations());
  const report = testInfo.outputPath("idle-budget.json");
  await writeFile(report, JSON.stringify({ seconds: 8, commits: counts.commits, mutations, commitsPerSecond: counts.commits / 8, mutationsPerSecond: mutations / 8 }));
  await testInfo.attach("idle-budget", { path: report, contentType: "application/json" });
  expect(counts.commits, JSON.stringify(counts.rendered)).toBeLessThanOrEqual(8);
  expect(mutations).toBeLessThan(40);
  await expect(page.locator(".xterm")).toHaveCount(0);
  const spinners = await page.evaluate(() => document.getAnimations().filter((animation) => animation.playState === "running" && (animation as CSSAnimation).animationName === "loading-spin").length);
  expect(spinners).toBe(0);
});

test("an idle board draws nothing between its minutes", async ({ page }) => {
  // Arrange: the clock stands five seconds into a minute.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  await open(page, fleet([...WORKING, ...RESTING]));
  await reset(page);

  // Act
  await page.clock.runFor(20_000);

  // Assert
  const counts = await counted(page);
  expect(counts.commits, JSON.stringify(counts.rendered)).toBe(0);
});

// openAsked opens the Command Center on a question fifty seconds old, with the
// clock five seconds into a minute (#1641).
async function openAsked(page: Page) {
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const asked = { id: "asked", identity: "c".repeat(64), task: "", status: "pending", created_at: "2026-10-27T11:59:15Z", text: "Merge the train?", options: ["Merge it", "Hold it"], recommended: "Merge it" };
  const snapshot = { ...fleet([...WORKING, ...RESTING]), questions: [asked] };
  await open(page, snapshot);
  await page.locator(".command-center-menu > summary").click();
  const shown = page.locator(".inbox-list.waiting time");
  await expect(shown).toHaveText("just now");
  return { snapshot, shown };
}

test("an open Command Center draws nothing between its minutes", async ({ page }) => {
  // Arrange
  const { shown } = await openAsked(page);
  await reset(page);

  // Act
  await page.clock.runFor(20_000);

  // Assert
  const counts = await counted(page);
  expect(counts.commits, JSON.stringify(counts.rendered)).toBe(0);
  await expect(shown).toHaveText("just now");
});

test("an age in the Command Center moves with the next snapshot", async ({ page }) => {
  // Arrange: the question passes its first minute between two snapshots.
  const { snapshot, shown } = await openAsked(page);
  await page.clock.runFor(20_000);

  // Act
  await push(page, { ...snapshot, revision: 2 });

  // Assert
  await expect(shown).toHaveText("1m ago");
});

test("an age in the Command Center moves with the minute", async ({ page }) => {
  // Arrange
  const { shown } = await openAsked(page);

  // Act: the clock reaches 12:02 with no snapshot on the way.
  await page.clock.runFor(115_000);

  // Assert
  await expect(shown).toHaveText("2m ago");
});

test("a snapshot that changes nothing draws no card and almost nothing else", async ({ page }) => {
  // Arrange: the clock stands five seconds into a minute.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const snapshot = fleet([...WORKING, ...RESTING]);
  await open(page, snapshot);
  await reset(page);

  // Act
  await push(page, { ...snapshot, revision: 2, at: "2026-10-27T09:00:15Z" });
  await page.waitForTimeout(500);

  // Assert
  const counts = await counted(page);
  expect(counts.rendered["task-card-shell"] ?? 0, JSON.stringify(counts.rendered)).toBe(0);
  expect(total(counts), JSON.stringify(counts.rendered)).toBeLessThanOrEqual(40);
});

test("a snapshot that changes nothing draws no queued card in the CEO's panel", async ({ page }) => {
  // Arrange: the clock stands five seconds into a minute, and the CEO's panel
  // shows its queue.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const snapshot = fleet([...WORKING, ...RESTING]);
  await open(page, snapshot);
  await page.locator(".ceo-pin").getByRole("button", { name: CEO_DOOR }).first().click();
  await openTaskList(page);
  await expect(page.locator(".ceo-queue .task-card-shell").first()).toBeVisible();
  await page.waitForTimeout(1000);
  await reset(page);

  // Act
  await push(page, { ...snapshot, revision: 2, at: "2026-10-27T09:00:15Z" });
  await page.waitForTimeout(500);

  // Assert
  const counts = await counted(page);
  expect(counts.rendered["task-card-shell"] ?? 0, JSON.stringify(counts.rendered)).toBe(0);
});

test("a snapshot that changes nothing draws no message in the CEO box's list again", async ({ page }) => {
  // Arrange: the clock stands five seconds into a minute, and the CEO's box
  // lists the five messages he sent last.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const sent = numbered(5, (number) => ({ id: "sent-" + number, kind: "message", task_id: "", generation: "", status: "succeeded", message: "Taken by the CEO.", awaiting: "", can_send_now: false, send_now_why: "", text: "Message " + number, created_at: since, updated_at: since }));
  const snapshot = { ...fleet([...WORKING, ...RESTING]), actions: sent };
  await open(page, snapshot);
  await expect(page.locator(".queued-message")).toHaveCount(5);
  await reset(page);

  // Act
  await push(page, { ...snapshot, revision: 2, at: "2026-10-27T09:00:15Z" });
  await page.waitForTimeout(500);

  // Assert
  const counts = await counted(page);
  expect(counts.rendered["queued-message"] ?? 0, JSON.stringify(counts.rendered)).toBe(0);
});

test("a snapshot that changes the meters alone draws no card", async ({ page }) => {
  // Arrange: the clock stands five seconds into a minute.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const snapshot = fleet([...WORKING, ...RESTING]);
  await open(page, snapshot);
  await reset(page);

  // Act
  await push(page, { ...snapshot, revision: 2, memory: { ...memory, available: memory.available - 2 ** 20 } });
  await page.waitForTimeout(500);

  // Assert
  const counts = await counted(page);
  expect(counts.rendered["task-card-shell"] ?? 0, JSON.stringify(counts.rendered)).toBe(0);
});

// A meter reading changed the snapshot, so the board parsed the whole fleet
// it holds for it: each build's time, revision and meters now come in an
// event of their own, laid over the snapshot the board shows (#1611).
test("a meter reading of its own moves its meter and draws no card", async ({ page }) => {
  // Arrange: the clock stands five seconds into a minute. The reading stays
  // over the 5 GB the next task starts at, under which the queue's first card
  // rightly says so.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  await open(page, fleet([...WORKING, ...RESTING]));
  const line = page.getByRole("group", { name: "Memory" }).locator(":scope > .memory-line");
  await expect(line).toHaveText("Memory free6.0 GB");
  await reset(page);

  // Act
  await read(page, { keys: { at: { value: "2026-10-27T09:00:15Z" }, revision: { value: 2 }, memory: { keys: { available: { value: 5.5 * 2 ** 30 } } } } });

  // Assert
  await expect(line).toHaveText("Memory free5.5 GB");
  const counts = await counted(page);
  expect(counts.rendered["task-card-shell"] ?? 0, JSON.stringify(counts.rendered)).toBe(0);
});

// While the board is open, the supervisor reads the machine every second and
// sends what moved in a live event of its own, never waiting on a snapshot
// build (#3395): it redraws the meter box alone, and never the board, App
// included, each second.
test("a beat's reading redraws the meter box alone", async ({ page }) => {
  // Arrange: the board took its first beat, every meter whole.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  await open(page, fleet([...WORKING, ...RESTING]));
  const line = page.getByRole("group", { name: "Memory" }).locator(":scope > .memory-line");
  await beat(page, { keys: { memory: { value: { ...memory, available: 5.5 * 2 ** 30 } } } });
  await expect(line).toHaveText("Memory free5.5 GB");
  await reset(page);

  // Act
  await beat(page, { keys: { memory: { keys: { available: { value: 5 * 2 ** 30 } } } } });

  // Assert
  await expect(line).toHaveText("Memory free5.0 GB");
  const counts = await counted(page);
  expect(Object.keys(counts.rendered).filter((drawn) => !["memory", "disk-meter"].includes(drawn)), JSON.stringify(counts.rendered)).toEqual([]);
});

// Memory moves by a few megabytes from one beat to the next, a second apart,
// which a meter of tenths of a gigabyte cannot show: its number ran its
// 600 ms glide for each, about 36 frames a second while the board was open.
test("a beat too small to see runs no animation frame", async ({ page }) => {
  // Arrange: a board with no goblin at work, its first beat shown.
  await open(page, fleet(RESTING));
  const line = page.getByRole("group", { name: "Memory" }).locator(":scope > .memory-line");
  await beat(page, { keys: { memory: { value: { ...memory, available: 5.55 * 2 ** 30 } } } });
  await expect(line).toHaveText("Memory free5.5 GB");
  await page.waitForTimeout(1500);
  await reset(page);

  // Act: memory moves by 10 MB.
  await beat(page, { keys: { memory: { keys: { available: { value: 5.55 * 2 ** 30 - 10 * 2 ** 20 } } } } });
  await page.waitForTimeout(1000);

  // Assert
  const counts = await counted(page);
  expect(counts.frames, JSON.stringify(counts.rendered)).toBe(0);
  await expect(line).toHaveText("Memory free5.5 GB");
});

// The disk meter shows a line for each drive the fleet writes to (#2196): a
// reading that moves one drive redraws that drive's line alone.
test("a disk reading redraws only the drive it moved", async ({ page }) => {
  // Arrange
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const GB = 2 ** 30;
  const drives = [{ drive: "C:", free: 331 * GB, total: 953 * GB }, { drive: "D:", free: 80 * GB, total: 200 * GB, dev_drive: true }];
  const disk = { drive: "D:", free: 80 * GB, total: 200 * GB, floor: 15 * GB, wake: 10 * GB, drives };
  await open(page, { ...fleet([...WORKING, ...RESTING]), disk });
  const lines = page.getByRole("group", { name: "Disk" }).locator(".memory-line");
  await expect(lines).toHaveText(["Disk free (C:)331.0 GB", "Disk free (D: Dev Drive)80.0 GB"]);
  await reset(page);

  // Act
  await read(page, { keys: { revision: { value: 2 }, disk: { keys: { free: { value: 79 * GB }, drives: { value: [drives[0], { ...drives[1], free: 79 * GB }] } } } } });

  // Assert
  await expect(lines).toHaveText(["Disk free (C:)331.0 GB", "Disk free (D: Dev Drive)79.0 GB"]);
  const counts = await counted(page);
  expect(counts.rendered["disk-drive"] ?? 0, JSON.stringify(counts.rendered)).toBe(1);
  expect(counts.rendered["task-card-shell"] ?? 0, JSON.stringify(counts.rendered)).toBe(0);
});

// The meters (memory, disk, processors, GPU and the pool) are read again for
// nearly every snapshot, every three seconds on 2026-10-28, and their bars
// eased each new width over 0.4 s: about 30 frames of layout and paint for
// each snapshot, 1,470 frames in two minutes of the live fleet (#1716). A bar
// takes its new width at once. Since #3393 it glides to a new reading by a
// transform alone, which the compositor runs with no layout or paint.
test("a meter's new reading moves its bar with no width animation, by transform alone", async ({ page }) => {
  // Arrange: the memory bar's animations are read as the board writes its
  // new width, before any frame, since an eased width is over in 0.4 s.
  const snapshot = fleet([...WORKING, ...RESTING]);
  await open(page, snapshot);
  await page.locator(".memory-fill").first().evaluate((bar) => {
    const widthWritten = new Promise<string[]>((resolve) => new MutationObserver(() => resolve(bar.getAnimations().map((animation) => (animation as CSSTransition).transitionProperty || animation.constructor.name))).observe(bar, { attributeFilter: ["style"] }));
    Object.assign(window, { widthWritten });
  });

  // Act
  await push(page, { ...snapshot, revision: 2, memory: { ...memory, available: memory.available - 2 ** 30 } });

  // Assert
  const animated = await page.evaluate(() => (window as unknown as { widthWritten: Promise<string[]> }).widthWritten);
  expect(animated.filter((property) => property !== "transform")).toEqual([]);
});

test("a snapshot that changes one goblin draws its card alone", async ({ page }) => {
  // Arrange: the clock stands five seconds into a minute.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const snapshot = fleet([...WORKING, ...RESTING]);
  await open(page, snapshot);
  await reset(page);

  // Act
  await push(page, { ...snapshot, revision: 2, tasks: [{ ...WORKING[0], title: "working-1 renamed" }, ...WORKING.slice(1), ...RESTING] });
  await expect(page.getByText("working-1 renamed")).toHaveCount(1);

  // Assert
  const counts = await counted(page);
  expect(counts.rendered["task-card-shell"], JSON.stringify(counts.rendered)).toBe(1);
});

test("a presentation reported since the clock's last minute shows at once", async ({ page }) => {
  // Arrange: the board's clock read the time five seconds into a minute, and
  // a goblin presents a page twenty seconds later.
  await page.clock.install({ time: new Date("2026-10-27T12:00:05Z") });
  const snapshot = fleet([...WORKING, ...RESTING]);
  await open(page, snapshot);
  await page.clock.runFor(20_000);
  const reported = "2026-10-27T12:00:20Z";
  const presenting = { ...WORKING[0], runtime: { state: "working", reason: "", at: reported } };
  const presentation = { id: "p1", kind: "browser", task_id: "working-1", generation: "working-1-1", source: "", target: "", state: "active", url: "https://example.com/walkthrough", at: reported, until: "2026-10-27T12:10:00Z" };

  // Act
  await push(page, { ...snapshot, revision: 2, tasks: [presenting, ...WORKING.slice(1), ...RESTING], activity: [presentation] });

  // Assert
  await expect(page.locator(".task-card-shell", { hasText: "working-1" }).getByText("Browser active")).toBeVisible();
});

test("a board with no goblin at work asks for no animation frame and runs no animation", async ({ page }) => {
  // Arrange
  await open(page, fleet(RESTING));
  await page.waitForTimeout(1500);
  await reset(page);

  // Act
  await page.waitForTimeout(2000);

  // Assert
  const counts = await counted(page);
  const running = await page.evaluate(() => document.getAnimations().filter((animation) => animation.playState === "running").map((animation) => (animation as CSSAnimation).animationName || animation.constructor.name));
  expect(counts.frames).toBe(0);
  expect(running).toEqual([]);
});

// The CEO, 2026-10-30, of the helix's return after Biff's panel at rest held
// the main thread 44 percent busy: "The helix must come back without the main
// thread working while nothing changes". Chrome wakes the main thread at
// every turn of a CSS animation while anything in the page listens for
// animationiteration, as React's root always does, and the helix's thirty
// dots, each turning on a phase of its own, recalculated the page's style
// about 140 times in three seconds of a conversation at rest; with them still
// it was about 15. Chrome's own counter reads it, past the first seconds, in
// which the compositor takes the animations over.
test("a working goblin's helix keeps the page's main thread still while nothing changes", async ({ page }) => {
  // Arrange
  await openSession(page, snapshot({}, { ...GOBLIN, runtime: { state: "working" } }));
  await openGoblin(page);
  await expect(page.locator(".reply-working .working-indicator")).toBeVisible();
  await page.waitForTimeout(8000);
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Performance.enable");
  const recalcs = async () => (await cdp.send("Performance.getMetrics")).metrics.find((metric) => metric.name === "RecalcStyleCount")!.value;
  const before = await recalcs();

  // Act
  await page.waitForTimeout(3000);

  // Assert
  expect(await recalcs() - before).toBeLessThan(40);
});

// The helix's animations, made by element.animate, run on behind a hidden
// view, where CSS animations stopped: a target with no box cannot go to the
// compositor, so the main thread would draw them every frame. While the
// panel shows its Task view the conversation runs none of them, and back on
// Chat they run again.
test("a working goblin's helix runs nothing while the panel shows its Task view and runs again back on Chat", async ({ page }) => {
  // Arrange
  await openSession(page, snapshot({}, { ...GOBLIN, runtime: { state: "working" } }));
  await openGoblin(page);
  const helix = () => page.evaluate(() => document.getAnimations().filter((animation) => animation.id.startsWith("working-")).length);
  await expect.poll(helix).toBeGreaterThan(0);
  const shown = await helix();

  // Act
  await openTaskList(page);

  // Assert
  await expect.poll(helix).toBe(0);

  // Act
  await openChat(page);

  // Assert
  await expect.poll(helix).toBe(shown);
});
