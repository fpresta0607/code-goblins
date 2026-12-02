import { expect, holdStream, test } from "./site";

const NOW = "2026-12-01T12:00:00Z";
const asks = [
  { name: "pull-requests", project: "code-goblins", ask: "Summarize open pull requests and say which wait on the CEO", schedule: "mon at 08:00", paused: false, next: "2026-12-07T13:00:00Z",
    last: { planned: "2026-11-30T13:00:00Z", count: 3, at: "2026-11-30T13:01:00Z", result: "asked the CEO" } },
  { name: "weekly-audit", project: "code-goblins", ask: "Audit the backlog", schedule: "every 60 minutes", paused: true, next: "" },
];

test.use({ timezoneId: "America/Chicago", locale: "en-US" });

// The asks sit in Tasks' schedule list, a row each with its next run, and a
// row opens the window that lists them in full (#3119).
for (const width of [1440, 390, 320]) {
  test(`scheduled asks list each rule with its next and last run at ${width}px`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.clock.install({ time: new Date(NOW) });
    await holdStream(page, { instance: "schedule-fixture", revision: 1, healthy: true, example: true, ceo_runs: true, scheduled_asks: asks });
    await page.goto("/");
    await page.getByRole("button", { name: "Board", exact: true }).click();
    const schedule = page.getByRole("region", { name: "Tasks", exact: true }).getByRole("region", { name: "Scheduled", exact: true });
    await expect(schedule.getByRole("heading")).toHaveText("Scheduled21 on · 1 paused");
    const opener = schedule.getByRole("button", { name: /^pull-requests/ });
    await expect(opener).toContainText("Next Mon 7:00 AM");
    await expect(schedule.getByRole("button", { name: /^weekly-audit/ })).toContainText("Paused");
    await expect(page.getByRole("button", { name: /^Scheduled asks/ })).toHaveCount(0);
    await opener.click();
    const panel = page.getByRole("dialog", { name: "Scheduled asks" });
    const rows = panel.getByRole("listitem");
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(0)).toContainText("pull-requests");
    await expect(rows.nth(0)).toContainText("Running");
    await expect(rows.nth(0)).toContainText("mon at 08:00");
    await expect(rows.nth(0)).toContainText("asked the CEO");
    await expect(rows.nth(0)).toContainText("3 runs at once");
    await expect(rows.nth(1)).toContainText("Paused");
    await expect(rows.nth(1)).toContainText("None while paused");
    await expect(rows.nth(1)).toContainText("Not run yet");
    await expect(panel).toContainText("no authority to merge or deliver");
    expect(await panel.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
    await panel.screenshot({ path: testInfo.outputPath(`scheduled-asks-${width}.png`) });
    await page.keyboard.press("Escape");
    await expect(panel).toBeHidden();
    await expect(opener).toBeFocused();
  });
}

test("a board with nothing scheduled shows no schedule list", async ({ page }) => {
  await page.clock.install({ time: new Date(NOW) });
  await holdStream(page, { instance: "schedule-fixture", revision: 1, healthy: true, example: true, ceo_runs: true });
  await page.goto("/");
  await page.getByRole("button", { name: "Board", exact: true }).click();
  await expect(page.getByRole("region", { name: "Tasks", exact: true })).toBeVisible();
  await expect(page.getByRole("region", { name: "Scheduled", exact: true })).toHaveCount(0);
});

const question = { id: "q-plan", text: "Which plan?", options: ["Hold it", "Do it"], recommended: "Hold it", status: "pending", task: "", generation: "", created_at: "2026-12-01T11:00:00Z" };
const ceoRows = [
  { name: "a closed CEO's rest row", fields: { ceo_runs: false, ceo_closed: true, ceo_configured: true }, row: ".ceo-rest", says: "The CEO is closed." },
  { name: "the CEO's lantern box while something waits and AFK is off", fields: { ceo_runs: true, afk: { state: "off" }, questions: [question] }, row: ".dialogue", says: "Open Command Center" },
];

// Whatever the CEO's row shows, it carries no Scheduled asks button, and the
// asks are in Tasks' Scheduled list (#3119).
for (const { name, fields, row, says } of ceoRows) {
  test(`scheduled asks open from Tasks beside ${name}`, async ({ page }) => {
    // Arrange
    await page.clock.install({ time: new Date(NOW) });
    await holdStream(page, { instance: "schedule-fixture", revision: 1, healthy: true, example: true, at: NOW, scheduled_asks: asks, ...fields });
    await page.goto("/");
    await page.getByRole("button", { name: "Board", exact: true }).click();
    const ceoRow = page.locator(".ceo-pin").locator(row);
    await expect(ceoRow).toContainText(says);
    await expect(page.locator(".ceo-pin").getByRole("button", { name: /^Scheduled asks/ })).toHaveCount(0);

    // Act
    await page.getByRole("region", { name: "Scheduled", exact: true }).getByRole("button", { name: /^pull-requests/ }).click();

    // Assert
    const panel = page.getByRole("dialog", { name: "Scheduled asks" });
    await expect(panel.getByRole("listitem")).toHaveCount(2);
    await expect(panel).toContainText("pull-requests");
  });
}
