import { expect, test, type Locator, type Page } from "./site";
import { at, GOBLIN, open, openGoblin, PAGE, snapshot } from "./session-board";

// The owner, 2026-12-03, of the new Home: "i notice scroll bar on ome is
// visible we dont ened scroll abars visible in cahts" (#3346). A chat
// scrolls by wheel, touch and keys with no bar drawn beside it, Home's first.

const CEO = { id: "ceo-1", native_id: "n-ceo", harness: "claude", role: "ceo", task_id: "", generation: "ceo-g1", phase: "working" };
// LONG is a conversation far taller than any window, so it scrolls.
const LONG = { ...PAGE, messages: Array.from({ length: 60 }, (_, index) => index % 2
  ? { id: "m" + index, seq: index, at, kind: "reply", blocks: [{ kind: "text", text: "Reply " + index + ": the nightly import moved to 02:00 and the backup finished first." }] }
  : { id: "m" + index, seq: index, at, kind: "prompt", source: "overlord", text: "Message " + index }) };

// bar measures what a scroll bar takes beside the chat's content, and how
// far the chat can scroll.
const bar = (chat: Locator) => chat.evaluate((element) => {
  if (!(element instanceof HTMLElement)) throw new Error("the chat is no HTML element");
  const style = getComputedStyle(element);
  return {
    barWidth: element.offsetWidth - element.clientWidth - parseFloat(style.borderLeftWidth) - parseFloat(style.borderRightWidth),
    canScroll: element.scrollHeight > element.clientHeight,
  };
});

// scrolls shows the chat still moves by the wheel and by its keys.
async function scrolls(page: Page, chat: Locator) {
  await expect.poll(() => chat.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);
  const bottom = await chat.evaluate((element) => element.scrollTop);
  const box = (await chat.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.wheel(0, -400);
  await expect.poll(() => chat.evaluate((element) => element.scrollTop)).toBeLessThan(bottom);
  const up = await chat.evaluate((element) => element.scrollTop);
  await chat.focus();
  await page.keyboard.press("End");
  await expect.poll(() => chat.evaluate((element) => element.scrollTop)).toBeGreaterThan(up);
}

test.describe("Home", () => {
  test.use({ opensOnBoard: false });

  for (const width of [375, 768, 1440]) {
    test(`Home's chat at ${width}px scrolls with no scroll bar drawn`, async ({ page }, testInfo) => {
      // Arrange
      await page.setViewportSize({ width, height: 900 });
      await open(page, snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [GOBLIN] }), "rebase onto main", LONG);
      const chat = page.getByRole("complementary", { name: "Home" }).locator(".conversation");
      await expect(chat).toContainText("Message 58");

      // Act
      const measured = await bar(chat);
      await page.screenshot({ path: testInfo.outputPath(`home-chat-${width}.png`) });

      // Assert
      expect(measured).toEqual({ barWidth: 0, canScroll: true });
      await scrolls(page, chat);
    });
  }
});

test("a goblin's chat scrolls with no scroll bar drawn", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, snapshot(), "rebase onto main", LONG);
  await openGoblin(page);
  const chat = page.locator(".context-pane .messages-view:not([hidden]) .conversation");
  await expect(chat).toContainText("Message 58");

  // Act
  const measured = await bar(chat);

  // Assert
  expect(measured).toEqual({ barWidth: 0, canScroll: true });
  await scrolls(page, chat);
});
