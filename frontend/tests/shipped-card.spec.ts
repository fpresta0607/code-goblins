import { mkdirSync } from "node:fs";
import path from "node:path";
import { expect, test, type Page, type TestInfo } from "./site";

// The Overlord approved this card on 2026-12-03 (issue 3369): one card in the
// Command Center for every landing, in plain words, that needs no answer and
// sits under his questions. Got it closes it to History.
test.use({ locale: "en-US", timezoneId: "America/Chicago" });

const FIXTURE = "/tests/fixtures/shipped-card.html";
const TRAIN = "train:code-goblins-20261203-190132";
const TRAIN_IDENTITY = "1796331180000000001";

// A picture goes where SHIPPED_CARD_PICTURES names, else with the test's own
// output.
function picture(testInfo: TestInfo, name: string): string {
  const folder = process.env.SHIPPED_CARD_PICTURES;
  if (!folder) return testInfo.outputPath(name);
  mkdirSync(folder, { recursive: true });
  return path.join(folder, name);
}

async function openInbox(page: Page) {
  await page.goto(FIXTURE);
  await page.locator(".command-center-menu > summary").click();
  return page.locator(".command-center-updates");
}

// openCard opens the Command Center on the shipped card whose row reads text.
async function openCard(page: Page, text: string) {
  const inbox = await openInbox(page);
  await inbox.locator(".inbox-list.waiting li").filter({ hasText: text }).getByRole("button", { name: /^Open / }).click();
  const card = page.getByRole("dialog").locator(".shipped-card");
  await expect(card).toBeVisible();
  return card;
}

for (const width of [1440, 390]) {
  test(`the Command Center shows the train's card under the question at ${width} wide`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: width === 390 ? 1400 : 1200 });
    const inbox = await openInbox(page);
    const rows = inbox.locator(".inbox-list.waiting li");
    await page.getByRole("button", { name: /^Answer The CEO: / }).click();

    // Act
    await expect(page.getByRole("dialog").locator(".stack-count")).toHaveText("1 of 4");
    await page.keyboard.press("Escape");
    await page.locator(".command-center-menu > summary").click();

    // Assert: the question first, the cards after it, oldest first, and only the question counted as waiting.
    await expect(rows).toHaveCount(4);
    await expect(rows.nth(0)).toContainText("Which layout should the store page use?");
    await expect(rows.nth(1)).toContainText("PrecisionDocs AI");
    await expect(rows.nth(2)).toContainText("10 changes merged into Code Goblins");
    await expect(rows.nth(3)).toContainText("8 changes are now on your PC");
    await expect(inbox.locator("h3 .column-count").first()).toHaveText("1");

    // Act
    const card = await openCard(page, "10 changes merged into Code Goblins");

    // Assert: the card's words, as the page the Overlord approved has them.
    await expect(card.locator(".shipped-source")).toHaveText("Code Goblins · merged at 19:29");
    await expect(card.getByRole("heading", { level: 3 })).toHaveText("10 changes merged into Code Goblins");
    await expect(card.locator(".shipped-status")).toHaveText("Not on your PC yet");
    await expect(card.locator(".shipped-status")).toHaveClass(/\bwait\b/);
    await expect(card.locator(".shipped-why")).toHaveText("They reach your PC with the next Code Goblins update. A card follows when it is installed.");
    const changes = card.locator(".shipped-changes li");
    await expect(changes).toHaveCount(5);
    await expect(changes.first()).toHaveText("On a Scrawl page you answer right on the page's own option cards.");
    await expect(card.getByRole("button", { name: "Show 3 more" })).toBeVisible();
    await expect(card.locator(".shipped-behind")).toHaveText("Behind the scenes: 2 changes to tests, docs or tooling.");
    await expect(card.getByRole("button", { name: "Got it" })).toHaveClass(/\bprimary\b/);
    await expect(card.getByRole("link")).toHaveCount(0);
    await expect(card).not.toContainText("#3292");
    await page.screenshot({ path: picture(testInfo, `after-${width}.png`) });
  });
}

test("Show more opens the rest of the lines, and Technical details names the pull requests as links", async ({ page }) => {
  // Arrange
  const card = await openCard(page, "10 changes merged into Code Goblins");

  // Act
  await card.getByRole("button", { name: "Show 3 more" }).click();
  await card.getByText("Technical details").click();

  // Assert
  await expect(card.locator(".shipped-changes li")).toHaveCount(8);
  await expect(card.getByRole("button", { name: /^Show / })).toHaveCount(0);
  await expect(card).toContainText("Merge train code-goblins-20261203-190132");
  await expect(card.getByRole("link")).toHaveCount(10);
  const first = card.getByRole("link", { name: "#3292", exact: true });
  await expect(first).toHaveAttribute("href", "https://github.com/fpresta0607/code-goblins/pull/3292");
  await expect(first).toHaveAttribute("target", "_blank");
  expect(await card.evaluate((element) => element.scrollWidth <= element.clientWidth + 1)).toBe(true);
});

test("a live card names its address and offers it as a link, with Got it beside it", async ({ page }) => {
  // Arrange
  const card = await openCard(page, "Site planning can lay out an office building");

  // Assert
  await expect(card.locator(".shipped-source")).toHaveText("PrecisionDocs AI · merged 27 Nov at 12:33");
  await expect(card.locator(".shipped-status")).toHaveText("Live at precisiondocs.ai");
  await expect(card.locator(".shipped-status")).toHaveClass(/\bon\b/);
  await expect(card.locator(".shipped-behind")).toHaveText("Behind the scenes: 1 change to tests, docs or tooling.");
  await expect(card.getByRole("button", { name: /^Show / })).toHaveCount(0);
  const open = card.getByRole("link", { name: "Open precisiondocs.ai" });
  await expect(open).toHaveAttribute("href", "https://precisiondocs.ai");
  await expect(open).toHaveAttribute("target", "_blank");
  await expect(card.getByRole("button", { name: "Got it" })).not.toHaveClass(/\bprimary\b/);
});

test("the card that follows says when it went live, and shows the lines it holds", async ({ page }) => {
  // Arrange
  const card = await openCard(page, "8 changes are now on your PC");

  // Assert
  await expect(card.locator(".shipped-source")).toHaveText("Code Goblins · live at 21:05");
  await expect(card.locator(".shipped-status")).toHaveText("Live with Code Goblins 0.5.23");
  await expect(card.locator(".shipped-changes li")).toHaveCount(5);
  await expect(card.getByRole("button", { name: "Show 3 more" })).toBeVisible();
  await expect(card.locator(".shipped-behind")).toHaveCount(0);
  await expect(card.getByRole("link", { name: /^Open / })).toHaveCount(0);
});

test("Got it posts the clear for the card it was pressed on", async ({ page }) => {
  // Arrange
  let sent: Record<string, unknown> = {};
  await page.route("**/api/actions", async (route) => {
    sent = route.request().postDataJSON();
    await route.fulfill({ json: { id: sent.id, kind: "shipped_clear", status: "succeeded" } });
  });
  const card = await openCard(page, "10 changes merged into Code Goblins");

  // Act
  await card.getByRole("button", { name: "Got it" }).click();

  // Assert
  await expect.poll(() => sent.kind).toBe("shipped_clear");
  expect(sent).toMatchObject({ shipped_id: TRAIN, generation: TRAIN_IDENTITY });
  await expect(page.getByRole("dialog").locator(".done-card")).toBeVisible();
});

test("a card he has seen shows in History without Got it", async ({ page }) => {
  // Arrange
  const inbox = await openInbox(page);
  await inbox.locator(".inbox-history summary").click();
  const row = inbox.locator(".inbox-history li").filter({ hasText: "The sign-in page loads faster" });

  // Act
  await row.locator(".history-open").click();

  // Assert
  const card = row.locator(".shipped-card");
  await expect(card.locator(".shipped-status")).toHaveText("Live at precisiondocs.ai");
  await expect(card.getByRole("button", { name: "Got it" })).toHaveCount(0);
  await expect(card.getByRole("link", { name: "Open precisiondocs.ai" })).toBeVisible();
});
