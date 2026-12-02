import { expect, type Locator, openTaskList, taskList, type Page, test } from "./site";

// A task's panel has one action row under its header: Start and Remove for a
// task that has not started, Pause or Resume and Stop for one that has, and
// nothing for one in Completed. A card carries none of them (the Overlord,
// 2026-10-16). A queued task is removed, never stopped, and is edited in
// place on its task line in the header.
const since = "2026-10-02T09:00:00Z";
const memory = { next: 5368709120, floor: 4294967296, total: 34359738368, available: 9442450944, commit_limit: 51539607552, commit_available: 21474836480, paged_pool: 536870912, nonpaged_pool: 322122547 };
const task = (id: string, phase: string, fields: Record<string, unknown> = {}) => ({ id, title: id, project: "code-goblins", phase, verified: false, generation: id + "-1", since, ...fields });
const QUEUED = task("queued-one", "queued", { generation: "", brief: true, queue_revision: "q1", detail: "Its detail." });
const BLOCKED = task("queued-blocked", "queued", { generation: "", brief: true, queue_revision: "q1", waits: [{ kind: "task", target: "queued-one" }], reason: "after queued-one" });
const WORKING = task("working-one", "working", { harness: "codex" });
const PAUSED = task("paused-one", "paused", { lifecycle: { phase: "paused", action: "pause", at: since, kept: ["worktree", "session"], stopped: [], problems: [], handoff_saved: true, validation_kept: false } });
const REMOVED = task("finished:queued-one", "stopped", { title: "queued-one", generation: "", archived: true, at: since, lifecycle: { phase: "stopped", action: "stop", at: since, kept: ["task brief"], stopped: [], problems: [], handoff_saved: false, validation_kept: false } });
// A delivered goblin whose session is still up, in Completed.
const DELIVERED = task("delivered-one", "done", { verified: true, merged: true, pr: "https://github.com/o/r/pull/9" });
const BOARD = [QUEUED, BLOCKED, WORKING, PAUSED];

const events = (revision: number, tasks: Record<string, unknown>[]) => `event: snapshot\ndata: ${JSON.stringify({ healthy: true, instance: "fixture", ceo_runs: true, revision, attention: [], memory, tasks })}\n\n`;

interface Posted { path: string; body: Record<string, unknown> }

// posted collects what the board asked the supervisor to change.
async function open(page: Page, posted: Posted[] = [], tasks: Record<string, unknown>[] = BOARD) {
  await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (route.request().method() === "POST") {
      posted.push({ path, body: route.request().postDataJSON() });
      await route.fulfill({ json: { revision: 2 } });
    } else if (path === "/api/events") await route.fulfill({ contentType: "text/event-stream", body: events(1, tasks) });
    else if (path === "/api/workspace") await route.fulfill({ json: { repository: "code-goblins", root: "C:/work/code-goblins", harness: "codex", notes: [] } });
    else await route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
  });
  await page.goto("/");
  await expect(page.locator(".board-column").first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
}

const panel = (page: Page) => page.locator(".context-pane");
const card = (page: Page, id: string) => page.locator(".task-board .task-card-shell").filter({ has: page.locator(".card-title").getByText(id, { exact: true }) });

async function select(page: Page, id: string) {
  // On a phone an open panel covers the board, and Back returns to it.
  const back = page.getByRole("button", { name: "Back to Board", exact: true });
  if (await back.count()) await back.click();
  await card(page, id).locator(".task-card").click();
  await expect(page.locator("#panel-title")).toHaveText(id);
  await openTaskList(page);
}

// The names of a row's buttons, in the order they are drawn.
const names = (row: Locator) => row.getByRole("button").evaluateAll((buttons) => buttons.map((button) => button.textContent));

async function inOneRow(row: Locator) {
  const tops = await row.getByRole("button").evaluateAll((buttons) => buttons.map((button) => Math.round(button.getBoundingClientRect().top)));
  expect(new Set(tops).size, "every button of the row starts on the same line").toBe(1);
}

// Every pair of controls in the panel that touch or overlap, and every one
// that reaches outside the panel; controls are measured by their boxes.
function crowded(): string[] {
  const GAP = 8;
  const region = document.querySelector(".context-pane")!;
  const frame = region.getBoundingClientRect();
  const controls = [...region.querySelectorAll<HTMLElement>(":is(.panel-header, .panel-task, .panel-view-switch) :is(button, a, textarea)")].filter((element) => element.getClientRects().length && !element.closest("dialog"));
  const name = (element: HTMLElement) => element.getAttribute("aria-label") || element.textContent || element.tagName;
  const problems: string[] = [];
  controls.forEach((first, at) => {
    const a = first.getBoundingClientRect();
    if (a.left < frame.left || a.right > frame.right) problems.push(name(first) + " reaches outside the panel");
    for (const second of controls.slice(at + 1)) {
      if (first.contains(second) || second.contains(first)) continue;
      const b = second.getBoundingClientRect();
      const across = Math.max(a.left, b.left) - Math.min(a.right, b.right), down = Math.max(a.top, b.top) - Math.min(a.bottom, b.bottom);
      if (across < GAP && down < GAP) problems.push(name(first) + " / " + name(second));
    }
  });
  return problems;
}

// How far the action row keeps from the line under the header.
async function clearance(page: Page) {
  const header = (await panel(page).locator(".panel-header").boundingBox())!;
  const row = (await panel(page).getByRole("group", { name: /^Controls for / }).boundingBox())!;
  return row.y - (header.y + header.height);
}

// The Overlord, 2026-10-08, of a queued panel with Remove alone: "why no run
// button when it says play in panel". A task held by what it waits on has no
// Start.
test("a queued task's panel has Start and Remove, and one held by what it waits on has Remove alone", async ({ page }) => {
  const posted: Posted[] = [];
  await open(page, posted);
  for (const [id, shown] of [["queued-one", ["Start", "Remove"]], ["queued-blocked", ["Remove"]]] as const) {
    await select(page, id);
    const row = panel(page).getByRole("group", { name: "Controls for " + id });
    expect(await names(row), id).toEqual(shown);
    // A labelled button needs no tip to say its name.
    for (const button of await row.getByRole("button").all()) await expect(button).not.toHaveAttribute("data-tip");
    await expect(panel(page).getByRole("button", { name: /^(Stop|Adjust) / })).toHaveCount(0);
    await inOneRow(row);
    expect(await clearance(page), id).toBeGreaterThanOrEqual(16);
  }
  await select(page, "queued-one");
  await panel(page).getByRole("button", { name: "Start queued-one", exact: true }).click();
  await expect.poll(() => posted).toEqual([{ path: "/api/tasks/start", body: { task: "queued-one" } }]);
});

// The Overlord, 2026-10-16: "remove all pause, stop. buttons as well as edit
// and stop buttons from the Goblin Board cards". A queued, a running, a
// paused and a delivered card carry no controls; their panels do.
test("no card has Start, Adjust, Remove, Pause, Resume or Stop, whatever its column", async ({ page }) => {
  // Arrange
  await open(page, [], [...BOARD, DELIVERED]);
  const board = page.locator(".task-board");

  // Assert
  for (const id of ["queued-one", "queued-blocked", "working-one", "paused-one", "delivered-one"]) {
    await expect(card(page, id), id).toBeVisible();
    await expect(card(page, id).getByRole("button"), id).toHaveCount(1);
  }
  await expect(board.locator(".task-controls")).toHaveCount(0);
  await expect(board.getByRole("button", { name: /^(Start|Adjust|Remove|Pause|Resume|Stop|Update|Cancel the update of) / })).toHaveCount(0);
});

// A delivered goblin's card sits in Completed, so its panel has nothing to
// pause, resume or stop, whatever session it left before cleanup retires it.
test("a completed goblin's panel has no Pause, Resume or Stop", async ({ page }) => {
  // Arrange
  await open(page, [], [WORKING, DELIVERED]);
  await expect(page.getByRole("region", { name: "Completed", exact: true }).locator(".card-title").getByText("delivered-one", { exact: true })).toBeVisible();

  // Act
  await select(page, "delivered-one");

  // Assert
  await expect(panel(page).getByRole("group", { name: /^Controls for / })).toHaveCount(0);
  await expect(panel(page).getByRole("button", { name: /^(Pause|Resume|Stop|Remove|Start) delivered-one$/ })).toHaveCount(0);
});

test("Remove asks first, then takes the task out of the queue and keeps its brief", async ({ page }) => {
  const posted: Posted[] = [];
  await open(page, posted);
  await select(page, "queued-one");
  const remove = panel(page).getByRole("button", { name: "Remove queued-one" });
  await remove.click();
  const dialog = page.getByRole("dialog", { name: "Remove this task?" });
  await expect(dialog).toContainText("It leaves the queue and will not start.");
  await expect(dialog).toContainText("Its brief is kept.");
  await expect(dialog.getByRole("button")).toHaveText(["Remove from queue", "Cancel"]);
  await expect(dialog).not.toContainText("Stop");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  expect(posted).toEqual([]);

  await remove.click();
  // The supervisor shows the task out of the queue only once it has the
  // request: the board asks for a snapshot twice a second, and one that
  // arrived before the press would take the confirmation away with its task.
  await page.route("**/api/tasks/lifecycle", async (route) => {
    posted.push({ path: "/api/tasks/lifecycle", body: route.request().postDataJSON() });
    await page.route("**/api/events", (stream) => stream.fulfill({ contentType: "text/event-stream", body: events(2, [BLOCKED, WORKING, PAUSED, REMOVED]) }));
    await route.fulfill({ json: { revision: 2 } });
  });
  await dialog.getByRole("button", { name: "Remove from queue" }).click();
  await expect.poll(() => posted.map((request) => request.path)).toEqual(["/api/tasks/lifecycle"]);
  expect(posted[0].body).toMatchObject({ task: "queued-one", generation: "", revision: "q1", action: "stop" });
  const queue = page.getByRole("region", { name: "Up next", exact: true });
  await expect(queue.locator(".task-card-shell")).toHaveCount(1);
  await expect(card(page, "queued-one").and(queue.locator(".task-card-shell"))).toHaveCount(0);
  await expect(panel(page).locator(".lifecycle-details li")).toHaveText(["Task brief"]);
});

test("removing a queued task says Removing while it goes", async ({ page }) => {
  await open(page);
  await page.route("**/api/tasks/lifecycle", () => { /* never answered: the removal stays under way */ });
  await select(page, "queued-one");
  await panel(page).getByRole("button", { name: "Remove queued-one" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Remove from queue" }).click();
  await expect(panel(page).locator(".panel-status")).toHaveText("Removing");
});

test("a running task keeps Pause, Hand off and Stop, and a paused one Resume and Stop, in the same row", async ({ page }) => {
  await open(page);
  await select(page, "working-one");
  const working = panel(page).getByRole("group", { name: "Controls for working-one" });
  expect(await names(working)).toEqual(["Pause", "Hand off", "Stop"]);
  await inOneRow(working);
  expect(await clearance(page)).toBeGreaterThanOrEqual(16);
  await working.getByRole("button", { name: "Stop working-one" }).click();
  const dialog = page.getByRole("dialog", { name: "Stop this task?" });
  await expect(dialog.getByRole("button")).toHaveText(["Pause instead (Recommended)", "Stop and delete", "Cancel"]);
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await select(page, "paused-one");
  const paused = panel(page).getByRole("group", { name: "Controls for paused-one" });
  expect(await names(paused)).toEqual(["Resume", "Stop"]);
  await inOneRow(paused);
  expect(await clearance(page)).toBeGreaterThanOrEqual(16);
});

for (const [size, viewport] of [["wide", { width: 1440, height: 1200 }], ["phone", { width: 390, height: 844 }]] as const) {
  test(`at ${size} width no control of a panel touches another, the line above it, or the panel's edge`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await open(page);
    for (const id of ["queued-one", "queued-blocked", "working-one", "paused-one"]) {
      await select(page, id);
      await expect(panel(page).getByRole("group", { name: "Controls for " + id })).toBeVisible();
      expect(await page.evaluate(crowded), id).toEqual([]);
      expect(await clearance(page), id).toBeGreaterThanOrEqual(16);
      if (!id.startsWith("queued-")) continue;
      // A queued task's pencil opens its edit box at the top of its Task view.
      await header(page).getByRole("button", { name: "Edit task", exact: true }).click();
      await expect(header(page).getByRole("textbox")).toBeVisible();
      expect(await page.evaluate(crowded), id + " editing").toEqual([]);
      expect(await clearance(page), id + " editing").toBeGreaterThanOrEqual(16);
    }
    // The measure sees a row whose buttons touch, so an empty report above
    // means they are apart, not that nothing was measured.
    await page.addStyleTag({ content: ".context-pane .task-controls { gap: 0 !important; }" });
    expect(await page.evaluate(crowded)).toEqual(["Resume paused-one / Stop paused-one"]);
  });
}

// The Overlord, 2026-10-08: "the caret icon should open up an edit field box
// right in the header of task panel under the goblin name ie where it says the
// task", with "no extra section that we see below it". A named queued task's
// line under its name opens a box holding its title and detail.
const NAMED = task("queued-named", "queued", { generation: "", brief: true, queue_revision: "q1", title: "Fix the billing sync", detail: "Say why it fails.", goblin_name: "Jerry", goblin_title: "Sync Fixer" });
const WRITTEN = "Fix the billing sync\n\nSay why it fails.";

async function openNamed(page: Page, posted: Posted[] = []) {
  await open(page, posted, [NAMED, WORKING]);
  await page.locator(".task-board .task-card-shell").filter({ hasText: "Jerry - Sync Fixer" }).locator(".task-card").click();
  await expect(page.locator("#panel-title")).toHaveText("Jerry - Sync Fixer");
}

// What heads a task's Task view: what the panel's one-row header has no room
// for, under it (the Overlord, 2026-10-29: "Minimize height and maximize the
// space").
const header = (page: Page) => panel(page).locator(".panel-header-details");
const taskLine = (page: Page) => header(page).locator(".task-line");
const pencil = (page: Page) => header(page).getByRole("button", { name: "Edit task", exact: true });
const editor = (page: Page) => header(page).getByRole("group", { name: "Edit the task" });
const box = (page: Page) => editor(page).getByRole("textbox", { name: "Task title and detail" });

// answerSaves answers each save with the next revision and keeps what it was
// asked.
async function answerSaves(page: Page, posted: Posted[]) {
  await page.route("**/api/tasks/adjust", async (route) => {
    posted.push({ path: "/api/tasks/adjust", body: route.request().postDataJSON() });
    await route.fulfill({ json: { saved: true, revision: "q" + (posted.length + 1) } });
  });
}

// Whether a CSS color reads as yellow or amber: a hue from orange to
// yellow-green that is not a grey.
function isYellow(color: string): boolean {
  const [r, g, b] = color.match(/[\d.]+/g)!.slice(0, 3).map((value) => Number(value) / 255);
  const max = Math.max(r, g, b), spread = max - Math.min(r, g, b);
  if (spread < 0.08) return false;
  const hue = max === r ? 60 * (((g - b) / spread + 6) % 6) : max === g ? 60 * ((b - r) / spread + 2) : 60 * ((r - g) / spread + 4);
  return hue >= 30 && hue <= 75;
}

test("a queued task's panel has no section to adjust it, and its box opens at the top of its Task view", async ({ page }) => {
  // Arrange
  await openNamed(page);
  const below = taskList(page).locator(".lifecycle-panel");

  // Act
  await pencil(page).click();

  // Assert
  await expect(box(page)).toBeVisible();
  await expect(panel(page).getByText("Adjust this task")).toHaveCount(0);
  await expect(below.getByRole("textbox")).toHaveCount(0);
  await expect(below.getByRole("button", { name: /Save/ })).toHaveCount(0);
  await expect(below.getByRole("button")).toHaveText(["Start", "Remove"]);
});

for (const where of ["pencil", "text"] as const) {
  test(`a click on the task line's ${where} turns it into an edit box in place, under the goblin's name`, async ({ page }) => {
    // Arrange
    await openNamed(page);
    await expect(taskLine(page)).toHaveText("Fix the billing sync");
    await expect(pencil(page)).toBeVisible();

    // Act
    await (where === "pencil" ? pencil(page) : taskLine(page).getByText("Fix the billing sync")).click();

    // Assert
    await expect(box(page)).toBeFocused();
    await expect(box(page)).toHaveValue(WRITTEN);
    await expect(taskLine(page)).toHaveCount(0);
    const name = (await page.locator("#panel-title").boundingBox())!;
    const project = (await header(page).locator(".project-label").boundingBox())!;
    const field = (await editor(page).boundingBox())!;
    expect(field.y, "under the goblin's name").toBeGreaterThanOrEqual(name.y + name.height);
    expect(field.y + field.height, "above its project").toBeLessThanOrEqual(project.y);
  });
}

// The board audit, 2026-10-27 (#1600): a queued task with no goblin named yet
// read its title in the heading, cut short, and again whole on its task line
// under it. Its title shows once, on the line that edits it.
test("a queued task with no goblin named yet shows its title once, on its task line, and is headed by its id", async ({ page }) => {
  // Arrange
  const title = "Tailscale remote access toggle in the CEO task panel with a very long title that wraps past two lines";
  await open(page, [], [task("queued-unnamed", "queued", { generation: "", brief: true, queue_revision: "q1", title }), WORKING]);

  // Act
  await page.locator(".task-board .task-card-shell").filter({ hasText: title }).locator(".task-card").click();
  await expect(page.locator("#panel-title")).not.toHaveText("CEO");
  await openTaskList(page);

  // Assert
  await expect(page.locator("#panel-title")).toHaveText("queued-unnamed");
  await expect(taskLine(page)).toHaveText(title);
  await expect(panel(page).getByText(title, { exact: true })).toHaveCount(1);
});

// The Overlord, 2026-10-10, of a queued panel whose task line carried a caret
// and whose status had More under it: "the [More] dropdown is not really
// necessary" and "I get editing pencil a little icon". The control that edits
// the task is a small pencil at the task's text, named by its tip, and the one
// button a keyboard or a screen reader meets there.
test("the task's edit control is a small pencil at its text, named by its tip, for the keyboard too", async ({ page }) => {
  // Arrange
  await openNamed(page);
  const text = taskLine(page).getByText("Fix the billing sync");

  // Assert: small, on the text's line and right after it.
  const button = (await pencil(page).boundingBox())!, words = (await text.boundingBox())!;
  expect(button.width, "small").toBeLessThanOrEqual(32);
  expect(button.height, "small").toBeLessThanOrEqual(32);
  expect(Math.min(button.width, button.height), "large enough to press").toBeGreaterThanOrEqual(24);
  expect(button.x, "after the text").toBeGreaterThanOrEqual(words.x + words.width);
  expect(button.x - (words.x + words.width), "at the text").toBeLessThanOrEqual(12);
  expect(Math.abs(button.y + button.height / 2 - (words.y + words.height / 2)), "on the text's line").toBeLessThanOrEqual(4);

  // Assert: it adds no words, and the header has no other button.
  await expect(header(page)).not.toContainText("Edit");
  expect(await header(page).getByRole("button").evaluateAll((buttons) => buttons.map((each) => each.getAttribute("aria-label")))).toEqual(["Edit task"]);

  // Act: point at it.
  await pencil(page).hover();

  // Assert
  await expect(page.getByRole("tooltip")).toHaveCount(0);

  // Act: come to it by keyboard, open the box with Enter and leave with Escape.
  await page.mouse.move(0, 0);
  await pencil(page).focus();
  await page.keyboard.press("Tab");
  await page.keyboard.press("Shift+Tab");
  await expect(pencil(page)).toBeFocused();
  await expect(page.getByRole("tooltip")).toHaveCount(0);
  await page.keyboard.press("Enter");
  await expect(box(page)).toBeFocused();
  await page.keyboard.press("Escape");

  // Assert: the keyboard is back on the pencil, which Space presses too.
  await expect(pencil(page)).toBeFocused();
  await page.keyboard.press("Space");
  await expect(box(page)).toBeFocused();
});

// What More held: the CEO's note on what the row waits for, or the
// supervisor's words for a task that already finished. Its status says either
// in a few words, and nothing folds under it.
const GB = 2 ** 30;
const NOTE = "needs 12 GB free for a minute, which only comes when his own apps are closed";
const EVIDENCE = "Already finished: its last report was done (2026-10-06 11:59Z: done: PR 9); it never starts again by itself. Move its row to ## Done, or queue new work under a new id";
const EVIDENCE_LINE = "Its last report was done (2026-10-06 11:59Z: done: PR 9).";
const HELD = task("queued-held", "queued", { generation: "", brief: true, queue_revision: "q1", waits: [{ kind: "memory", target: "memory 12 GB", bytes: 12 * GB }], reason: NOTE });
const FINISHED = task("queued-finished", "queued", { generation: "", brief: true, queue_revision: "q1", finished: EVIDENCE });
const START_FAILED = task("queued-failed", "queued", { generation: "", brief: true, queue_revision: "q1", start_error: "goblins spawn: the brief names no project" });

test("a queued task's panel has no More under its status, whatever its row waits for or says finished", async ({ page }) => {
  // Arrange
  await open(page, [], [HELD, FINISHED, QUEUED, START_FAILED, WORKING]);

  for (const [id, status, hidden] of [["queued-held", "Waits for 12 GB free", NOTE], ["queued-finished", "Already finished", "Move its row to ## Done"], ["queued-one", "Queued", "Its detail."]] as const) {
    // Act
    await select(page, id);

    // Assert
    await expect(header(page).locator(".panel-status"), id).toHaveText(status);
    await expect(header(page).locator("details"), id).toHaveCount(0);
    await expect(panel(page).getByText("More", { exact: true }), id).toHaveCount(0);
    await expect(panel(page), id).not.toContainText(hidden);
  }

  // The measure sees what folds under a status: why a start failed stays
  // behind Details, so none found above means none is there.
  await select(page, "queued-failed");
  await expect(header(page).locator("details > summary")).toHaveText(["Details"]);
});

// The one thing of More a person needs to act on a queued task: what says it
// already finished, before he removes it or has it queued again. It shows
// under the status that says so, muted, and in no tip (decision 1013298: "No
// panel tips, those texts move onto the page").
test("a queued task that already finished says what says so under its status, with no tip", async ({ page }) => {
  // Arrange
  await open(page, [], [FINISHED, HELD, WORKING]);
  await select(page, "queued-finished");
  const status = header(page).locator(".panel-status");
  await expect(status).toHaveText("Already finished");

  // Act: point at the status.
  await status.hover();

  // Assert: the evidence alone, as a sentence with no semicolon, muted under
  // the status, with no tip and no keyboard stop on the status.
  await expect(header(page).getByText(EVIDENCE_LINE, { exact: true })).toHaveClass("muted");
  await expect(page.getByRole("tooltip")).toHaveCount(0);
  await expect(status).not.toHaveAttribute("tabindex");

  // A status with nothing behind it has no line under it.
  await select(page, "queued-held");
  await expect(status).toHaveText("Waits for 12 GB free");
  await expect(header(page).getByText("last report")).toHaveCount(0);
});

// A caret on the board opens or closes what it stands before. The one on a
// queued task's line opened its edit box, which a pencil does now.
test("no caret on a queued task's panel does anything but open or close", async ({ page }) => {
  // Arrange: a queued task whose header has a Details, and the panel's caret
  // as the one before Workspace draws it.
  await open(page, [], [START_FAILED, WORKING]);
  await select(page, "queued-failed");
  const sections = panel(page).locator("details.disclosure");
  const shape = await panel(page).locator(".panel-content > details.disclosure > summary").filter({ hasText: "Workspace" }).locator("> svg").innerHTML();

  // Act: every caret the panel draws, by what it stands in.
  const carets = await panel(page).locator("svg").evaluateAll((icons, caret) => icons.filter((icon) => icon.innerHTML === caret).map((icon) => {
    const summary = icon.parentElement!;
    return summary.matches("details.disclosure > summary") ? "disclosure" : summary.closest("button, a")?.getAttribute("aria-label") || summary.tagName;
  }), shape);

  // Assert: each is a disclosure's, the header's Details among them.
  const count = await sections.count();
  expect(count, "the header's Details and the sections under it").toBeGreaterThan(2);
  expect(carets).toEqual(Array.from({ length: count }, () => "disclosure"));
  await expect(header(page).locator("details.disclosure > summary")).toHaveText(["Details"]);

  // Act and assert: a click on each caret opens what it stands before and a
  // second closes it, and none opens the edit box.
  for (let index = 0; index < count; index++) {
    const section = sections.nth(index), caret = section.locator("> summary > svg");
    await expect(section).not.toHaveAttribute("open");
    await caret.click();
    await expect(section).toHaveAttribute("open");
    await expect(editor(page)).toHaveCount(0);
    await caret.click();
    await expect(section).not.toHaveAttribute("open");
  }
});

test("the edit box grows with its text", async ({ page }) => {
  // Arrange
  await openNamed(page);
  await pencil(page).click();
  const height = async () => (await box(page).boundingBox())!.height;
  await box(page).fill("One line");
  const short = await height();

  // Act
  await box(page).fill(["One", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight"].join("\n"));

  // Assert
  expect(await height()).toBeGreaterThan(short * 3);
  expect(await box(page).evaluate((element) => element.scrollHeight <= element.clientHeight + 1), "it shows every line without scrolling").toBe(true);
});

for (const how of ["Enter", "the check"] as const) {
  test(`${how} saves the box with the task's revision, and Shift+Enter adds a line`, async ({ page }) => {
    // Arrange
    const posted: Posted[] = [];
    await openNamed(page);
    await answerSaves(page, posted);
    await pencil(page).click();
    await box(page).fill("A better title");
    await box(page).press("Shift+Enter");
    await box(page).pressSequentially("Its new detail.");
    await expect(box(page)).toHaveValue("A better title\nIts new detail.");

    // Act
    if (how === "Enter") await box(page).press("Enter");
    else await editor(page).getByRole("button", { name: "Save task" }).click();

    // Assert
    await expect.poll(() => posted).toEqual([{ path: "/api/tasks/adjust", body: { task: "queued-named", revision: "q1", text: "A better title\nIts new detail.", action: "save", operation: expect.any(String) } }]);
    await expect(editor(page)).toHaveCount(0);
    await expect(taskLine(page)).toHaveText("A better title");
    await expect(pencil(page)).toBeFocused();
  });
}

test("a second edit before the board hears of the first saves on the revision the first returned", async ({ page }) => {
  // Arrange
  const posted: Posted[] = [];
  await openNamed(page);
  await answerSaves(page, posted);
  await pencil(page).click();
  await box(page).fill("A better title");
  await box(page).press("Enter");
  await expect(taskLine(page)).toHaveText("A better title");

  // Act
  await pencil(page).click();
  await expect(box(page)).toHaveValue("A better title");
  await box(page).fill("The best title");
  await box(page).press("Enter");

  // Assert
  await expect.poll(() => posted.map((request) => request.body.revision)).toEqual(["q1", "q2"]);
  await expect(taskLine(page)).toHaveText("The best title");
});

for (const how of ["Escape", "the cross"] as const) {
  test(`${how} puts the task line back unchanged and keeps the panel open`, async ({ page }) => {
    // Arrange
    const posted: Posted[] = [];
    await openNamed(page, posted);
    await pencil(page).click();
    await box(page).fill("Something else");

    // Act
    if (how === "Escape") await box(page).press("Escape");
    else await editor(page).getByRole("button", { name: "Cancel edit" }).click();

    // Assert
    await expect(editor(page)).toHaveCount(0);
    await expect(taskLine(page)).toHaveText("Fix the billing sync");
    await expect(pencil(page)).toBeFocused();
    await expect(page.locator("#panel-title")).toHaveText("Jerry - Sync Fixer");
    await pencil(page).click();
    await expect(box(page)).toHaveValue(WRITTEN);
    expect(posted).toEqual([]);
  });
}

test("while it saves, the box shows it is busy", async ({ page }) => {
  // Arrange
  await openNamed(page);
  await page.route("**/api/tasks/adjust", () => { /* never answered: the save stays under way */ });
  await pencil(page).click();

  // Act
  await box(page).press("Enter");

  // Assert
  await expect(editor(page)).toHaveAttribute("aria-busy", "true");
  await expect(box(page)).not.toBeEditable();
  await expect(editor(page).getByRole("button", { name: "Save task" })).toBeDisabled();
});

test("a refused save keeps the text and says why beside the box for a moment, never in yellow", async ({ page }) => {
  // Arrange
  await page.clock.install();
  await openNamed(page);
  await page.route("**/api/tasks/adjust", (route) => route.fulfill({ status: 409, json: { error: "The queued task changed; reopen its card" } }));
  await pencil(page).click();
  await box(page).fill("A better title");

  // Act
  await box(page).press("Enter");

  // Assert
  const why = header(page).getByRole("status").filter({ hasText: "The queued task changed. Reopen its card." });
  await expect(why).toBeVisible();
  await expect(box(page)).toHaveValue("A better title");
  await expect(box(page)).toBeEditable();
  const color = await why.evaluate((element) => getComputedStyle(element).color);
  expect(isYellow(color), color).toBe(false);
  expect(isYellow("rgb(231, 211, 163)"), "the measure sees the waiting amber").toBe(true);
  await expect(page.getByRole("alert")).toHaveCount(0);
  const field = (await editor(page).boundingBox())!, words = (await why.boundingBox())!;
  expect(words.y - (field.y + field.height), "beside the box").toBeLessThan(16);
  await page.clock.runFor(6500);
  await expect(why).toHaveCount(0);
  await expect(box(page)).toHaveValue("A better title");
});

// The Overlord, 2026-10-07, on an amber box at the head of Tasks saying a
// start needs more memory: "any alerts that are critical go through cfo to me
// as needed". A start the supervisor tried by itself and could not make shows
// nothing on the card: the CEO is told, and the meter shows memory.
test("a queued card whose supervisor start failed shows no failure", async ({ page }) => {
  // Arrange
  const failed = { ...QUEUED, start_error: "memory 4.6 GB free; a start needs 5 GB of memory and commit to keep the 4 GB floor" };
  await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
  await page.route("**/api/**", async (route) => {
    if (new URL(route.request().url()).pathname === "/api/events") await route.fulfill({ contentType: "text/event-stream", body: events(1, [failed, WORKING]) });
    else await route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
  });

  // Act
  await page.goto("/");
  await expect(page.locator(".board-column").first()).toBeVisible();

  // Assert
  const queued = card(page, "queued-one");
  await expect(queued).toBeVisible();
  await expect(queued.getByRole("alert")).toHaveCount(0);
  await expect(page.getByText("keep the 4 GB floor")).toHaveCount(0);
});
