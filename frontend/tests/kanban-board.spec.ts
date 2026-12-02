import { expect, openTaskList, type Page, test } from "./site";

// The board as the Overlord approved it: a kanban of Tasks, In progress and
// Completed side by side, paused tasks waiting in Tasks under a divider,
// and a button in the top bar that switches to the stacked layout and back,
// remembered in this browser.
const since = "2026-09-30T20:00:00Z";
const task = (id: string, phase: string, fields: Record<string, unknown> = {}) => ({ id, title: id, project: "code-goblins", phase, verified: false, generation: id + "-1", since, ...fields });
const BOARD = [
  task("queued-one", "queued", { generation: "", brief: true }),
  task("working-one", "working"),
  task("working-two", "waiting", { waiting_on: "ci" }),
  task("paused-one", "paused"),
  task("finished:done-one", "done", { archived: true, merged: true, verified: true, generation: "", branch: "fix/done-one" }),
];

async function open(page: Page, tasks: Record<string, unknown>[] = BOARD) {
  const snapshot = { healthy: true, instance: "fixture", ceo_runs: true, revision: 1, attention: [], tasks };
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/events") await route.fulfill({ contentType: "text/event-stream", body: `event: snapshot\ndata: ${JSON.stringify(snapshot)}\n\n` });
    else await route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
  });
  await page.goto("/");
  await expect(page.locator(".board-column").first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
}
const columns = (page: Page) => page.locator(".task-board").evaluate((board) => getComputedStyle(board).gridTemplateColumns.split(" ").length);
const inProgress = (page: Page) => page.getByRole("region", { name: "In progress", exact: true });
const tasksColumn = (page: Page) => page.getByRole("region", { name: "Tasks", exact: true });

for (const width of [390, 1707]) {
  test(`blocked goblins read Waiting on the CEO across board views at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 1000 });
    const waits = [
      { id: "gate-wait", reason: "Review gate needs approval before continuing", status: "Waiting on the CEO" },
      { id: "dependency-wait", reason: "Wait for the dependency task to land before continuing", status: "Waiting on the CEO" },
      { id: "ceo-wait", reason: "Waiting on the CEO: Which dependency should land first?", status: "Waiting on the CEO" },
    ];
    await open(page, waits.map(({ id, reason }) => task(id, "blocked", { report: "blocked", reason })));
    if (width === 1707) await page.getByRole("button", { name: "Close panel" }).click();

    // Act and assert
    for (const { id, reason, status } of waits) {
      const card = inProgress(page).locator(`[data-sort-id='${id}']`);
      await expect(card.locator(".card-status-text")).toHaveText(status);
      await expect(card.locator(".plain-status")).toHaveClass(/phase-blocked/);
      await card.screenshot({ path: testInfo.outputPath(`${id}-${width}.png`) });
      await card.locator(".task-card").click();
      const header = await openTaskList(page);
      await expect(header.locator(".panel-status")).toHaveText(status);
      await expect(header).toContainText(reason.replace("Waiting on the CEO: ", ""));
      if (width === 390) await page.getByRole("button", { name: "Back to Board" }).click();
    }
    await page.getByRole("button", { name: "Orchestration", exact: true }).click();
    for (const { id, status } of waits) {
      const node = page.locator(width === 390 ? ".workflow-node" : ".flow-node").filter({ has: page.locator("strong").getByText(id, { exact: true }) });
      await expect(node.locator(".card-status-text")).toHaveText(status);
    }
  });
}

test.describe("on a wide screen", () => {
  test.use({ viewport: { width: 2400, height: 1300 } });

  // The Overlord, 2026-12-02: "in progress shouldn't have a paused section it
  // should either go back to tasks" (#3119).
  test("the board is a kanban by default, with paused tasks waiting in Tasks under a divider after the queue, and none in In progress", async ({ page }) => {
    await open(page);
    expect(await columns(page)).toBe(3);
    expect(await page.locator(".board-column").evaluateAll((sections) => sections.map((section) => section.getAttribute("aria-label")))).toEqual(["Tasks", "In progress", "Completed"]);
    const tops = await page.locator(".board-column").evaluateAll((sections) => sections.map((section) => Math.round(section.getBoundingClientRect().top)));
    expect(new Set(tops).size).toBe(1);
    const paused = tasksColumn(page).getByRole("region", { name: "Waiting", exact: true });
    await expect(paused.getByRole("heading", { name: /^Waiting/ })).toHaveText("Waiting1");
    await expect(tasksColumn(page).getByRole("heading", { name: /^Up next/ })).toHaveText("Up next1");
    await expect(paused.getByText("paused-one")).toBeVisible();
    await expect(paused.getByRole("button", { name: "Stop paused-one" })).toHaveCount(0);
    const lastQueued = (await tasksColumn(page).locator(".task-card-shell").filter({ hasText: "queued-one" }).boundingBox())!;
    expect((await paused.boundingBox())!.y).toBeGreaterThan(lastQueued.y + lastQueued.height);
    await expect(inProgress(page).getByText("paused-one")).toHaveCount(0);
    await expect(inProgress(page).getByRole("region")).toHaveCount(0);
  });

  // The Overlord, 2026-10-16: "remove all pause, stop. buttons as well as
  // edit and stop buttons from the Goblin Board cards". A card shows its
  // goblin, project, status and pull request, and a click opens its panel;
  // the actions live there alone.
  test("no goblin card carries an action button, in any column", async ({ page }) => {
    await open(page, [...BOARD, task("delivered-one", "done", { verified: true, merged: true, pr: "https://github.com/o/r/pull/9" })]);
    for (const name of ["Tasks", "In progress", "Completed"]) {
      const column = page.getByRole("region", { name, exact: true });
      await expect(column.locator(".task-card-shell").first()).toBeVisible();
      await expect(column.getByRole("button", { name: /^(Start|Adjust|Remove|Pause|Resume|Stop|Update|Cancel the update of) / })).toHaveCount(0);
    }
  });

  test("with nothing paused or scheduled there is no divider", async ({ page }) => {
    await open(page, BOARD.filter((item) => item.phase !== "paused"));
    await expect(inProgress(page).locator(".task-card-shell")).toHaveCount(2);
    await expect(page.getByRole("region", { name: "Waiting", exact: true })).toHaveCount(0);
    await expect(tasksColumn(page).getByRole("heading", { name: /^Up next/ })).toHaveCount(0);
  });

  test("the layout button switches to stacked and back, and the browser remembers it", async ({ page }) => {
    await open(page);
    await page.getByRole("button", { name: "Stacked layout" }).click();
    expect(await columns(page)).toBe(1);
    await expect(page.locator(".task-board")).toHaveClass(/stacked/);
    await page.reload();
    await expect(page.locator(".board-column").first()).toBeVisible();
    expect(await columns(page)).toBe(1);
    await page.getByRole("button", { name: "Kanban layout" }).click();
    expect(await columns(page)).toBe(3);
    await page.reload();
    await expect(page.locator(".board-column").first()).toBeVisible();
    expect(await columns(page)).toBe(3);
  });

  test("a browser whose storage is blocked still gets the kanban and can switch", async ({ page }) => {
    await page.addInitScript(() => Object.defineProperty(window, "localStorage", { get() { throw new Error("storage blocked"); } }));
    await open(page);
    expect(await columns(page)).toBe(3);
    await page.getByRole("button", { name: "Stacked layout" }).click();
    expect(await columns(page)).toBe(1);
  });
});

// A window that cannot hold three columns beside a panel stacks the board
// whatever the layout, so there the layout button changes nothing and says
// why; with the panel closed the board has the room and the button works.
test("a board too narrow for three columns stacks, and its layout button says why", async ({ page }) => {
  await page.setViewportSize({ width: 1300, height: 900 });
  await open(page);
  expect(await page.locator(".canvas-region").evaluate((canvas) => canvas.clientWidth)).toBeLessThanOrEqual(960);
  expect(await columns(page)).toBe(1);
  const layout = page.getByRole("button", { name: /^Layout: stacked/ });
  await expect(layout).toHaveAttribute("aria-disabled", "true");
  await expect(layout).toHaveAccessibleName(/too narrow for columns side by side\. Close or narrow the panel, or widen the window\.$/);
  // The button is marked disabled, so the press skips the wait for an enabled one.
  await layout.click({ force: true });
  expect(await columns(page)).toBe(1);
  await page.getByRole("button", { name: "Close panel" }).click();
  await expect(page.getByRole("button", { name: "Stacked layout" })).toBeVisible();
  expect(await columns(page)).toBe(3);
});

// The Overlord's window on 2026-10-02: 2560 by 1600 at 150 percent, so 1707
// CSS pixels wide, each drawn on one and a half device pixels. The panel took half and left the board 835, under the 961
// its columns need, and the layout button looked dead. By default the panel
// yields to a kanban board, long enough here to scroll, since its scroll bar
// takes room from its columns.
test.describe("in a window 1707 px wide", () => {
  test.use({ viewport: { width: 1707, height: 1067 }, deviceScaleFactor: 1.5 });

  test("the kanban keeps its three columns beside an open panel", async ({ page }) => {
    await open(page, [...BOARD, ...Array.from({ length: 9 }, (_, index) => task("working-" + (index + 3), "working"))]);
    expect(await page.locator(".canvas-region").evaluate((canvas) => canvas.scrollHeight > canvas.clientHeight)).toBe(true);
    await expect(page.locator(".context-pane")).toBeVisible();
    expect(await columns(page)).toBe(3);
    // The CEO's own panel, on its Task view, beside the board.
    await page.keyboard.press("Control+Alt+1");
    await openTaskList(page);
    await expect(page.locator(".context-pane")).toBeVisible();
    expect(await columns(page)).toBe(3);
    expect(await page.locator(".canvas-region").evaluate((canvas) => canvas.clientWidth)).toBeGreaterThan(960);
    expect(Math.round(await page.locator(".context-pane").evaluate((pane) => pane.getBoundingClientRect().width))).toBe(693);
    await expect(page.getByRole("button", { name: "Stacked layout" })).toBeVisible();
  });

  // The Overlord, 2026-10-07: "please stop kanban container at last goblin it
  // doesnt need to extend to fit the in progress group container".
  test("each column ends below its last card instead of stretching to the tallest", async ({ page }) => {
    await open(page, [...BOARD, ...Array.from({ length: 4 }, (_, index) => task("working-" + (index + 3), "working"))]);
    const ends = await page.locator(".board-column").evaluateAll((sections) => sections.map((section) => {
      const box = section.getBoundingClientRect(), cards = [...section.querySelectorAll(".task-card-shell")].map((card) => card.getBoundingClientRect().bottom);
      return { name: section.getAttribute("aria-label"), height: box.height, gapUnderLast: box.bottom - Math.max(...cards) };
    }));
    const progress = ends.find((column) => column.name === "In progress")!;
    for (const column of ends.filter((column) => column.name !== "In progress")) {
      expect(column.height, column.name!).toBeLessThan(progress.height);
      expect(column.gapUnderLast, column.name!).toBeLessThan(48);
    }
  });

  test("a stacked board leaves the panel its half", async ({ page }) => {
    await open(page);
    await page.getByRole("button", { name: "Stacked layout" }).click();
    expect(await columns(page)).toBe(1);
    const board = await page.locator(".canvas-region").evaluate((canvas) => canvas.getBoundingClientRect().width);
    const pane = await page.locator(".context-pane").evaluate((panel) => panel.getBoundingClientRect().width);
    expect(Math.abs(board - pane)).toBeLessThanOrEqual(1);
    // The board is now under 961 px, yet the way back to the kanban stays.
    const kanban = page.getByRole("button", { name: "Kanban layout" });
    await expect(kanban).toBeVisible();
    await expect(kanban).not.toHaveAttribute("aria-disabled", "true");
    await kanban.click();
    expect(await columns(page)).toBe(3);
  });

  test("a panel width the Overlord dragged still wins", async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem("ceo-pane-width", "900"));
    await open(page);
    expect(Math.round(await page.locator(".context-pane").evaluate((pane) => pane.getBoundingClientRect().width))).toBe(900);
    expect(await columns(page)).toBe(1);
    await expect(page.getByRole("button", { name: /^Layout: stacked/ })).toHaveAttribute("aria-disabled", "true");
  });
});

// In progress never pages, so past ten goblins the board scrolls, and a
// paused goblin waits in Tasks, never under the working cards.
test("past ten goblins In progress still shows every card, and a paused one waits in Tasks", async ({ page }) => {
  await page.setViewportSize({ width: 2400, height: 1100 });
  const working = Array.from({ length: 12 }, (_, index) => task("working-" + (index + 1), "working"));
  await open(page, [...working, task("paused-one", "paused")]);
  await expect(inProgress(page).locator("[data-sort-id]")).toHaveCount(12);
  await expect(inProgress(page).locator(".pager")).toHaveCount(0);
  await expect(tasksColumn(page).getByRole("region", { name: "Waiting", exact: true }).locator("[data-sort-id='paused-one']")).toHaveCount(1);
});
