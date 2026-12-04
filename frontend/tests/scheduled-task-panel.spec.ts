import { expect, test, type Locator, type Page } from "./site";
import { at, GOBLIN, NAME, open, reportSession, snapshot } from "./session-board";

// The Overlord, 2026-12-04 about 02:20Z, with a phone picture of Rex paused
// until 5 Dec, whose chat showed his last pause request with Scheming... under
// it: "Task goblins that are scheduled have a terminal and chat with
// sanitation as if it's working maybe instead when you click on a scheduled
// task it should a task panel with controls for task and edit of time when it
// runs" (#3427). A goblin paused until a time opens to its schedule: its
// picture, its title, project and goal, when it runs in his time zone and how
// long until then, and why it waits, with Change time, Run now and Keep
// waiting. Its last conversation is one press away, and nothing on it moves.
// The supervisor and its clock are played here: the stream says Zeke's turn
// still runs, as a session paused mid-turn leaves it.
const NOW = Date.parse("2026-12-03T15:00:00Z");
const RUNS = "2026-12-05T05:00:00Z";
const pausedUntil = (until: string) => ({
  phase: "paused", at, reason: "Paused until " + until, activity: "lifecycle-paused: dependency",
  last_report: "waiting on deploy: the release window opens Friday night, so the migration waits for it",
  lifecycle: { phase: "paused", action: "pause", at, kept: [], stopped: [], problems: [], handoff_saved: true, validation_kept: false, pause: { reason: "dependency", until: "date:" + until, at } },
});
const SCHEDULED = snapshot({}, pausedUntil(RUNS));

test.use({ timezoneId: "America/Chicago", locale: "en-US" });

interface Posted { path: string; body: Record<string, unknown> }

// openScheduled opens Zeke's panel from his row in Scheduled and keeps what
// the board posts to the supervisor.
async function openScheduled(page: Page, width: number): Promise<Posted[]> {
  await page.setViewportSize({ width, height: width < 500 ? 812 : 1000 });
  await page.clock.setFixedTime(NOW);
  await open(page, SCHEDULED);
  const posted: Posted[] = [];
  await page.route("**/api/tasks/lifecycle", async (route) => {
    posted.push({ path: new URL(route.request().url()).pathname, body: route.request().postDataJSON() });
    await route.fulfill({ status: 202, json: { accepted: true, revision: 2 } });
  });
  await reportSession(page, { state: "running" });
  await scheduledRow(page).click();
  await expect(page.locator("#panel-title")).toHaveText(NAME);
  await page.evaluate(() => document.fonts.ready);
  return posted;
}

const scheduledRow = (page: Page) => page.getByRole("region", { name: "Scheduled", exact: true }).getByRole("button").filter({ hasText: GOBLIN.goblin_name });
const schedule = (page: Page) => page.getByRole("region", { name: "Schedule", exact: true });
const pane = (page: Page) => page.locator(".context-pane");
// still is what a place shows of work, as paused-display.spec.ts reads it.
const still = (place: Locator) => place.evaluate((element) => ({
  hasIndicator: !!element.querySelector(".working-indicator, .reply-working"),
  animations: element.getAnimations({ subtree: true }).length,
}));
const STILL = { hasIndicator: false, animations: 0 };
const settled = (page: Page) => page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
const publish = (page: Page, next: object) => page.evaluate((detail) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail })), next);

for (const width of [375, 768, 1440]) {
  test(`at ${width}px a goblin paused until a time opens to its schedule, with no chat, no terminal and nothing moving`, async ({ page }, testInfo) => {
    // Arrange and act
    await openScheduled(page, width);
    await settled(page);
    await pane(page).screenshot({ path: testInfo.outputPath(`scheduled-panel-${width}.png`) });

    // Assert: his goblin, its title, project and goal, when it runs in his
    // time zone with how long until then, and why it waits.
    await expect(schedule(page)).toBeVisible();
    await expect(schedule(page).locator(".goblin-avatar")).toBeVisible();
    await expect(schedule(page).getByText(GOBLIN.goblin_title, { exact: true })).toBeVisible();
    await expect(schedule(page).getByText("code-goblins", { exact: true })).toBeVisible();
    await expect(schedule(page).getByText("Swipes scroll the phone terminal", { exact: true })).toBeVisible();
    await expect(schedule(page).getByRole("time")).toHaveText("Fri, Dec 4, 11:00 PM CST");
    await expect(schedule(page)).toContainText("in 1 day 14 hours");
    await expect(schedule(page)).toContainText(/the release window opens Friday night, so the migration waits for it/i);
    for (const control of ["Change time", "Run now", "Keep waiting with no time"]) await expect(schedule(page).getByRole("button", { name: control, exact: true })).toBeVisible();
    // No chat, no terminal and no view switch to them.
    await expect(page.getByRole("region", { name: "Messages", exact: true })).toHaveCount(0);
    await expect(page.locator(".terminal-view:not(.staged)")).toBeHidden();
    await expect(page.getByRole("group", { name: "Panel view", exact: true })).toHaveCount(0);
    expect(await still(pane(page))).toEqual(STILL);
    expect(await pane(page).evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
  });
}

test("a time typed in words is read back, saved on his OK, and the Scheduled list shows it at once", async ({ page }) => {
  // Arrange
  const posted = await openScheduled(page, 1440);

  // Act
  await schedule(page).getByRole("button", { name: "Change time", exact: true }).click();
  await schedule(page).getByRole("textbox", { name: "When should it run?", exact: true }).fill("tomorrow 9am");
  await schedule(page).getByRole("textbox", { name: "When should it run?", exact: true }).press("Enter");

  // Assert: what it understood, before anything is saved.
  await expect(schedule(page).getByRole("status")).toHaveText("Runs Fri, Dec 4, 9:00 AM CST");
  expect(posted).toEqual([]);

  // Act
  await schedule(page).getByRole("button", { name: "Save", exact: true }).click();

  // Assert: the board asks the supervisor to pause Zeke again until then, the
  // pause that moves his start.
  await expect.poll(() => posted.length).toBe(1);
  expect(posted[0].body).toMatchObject({ task: GOBLIN.id, generation: GOBLIN.generation, action: "pause", until: "2026-12-04T15:00:00.000Z" });
  // At once, before any snapshot shows it, and still once one does.
  await expect(scheduledRow(page)).toContainText("Starts Fri 9:00 AM");
  await expect(schedule(page).getByRole("time")).toHaveText("Fri, Dec 4, 9:00 AM CST");
  await publish(page, snapshot({ revision: 2 }, pausedUntil("2026-12-04T15:00:00Z")));
  await expect(scheduledRow(page)).toContainText("Starts Fri 9:00 AM");
  await expect(schedule(page).getByRole("time")).toHaveText("Fri, Dec 4, 9:00 AM CST");
});

test("a quick choice reads back its time before it saves", async ({ page }) => {
  // Arrange
  const posted = await openScheduled(page, 768);

  // Act
  await schedule(page).getByRole("button", { name: "Change time", exact: true }).click();
  await schedule(page).getByRole("button", { name: "Next Monday 9 AM", exact: true }).click();
  await schedule(page).getByRole("button", { name: "Save", exact: true }).click();

  // Assert
  await expect.poll(() => posted.length).toBe(1);
  expect(posted[0].body).toMatchObject({ action: "pause", until: "2026-12-07T15:00:00.000Z" });
});

test("a time it cannot read is refused in plain words and nothing is saved", async ({ page }) => {
  // Arrange
  const posted = await openScheduled(page, 375);

  // Act
  await schedule(page).getByRole("button", { name: "Change time", exact: true }).click();
  await schedule(page).getByRole("textbox", { name: "When should it run?", exact: true }).fill("whenever the moon is blue");
  await schedule(page).getByRole("textbox", { name: "When should it run?", exact: true }).press("Enter");

  // Assert
  await expect(schedule(page).getByRole("status")).toHaveText(`I could not read "whenever the moon is blue" as a time. Try "tomorrow 9am", "Friday at 8" or "Dec 6 2pm".`);
  await expect(schedule(page).getByRole("button", { name: "Save", exact: true })).toHaveCount(0);
  expect(posted).toEqual([]);
});

test("a time that passes before Save is refused in the panel and nothing is sent", async ({ page }) => {
  // Arrange
  const posted = await openScheduled(page, 1440);
  await schedule(page).getByRole("button", { name: "Change time", exact: true }).click();
  await schedule(page).getByRole("textbox", { name: "When should it run?", exact: true }).fill("today at 9:01am");
  await schedule(page).getByRole("textbox", { name: "When should it run?", exact: true }).press("Enter");
  await expect(schedule(page).getByRole("status")).toHaveText("Runs Thu, Dec 3, 9:01 AM CST");

  // Act
  await page.clock.setFixedTime(NOW + 2 * 60_000);
  await schedule(page).getByRole("button", { name: "Save", exact: true }).click();

  // Assert
  await expect(schedule(page).getByRole("status")).toHaveText("That time has passed. Choose a time ahead.");
  expect(posted).toEqual([]);
});

for (const [control, body] of [["Run now", { action: "resume" }], ["Keep waiting with no time", { action: "pause" }]] as const) {
  test(`${control} acts on the goblin itself`, async ({ page }) => {
    // Arrange
    const posted = await openScheduled(page, 1440);

    // Act
    await schedule(page).getByRole("button", { name: control, exact: true }).click();

    // Assert
    await expect.poll(() => posted.length).toBe(1);
    expect(posted[0].body).toMatchObject({ task: GOBLIN.id, generation: GOBLIN.generation, ...body });
    expect(posted[0].body.until).toBeUndefined();
  });
}

test("its last conversation is one press away, and still", async ({ page }) => {
  // Arrange
  await openScheduled(page, 1440);

  // Act
  await schedule(page).getByRole("button", { name: "Open its last conversation", exact: true }).click();

  // Assert
  const chat = page.getByRole("region", { name: "Messages", exact: true });
  await expect(chat).toContainText("On it.");
  await settled(page);
  expect(await still(chat)).toEqual(STILL);
});
