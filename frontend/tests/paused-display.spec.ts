import { expect, test, type Locator, type Page } from "./site";
import { at, box, card, GOBLIN, NAME, open, PAGE, pickStyle, reportSession, snapshot } from "./session-board";

// The Overlord, 2026-12-03 about 02:44Z: "paused goblins shoudl not have the
// animaiton ditehr  if paused...also wont let me change to temrinal either"
// (#3235). A goblin paused mid-turn never wrote its turn's end, so the fleet's
// stream still says the turn runs. Nowhere on the board does a goblin that is
// not running look at work: its card, its panel's header row and its chat are
// still and say why it paused, and Orchestration draws no card for it. Its Terminal is one choice
// away, as a live goblin's is, and says there is no screen to show and how it
// starts again, with its message box still under it.

// A goblin paused for each reason a goblin stops running without ending: his
// Pause, and the supervisor's while memory is short.
const PAUSES = [
  ["by the Overlord", "overlord", "Paused until you resume it"],
  ["for memory", "memory", "Paused until memory frees"],
] as const;
const paused = (reason: string) => ({
  phase: "paused", at, reason: "Paused", activity: "lifecycle-paused: " + reason,
  lifecycle: { phase: "paused", action: "pause", at, kept: [], stopped: [], problems: [], handoff_saved: true, validation_kept: false, pause: { reason, until: "", at } },
});

// still is what a place shows of work: whether a working indicator or the
// canvas's working glow is in it, and how many animations run in it.
const still = (place: Locator) => place.evaluate((element) => ({
  hasIndicator: !!element.querySelector(".working-indicator, .reply-working"),
  glows: element.matches(".is-working"),
  animations: element.getAnimations({ subtree: true }).length,
}));
const STILL = { hasIndicator: false, glows: false, animations: 0 };
const chat = (page: Page) => page.getByRole("region", { name: "Messages", exact: true });
// Orchestration draws a canvas in a window and a list on a phone.
const canvasCard = (page: Page) => page.locator(".flow-node, .workflow-node").filter({ hasText: GOBLIN.goblin_name });

// settled waits two frames, so a report the board just took is drawn.
const settled = (page: Page) => page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));

for (const [size, viewport] of [["the Overlord's window", { width: 1707, height: 960 }], ["a phone", { width: 390, height: 844 }]] as const) {
  test.describe(`at ${size}`, () => {
    test.use({ viewport });

    for (const [why, reason, status] of PAUSES) {
      test(`a goblin paused ${why} looks paused everywhere though its stream says its turn runs`, async ({ page }) => {
        // Arrange
        await open(page, snapshot({}, paused(reason)));
        await reportSession(page, { state: "running" });

        // Act: Orchestration, then its card and its panel's chat.
        await page.getByRole("group", { name: "Workspace view" }).getByRole("button", { name: "Orchestration", exact: true }).click();
        await expect(page.getByRole("main", { name: "Orchestration", exact: true })).toBeVisible();
        const onCanvas = await canvasCard(page).count();
        await page.getByRole("group", { name: "Workspace view" }).getByRole("button", { name: "Board", exact: true }).click();
        await expect(card(page, NAME)).toContainText(status);
        const onCard = await still(card(page, NAME));
        await card(page, NAME).click();
        await expect(chat(page)).toContainText("On it.");
        await settled(page);

        // Assert
        await expect(page.locator(".context-pane .panel-status")).toHaveText(status);
        // A paused goblin waits in the board's Tasks, so Orchestration draws
        // no card for it (workflowNodes).
        expect(onCanvas, "canvas cards").toBe(0);
        expect(onCard, "card").toEqual(STILL);
        expect(await still(page.locator(".context-pane .panel-status")), "panel's header row").toEqual(STILL);
        expect(await still(chat(page)), "chat").toEqual(STILL);
      });

      test(`a goblin paused ${why} opens its Terminal, which says why there is no screen and how it starts again`, async ({ page }) => {
        // Arrange
        const relay = await open(page, snapshot({}, paused(reason)));
        await card(page, NAME).click();
        await expect(chat(page)).toContainText("On it.");

        // Act
        await pickStyle(page, "Terminal");

        // Assert: the still paused terminal, the reason it paused and the one
        // plain line, the box that queues his messages under it, and no
        // connection to a terminal that is gone.
        const terminal = page.getByRole("region", { name: "Session paused", exact: true });
        await expect(terminal).toBeVisible();
        await expect(chat(page)).toBeHidden();
        await expect(terminal.getByText(status, { exact: true })).toBeVisible();
        await expect(terminal.getByText("Its terminal closed when it paused, so there is no screen to show. Resume starts it again.", { exact: true })).toBeVisible();
        await expect(box(page)).toBeVisible();
        expect(await still(terminal)).toEqual(STILL);
        expect(relay.addresses.filter((address) => new URL(address).searchParams.get("task") === "cg-touch")).toEqual([]);

        // Act and Assert: Modern chat brings the conversation back.
        await pickStyle(page, "Modern chat");
        await expect(chat(page)).toContainText("On it.");
      });
    }

    // A resuming goblin's new session may already run his message, so its
    // chat keeps the stream's word and its Stop; its Terminal says it resumes,
    // with the box that queues his messages under it.
    test("a resuming goblin keeps its working indicator and offers its Terminal, which says it resumes", async ({ page }) => {
      // Arrange
      await open(page, snapshot({}, { ...paused("overlord"), phase: "resuming" }));
      await card(page, NAME).click();
      await expect(chat(page)).toContainText("On it.");

      // Act
      await reportSession(page, { state: "running" });

      // Assert
      await expect(chat(page).locator(".reply-working .working-indicator")).toBeVisible();
      await pickStyle(page, "Terminal");
      await expect(page.getByText("Resuming session...", { exact: true })).toBeVisible();
      await expect(box(page)).toBeVisible();
    });

    test("a working goblin keeps its working indicator and its live terminal", async ({ page }) => {
      // Arrange
      await open(page, snapshot(), "", PAGE);
      await card(page, NAME).click();
      await expect(chat(page)).toContainText("On it.");

      // Act
      await reportSession(page, { state: "running" });

      // Assert
      await expect(chat(page).locator(".reply-working .working-indicator")).toBeVisible();
      await pickStyle(page, "Terminal");
      await expect(page.getByRole("textbox", { name: "Terminal input", exact: true })).toBeVisible();
      await expect(page.getByRole("region", { name: "Session paused", exact: true })).toHaveCount(0);
    });
  });
}
