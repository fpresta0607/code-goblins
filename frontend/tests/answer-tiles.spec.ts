import { CEO_DOOR, expect, test } from "./site";
import { at, open, snapshot } from "./session-board";

// The CEO's conversation with each kind of answer he gave on the Command
// Center or a Scrawl page, in the words the board types for it
// (internal/supervisor), each on one line (oneLine in ceo.go) with its
// question's options, verdict and details, and one answer of his in words of
// another shape.
const QUESTION = "Ship the fold across messages? - A: yes, as shown - B: not yet **Recommended: A** Details: It folds the CEO's calls between its words. options: A (Recommended) | B";
const ANSWER = "User answer to CEO question q-7. Question: " + QUESTION + " Answer: A (Recommended)";
const prompt = (seq: number, source: string, text: string) => ({ id: "m" + seq, seq, at, kind: "prompt", source, text });
const ANSWERS = { conversation: "fixture-conversation", more: false, messages: [
  prompt(0, "overlord", "Build the tiles."),
  { id: "m1", seq: 1, at, kind: "reply", blocks: [{ kind: "text", text: "Asking before I ship." }] },
  prompt(2, "answer", ANSWER),
  prompt(3, "answer", "2 user answers to CEO questions, in the order he gave them. [1/2] User answer to CEO question q-8. Question: Which first? - A: the fold - B: the tiles options: A | B Answer: The fold [2/2] User answer to CEO question q-9. Question: Keep Classic one click away? **Recommended: yes** Details: Terminal stays in the task panel. options: yes | no Answer (Other): Yes, in the task panel"),
  prompt(4, "page", "The Overlord answered on your review page C:\\pages\\answer-tiles.html: Build it as shown"),
  prompt(5, "answer", "Ship it once the phone spec passes"),
  { id: "m6", seq: 6, at, kind: "reply", blocks: [{ kind: "text", text: "Shipping." }] },
] };

// The board typed a whole question and its options for each answer, so his
// side of the chat read as walls of the CEO's own words (#3036).
for (const width of [390, 1440]) {
  test(`each answer he gave on the Command Center or a Scrawl page reads as a small tile with the option he chose at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 1100 });
    await open(page, snapshot(), undefined, ANSWERS);

    // Act
    await page.getByRole("button", { name: CEO_DOOR }).first().click();
    const messages = page.getByRole("log", { name: "Messages of CEO" });
    await expect(messages.getByText("Shipping.")).toBeVisible();
    // Its picture is taken before the checks, so a run that fails them keeps it too.
    await page.screenshot({ path: testInfo.outputPath(`answer-tiles-${width}.png`) });

    // Assert
    const tiles = messages.locator(".answer-tile");
    await expect(tiles.locator(".answer-tile-title")).toHaveText(["Ship the fold across messages?", "Which first?", "Keep Classic one click away?", "answer-tiles"]);
    await expect(tiles.locator(".answer-tile-choice")).toHaveText(["A (Recommended)", "The fold", "Yes, in the task panel", "Build it as shown"]);
    for (const details of ["It folds the CEO's calls between its words.", "Terminal stays in the task panel."]) await expect(messages.getByText(details)).toHaveCount(0);
    // His answers on the board read as his by their tiles alone, with no caption under them (#3407).
    await expect(messages.locator('[data-message="m2"] .message-origin')).toHaveCount(0);
    await expect(messages.getByText("Answered on the board")).toHaveCount(0);
    await expect(messages.locator('[data-message="m4"] .message-origin')).toHaveText("Answered on the page");
    await expect(messages.locator('[data-message="m5"] .message-bubble')).toHaveText("Ship it once the phone spec passes");
    for (const tile of await tiles.all()) expect((await tile.boundingBox())?.height ?? 0, "a tile stays small").toBeLessThan(90);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });
}

test("Copy on an answer's tile copies the whole answer the board typed", async ({ page, context }) => {
  // Arrange
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.setViewportSize({ width: 1440, height: 1100 });
  await open(page, snapshot(), undefined, ANSWERS);
  await page.getByRole("button", { name: CEO_DOOR }).first().click();
  const answer = page.getByRole("log", { name: "Messages of CEO" }).locator('[data-message="m2"]');
  await expect(answer.locator(".answer-tile")).toBeVisible();

  // Act
  await answer.hover();
  await answer.getByRole("button", { name: "Copy" }).click();

  // Assert
  expect((await page.evaluate(() => navigator.clipboard.readText())).replaceAll("\r\n", "\n")).toBe(ANSWER);
});
