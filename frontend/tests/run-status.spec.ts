import { expect, test } from "./site";
import { card, NAME, open, openGoblin, snapshot } from "./session-board";

// The Overlord, 2026-12-03 (#3368), of Merle's card reading Working while her
// full tests ran: "It shows in his session, nothing's happening. But if a CI
// is running or if a verification is running, shouldn't my status show?"
// While Zeke's full tests run, his card, the line under his name in his
// session and one run line at the end of his chat say so with how long they
// have run, and once they passed the card and that line say so while the run
// line goes.
const NOW = "2026-10-22T09:30:00Z";
const ago = (minutes: number) => new Date(Date.parse(NOW) - minutes * 60_000).toISOString();
const tree = (verify: object) => ({ tree: { task_id: "cg-touch", generation: "cg-touch-1", harness: "claude", children: [], verify } });
const zeke = (verify: object) => ({ phase: "working", report: "working", reported_at: ago(30), ...tree(verify) });
const QUIET = { type: "screen", asking: false, open: false, working: false, submission: "" };

for (const [where, width, height] of [["a desktop", 1440, 900], ["a phone", 390, 844]] as const) {
  test(`a goblin's running full tests show on its card, under its name and at the end of its chat, then how they went, on ${where}`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height });
    const relay = await open(page, snapshot({ at: NOW }, zeke({ tier: "full", status: "running", started: ago(12) })));
    const shell = page.locator(".task-board .task-card-shell").filter({ hasText: NAME });
    const picture = async (name: string, target: { screenshot: (options: { path: string }) => Promise<unknown> }) => {
      const path = testInfo.outputPath(`${name}-${where.replace("a ", "")}.png`);
      await target.screenshot({ path });
      await testInfo.attach(`${name}-${where.replace("a ", "")}`, { path, contentType: "image/png" });
    };

    // Act and Assert: the card says the tests run.
    await expect(shell.locator(".card-status-text")).toHaveText("Verifying, full tests, 12 min");
    await expect(shell.locator(".plain-status")).toHaveClass(/phase-pr-pending/);
    await picture("card-running", shell);

    // His session, quiet as Merle's was, says it under his name and at its end.
    await openGoblin(page);
    await expect.poll(() => relay.views).toBeGreaterThan(0);
    relay.say(QUIET);
    const pane = page.locator(".context-pane");
    await expect(pane.getByRole("status", { name: "Run", exact: true })).toHaveText("Verifying, full tests, 12 min");
    const line = pane.getByRole("status", { name: "Run in progress" });
    await expect(line.locator("span:not(.status-dot)")).toHaveText(["Verifying, full tests", "12 min so far"]);
    await expect(line).toBeInViewport();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "no sideways scroll").toBe(true);
    await picture("session-running", width > 640 ? pane : page);

    // Once they passed, the header says so and the run line goes.
    await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })),
      snapshot({ at: NOW, revision: 2 }, zeke({ tier: "full", status: "passed", started: ago(20), ended: ago(1) })));
    await expect(pane.getByRole("status", { name: "Run", exact: true })).toHaveText("Full tests passed in 19 min");
    await expect(line).toHaveCount(0);
    await picture("session-passed", width > 640 ? pane : page);
  });
}

test("a goblin with nothing running keeps Working on its card and shows no run in its session", async ({ page }) => {
  // Arrange
  const relay = await open(page, snapshot({ at: NOW }, { phase: "working", report: "working", reported_at: ago(30) }));

  // Act
  await expect(card(page, NAME).locator(".card-status-text")).toHaveText("Working");
  await openGoblin(page);
  await expect.poll(() => relay.views).toBeGreaterThan(0);
  relay.say(QUIET);

  // Assert
  const pane = page.locator(".context-pane");
  await expect(pane.getByRole("status", { name: "Run", exact: true })).toHaveCount(0);
  await expect(pane.getByRole("status", { name: "Run in progress" })).toHaveCount(0);
});
