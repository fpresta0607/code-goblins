import { CEO_DOOR, expect, test, type Page } from "./site";
import { at, GOBLIN, OTHER, open, snapshot } from "./session-board";

// One top bar on a phone for Home, Board and Orchestration (#3391, the
// Overlord, 2026-12-03: "the board and orchestration toggle doesn't include it
// ... unify banner nav and banner on mobile"): the same parts in the same
// places on all three views, and a menu at its start that holds the views
// not showing, with no navigation at the foot of the screen (the Overlord,
// 2026-12-04). A tablet and a desktop keep the bar's switch of the views. The supervisor is played by tests/session-board.ts.
test.use({ opensOnBoard: false });

const CEO = { id: "ceo-1", native_id: "n-ceo", harness: "claude", role: "ceo", task_id: "", generation: "ceo-g1", phase: "working" };
const WAITS = { id: "waiting-cg-other-1", identity: "i".repeat(64), task: OTHER.id, title: "Waiting on you: pick the settings layout", state: "open", created_at: at, updated_at: at };
const board = () => snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [GOBLIN, { ...OTHER, phase: "waiting", waiting_on: "overlord" }], reviews: [WAITS] });

const VIEWS = ["Home", "Board", "Orchestration"] as const;
type View = typeof VIEWS[number];
const navigation = (page: Page) => page.getByRole("group", { name: "Workspace view", exact: true });

// choose picks a view from the menu at a phone's bar's start.
async function choose(page: Page, view: View) {
  await page.locator(".topbar").getByRole("button", { name: "Menu", exact: true }).click();
  await page.getByRole("menu", { name: "Menu", exact: true }).getByRole("menuitem", { name: view, exact: true }).click();
}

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

  test("the phone menu marks the current view", async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    await open(page, board());
    for (const view of VIEWS) {
      if (view !== "Home") await choose(page, view);
      await page.locator(".topbar").getByRole("button", { name: "Menu", exact: true }).click();
      await expect(page.getByRole("menu", { name: "Menu" }).getByRole("menuitem", { name: view, exact: true })).toHaveAttribute("aria-current", "page");
      await page.keyboard.press("Escape");
    }
  });

  test("the phone menu keeps Settings reachable with a full roster", async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 });
    const tasks = Array.from({ length: 40 }, (_, index) => ({ ...GOBLIN, id: `crew-${index}`, goblin_name: `Goblin ${index}`, generation: `crew-${index}` }));
    await open(page, snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks }));
    await page.locator(".topbar").getByRole("button", { name: "Menu", exact: true }).click();
    const menu = page.getByRole("menu", { name: "Menu" });
    const menuBox = (await menu.boundingBox())!;
    expect(menuBox.y + menuBox.height).toBeLessThanOrEqual(812);
    await menu.getByRole("menuitem", { name: "Settings", exact: true }).click();
    await expect(page.getByRole("dialog", { name: "Settings" })).toBeVisible();
  });

  for (const width of [375, 320]) {
    test(`on a ${width} px phone the top bar keeps the same parts in the same places on Home, Board and Orchestration, no taller than 56 px`, async ({ page }, testInfo) => {
      // Arrange
      await page.setViewportSize({ width, height: 812 });
      await open(page, board());
      await shows(page, "Home");
      const parts: Record<string, unknown> = {};

      // Act: each view in turn, from the bar's menu.
      for (const view of VIEWS) {
        if (view !== "Home") await choose(page, view);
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

  // The Overlord, 2026-12-04: "dont need bottom nav on codeg oblins mobile",
  // since the bar's menu reaches every view.
  test("on a phone no navigation sits at the foot of the screen on Home, the Board or Orchestration, and nothing keeps room for one", async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });
    await open(page, board());
    await shows(page, "Home");

    for (const view of VIEWS) {
      // Act
      if (view !== "Home") await choose(page, view);
      await shows(page, view);

      // Assert
      await expect(page.locator(".phone-nav"), view).toHaveCount(0);
      await expect(page.getByRole("group", { name: "Workspace view", exact: true }), view).toHaveCount(0);
      const [foot, scrollPadding] = await page.evaluate(() => [getComputedStyle(document.querySelector(".app-shell")!).paddingBottom, getComputedStyle(document.documentElement).scrollPaddingBottom]);
      expect(parseFloat(foot), view + ": the shell's foot keeps its 6 px edge alone").toBeLessThanOrEqual(6);
      expect(scrollPadding, view + ": no room kept for it when a control scrolls into view").toBe("auto");
      await page.screenshot({ path: testInfo.outputPath(`no-nav-${view.toLowerCase()}-375.png`) });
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
    await expect(goblins.locator(".goblin-avatar"), "the 2D goblins, the CEO's and each goblin's").toHaveCount(3);
    await expect(goblins.locator(".goblin-loop")).toHaveCount(0);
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
  });

  test("on a phone the menu holds the views, Home tiles and Settings, and the bar holds no cog", async ({ page }, testInfo) => {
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
    await expect(items.getByRole("menuitem")).toHaveText(["Home", "Board", "Orchestration", "Tasks", "Terminal", "Diagnostics", "Zeke's browser", "Ivy's browser", "Settings"]);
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

    // Act
    await choose(page, "Board");
    await shows(page, "Board");
    await menu.tap();

    // Assert: Home's tiles are Home's alone.
    await expect(items.getByRole("menuitem")).toHaveText(["Home", "Board", "Orchestration", "Settings"]);
  });

  test("on a phone the CEO's chat opened from the Board is Home's, not a full screen chat of the Board's own", async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });
    await open(page, board());
    await shows(page, "Home");
    await choose(page, "Board");
    await shows(page, "Board");

    // Act: the chat button on the Board's CEO card.
    await page.getByRole("button", { name: CEO_DOOR }).first().tap();

    // Assert
    await shows(page, "Home");
    await expect(page.locator(".topbar")).toBeVisible();
  });

  for (const from of VIEWS) {
    for (const to of VIEWS.filter((view) => view !== from)) {
      test(`on a phone ${from} reaches ${to} from the bar's menu, which then offers the others`, async ({ page }) => {
        // Arrange
        await page.setViewportSize({ width: 375, height: 812 });
        await open(page, board());
        await shows(page, "Home");
        if (from !== "Home") await choose(page, from);
        await shows(page, from);

        // Act
        await choose(page, to);

        // Assert
        await shows(page, to);
        await page.locator(".topbar").getByRole("button", { name: "Menu", exact: true }).click();
        await expect(page.getByRole("menu", { name: "Menu", exact: true }).getByRole("menuitem")).toHaveText([...VIEWS, ...(to === "Home" ? ["Tasks", "Terminal", "Diagnostics", "Zeke's browser", "Ivy's browser"] : []), "Settings"]);
      });
    }
  }
});

// Wider than a phone the CEO is not in the header: it stands there on a
// phone only, and wider it is in Home's chat (the Overlord, 2026-12-04: "on
// desktop and tablet width we dont need ceo in the header it was only on caht
// and mobile views"), so the brand keeps its own icon.
for (const width of [768, 1440]) {
  test(`at ${width} px no CEO stands in the header on Home, the Board or Orchestration, and the brand shows its own icon`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    await open(page, board());
    await shows(page, "Home");

    for (const view of VIEWS) {
      // Act
      await navigation(page).getByRole("button", { name: view, exact: true }).click();
      await shows(page, view);

      // Assert
      const bar = page.locator(".topbar");
      await expect(bar.locator(".ceo-menu"), view).toHaveCount(0);
      await expect(bar.getByRole("button", { name: /^CEO, /u }), view).toHaveCount(0);
      await expect(bar.getByRole("link", { name: "Code Goblins home", exact: true }).locator("img"), view).toBeVisible();
    }
  });
}

test("on a 768 px tablet each view keeps the brand, the switch of all three views and the cog", async ({ page }, testInfo) => {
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
    await page.screenshot({ path: testInfo.outputPath(`${view.toLowerCase()}-768.png`) });
  }
});

// Between a tablet and a wide desktop the brand, the views and the bar's
// end share one row without overlapping.
interface Box { x: number; y: number; width: number; height: number }
const overlaps = (one: Box, other: Box) => one.x < other.x + other.width && other.x < one.x + one.width && one.y < other.y + other.height && other.y < one.y + one.height;
for (const width of [801, 900, 1000, 1100, 1280]) {
  test(`at ${width} px the brand, the views and the bar's end never overlap, and nothing scrolls sideways`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });

    // Act
    await open(page, board());
    await shows(page, "Home");

    // Assert
    const bar = page.locator(".topbar");
    const [brand, views, cog] = await Promise.all([bar.getByRole("link", { name: "Code Goblins home", exact: true }), bar.getByRole("group", { name: "Workspace view", exact: true }), bar.getByRole("button", { name: "Settings", exact: true })].map(async (part) => (await part.boundingBox())!));
    expect(overlaps(brand, views), "the brand off the views").toBe(false);
    expect(overlaps(views, cog), "the views off the cog").toBe(false);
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

test("on a 1440 px desktop the top bar is one row: the brand at its start, the switch of all three views in its middle, and the cog and the Command Center at its end", async ({ page }, testInfo) => {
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
  const [brand, views, cog] = await Promise.all([bar.getByRole("link", { name: "Code Goblins home", exact: true }), bar.getByRole("group", { name: "Workspace view", exact: true }), bar.getByRole("button", { name: "Settings", exact: true })].map(async (part) => (await part.boundingBox())!));
  expect(Math.abs(views.x + views.width / 2 - 720), "the views in the middle").toBeLessThanOrEqual(1);
  expect(brand.x + brand.width, "the brand at its start").toBeLessThan(views.x);
  expect(cog.x, "the cog at its end").toBeGreaterThan(views.x + views.width);
  expect(Math.abs(brand.y + brand.height / 2 - (cog.y + cog.height / 2)), "one row").toBeLessThanOrEqual(2);
  await expect(page.locator(".phone-nav")).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath("home-1440.png") });
});

// The CEO is in the bar on a phone only (above).
test("the CEO's drop-down closes when the keyboard leaves it, as a press outside closes it", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, board());
  await shows(page, "Home");
  const ceo = page.locator(".topbar").getByRole("button", { name: "CEO, Working. The goblins", exact: true });
  await ceo.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("group", { name: "The goblins", exact: true })).toBeVisible();

  // Act
  await page.keyboard.press("Shift+Tab");

  // Assert
  await expect(page.getByRole("group", { name: "The goblins", exact: true })).toHaveCount(0);
  await expect(ceo).toHaveAttribute("aria-expanded", "false");
});
