import { CEO_DOOR, expect, openTaskList, taskList, test, type Page } from "./site";
import { fleet, play } from "./connectors-supervisor";
import { at, card, NAME, open, snapshot } from "./session-board";

// Settings (#3041): the top bar's cog, where the tour's question mark was,
// opens one side panel that holds the board's settings in tabs, each setting
// one press further, and arrives the first time it opens. Its Connectors tab
// is the Connectors page itself, for which it widens. The settings it holds
// have left their old places in the CEO's and a goblin's panel. The
// supervisor is played by tests/session-board.ts, and the panel's own reads
// here.
const WORKSPACE = { project: "", repository: "code-goblins", root: "C:\\work\\code-goblins", branch: "main", harness: "claude", notes: [] };

async function serveSettings(page: Page) {
  await page.route(/\/api\/workspace(\?|$)/, (route) => route.fulfill({ json: WORKSPACE }));
  await page.route("**/api/remote", (route) => route.fulfill({ json: { enabled: false, ready: false, tailscale: "ready", scrawl: false } }));
  await page.route("**/api/remote/machines", (route) => route.fulfill({ json: { machines: [] } }));
  await page.route("**/api/link/machines", (route) => route.fulfill({ json: { machines: [] } }));
}

// The cog, or on a phone the menu at the bar's start that holds Settings
// (#3391).
const cog = (page: Page) => page.locator(".topbar").getByRole("button", { name: /^(Settings|Menu)$/ });
async function pressCog(page: Page) {
  await cog(page).click();
  if (await cog(page).getAttribute("aria-label") === "Menu") await page.getByRole("menuitem", { name: "Settings", exact: true }).click();
}
const settings = (page: Page) => page.getByRole("dialog", { name: "Settings" });
const tab = (page: Page, name: string) => settings(page).getByRole("tab", { name, exact: true });
const shown = (page: Page) => settings(page).getByRole("tabpanel");
const sidewaysScroll = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth > innerWidth);

for (const width of [1440, 390]) {
  test(`the cog opens Settings on its tabs with each setting one press further, its code arriving only then, and Escape hands the keyboard back to the cog, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    const loaded: string[] = [];
    page.on("request", (request) => { if (request.url().includes("settings-panel")) loaded.push(request.url()); });
    await open(page, snapshot());
    await serveSettings(page);
    expect(loaded, "Settings' code waits for the cog").toEqual([]);

    // Act
    await pressCog(page);

    // Assert: its tabs, on General.
    await expect(settings(page).getByRole("tab")).toHaveText(["General", "Connectors", "CEO", "Devices"]);
    await expect(tab(page, "General")).toHaveAttribute("aria-selected", "true");
    await expect(shown(page).getByRole("radiogroup", { name: "Chat style" })).toBeVisible();
    // A small screen keeps the tour off, as its top bar did.
    await expect(shown(page).getByRole("button", { name: "Replay the tour" })).toHaveCount(width === 1440 ? 1 : 0);
    expect(loaded.length).toBeGreaterThan(0);
    expect(await sidewaysScroll(page)).toBe(false);

    // Act: the wheel over Settings.
    await page.mouse.move(width - 40, 450);
    await page.mouse.wheel(0, 600);

    // Assert: the board behind it holds still and draws no scrollbar beside it.
    expect(await page.evaluate(() => scrollY)).toBe(0);
    expect(await page.evaluate(() => document.documentElement.clientWidth)).toBe(width);
    await page.screenshot({ path: testInfo.outputPath(`settings-${width}.png`) });

    // Act: the arrow keys walk the tabs, as a tab row's do.
    await tab(page, "General").focus();
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("ArrowRight");

    // Assert: the CEO tab, with the settings from the CEO's panel.
    await expect(tab(page, "CEO")).toBeFocused();
    await expect(shown(page).getByText("C:\\work\\code-goblins", { exact: true })).toBeVisible();
    await expect(shown(page).getByRole("button", { name: "Restart the CEO" })).toBeVisible();

    // Act
    await page.keyboard.press("ArrowRight");

    // Assert: Devices, with Remote access.
    await expect(shown(page).getByRole("region", { name: "Remote access" })).toBeVisible();
    expect(await sidewaysScroll(page)).toBe(false);

    // Act
    await page.keyboard.press("Escape");

    // Assert: closed, with the keyboard on the cog and the panel beside it still open.
    await expect(settings(page)).toHaveCount(0);
    await expect(cog(page)).toBeFocused();
  });
}

for (const width of [1440, 390]) {
  test(`the Connectors tab is the Connectors page, which the top bar no longer offers, with Settings widened to keep its places at its left, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    await open(page, snapshot());
    await play(page, fleet());
    await serveSettings(page);
    // A phone's bar holds the views in the menu at its start (#3391).
    if (width > 640) {
      const views = page.getByRole("group", { name: "Workspace view" }).getByRole("button");
      for (const [index, name] of ["Home", "Board", "Orchestration"].entries()) await expect(views.nth(index)).toHaveAccessibleName(name);
    } else {
      await page.locator(".topbar").getByRole("button", { name: "Menu", exact: true }).click();
      await expect(page.getByRole("menu", { name: "Menu", exact: true }).getByRole("menuitem")).toHaveText(["Home", "Board", "Orchestration", "Settings"]);
      await page.keyboard.press("Escape");
    }
    await pressCog(page);
    const narrow = (await settings(page).boundingBox())!.width;

    // Act
    await tab(page, "Connectors").click();

    // Assert: the page, with its search, and its places at its left where
    // the window has the room, in a wider panel.
    await expect(shown(page).getByRole("searchbox", { name: "Search connectors" })).toBeVisible();
    await expect(shown(page).getByRole("region", { name: "Needs a look", exact: true })).toBeVisible();
    await expect(shown(page).getByRole("navigation", { name: "Where connectors live" })).toBeVisible({ visible: width === 1440 });
    expect(narrow).toBe(Math.min(440, width));
    await expect.poll(async () => (await settings(page).boundingBox())!.width).toBe(Math.min(960, width));
    expect(await sidewaysScroll(page)).toBe(false);
    await page.screenshot({ path: testInfo.outputPath(`settings-connectors-${width}.png`) });

    // Act
    await tab(page, "General").click();

    // Assert: narrow again.
    await expect.poll(async () => (await settings(page).boundingBox())!.width).toBe(Math.min(440, width));
  });
}

// A repair from the Connectors tab that starts a run closes Settings, so the
// run's card shows in the Command Center. The supervisor records the run, which
// its stream carries, before it answers the fix with the run's id.
const REPAIR = { id: "fix-run-1", identity: "f".repeat(64), title: "Store SUPABASE_KEY for globex", shell: "powershell", command: "goblins auth store globex SUPABASE_KEY", state: "ready", task: "", terminal: false, created_at: at };

for (const width of [1440, 390]) {
  test(`a repair that starts a run from the Connectors tab closes Settings and opens the Command Center on its card, at ${width}px`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    const board = snapshot();
    await open(page, board);
    await play(page, fleet());
    await serveSettings(page);
    const fixes: unknown[] = [];
    await page.route("**/api/connectors/fix", async (route) => {
      fixes.push(route.request().postDataJSON());
      await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })), { ...board, revision: 2, runs: [REPAIR] });
      await route.fulfill({ json: { message: "Store card is ready in the Command Center.", run_id: REPAIR.id } });
    });
    const commandCenter = page.locator("dialog.question-modal");
    await pressCog(page);
    await tab(page, "Connectors").click();
    await shown(page).getByRole("region", { name: "Needs a look", exact: true }).locator(".connector-open").filter({ hasText: /^Supabase$/ }).click();
    await expect(commandCenter).not.toBeVisible();

    // Act
    await shown(page).getByRole("button", { name: "Store SUPABASE_KEY from clipboard" }).click();

    // Assert
    await expect(settings(page)).toHaveCount(0);
    await expect(commandCenter).toBeVisible();
    await expect(commandCenter.locator(".run-card").getByRole("heading", { name: REPAIR.title })).toBeVisible();
    expect(fixes).toEqual([{ project: "globex", connection: "service:supabase", action: "store:SUPABASE_KEY" }]);
  });
}

test("Replay the tour in Settings closes it and starts the tour", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, snapshot());
  await serveSettings(page);

  // Act
  await pressCog(page);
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
