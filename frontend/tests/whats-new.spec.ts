import { expect, openSettings, test, type Page } from "./site";
import { open, snapshot } from "./session-board";
import { RELEASES } from "../src/whats-new-releases";

// The Overlord, 2026-12-04 (#3456): "on update complete have a whats new
// modal code goblins theme big icons and pcitures and rotesxt examples fore
// ach new major feature/release". After an update the board opens a What's
// New window once, in the Code Goblins look, one card per major feature of
// each release the browser has not seen: its big icon, a picture of it and a
// short example of what you type or click and what happens. It opens again
// from the board's menu, and from the update card's What's new link, which
// keeps the release's GitHub page one click away. The pictures each test
// keeps are the pull request's before and after.
test.use({ opensOnBoard: false });

const NEWEST = RELEASES[0];
const FEATURES = NEWEST.features;
const KEY = "ceo-whats-new";

const whatsNew = (page: Page) => page.getByRole("dialog", { name: /^What's new/ });
const slide = (page: Page) => whatsNew(page).getByRole("group", { name: /^\d+ of \d+: / });
// The board drew its snapshot: the CEO stands in the top bar.
const drawn = (page: Page) => expect(page.locator(".topbar").getByRole("button", { name: /^CEO, / })).toBeVisible();
const recorded = (page: Page) => page.evaluate((key) => localStorage.getItem(key), KEY);

// kept is the version the browser recorded before the board loaded, once per
// tab, so a reload finds what the board itself recorded.
async function kept(page: Page, version: string) {
  await page.addInitScript(({ key, value }) => {
    if (sessionStorage.getItem("whats-new-seeded")) return;
    localStorage.setItem(key, value);
    sessionStorage.setItem("whats-new-seeded", "yes");
  }, { key: KEY, value: version });
}

test("it opens by itself once after the board's version changes, and never again for that version", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await kept(page, "v0.0.1");

  // Act
  await open(page, snapshot({ version: NEWEST.version }));

  // Assert
  await expect(whatsNew(page)).toBeVisible();
  await expect(whatsNew(page).getByRole("heading", { name: "What's new in " + NEWEST.version })).toBeVisible();
  await expect(slide(page)).toHaveAccessibleName(`1 of ${FEATURES.length}: ${FEATURES[0].title}`);
  expect(await recorded(page)).toBe(NEWEST.version);

  // Act
  await whatsNew(page).getByRole("button", { name: "Close What's new" }).click();
  await expect(whatsNew(page)).toHaveCount(0);
  await page.reload();

  // Assert
  await drawn(page);
  await expect(whatsNew(page)).toHaveCount(0);
});

for (const width of [375, 768, 1440]) {
  test(`a browser that never recorded a version sees the newest release once, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: width === 768 ? 1024 : width === 375 ? 812 : 900 });

    // Act
    await open(page, snapshot({ version: NEWEST.version }));

    // Assert: the newest release alone, with no releases to pick between.
    await expect(whatsNew(page)).toBeVisible();
    await expect(whatsNew(page).getByRole("heading", { name: "What's new in " + NEWEST.version })).toBeVisible();
    await expect(whatsNew(page).getByRole("group", { name: "Releases" })).toHaveCount(0);
    await expect(slide(page).getByRole("img", { name: FEATURES[0].alt })).toBeVisible();
    await expect(slide(page).getByRole("heading", { name: FEATURES[0].title })).toBeVisible();
    await expect(slide(page)).toContainText(FEATURES[0].example.action);
    await expect(slide(page)).toContainText(FEATURES[0].example.result);
    await expect(whatsNew(page)).toBeInViewport({ ratio: 1 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), "nothing scrolls sideways").toBe(true);
    await page.evaluate(() => Promise.all([document.fonts.ready, ...[...document.images].map((image) => image.decode().catch(() => undefined))]));
    await page.screenshot({ path: testInfo.outputPath(`whats-new-${width}.png`) });

    // Act
    await page.keyboard.press("Escape");
    await expect(whatsNew(page)).toHaveCount(0);
    await page.reload();

    // Assert
    await drawn(page);
    await expect(whatsNew(page)).toHaveCount(0);
  });
}

test("a board built from a clone opens nothing by itself, and Settings shows every release", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });

  // Act
  await open(page, snapshot({ version: "dev" }));

  // Assert
  await drawn(page);
  await expect(whatsNew(page)).toHaveCount(0);
  expect(await recorded(page)).toBeNull();

  // Act
  await (await openSettings(page)).getByRole("button", { name: "What's new", exact: true }).click();

  // Assert
  await expect(whatsNew(page).getByRole("heading", { name: "What's new in " + NEWEST.version })).toBeVisible();
  await expect(slide(page)).toHaveAccessibleName(`1 of ${RELEASES.flatMap((release) => release.features).length}: ${FEATURES[0].title}`);
});

for (const width of [768, 1440]) {
  test(`Settings' What's new opens it at any time, and closing it hands the keyboard back, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    await kept(page, NEWEST.version);
    await open(page, snapshot({ version: NEWEST.version }));
    await drawn(page);
    await expect(whatsNew(page)).toHaveCount(0);
    const settings = await openSettings(page);
    await page.screenshot({ path: testInfo.outputPath(`settings-${width}.png`) });
    const entry = settings.getByRole("button", { name: "What's new", exact: true });

    // Act
    await entry.click();

    // Assert
    await expect(whatsNew(page)).toBeVisible();
    await expect(slide(page)).toHaveAccessibleName(`1 of ${FEATURES.length}: ${FEATURES[0].title}`);
    await page.screenshot({ path: testInfo.outputPath(`settings-whats-new-${width}.png`) });

    // Act
    await whatsNew(page).getByRole("button", { name: "Close What's new" }).click();

    // Assert
    await expect(whatsNew(page)).toHaveCount(0);
    await expect(entry).toBeFocused();
  });
}

test.describe("on a phone", () => {
  test.use({ isMobile: true, hasTouch: true });

  test("the menu's What's new opens it at any time, and Escape hands the keyboard back to the menu", async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width: 375, height: 812 });
    await kept(page, NEWEST.version);
    await open(page, snapshot({ version: NEWEST.version }));
    const menu = page.locator(".topbar").getByRole("button", { name: "Menu", exact: true });
    await menu.click();
    await page.screenshot({ path: testInfo.outputPath("menu-375.png") });

    // Act
    await page.getByRole("menuitem", { name: "What's new", exact: true }).click();

    // Assert
    await expect(whatsNew(page)).toBeVisible();

    // Act
    await page.keyboard.press("Escape");

    // Assert
    await expect(whatsNew(page)).toHaveCount(0);
    await expect(menu).toBeFocused();
  });
});

test("it is a labelled dialog that holds the keyboard, moves between cards with the arrow keys, and gives every picture words", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, snapshot({ version: NEWEST.version }));
  await expect(whatsNew(page)).toBeVisible();

  // Act
  await page.keyboard.press("ArrowRight");

  // Assert
  await expect(slide(page)).toHaveAccessibleName(`2 of ${FEATURES.length}: ${FEATURES[1].title}`);

  // Act
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("ArrowLeft");

  // Assert: the first card is the first, and the last one ends on Done.
  await expect(slide(page)).toHaveAccessibleName(`1 of ${FEATURES.length}: ${FEATURES[0].title}`);
  for (let step = 1; step < FEATURES.length; step++) await whatsNew(page).getByRole("button", { name: "Next", exact: true }).click();
  await expect(slide(page)).toHaveAccessibleName(`${FEATURES.length} of ${FEATURES.length}: ${FEATURES.at(-1)!.title}`);
  await expect(whatsNew(page).getByRole("button", { name: "Done", exact: true })).toBeVisible();
  await expect(whatsNew(page).getByRole("link", { name: /on GitHub/ })).toHaveAttribute("href", "https://github.com/fpresta0607/code-goblins/releases/tag/" + NEWEST.version);
  const pictures = await whatsNew(page).locator("img").evaluateAll((images) => images.map((image) => (image as HTMLImageElement).alt));
  expect(pictures.length).toBeGreaterThan(0);
  expect(pictures.every((alt) => alt.trim().length > 0), "every picture has alt text").toBe(true);
  for (let press = 0; press < 12; press++) {
    await page.keyboard.press("Tab");
    expect(await whatsNew(page).evaluate((dialog) => dialog.contains(document.activeElement)), "the keyboard stays in the window").toBe(true);
  }

  // Act
  await whatsNew(page).getByRole("button", { name: "Done", exact: true }).click();

  // Assert
  await expect(whatsNew(page)).toHaveCount(0);
});

for (const reducedMotion of ["no-preference", "reduce"] as const) {
  test(`a card ${reducedMotion === "reduce" ? "appears without sliding when motion is reduced" : "slides in"}`, async ({ page }) => {
    // Arrange
    await page.emulateMedia({ reducedMotion });
    await page.setViewportSize({ width: 1440, height: 900 });
    await open(page, snapshot({ version: NEWEST.version }));
    await expect(whatsNew(page)).toBeVisible();

    // Act
    await page.keyboard.press("ArrowRight");

    // Assert
    const motion = await slide(page).evaluate((card) => getComputedStyle(card).animationName);
    if (reducedMotion === "reduce") expect(motion).toBe("none");
    else expect(motion).not.toBe("none");
  });
}

test("a browser that skipped versions sees every release it missed, newest first", async ({ page }) => {
  // Arrange: a board on v9.1.2 whose browser last showed v9.1.0.
  await page.setViewportSize({ width: 1440, height: 900 });

  // Act
  await page.goto("/tests/fixtures/whats-new.html");

  // Assert
  const releases = whatsNew(page).getByRole("group", { name: "Releases" });
  await expect(releases.getByRole("button")).toHaveText(["v9.1.2", "v9.1.1"]);
  await expect(releases.getByRole("button", { name: "v9.1.2" })).toHaveAttribute("aria-pressed", "true");
  await expect(whatsNew(page)).toContainText("2 releases since you last looked");
  await expect(slide(page)).toHaveAccessibleName("1 of 3: Newest first");

  // Act
  await whatsNew(page).getByRole("button", { name: "Next", exact: true }).click();
  await whatsNew(page).getByRole("button", { name: "Next", exact: true }).click();

  // Assert: past the newest release's cards, the one before it.
  await expect(slide(page)).toHaveAccessibleName("3 of 3: The release before");
  await expect(whatsNew(page).getByRole("heading", { name: "What's new in v9.1.1" })).toBeVisible();
  await expect(releases.getByRole("button", { name: "v9.1.1" })).toHaveAttribute("aria-pressed", "true");

  // Act
  await releases.getByRole("button", { name: "v9.1.2" }).click();

  // Assert
  await expect(slide(page)).toHaveAccessibleName("1 of 3: Newest first");
});

for (const width of [375, 768, 1440]) {
  test(`the update card's What's new opens the window on the release it offers, its GitHub page one click away, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/tests/fixtures/update-item.html");
    await page.getByLabel("Command Center, 1 waiting on you").click();
    await page.locator(".inbox-list li").first().getByRole("button").click();
    const card = page.locator(".update-card");
    await expect(card).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`update-card-${width}.png`) });
    const link = card.getByRole("link", { name: "What's new" });
    await expect(link).toHaveAttribute("href", "https://github.com/fpresta0607/code-goblins/releases/tag/v0.5.0");

    // Act
    await link.click();

    // Assert
    await expect(whatsNew(page)).toBeVisible();
    await expect(whatsNew(page).getByRole("heading", { name: "What's new in v0.5.0" })).toBeVisible();
    await expect(slide(page).getByRole("heading", { name: "v0.5.0 is ready to install" })).toBeVisible();
    await expect(slide(page)).toContainText("AFK mode holds questions for you");
    await expect(whatsNew(page).getByRole("link", { name: /on GitHub/ })).toHaveAttribute("href", "https://github.com/fpresta0607/code-goblins/releases/tag/v0.5.0");
    expect(page.url()).toContain("/tests/fixtures/update-item.html");
    await page.screenshot({ path: testInfo.outputPath(`update-whats-new-${width}.png`) });

    // Act
    await page.keyboard.press("Escape");

    // Assert
    await expect(whatsNew(page)).toHaveCount(0);
    await expect(link).toBeFocused();
  });
}
