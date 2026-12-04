import { expect, openCeoPanel, test, type Page } from "./site";
import { at, box, open, snapshot } from "./session-board";

// Home's chat after his Dots reference (#3394, the Overlord, 2026-12-03:
// "For home chat reference and mobile look at how dots looks so cool"): his
// messages in a filled blue bubble on the right, the CEO's replies in a soft
// bubble on the left, while the CEO works a pill of its own working loop and
// the words of what it does, and a rounder box. The Board's panels keep
// their own look. The conversation is made up.
test.use({ opensOnBoard: false });

const CEO = { id: "ceo-1", native_id: "n-ceo", harness: "claude", role: "ceo", task_id: "", generation: "ceo-g1", phase: "working" };
const board = snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [] });
const CHAT = {
  conversation: "home-chat", more: false, messages: [
    { id: "m-1", seq: -1, at, kind: "prompt", source: "slash", text: "/model" },
    { id: "m0", seq: 0, at, kind: "prompt", source: "overlord", text: "Run the board's checks before the train" },
    { id: "m1", seq: 1, at, kind: "reply", blocks: [{ kind: "text", text: "I'll run the board's checks on the train's head and tell you which fail, without touching the queue." }] },
    { id: "m2", seq: 2, at, kind: "prompt", source: "overlord", text: "Thanks" },
  ],
};
const BLUE = "rgb(11, 99, 196)";
const SOFT = "rgb(21, 35, 43)";

const home = (page: Page) => page.getByRole("complementary", { name: "Home" });
const bubble = (page: Page, text: string) => home(page).locator(".message-prompt .message-bubble", { hasText: text });
const reply = (page: Page) => home(page).locator(".message-reply > .message-words").first();
const working = (page: Page) => home(page).locator(".reply-working");

for (const [width, height] of [[375, 812], [768, 1024], [1440, 900]]) {
  test(`at ${width} px Home's chat has his messages in blue bubbles, the CEO's in soft ones, a pill of the CEO at work and a round box`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height });

    // Act
    await open(page, board, "", CHAT);
    await expect(bubble(page, "Thanks")).toBeVisible();
    await expect(working(page)).toBeVisible();

    // Assert: his message in a blue bubble with light words, on the right.
    const column = (await home(page).locator(".conversation-items").boundingBox())!;
    const his = bubble(page, "Run the board's checks");
    await expect(his).toHaveCSS("background-color", BLUE);
    await expect(his).toHaveCSS("color", "rgb(244, 251, 255)");
    await expect(bubble(page, "/model"), "a command of his as blue as his words").toHaveCSS("background-color", BLUE);
    expect(parseFloat(await his.evaluate((node) => getComputedStyle(node).borderTopLeftRadius))).toBeGreaterThanOrEqual(20);
    const hisBox = (await his.boundingBox())!;
    expect(Math.abs(hisBox.x + hisBox.width - (column.x + column.width)), "his bubble on the right").toBeLessThanOrEqual(2);

    // Assert: the CEO's reply in a soft bubble on the left, narrower than
    // the column.
    await expect(reply(page)).toHaveCSS("background-color", SOFT);
    const its = (await reply(page).boundingBox())!;
    expect(Math.abs(its.x - column.x), "the CEO's bubble on the left").toBeLessThanOrEqual(2);
    expect(its.width).toBeLessThanOrEqual(column.width * 0.9);
    expect(its.y - (hisBox.y + hisBox.height), "speakers as close as Dots has them").toBeLessThanOrEqual(36);

    // Assert: while the CEO works, a pill on the left holds its working loop
    // and says it works.
    await expect(working(page)).toHaveCSS("background-color", SOFT);
    await expect(working(page).getByRole("status", { name: "Working" })).toHaveClass("goblin-loop ceo-working");
    await expect(working(page).locator(".goblin-loop")).toHaveCSS("animation-name", "goblin-loop-play");
    const pill = (await working(page).boundingBox())!;
    expect(Math.abs(pill.x - column.x), "the pill on the left").toBeLessThanOrEqual(2);
    expect(pill.width, "the pill as wide as what it holds").toBeLessThan(column.width / 2);

    // Assert: a round box at the foot of the screen, with the conversation
    // filling the room over it, at a tablet's width too, where the Board's
    // pane under its board keeps to its own height.
    expect(parseFloat(await box(page, "CEO").locator(".composer-input").evaluate((node) => getComputedStyle(node).borderTopLeftRadius))).toBeGreaterThanOrEqual(24);
    const field = (await box(page, "CEO").locator(".composer-input").boundingBox())!;
    expect(height - (field.y + field.height), "the box at the foot of the screen").toBeLessThan(100);
    await page.screenshot({ path: testInfo.outputPath(`home-chat-${width}.png`) });
  });
}

test("on a tall tablet Home's box sits at the foot of the screen", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 768, height: 1400 });

  // Act
  await open(page, board, "", CHAT);
  await expect(bubble(page, "Thanks")).toBeVisible();

  // Assert
  const field = (await box(page, "CEO").locator(".composer-input").boundingBox())!;
  expect(1400 - (field.y + field.height)).toBeLessThan(40);
  expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(1400);
});

test("on a screen that reduces motion the CEO's pill holds its picture still", async ({ page }) => {
  // Arrange
  await page.emulateMedia({ reducedMotion: "reduce" });

  // Act
  await open(page, board, "", CHAT);

  // Assert
  await expect(working(page).locator(".goblin-loop.ceo-working")).toHaveCSS("animation-name", "none");
});

test("the CEO's panel on the Board keeps its own look: plain replies and the harness's working dither", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board, "", CHAT);

  // Act
  await page.getByRole("group", { name: "Workspace view" }).getByRole("button", { name: "Board", exact: true }).click();
  await openCeoPanel(page);

  // Assert
  const panel = page.locator(".context-pane:not(.home)");
  await expect(panel.locator(".message-reply > .message-words").first()).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await expect(panel.locator(".reply-working .working-indicator")).toBeVisible();
  await expect(panel.locator(".reply-working .goblin-loop")).toHaveCount(0);
});
