import { expect, test, type Page } from "./site";

// #3035, the Overlord's ask of 2026-12-01 to replace walls of text in his
// Command Center: a question leads with a short title, its first line of at
// most 80 characters, which its card draws as its heading and its row shows
// whole, then at most three short lines, with its evidence folded under
// Technical details.

const LONG_TITLE = "Move the nightly import to 02:00 so it no longer runs into the database backups?";
const UNTITLED = "Approve the step that rewrites the nightly import so it waits for the database backup to finish, retries each locked table three times, and reports every skipped table to the CEO before morning?";

async function openInbox(page: Page) {
  await page.goto("/tests/fixtures/question-titles.html");
  await page.getByLabel("Command Center, 2 waiting on you").click();
  return page.getByRole("region", { name: "Waiting on you", exact: true });
}

for (const width of [1440, 390]) {
  test(`a question's row shows its whole title at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });

    // Act
    const waiting = await openInbox(page);

    // Assert
    const rows = waiting.locator(".inbox-summary");
    await expect(rows).toHaveText([LONG_TITLE, "Keep the old release notes page?"]);
    // Whole, not cut after two lines as every row was before.
    expect(await rows.first().evaluate((row) => row.scrollHeight - row.clientHeight)).toBeLessThanOrEqual(0);
    await expect(waiting.getByRole("button", { name: "Answer The CEO: " + LONG_TITLE, exact: true })).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`question-row-${width}.png`) });
  });

  test(`a question's card draws its title as its heading, its lines below and its evidence folded at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/tests/fixtures/question-titles.html");

    // Act
    await page.getByRole("button", { name: "Open the long question", exact: true }).click();

    // Assert
    const card = page.getByRole("dialog").locator(".question-card");
    await expect(card.getByRole("heading", { level: 3 })).toHaveText(LONG_TITLE);
    const body = card.locator(".question-decision");
    await expect(body.getByRole("listitem")).toHaveText([
      "Recommended: move it. The 01:00 slot collides with the backup.",
      "Move it: the import runs an hour later, after the backup ends.",
      "Keep 01:00: the import keeps failing about one night in three.",
    ]);
    await expect(body).not.toContainText("nightly-backup-7f3a");
    await expect(card.locator(".question-details")).toHaveJSProperty("open", false);
    await expect(page.getByRole("form", { name: new RegExp("^" + LONG_TITLE.replace(/[?.]/g, "\\$&")) })).toBeVisible();
    // The title reads above the lines, with nothing past the card's edge.
    const [title, first] = await Promise.all([card.getByRole("heading", { level: 3 }).boundingBox(), body.getByRole("listitem").first().boundingBox()]);
    expect(title!.y + title!.height).toBeLessThanOrEqual(first!.y);
    expect(await card.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0);
    await page.screenshot({ path: testInfo.outputPath(`question-card-${width}.png`) });
  });

  // A first line past 80 characters, as an AFK step's own words can be, is no
  // title: its row keeps the two-line clamp and its card draws no heading.
  test(`a question whose first line is past 80 characters keeps the clamped row and draws no title at ${width}px`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/tests/fixtures/question-titles.html?untitled");

    // Act
    await page.getByLabel("Command Center, 1 waiting on you").click();
    const row = page.getByRole("region", { name: "Waiting on you", exact: true }).locator(".inbox-summary");

    // Assert
    await expect(row).toContainText(UNTITLED);
    await expect(row).not.toHaveClass(/\bwhole\b/);
    const { height, lineHeight } = await row.evaluate((element) => ({ height: element.clientHeight, lineHeight: parseFloat(getComputedStyle(element).lineHeight) }));
    expect(height).toBeLessThanOrEqual(lineHeight * 2 + 1);

    // Act
    await page.goto("/tests/fixtures/question-titles.html?untitled");
    await page.getByRole("button", { name: "Open the long question", exact: true }).click();

    // Assert
    const card = page.getByRole("dialog").locator(".question-card");
    await expect(card.locator(".question-decision")).toContainText(UNTITLED);
    await expect(card.locator("h3.question-title")).toHaveCount(0);
  });
}
