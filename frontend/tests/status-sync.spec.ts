import { expect, holdStream, type Locator, openTaskList, type Page, test } from "./site";

// The Overlord, 2026-10-08, with the Tasks list and Zane's panel: his card
// read "Not started" with Start while the supervisor had already started
// him, and his panel read "Not started" with Remove alone. "in queue should
// say 'Queued' ... why no run button when it says play in panel ... when its
// starting... it displays where the status dot is in the board panel as well
// status dots need to be better synched across pane and panels and boards".
// A task reads one status, the same words and the same dot, on its card, its
// panel and its canvas node, from one snapshot. The
// supervisor is played by one held snapshot per state.
const since = "2026-10-08T21:30:00Z";
// The snapshot's time: half a minute after the goblin's session started.
const AT = "2026-10-08T21:30:30Z";
const GB = 2 ** 30;
const memory = { next: 5 * GB, floor: 4 * GB, total: 32 * GB, available: 9 * GB, commit_limit: 48 * GB, commit_available: 40 * GB, paged_pool: GB / 2, nonpaged_pool: GB / 4 };
const ZANE = "Zane - Train Tamer";
const zane = (fields: Record<string, unknown>) => ({
  id: "cg-train-history", title: "Train history", goblin_name: "Zane", goblin_title: "Train Tamer", project: "code-goblins", verified: false,
  harness: "claude", model: "claude-opus-5-5", effort: "xhigh", since, brief: true, queue_revision: "q1", generation: "", ...fields,
});
const WORKING_OTHER = { id: "cg-other", title: "Other work", goblin_name: "Ned", goblin_title: "Docs Scribe", project: "code-goblins", phase: "working", verified: false, generation: "cg-other-1", harness: "claude", since };

const STATES = [
  { name: "queued", task: zane({ phase: "queued" }), text: "Queued", phase: "queued", column: "Tasks" },
  { name: "started by the scheduler", task: zane({ phase: "queued", starting: true }), text: "Starting", phase: "started", column: "In progress" },
  { name: "starting with its session recorded", task: zane({ phase: "unknown", starting: true, generation: "s1", backend: "native" }), text: "Starting", phase: "started", column: "In progress" },
  { name: "started, with no evidence of it yet", task: zane({ phase: "unknown", generation: "s1", backend: "native" }), text: "Starting", phase: "started", column: "In progress" },
  { name: "working", task: zane({ phase: "working", generation: "s1", backend: "native" }), text: "Working", phase: "working", column: "In progress" },
  { name: "a failed start", task: zane({ phase: "queued", start_error: "goblins spawn: the brief names no project" }), text: "Start failed", phase: "failed", column: "Tasks" },
] as const;

interface Posted { path: string; body: Record<string, unknown> }

async function open(page: Page, task: Record<string, unknown>, posted: Posted[] = []) {
  await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
  await holdStream(page, { healthy: true, instance: "fixture", ceo_runs: true, revision: 1, at: AT, attention: [], memory, tasks: [task, WORKING_OTHER] });
  await page.route("**/api/**", async (route) => {
    if (route.request().method() === "POST") {
      posted.push({ path: new URL(route.request().url()).pathname, body: route.request().postDataJSON() });
      return route.fulfill({ status: 202, json: { revision: 2 } });
    }
    return route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
  });
  await page.goto("/");
  await expect(page.locator(".board-column").first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
}

const board = (page: Page) => page.locator(".task-board");
const card = (page: Page) => board(page).locator(".task-card-shell").filter({ has: page.locator(".card-title").getByText(ZANE, { exact: true }) });
// A goblin's status is said at the top of its panel's Task view.
const details = (page: Page) => page.locator(".goblin-panel .panel-header-details");

// A status as a surface draws it: its words and the phase its dot is drawn in.
async function read(status: Locator) {
  return status.evaluate((element) => ({
    text: element.textContent?.trim() || "",
    phase: [...element.classList].find((name) => name.startsWith("phase-"))?.slice("phase-".length) || "",
    dot: element.querySelector(".working-indicator") ? getComputedStyle(element.querySelector(".working-indicator")!).color : getComputedStyle(element.querySelector(".status-dot")!).backgroundColor,
  }));
}

const YELLOWS = ["rgb(243, 197, 120)", "rgb(217, 183, 106)"];

for (const state of STATES) {
  test(`${state.name} reads ${state.text} at the same dot on its card, its panel and its canvas node`, async ({ page }) => {
    // Arrange
    await open(page, state.task);

    // Act
    const onCard = await read(card(page).locator(".plain-status"));
    await card(page).locator(".task-card").click();
    await expect(page.locator("#panel-title")).toHaveText(ZANE);
    await openTaskList(page);
    const onPanel = await read(details(page).locator(".panel-status"));
    await page.getByRole("button", { name: "Orchestration", exact: true }).click();
    const node = page.locator(".flow-node").filter({ has: page.locator("strong", { hasText: ZANE }) });
    const onCanvas = state.column === "Tasks" ? null : await read(node.locator(".plain-status"));

    // Assert
    const want = { text: state.text, phase: state.phase };
    expect({ text: onCard.text, phase: onCard.phase }, "card").toEqual(want);
    expect({ text: onPanel.text, phase: onPanel.phase }, "panel").toEqual(want);
    expect(onPanel.dot, "the panel's dot is the card's").toBe(onCard.dot);
    expect(YELLOWS, "never a yellow dot").not.toContain(onCard.dot);
    if (onCanvas) {
      expect({ text: onCanvas.text, phase: onCanvas.phase }, "canvas node").toEqual(want);
      expect(onCanvas.dot, "the canvas node's dot is the card's").toBe(onCard.dot);
    } else await expect(node).toHaveCount(0);
  });

  test(`${state.name} sits in ${state.column}${state.column === "Tasks" ? "" : ", with no Start"}`, async ({ page }) => {
    await open(page, state.task);
    const column = board(page).getByRole("region", { name: state.column, exact: true });
    await expect(column.locator(".card-title").getByText(ZANE, { exact: true })).toHaveCount(1);
    await expect(board(page).locator(".card-title").getByText(ZANE, { exact: true })).toHaveCount(1);
    if (state.column === "Tasks") return;
    // A card carries no Start of its own, so the panel is where one would be.
    await card(page).locator(".task-card").click();
    await expect(page.locator("#panel-title")).toHaveText(ZANE);
    await openTaskList(page);
    const controls = page.locator(".goblin-panel").getByRole("group", { name: "Controls for Train history" });
    await expect(controls).toBeVisible();
    await expect(controls.getByRole("button", { name: /^Start / })).toHaveCount(0);
  });
}

// The Overlord's own Start heads In progress, and a start the supervisor
// makes by itself joins its bottom, where the supervisor puts each once its
// start ends.
for (const [when, fields] of [["before", { phase: "queued", starting: true }], ["once", { phase: "unknown", starting: true, generation: "s1", backend: "native" }]] as const) {
  for (const [whose, isOverlordStart, want] of [["the Overlord's Start", true, [ZANE, "Ned - Docs Scribe"]], ["the supervisor's own start", false, ["Ned - Docs Scribe", ZANE]]] as const) {
    test(`a task ${whose} starts sits in its place in In progress ${when} its session is recorded`, async ({ page }) => {
      await open(page, zane({ ...fields, overlord_start: isOverlordStart }));
      const progress = board(page).getByRole("region", { name: "In progress", exact: true });
      await expect(progress.locator(".card-title")).toHaveText([...want]);
    });
  }
}

// The Overlord, 2026-10-16: no action buttons on a card. A queued task's
// Start is in its panel alone.
test("a queued task's Start is in its panel, not on its card, and it starts the task", async ({ page }) => {
  // Arrange
  const posted: Posted[] = [];
  await open(page, zane({ phase: "queued" }), posted);
  await expect(card(page)).toBeVisible();
  await expect(card(page).getByRole("button", { name: /^Start / })).toHaveCount(0);
  await card(page).locator(".task-card").click();
  const controls = page.locator(".goblin-panel").getByRole("group", { name: "Controls for Train history" });

  // Act
  const shown = await controls.getByRole("button").allTextContents();
  await controls.getByRole("button", { name: "Start Train history" }).click();

  // Assert
  expect(shown).toEqual(["Start", "Remove"]);
  await expect.poll(() => posted).toEqual([{ path: "/api/tasks/start", body: { task: "cg-train-history" } }]);
  await expect(details(page).locator(".panel-status")).toHaveText("Starting");
  await expect(card(page).locator(".card-status-text")).toHaveText("Starting");
});

test("a task with no terminal yet says its status where its terminal will be", async ({ page }) => {
  await open(page, zane({ phase: "queued", starting: true }));
  await card(page).locator(".task-card").click();
  await expect(page.locator(".deck-slot:not([hidden]) .terminal-empty")).toHaveText("Starting");
});

// A task the board placed on a machine that works for it is that machine's
// to change: it reads where it stands there on its card and its panel, sits
// in In progress, and its panel offers no control of this PC's.
test("a task placed on another machine says where it stands there and offers no control", async ({ page }) => {
  // Arrange
  const posted: Posted[] = [];
  await open(page, zane({ phase: "waiting", reason: "Waits for desk, which is out of reach", machine: "desk" }), posted);

  // Act
  const onCard = await read(card(page).locator(".plain-status"));
  await card(page).locator(".task-card").click();
  await expect(page.locator("#panel-title")).toHaveText(ZANE);
  await openTaskList(page);

  // Assert
  expect(onCard.text).toBe("Waits for desk, which is out of reach");
  await expect(details(page).locator(".panel-status")).toHaveText("Waits for desk, which is out of reach");
  await expect(board(page).getByRole("region", { name: "In progress", exact: true }).locator(".card-title").getByText(ZANE, { exact: true })).toHaveCount(1);
  await expect(page.locator(".goblin-panel").getByRole("group", { name: "Controls for Train history" })).toHaveCount(0);
  expect(posted).toEqual([]);
});

// A task placed on another machine that did not start there says what its
// start said, under its status on its card and behind its panel's Details,
// and offers no log of this PC's to open.
test("a task that did not start on another machine says what its start said on its card and its panel", async ({ page }) => {
  // Arrange
  const said = `goblins spawn: project "code-goblins" is not under the projects root`;
  await open(page, zane({ phase: "failed", reason: "Did not start on desk", start_error: said, machine: "desk" }));

  // Act
  await card(page).locator(".task-card").click();
  await expect(page.locator("#panel-title")).toHaveText(ZANE);
  await openTaskList(page);
  await details(page).locator("details.raw-details > summary").click();

  // Assert
  await expect(card(page).locator(".card-status-text")).toHaveText("Did not start on desk");
  await expect(card(page).locator(".card-activity")).toHaveText(said);
  await expect(details(page).locator(".panel-status")).toHaveText("Did not start on desk");
  await expect(details(page).locator(".raw-details-text")).toHaveText(said);
  await expect(details(page).getByRole("button", { name: "Open the log" })).toHaveCount(0);
});

// A task placed on another machine is that machine's to change: its panel's
// Harness names the harness and model it was given and offers no choice of
// them and no Restart, nor reads this PC's engines.
test("a task placed on another machine names its harness and model and offers no engine control", async ({ page }) => {
  // Arrange
  const engines: string[] = [];
  page.on("request", (request) => { if (new URL(request.url()).pathname === "/api/engines") engines.push(request.url()); });
  await open(page, zane({ phase: "working", reason: "Runs on desk", machine: "desk" }));
  await card(page).locator(".task-card").click();
  await expect(page.locator("#panel-title")).toHaveText(ZANE);
  await openTaskList(page);
  const harness = page.locator(".goblin-panel details.harness");

  // Act
  await harness.locator("> summary").click();

  // Assert
  await expect(harness.getByRole("list", { name: "Harness and model" })).toContainText("Claude Code");
  await expect(harness.getByRole("list", { name: "Harness and model" })).toContainText("claude-opus-5-5");
  await expect(harness.getByRole("combobox", { name: "Harness" })).toHaveCount(0);
  await expect(harness.getByRole("button", { name: /^Restart/ })).toHaveCount(0);
  expect(engines).toEqual([]);
});
