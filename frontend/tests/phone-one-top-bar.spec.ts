import { expect, test, type Page } from "./site";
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

// The bar's parts, each by its name and where it is drawn, rounded to the
// pixel: what the bar's own row holds, and what its controls' group holds.
const barParts = (page: Page) => page.locator(".topbar").evaluate((bar) => [...bar.children, ...bar.querySelector(".topbar-controls")?.children ?? []]
  .filter((part) => !part.classList.contains("topbar-controls") && part.getClientRects().length)
  .map((part) => {
    const box = part.getBoundingClientRect();
    return { name: part.getAttribute("aria-label") || (part.textContent ?? "").trim() || part.className, x: Math.round(box.x), y: Math.round(box.y), width: Math.round(box.width), height: Math.round(box.height) };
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
      expect(parts.Home).toEqual(expect.arrayContaining([expect.objectContaining({ name: "Settings" })]));
      expect(parts.Board, "the Board's bar is Home's").toEqual(parts.Home);
      expect(parts.Orchestration, "Orchestration's bar is Home's").toEqual(parts.Home);
    });
  }

  test("on a phone the navigation holds Home, Board and Orchestration and marks Home while Home shows", async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });

    // Act
    await open(page, board());
    await shows(page, "Home");

    // Assert
    const buttons = navigation(page).getByRole("button");
    await expect(buttons).toHaveText(["Home", "Board", "Orchestration"]);
    await expect(navigation(page).getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(navigation(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "false");
    await expect(navigation(page).getByRole("button", { name: "Orchestration", exact: true })).toHaveAttribute("aria-pressed", "false");
    for (const button of await buttons.all()) {
      const box = (await button.boundingBox())!;
      expect(box.height, "a 44 px target").toBeGreaterThanOrEqual(44);
    }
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

test("on a 768 px tablet each view keeps the bar it has today, its switch holding all three views", async ({ page }, testInfo) => {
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
    await page.screenshot({ path: testInfo.outputPath(`${view.toLowerCase()}-768.png`) });
  }
});

test("on a 1440 px desktop the top bar is today's: the brand, the view switch of all three views in it, the cog and the Command Center, on one row", async ({ page }, testInfo) => {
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
  expect((await bar.boundingBox())!.height).toBe(76);
  await expect(page.locator(".phone-nav")).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath("home-1440.png") });
});
