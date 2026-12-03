import { CEO_DOOR, expect, holdStream, openTaskList, taskList, test, type Locator, type Page } from "./site";

// The Overlord, 2026-12-02 about 22:59Z: "loading orchestration loading text
// whenn navgiating to rhcestatriton is ugly have it centered in space and
// amtch connecting messages keeping loads uniform across teh app" (#3219).
// Every loading state is one spinner and one line of text, the look of the
// line that says the messages are connecting; one that stands in for a whole
// view sits centered in that view's space, and one beside what is already
// there keeps its place.
const SNAPSHOT = {
  healthy: true, instance: "fixture", revision: 1, attention: [], ceo_runs: true, ceo_harness: "claude", ceo_terminal: "ceo-1", afk: { state: "off" }, history_count: 3,
  tasks: [{ id: "nw-invoice-export", title: "Export invoices as CSV", project: "northwind-api", goblin_name: "Kip", goblin_title: "Ledger Scout", phase: "working", verified: false, generation: "nw-invoice-export-1", harness: "claude", model: "claude-opus-5-5", effort: "xhigh", backend: "native" }],
  sessions: [{ id: "ceo-1", role: "ceo", harness: "claude", host_id: "ceo-1", phase: "working" }],
};

const WIDTHS = [{ width: 1440, height: 900 }, { width: 390, height: 844 }] as const;

// Opens the board on a supervisor whose every read is held, so each loading
// state stays on screen for as long as the test looks at it.
async function open(page: Page, viewport: { width: number; height: number }) {
  await page.setViewportSize(viewport);
  await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
  await holdStream(page, SNAPSHOT);
  await page.route("**/api/**", () => new Promise<void>(() => {}));
  await page.goto("/");
}

// The loader's look: one spinner and its words, with no trailing ellipsis.
async function expectLoader(loader: Locator, words: string) {
  await expect(loader).toHaveText(words);
  await expect(loader).toHaveClass(/\bloading-line\b/);
  await expect(loader.locator(".loading-spinner")).toHaveCount(1);
  await expect(loader.locator(".loading-spinner")).toHaveAttribute("aria-hidden", "true");
}

// Whether the loader's spinner and words, together, have their centre within
// two pixels of the space's.
async function expectCentered(loader: Locator, space: Locator) {
  const a = await loader.evaluate((line) => {
    const range = document.createRange();
    range.selectNodeContents(line);
    const box = range.getBoundingClientRect();
    return { x: box.x, y: box.y, width: box.width, height: box.height };
  });
  const b = (await space.boundingBox())!;
  expect(Math.abs(a.x + a.width / 2 - (b.x + b.width / 2))).toBeLessThanOrEqual(2);
  expect(Math.abs(a.y + a.height / 2 - (b.y + b.height / 2))).toBeLessThanOrEqual(2);
}

for (const viewport of WIDTHS) {
  test(`at ${viewport.width} px Orchestration's cold load shows the spinner and its words centered in the view's space`, async ({ page }, testInfo) => {
    // Arrange: its code never arrives.
    await page.route(/\/assets\/(Orchestration|Lineage)-[^/]*\.js$/, () => new Promise<void>(() => {}));
    await open(page, viewport);

    // Act
    await page.getByRole("button", { name: "Orchestration", exact: true }).click();

    // Assert
    const loader = page.getByRole("status").filter({ hasText: "Loading Orchestration" });
    await expect(loader).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`orchestration-${viewport.width}.png`) });
    await expectLoader(loader, "Loading Orchestration");
    await expectCentered(loader, page.locator(".canvas-region"));
  });

  test(`at ${viewport.width} px History's loader keeps its place above the history in the shared look`, async ({ page }, testInfo) => {
    // Arrange
    await open(page, viewport);
    await page.getByRole("button", { name: "Board", exact: true }).click();

    // Act
    await page.locator(".command-center-menu > summary").click();
    await page.locator(".command-center-menu .disclosure > summary").filter({ hasText: "History" }).click();

    // Assert
    const loader = page.locator(".command-center-menu").getByRole("status").filter({ hasText: "Loading History" });
    await expect(loader).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`history-${viewport.width}.png`) });
    await expectLoader(loader, "Loading History");
    await expect(loader).not.toHaveClass(/\bcentered\b/);
  });

  test(`at ${viewport.width} px a task's Activity panel shows the shared loader centered in its place`, async ({ page }, testInfo) => {
    // Arrange
    await open(page, viewport);
    await page.getByRole("button", { name: "Board", exact: true }).click();
    await page.locator(".task-card").filter({ hasText: "Kip" }).first().click();
    await openTaskList(page);
    const list = taskList(page);

    // Act
    await list.locator(".panel-content > details.disclosure > summary").filter({ hasText: "Activity" }).click();

    // Assert
    const loader = list.getByRole("status").filter({ hasText: "Loading activity" });
    await expect(loader).toBeVisible();
    await loader.scrollIntoViewIfNeeded();
    await page.screenshot({ path: testInfo.outputPath(`activity-${viewport.width}.png`) });
    await expectLoader(loader, "Loading activity");
    await expect(loader).toHaveClass(/\bcentered\b/);
  });

  test(`at ${viewport.width} px the CEO's connecting messages line keeps its place over the conversation in the shared look`, async ({ page }, testInfo) => {
    // Arrange: the messages stream never sends its first page.
    await open(page, viewport);

    // Act
    await page.getByRole("button", { name: CEO_DOOR }).first().click();

    // Assert
    const loader = page.locator(".messages-view:not([hidden])").getByRole("status").filter({ hasText: "Connecting to the messages" });
    await expect(loader).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`messages-${viewport.width}.png`) });
    await expectLoader(loader, "Connecting to the messages");
    await expect(loader).not.toHaveClass(/\bcentered\b/);
  });
}

test("with reduced motion the spinner turns at its slower speed", async ({ page }) => {
  // Arrange
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.route(/\/assets\/(Orchestration|Lineage)-[^/]*\.js$/, () => new Promise<void>(() => {}));
  await open(page, WIDTHS[0]);

  // Act
  await page.getByRole("button", { name: "Orchestration", exact: true }).click();

  // Assert
  const spinner = page.getByRole("status").filter({ hasText: "Loading Orchestration" }).locator(".loading-spinner");
  await expect(spinner).toHaveCSS("animation-duration", "2.4s");
});
