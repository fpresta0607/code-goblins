import { CEO_DOOR, expect, openTaskList, taskList, test, type Page } from "./site";
import { card, NAME, open, snapshot } from "./session-board";

// Settings (#3041): the top bar's cog, where the tour's question mark was,
// opens one side panel that holds the board's settings, each one press
// further, and arrives the first time it opens. The settings it holds have
// left their old places in the CEO's and a goblin's panel. The supervisor is
// played by tests/session-board.ts, and the panel's own reads here.
const WORKSPACE = { project: "", repository: "code-goblins", root: "C:\\work\\code-goblins", branch: "main", harness: "claude", notes: [] };

async function serveSettings(page: Page) {
  await page.route(/\/api\/workspace(\?|$)/, (route) => route.fulfill({ json: WORKSPACE }));
  await page.route("**/api/remote", (route) => route.fulfill({ json: { enabled: false, ready: false, tailscale: "ready", scrawl: false } }));
  await page.route("**/api/remote/machines", (route) => route.fulfill({ json: { machines: [] } }));
  await page.route("**/api/link/machines", (route) => route.fulfill({ json: { machines: [] } }));
}

const cog = (page: Page) => page.getByRole("button", { name: "Settings", exact: true });
const settings = (page: Page) => page.getByRole("dialog", { name: "Settings" });
const sidewaysScroll = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth > innerWidth);

for (const width of [1440, 390]) {
  test(`the cog opens Settings with each setting one press further, its code arriving only then, and Escape hands the keyboard back to the cog, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    const loaded: string[] = [];
    page.on("request", (request) => { if (request.url().includes("settings-panel")) loaded.push(request.url()); });
    await open(page, snapshot());
    await serveSettings(page);
    expect(loaded, "Settings' code waits for the cog").toEqual([]);

    // Act
    await cog(page).click();

    // Assert: its sections, and in them the settings from the CEO's panel.
    await expect(settings(page).getByRole("heading", { level: 3 })).toHaveText(["General", "Connectors", "CEO", "Devices"]);
    await expect(settings(page).getByRole("radiogroup", { name: "Chat style" })).toBeVisible();
    await expect(settings(page).getByRole("button", { name: "Open Connectors" })).toBeVisible();
    await expect(settings(page).getByText("C:\\work\\code-goblins", { exact: true })).toBeVisible();
    await expect(settings(page).getByRole("button", { name: "Restart the CEO" })).toBeVisible();
    await expect(settings(page).getByRole("region", { name: "Remote access" })).toBeVisible();
    // A small screen keeps the tour off, as its top bar did.
    await expect(settings(page).getByRole("button", { name: "Replay the tour" })).toHaveCount(width === 1440 ? 1 : 0);
    expect(loaded.length).toBeGreaterThan(0);
    expect(await sidewaysScroll(page)).toBe(false);
    await page.screenshot({ path: testInfo.outputPath(`settings-${width}.png`) });

    // Act
    await page.keyboard.press("Escape");

    // Assert: closed, with the keyboard on the cog and the panel beside it still open.
    await expect(settings(page)).toHaveCount(0);
    await expect(cog(page)).toBeFocused();
  });
}

test("Open Connectors in Settings shows the Connectors page, which the top bar no longer offers", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, snapshot());
  await serveSettings(page);
  await expect(page.getByRole("group", { name: "Workspace view" }).getByRole("button")).toHaveText(["Home", "Board", "Orchestration"]);

  // Act
  await cog(page).click();
  await settings(page).getByRole("button", { name: "Open Connectors" }).click();

  // Assert
  await expect(settings(page)).toHaveCount(0);
  await expect(page.getByRole("main", { name: "Connectors" })).toBeVisible();
});

test("Replay the tour in Settings closes it and starts the tour", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, snapshot());
  await serveSettings(page);

  // Act
  await cog(page).click();
  await settings(page).getByRole("button", { name: "Replay the tour" }).click();

  // Assert
  await expect(settings(page)).toHaveCount(0);
  await expect(page.locator("dialog.quick-tour")).toBeVisible();
});

test("the CEO's panel holds none of the settings Settings took, and a goblin's Workspace has no chat style", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, snapshot());
  await serveSettings(page);

  // Act: the CEO's task list.
  await page.locator(".ceo-pin").getByRole("button", { name: CEO_DOOR }).last().click();
  await expect(page.locator("#panel-title")).toHaveText("CEO");
  await openTaskList(page);

  // Assert
  await expect(taskList(page).locator("details.disclosure > summary", { hasText: /^(Workspace|Harness|Remote access)$/ })).toHaveCount(0);
  await expect(taskList(page).getByRole("button", { name: "Restart the CEO" })).toHaveCount(0);

  // Act: a goblin's Workspace, opened.
  await card(page, NAME).click();
  await expect(page.locator("#panel-title")).toHaveText(NAME);
  await openTaskList(page);
  await taskList(page).locator("details.disclosure > summary", { hasText: "Workspace" }).click();

  // Assert
  await expect(taskList(page).getByText("Working folder", { exact: true })).toBeVisible();
  await expect(taskList(page).getByRole("radiogroup", { name: "Chat style" })).toHaveCount(0);
});
