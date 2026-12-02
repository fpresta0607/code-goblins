import { expect, holdStream, type Page, test } from "./site";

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

async function open(page: Page, style: string) {
  await page.addInitScript((chosen) => localStorage.setItem("ceo-chat-style", chosen), style);
  await page.clock.setFixedTime(NOW);
  await holdStream(page, { healthy: true, instance: "fixture", ceo_runs: true, revision: 1, attention: [], tasks: TASKS, scheduled_asks: ASKS });
  await page.route("**/api/**", (route) => route.fulfill({ status: 404, json: { error: "No fixture for this resource" } }));
  await page.goto("/");
  await expect(page.locator(".board-column").first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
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
