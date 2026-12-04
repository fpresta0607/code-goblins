import { expect, holdStream, type Locator, openTaskList, type Page, test } from "./site";

// The Overlord, 2026-12-02, of a build held for a later night that sat under
// Paused in In progress for days: "in progress shouldn't have a paused
// section it should either go back to tasks" (#3119). In progress holds only
// work running now, in Modern and in Classic alike. Tasks holds Up next, then
// Waiting, each paused goblin with what it waits on, then Scheduled, one list
// of the tasks held until a time and the scheduled asks, each with when it
// next runs in the owner's time zone, as he picked on his Scrawl page.
const NOW = new Date("2026-12-02T15:00:00Z").getTime();
const FRIDAY_NIGHT = "2026-12-05T05:00:00Z";
const task = (id: string, phase: string, fields: Record<string, unknown> = {}) => ({ id, title: id, project: "code-goblins", phase, verified: false, generation: id + "-1", since: "2026-12-02T13:00:00Z", ...fields });
const paused = (id: string, reason: string, until: string) => task(id, "paused", { at: "2026-12-02T14:00:00Z",
  lifecycle: { phase: "paused", action: "pause", at: "2026-12-02T14:00:00Z", kept: [], stopped: [], problems: [], handoff_saved: true, validation_kept: false, pause: { reason, until, at: "2026-12-02T14:00:00Z" } } });
const TASKS = [
  task("queued-one", "queued", { generation: "", brief: true }),
  task("queued-later", "queued", { generation: "", brief: true, waits: [{ kind: "time", target: "", until: "2026-12-07T14:00:00Z", bytes: 0, problem: "" }] }),
  task("working-one", "working"),
  paused("genesis-build", "dependency", "date:" + FRIDAY_NIGHT),
  paused("paused-pull", "dependency", "pr:https://github.com/o/r/pull/331"),
  paused("paused-answer", "question", "q-7"),
  paused("paused-memory", "memory", ""),
];
const ASKS = [
  { name: "morning-summary", project: "code-goblins", ask: "Sum up open pull requests", schedule: "daily at 08:00", paused: false, next: "2026-12-03T14:00:00Z",
    last: { planned: "2026-12-02T14:00:00Z", count: 1, at: "2026-12-02T14:00:30Z", result: "asked the CEO" } },
  { name: "weekly-audit", project: "code-goblins", ask: "Audit the backlog", schedule: "mon at 09:00", paused: true, next: "" },
];

test.use({ timezoneId: "America/Chicago", locale: "en-US" });

interface Posted { path: string; body: Record<string, unknown> }

// Opens the board on a stream that stays open. The returned list collects
// what the board asked the supervisor to change.
async function open(page: Page, style: string, tasks: object[] = TASKS) {
  const posted: Posted[] = [];
  await page.addInitScript((chosen) => localStorage.setItem("ceo-chat-style", chosen), style);
  await page.clock.setFixedTime(NOW);
  await holdStream(page, { healthy: true, instance: "fixture", ceo_runs: true, revision: 1, attention: [], tasks, scheduled_asks: ASKS });
  await page.route("**/api/**", async (route) => {
    if (route.request().method() !== "POST") return route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
    posted.push({ path: new URL(route.request().url()).pathname, body: route.request().postDataJSON() });
    await route.fulfill({ json: { revision: 2 } });
  });
  await page.goto("/");
  await expect(page.locator(".board-column").first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  return posted;
}
const column = (page: Page, name: string) => page.locator(".task-board").getByRole("region", { name, exact: true });
const titles = (page: Page, region: string) => column(page, "Tasks").getByRole("region", { name: region, exact: true }).locator(".card-title");

for (const style of ["modern", "classic"]) {
  for (const width of [1440, 390]) {
    test(`in ${style} at ${width}px In progress holds only running work and Tasks holds what waits and what is scheduled`, async ({ page }, testInfo) => {
      // Arrange
      await page.setViewportSize({ width, height: 2400 });

      // Act
      await open(page, style);

      // Assert: In progress has no Paused section and no paused goblin.
      const progress = column(page, "In progress");
      await expect(progress.locator(".card-title")).toHaveText(["working-one"]);
      await expect(progress.getByRole("region")).toHaveCount(0);
      await expect(page.getByRole("region", { name: "Paused", exact: true })).toHaveCount(0);

      // Up next is the queue, without the task held until a time.
      await expect(titles(page, "Up next")).toHaveText(["queued-one"]);

      // Waiting holds each paused goblin with what it waits on.
      await expect(titles(page, "Waiting")).toHaveText(["paused-memory", "paused-pull", "paused-answer"]);
      const waiting = column(page, "Tasks").getByRole("region", { name: "Waiting", exact: true });
      for (const [id, words] of [["paused-memory", "Paused until memory frees"], ["paused-pull", "Paused until PR #331 merges"], ["paused-answer", "Paused until you answer"]]) {
        await expect(waiting.locator(".task-card-shell").filter({ hasText: id }).locator(".card-status-text"), id).toHaveText(words);
      }

      // Scheduled is one list: soonest first, each with when it starts in his
      // time zone, the paused ask last.
      const rows = column(page, "Tasks").getByRole("region", { name: "Scheduled", exact: true }).getByRole("button");
      await expect(rows).toHaveCount(4);
      await expect(rows.nth(0)).toContainText("morning-summary");
      await expect(rows.nth(0)).toContainText("Next Thu 8:00 AM");
      await expect(rows.nth(1)).toContainText("genesis-build");
      await expect(rows.nth(1)).toContainText("Starts Fri 11:00 PM");
      await expect(rows.nth(2)).toContainText("queued-later");
      await expect(rows.nth(2)).toContainText("Starts Mon 8:00 AM");
      await expect(rows.nth(3)).toContainText("weekly-audit");
      await expect(rows.nth(3)).toContainText("Paused");
      expect(await column(page, "Tasks").evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
      await column(page, "Tasks").screenshot({ path: testInfo.outputPath(`tasks-${style}-${width}.png`) });
    });
  }
}

// The Overlord, 2026-12-03, of the phone Board: "Up next needs better padding
// between card and itself" (#3392). Each group's heading leaves the same
// space above the first row under it, Up next as Waiting and Scheduled do.
for (const [style, width] of ["modern", "classic"].flatMap((style) => [375, 768, 1440].map((width) => [style, width] as const))) {
  test(`in ${style} at ${width}px each group's heading in Tasks leaves the same space above its first row`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 2400 });
    await open(page, style);
    const gap = (region: string, first: string) => column(page, "Tasks").getByRole("region", { name: region, exact: true }).evaluate((group, selector) => {
      const heading = group.querySelector(".column-divider")!.getBoundingClientRect();
      return group.querySelector(selector)!.getBoundingClientRect().top - heading.bottom;
    }, first);

    // Act
    const gaps = { upNext: await gap("Up next", ".task-card-shell"), waiting: await gap("Waiting", ".task-card-shell"), scheduled: await gap("Scheduled", ".schedule-row") };
    await column(page, "Tasks").screenshot({ path: testInfo.outputPath(`up-next-${style}-${width}.png`) });

    // Assert
    expect(gaps.waiting).toBeGreaterThanOrEqual(12);
    expect(Math.abs(gaps.upNext - gaps.waiting), JSON.stringify(gaps)).toBeLessThanOrEqual(1);
    expect(Math.abs(gaps.scheduled - gaps.waiting), JSON.stringify(gaps)).toBeLessThanOrEqual(1);
  });
}

test("a held task's row opens its panel, and an ask's row opens the scheduled asks", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 1600 });
  await open(page, "modern");
  const schedule = column(page, "Tasks").getByRole("region", { name: "Scheduled", exact: true });

  // Act and assert
  await schedule.getByRole("button", { name: /^genesis-build/ }).click();
  await expect(page.locator("#panel-title")).toHaveText("genesis-build");
  await schedule.getByRole("button", { name: /^weekly-audit/ }).click();
  await expect(page.getByRole("dialog", { name: "Scheduled asks" })).toBeVisible();
});

// The Overlord, 2026-12-03, of the Scheduled list: "you can include goblin
// photo as well and space name otu better" (#3341). His picture showed each
// name and title wrapped beside the start time in a narrow column, one title
// broken mid-word ("Succeede" / "d Sleuth"). So each task's row shows its
// goblin's picture, its name on a line of its own beside when it starts, and
// its title under it, no word of either broken across two lines.
const NAMED = [
  { ...paused("genesis-build", "dependency", "date:" + FRIDAY_NIGHT), goblin_name: "Bramblewick", goblin_title: "Succeeded Sleuth" },
  task("queued-later", "queued", { generation: "", brief: true, goblin_name: "Mossgrin", goblin_title: "Overnight Build Quartermaster", waits: [{ kind: "time", target: "", until: "2026-12-07T14:00:00Z", bytes: 0, problem: "" }] }),
];
for (const style of ["modern", "classic"]) {
  for (const width of [375, 768, 1440]) {
    test(`in ${style} at ${width}px each scheduled task shows its goblin's picture with its name and title whole`, async ({ page }, testInfo) => {
      // Arrange
      await page.setViewportSize({ width, height: 1600 });

      // Act
      await open(page, style, NAMED);

      // Assert
      const schedule = column(page, "Tasks").getByRole("region", { name: "Scheduled", exact: true });
      const tasks = schedule.getByRole("button").filter({ hasText: "Starts" });
      await expect(tasks).toHaveCount(2);
      for (const [name, title] of [["Bramblewick", "Succeeded Sleuth"], ["Mossgrin", "Overnight Build Quartermaster"]]) {
        const row = tasks.filter({ hasText: name });
        await expect(row.locator(".goblin-avatar"), name).toBeVisible();
        await expect(row.locator(".schedule-name"), name).toHaveText(name);
        await expect(row.locator(".schedule-title"), name).toHaveText(title);
        const layout = await row.evaluate((button) => {
          // The lines a range of text is drawn on, by their tops: a word
          // broken across two lines draws on two.
          const lines = (range: Range) => new Set([...range.getClientRects()].map((rect) => Math.round(rect.top))).size;
          const textOf = (selector: string) => {
            const text = button.querySelector(selector)?.firstChild;
            if (!(text instanceof Text)) throw new Error(`${selector} holds no text`);
            return text;
          };
          const brokenWords = [".schedule-name", ".schedule-title"].flatMap((selector) => {
            const text = textOf(selector);
            return [...text.data.matchAll(/\S+/g)].filter((word) => {
              const range = document.createRange();
              range.setStart(text, word.index);
              range.setEnd(text, word.index + word[0].length);
              return lines(range) > 1;
            }).map((word) => word[0]);
          });
          const name = document.createRange();
          name.selectNodeContents(textOf(".schedule-name"));
          return { nameLines: lines(name), brokenWords };
        });
        expect(layout, name).toEqual({ nameLines: 1, brokenWords: [] });
      }
      await expect(schedule.getByRole("button").filter({ hasText: "morning-summary" }).locator(".goblin-avatar")).toHaveCount(0);
      expect(await column(page, "Tasks").evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
      await schedule.screenshot({ path: testInfo.outputPath(`scheduled-${style}-${width}.png`) });
    });
  }
}

// Drags a card by its title until its middle is above the middle of another.
async function drag(page: Page, card: Locator, over: Locator) {
  const title = card.locator(".card-title");
  await title.scrollIntoViewIfNeeded();
  const from = (await title.boundingBox())!, to = (await over.boundingBox())!;
  const start = { x: from.x + 24, y: from.y + 12 };
  await page.mouse.move(start.x, start.y);
  await page.mouse.down();
  await page.mouse.move(start.x, start.y + 12, { steps: 3 });
  await expect(card).toHaveClass(/dragging/);
  await page.mouse.move(start.x, to.y + 4, { steps: 8 });
  await page.mouse.up();
}

// The supervisor saves an order only when it names every queued task, so a
// drop in Up next saves the whole queue with the task held until a time in
// the place the queue holds it.
test("a drop in Up next saves the whole queue, the task held until a time kept in its place", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 1600 });
  const queue = [task("queued-a", "queued", { generation: "", brief: true }), TASKS[1], task("queued-b", "queued", { generation: "", brief: true })];
  const posted = await open(page, "modern", queue);
  const upNext = column(page, "Tasks").getByRole("region", { name: "Up next", exact: true });
  await expect(upNext.locator("[data-sort-id]")).toHaveCount(2);

  // Act
  await drag(page, upNext.locator("[data-sort-id='queued-b']"), upNext.locator("[data-sort-id='queued-a']"));

  // Assert
  await expect.poll(() => posted.filter((post) => post.path === "/api/order")).toEqual([{ path: "/api/order", body: { list: "queued", order: ["queued-b", "queued-later", "queued-a"] } }]);
});

// Outside the board, the CEO's Task view lists the schedule under the queue,
// and beside the board it leaves the schedule to the Tasks column (#3119).
test("the CEO's Task view lists the schedule only where no Tasks column shows it, and its rows open the task and the asks", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 1600 });
  await open(page, "modern");
  await page.keyboard.press("Control+Alt+1");
  await openTaskList(page);
  const queue = page.locator(".context-pane").getByRole("region", { name: "Queued tasks", exact: true });
  await expect(queue.getByText("queued-one", { exact: true })).toBeVisible();
  await expect(queue.getByRole("region", { name: "Scheduled", exact: true })).toHaveCount(0);

  // Act
  await page.getByRole("button", { name: "Orchestration", exact: true }).click();
  await openTaskList(page);

  // Assert
  const schedule = queue.getByRole("region", { name: "Scheduled", exact: true });
  await expect(schedule.getByRole("button")).toHaveCount(4);
  await expect(schedule.getByRole("button", { name: /^queued-later/ })).toContainText("Starts Mon 8:00 AM");
  await expect(schedule.getByRole("button", { name: /^morning-summary/ })).toContainText("Next Thu 8:00 AM");
  await schedule.getByRole("button", { name: /^weekly-audit/ }).click();
  await expect(page.getByRole("dialog", { name: "Scheduled asks" })).toBeVisible();
  await page.keyboard.press("Escape");
  await schedule.getByRole("button", { name: /^genesis-build/ }).click();
  await expect(page.locator("#panel-title")).toHaveText("genesis-build");
});

// A queue whose only task is held until a time has nothing Up next, so beside
// the board, where the Tasks column lists the schedule, the CEO's Task view
// draws no empty queue; without the board it lists the held task's row.
test("the CEO's Task view draws no queue beside the board while its only queued task is scheduled", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 1600 });
  await open(page, "modern", [TASKS[1]]);
  await page.keyboard.press("Control+Alt+1");
  await openTaskList(page);
  const queue = page.locator(".context-pane").getByRole("region", { name: "Queued tasks", exact: true });
  await expect(column(page, "Tasks").getByRole("region", { name: "Scheduled", exact: true }).getByRole("button", { name: /^queued-later/ })).toBeVisible();

  // Act and assert
  await expect(queue).toHaveCount(0);
  await page.getByRole("button", { name: "Orchestration", exact: true }).click();
  await openTaskList(page);
  await expect(queue.getByRole("region", { name: "Scheduled", exact: true }).getByRole("button", { name: /^queued-later/ })).toContainText("Starts Mon 8:00 AM");
});
