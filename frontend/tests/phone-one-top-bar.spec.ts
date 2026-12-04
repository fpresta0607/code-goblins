import { CEO_DOOR, expect, test, type Page } from "./site";
import { at, GOBLIN, OTHER, open, snapshot } from "./session-board";

// One top bar on a phone for Home, Board and Orchestration (#3391, the
// Overlord, 2026-12-03: "the board and orchestration toggle doesn't include it
// ... unify banner nav and banner on mobile"): the same parts in the same
// places on all three views, a navigation that holds all three and marks the
// one showing, and one tap from each view to each other. A tablet and a
// desktop keep today's bar. The supervisor is played by tests/session-board.ts.
test.use({ opensOnBoard: false });

const CEO = { id: "ceo-1", native_id: "n-ceo", harness: "claude", role: "ceo", task_id: "", generation: "ceo-g1", phase: "working" };
const WAITS = { id: "waiting-cg-other-1", identity: "i".repeat(64), task: OTHER.id, title: "Waiting on you: pick the settings layout", state: "open", created_at: at, updated_at: at };
const board = () => snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [GOBLIN, { ...OTHER, phase: "waiting", waiting_on: "overlord" }], reviews: [WAITS] });

const VIEWS = ["Home", "Board", "Orchestration"] as const;
type View = typeof VIEWS[number];
const navigation = (page: Page) => page.getByRole("group", { name: "Workspace view", exact: true });

// shows waits for a view's own content: Home's conversation, the Board's
// cards, or Orchestration's graph.
async function shows(page: Page, view: View) {
  if (view === "Home") await expect(page.getByRole("complementary", { name: "Home" }).getByRole("region", { name: "Messages", exact: true })).toContainText("Read the brief");
  else if (view === "Board") await expect(page.locator(".task-board")).toBeVisible();
  else await expect(page.getByRole("main", { name: "Orchestration" }).getByText("Zeke - Touch Wrangler", { exact: true })).toBeVisible();
}

// The bar's parts, each by its name, or its first named control's, and where
// it is drawn, rounded to the pixel: what the bar's own row holds, and what
// its controls' group holds.
const barParts = (page: Page) => page.locator(".topbar").evaluate((bar) => [...bar.children, ...bar.querySelector(".topbar-controls")?.children ?? []]
  .filter((part) => !part.classList.contains("topbar-controls") && part.getClientRects().length)
  .map((part) => {
    const box = part.getBoundingClientRect();
    return { name: part.getAttribute("aria-label") || part.querySelector("[aria-label]")?.getAttribute("aria-label") || (part.textContent ?? "").trim() || part.className, x: Math.round(box.x), y: Math.round(box.y), width: Math.round(box.width), height: Math.round(box.height) };
  }));

// A phone's browser draws its scrollbar over the page, as a mobile Chromium
// does, so a view that scrolls keeps the width of one that does not.
test.describe("on a phone", () => {
  test.use({ isMobile: true, hasTouch: true });

  for (const width of [375, 320]) {
    test(`on a ${width} px phone the top bar keeps the same parts in the same places on Home, Board and Orchestration, no taller than 56 px`, async ({ page }, testInfo) => {
      // Arrange
      await page.setViewportSize({ width, height: 812 });
      await open(page, board());
      await shows(page, "Home");
      const parts: Record<string, unknown> = {};

      // Act: each view in turn, from the bar's navigation.
      for (const view of VIEWS) {
        await navigation(page).getByRole("button", { name: view, exact: true }).click();
        await shows(page, view);
        parts[view] = await barParts(page);
        expect((await page.locator(".topbar").boundingBox())!.height, view + "'s bar").toBeLessThanOrEqual(56);
        expect(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), view + " scrolls sideways").toBe(false);
        await page.screenshot({ path: testInfo.outputPath(`${view.toLowerCase()}-${width}.png`) });
      }

      // Assert
      expect(parts.Home).toEqual(expect.arrayContaining([expect.objectContaining({ name: "Menu" })]));
      expect(parts.Board, "the Board's bar is Home's").toEqual(parts.Home);
      expect(parts.Orchestration, "Orchestration's bar is Home's").toEqual(parts.Home);
    });
  }

  test("on a phone the navigation holds Home, Board and Orchestration as evenly spaced icons with their names, and marks Home while Home shows", async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });

    // Act
    await open(page, board());
    await shows(page, "Home");

    // Assert
    const buttons = navigation(page).getByRole("button");
    await expect(buttons).toHaveCount(3);
    for (const [index, view] of VIEWS.entries()) await expect(buttons.nth(index)).toHaveAccessibleName(view);
    await expect(navigation(page), "icons, no words").toHaveText("");
    await expect(navigation(page).getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(navigation(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "false");
    await expect(navigation(page).getByRole("button", { name: "Orchestration", exact: true })).toHaveAttribute("aria-pressed", "false");
    const boxes = await Promise.all((await buttons.all()).map(async (button) => (await button.boundingBox())!));
    for (const box of boxes) {
      expect(box.height, "a 44 px target").toBeGreaterThanOrEqual(44);
      expect(Math.abs(box.width - boxes[0].width), "evenly spaced").toBeLessThanOrEqual(1);
    }
  });

  test("on a phone the CEO in the middle of the bar opens the goblins, the CEO first with the AFK switch beside it, and the bar holds no other AFK switch", async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });
    await open(page, board());
    await shows(page, "Home");
    const bar = page.locator(".topbar");
    const ceo = bar.getByRole("button", { name: "CEO, Working. The goblins", exact: true });
    await expect(ceo).toHaveAttribute("aria-expanded", "false");
    await expect(page.getByRole("switch", { name: "AFK mode", exact: true })).toHaveCount(0);

    // Act
    await ceo.tap();

    // Assert
    await expect(ceo).toHaveAttribute("aria-expanded", "true");
    const goblins = page.getByRole("group", { name: "The goblins", exact: true });
    await expect(goblins.getByRole("button")).toHaveText(["CEOWorking", "Zeke - Touch WranglerWorking", "Ivy - Window PainterWaiting on you"]);
    await expect(goblins.getByRole("switch", { name: "AFK mode", exact: true })).toBeVisible();
    await expect(page.getByRole("switch", { name: "AFK mode", exact: true })).toHaveCount(1);
    await expect(goblins.locator(".goblin-loop.builder-working")).toHaveCount(1);
    const shown = (await goblins.boundingBox())!;
    expect(shown.x, "inside the screen").toBeGreaterThanOrEqual(0);
    expect(shown.x + shown.width, "inside the screen").toBeLessThanOrEqual(375);
    await page.screenshot({ path: testInfo.outputPath("ceo-menu-375.png") });

    // Act: Escape closes it, back on the CEO.
    await page.keyboard.press("Escape");

    // Assert
    await expect(goblins).toHaveCount(0);
    await expect(ceo).toBeFocused();
  });

  test("on a phone a goblin picked from the CEO's drop-down opens its panel, and the CEO picked there brings Home back", async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });
    await open(page, board());
    await shows(page, "Home");
    const ceo = page.locator(".topbar").getByRole("button", { name: "CEO, Working. The goblins", exact: true });
    await ceo.tap();

    // Act
    await page.getByRole("group", { name: "The goblins", exact: true }).getByRole("button", { name: /^Zeke/ }).tap();

    // Assert
    await expect(page.locator("#panel-title")).toContainText("Zeke");

    // Act
    await page.getByRole("button", { name: "Back to Board", exact: true }).tap();
    await ceo.tap();
    await page.getByRole("group", { name: "The goblins", exact: true }).getByRole("button", { name: /^CEO/ }).tap();

    // Assert
    await shows(page, "Home");
    await expect(navigation(page).getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
  });

  test("on a phone the menu at the bar's start holds the views not showing and then Settings, which opens from it, and the bar holds no cog", async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });
    await open(page, board());
    await shows(page, "Home");
    const bar = page.locator(".topbar");
    await expect(bar.getByRole("button", { name: "Settings", exact: true })).toHaveCount(0);
    const menu = bar.getByRole("button", { name: "Menu", exact: true });
    const place = (await menu.boundingBox())!;
    expect(place.x, "at the bar's start").toBeLessThan(375 / 4);

    // Act
    await menu.tap();

    // Assert
    const items = page.getByRole("menu", { name: "Menu", exact: true });
    await expect(items.getByRole("menuitem")).toHaveText(["Board", "Orchestration", "Settings"]);
    const shown = (await items.boundingBox())!;
    expect(shown.x, "inside the screen").toBeGreaterThanOrEqual(0);
    for (const item of await items.getByRole("menuitem").all()) expect((await item.boundingBox())!.height, "a 44 px target").toBeGreaterThanOrEqual(44);
    await page.screenshot({ path: testInfo.outputPath("menu-375.png") });

    // Act
    await items.getByRole("menuitem", { name: "Settings", exact: true }).tap();

    // Assert
    const settings = page.getByRole("dialog", { name: "Settings" });
    await expect(settings).toBeVisible();

    // Act
    await page.keyboard.press("Escape");

    // Assert
    await expect(settings).toHaveCount(0);
    await expect(menu).toBeFocused();
  });

  test("on a phone the CEO's chat opened from the Board is Home's, not a full screen chat of the Board's own", async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });
    await open(page, board());
    await navigation(page).getByRole("button", { name: "Board", exact: true }).tap();
    await shows(page, "Board");

    // Act: the chat button on the Board's CEO card.
    await page.getByRole("button", { name: CEO_DOOR }).first().tap();

    // Assert
    await shows(page, "Home");
    await expect(navigation(page).getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator(".topbar")).toBeVisible();
  });

  for (const from of VIEWS) {
    for (const to of VIEWS.filter((view) => view !== from)) {
      test(`on a phone ${from} reaches ${to} in one tap and marks it`, async ({ page }) => {
        // Arrange
        await page.setViewportSize({ width: 375, height: 812 });
        await open(page, board());
        await shows(page, "Home");
        if (from !== "Home") await navigation(page).getByRole("button", { name: from, exact: true }).tap();
        await shows(page, from);

        // Act
        await navigation(page).getByRole("button", { name: to, exact: true }).tap();

        // Assert
        await shows(page, to);
        for (const view of VIEWS) await expect(navigation(page).getByRole("button", { name: view, exact: true })).toHaveAttribute("aria-pressed", String(view === to));
      });
    }
  }
});

test("on a 768 px tablet each view keeps the brand, the switch of all three views and the cog, with the CEO in the brand's little icon's place", async ({ page }, testInfo) => {
  // Arrange
  await page.setViewportSize({ width: 768, height: 1024 });
  await open(page, board());
  await shows(page, "Home");

  for (const view of VIEWS) {
    // Act
    await navigation(page).getByRole("button", { name: view, exact: true }).click();
    await shows(page, view);

    // Assert
    await expect(page.locator(".topbar").getByRole("group", { name: "Workspace view", exact: true }).getByRole("button")).toHaveText(["Home", "Board", "Orchestration"]);
    await expect(page.getByRole("link", { name: "Code Goblins home", exact: true })).toContainText("Code Goblins");
    await expect(page.locator(".topbar").getByRole("button", { name: "Settings", exact: true })).toBeVisible();
    // The CEO is centred on a phone only (the Overlord, 2026-12-04: "only
    // need it in the center in mobile"), and wider it takes the place of the
    // brand's little icon ("little icon wont be needed in header becasue we
    // have the 3d").
    await expect(page.locator(".topbar .brand img"), view + ": no little icon").toHaveCount(0);
    const [ceo, words] = await Promise.all([page.locator(".topbar").getByRole("button", { name: "CEO, Working. The goblins", exact: true }), page.locator(".topbar .brand h1")].map(async (part) => (await part.boundingBox())!));
    expect(ceo.x, view + ": the CEO at the bar's start").toBeLessThan(80);
    expect(ceo.x + ceo.width, view + ": before the brand's words").toBeLessThanOrEqual(words.x);
    await page.screenshot({ path: testInfo.outputPath(`${view.toLowerCase()}-768.png`) });
  }
});

// Between a tablet and a wide desktop the CEO, the brand, the views and the
// bar's end share one row, and none of them is drawn over another.
interface Box { x: number; y: number; width: number; height: number }
const overlaps = (one: Box, other: Box) => one.x < other.x + other.width && other.x < one.x + one.width && one.y < other.y + other.height && other.y < one.y + one.height;
for (const width of [801, 900, 1000, 1100, 1280]) {
  test(`at ${width} px the bar's start, the CEO and its end never overlap, and nothing scrolls sideways`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });

    // Act
    await open(page, board());
    await shows(page, "Home");

    // Assert
    const bar = page.locator(".topbar");
    const [views, ceo, cog] = await Promise.all([bar.getByRole("group", { name: "Workspace view", exact: true }), bar.getByRole("button", { name: "CEO, Working. The goblins", exact: true }), bar.getByRole("button", { name: "Settings", exact: true })].map(async (part) => (await part.boundingBox())!));
    expect(overlaps(views, ceo), "the views off the CEO").toBe(false);
    expect(overlaps(ceo, cog), "the CEO off the cog").toBe(false);
    expect(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)).toBe(false);
  });
}

// A bar whose sides hold the most they do, the example workspace's label at
// its start and the Board's layout button and a connection problem at its
// end, still fits the window: its end wraps before the page scrolls sideways.
for (const width of [641, 800, 1100, 1280]) {
  test(`at ${width} px the bar with the example workspace's label and a connection problem fits the window`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    await open(page, snapshot({ example: true, ceo_session: CEO.id, sessions: [CEO] }));
    await page.locator(".topbar").getByRole("group", { name: "Workspace view", exact: true }).getByRole("button", { name: "Board", exact: true }).click();
    await expect(page.locator(".task-board")).toBeVisible();

    // Act
    await page.evaluate(() => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: 42 })));

    // Assert
    await expect(page.locator(".topbar-controls > .notice")).toHaveText("Invalid stream");
    expect(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), "scrolls sideways").toBe(false);
    const bar = (await page.locator(".topbar").boundingBox())!;
    for (const part of await page.locator(".topbar :is(a, button, summary, .notice):visible").all()) {
      const box = (await part.boundingBox())!;
      expect(box.x + box.width, (await part.getAttribute("aria-label")) ?? (await part.textContent()) ?? "a part").toBeLessThanOrEqual(bar.x + bar.width);
    }
  });
}

test("on a 1440 px desktop the top bar is one row: the CEO and the brand at its start, the switch of all three views in its middle, and the cog and the Command Center at its end", async ({ page }, testInfo) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });

  // Act
  await open(page, board());
  await shows(page, "Home");

  // Assert
  const bar = page.locator(".topbar");
  await expect(bar.getByRole("link", { name: "Code Goblins home", exact: true })).toContainText("Code Goblins");
  await expect(bar.getByRole("group", { name: "Workspace view", exact: true }).getByRole("button")).toHaveText(["Home", "Board", "Orchestration"]);
  await expect(bar.getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
  await expect(bar.getByRole("button", { name: "Settings", exact: true })).toBeVisible();
  await expect(bar.locator(".command-center-menu summary")).toBeVisible();
  const [views, ceo, cog] = await Promise.all([bar.getByRole("group", { name: "Workspace view", exact: true }), bar.getByRole("button", { name: "CEO, Working. The goblins", exact: true }), bar.getByRole("button", { name: "Settings", exact: true })].map(async (part) => (await part.boundingBox())!));
  expect(ceo.x, "the CEO at its start").toBeLessThan(80);
  expect(Math.abs(views.x + views.width / 2 - 720), "the views in the middle").toBeLessThanOrEqual(1);
  expect(cog.x, "the cog at its end").toBeGreaterThan(views.x + views.width);
  expect(Math.round((await bar.boundingBox())!.height), "one row").toBe(76);
  await expect(page.locator(".phone-nav")).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath("home-1440.png") });
});

test("the CEO's drop-down closes when the keyboard leaves it, as a press outside closes it", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board());
  await shows(page, "Home");
  const ceo = page.locator(".topbar").getByRole("button", { name: "CEO, Working. The goblins", exact: true });
  await ceo.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("group", { name: "The goblins", exact: true })).toBeVisible();
  await page.getByRole("group", { name: "The goblins", exact: true }).getByRole("button").last().focus();

  // Act: past its last goblin to the brand, which follows the CEO in a wide
  // bar, since the CEO is the bar's first part.
  await page.keyboard.press("Tab");

  // Assert
  await expect(page.getByRole("group", { name: "The goblins", exact: true })).toHaveCount(0);
  await expect(ceo).toHaveAttribute("aria-expanded", "false");
  await expect(page.getByRole("link", { name: "Code Goblins home", exact: true })).toBeFocused();
});
