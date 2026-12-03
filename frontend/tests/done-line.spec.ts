import { expect, test, type Page } from "./site";

// #3113, the Overlord on 2026-12-02: "compelte command center green text after
// selected answer for scrawl and outputs from terminals or powerhsell run type
// cards sometimes are massive and long run on text gets embeded instead of
// simple concise "Complete"". A card that finished well says Complete on its
// done line, and the whole answer or output stays one press away in History.

// A few words of the fixture's long answer and of its command's long reason.
const ANSWER_WORDS = "keep the header as it is today";
const REASON_WORDS = "chunk-11.js to the release folder";
// What he types in the review card's box, which the fixture's answer holds.
const LONG_ANSWER_START = "Ship the calmer layout, but keep the header as it is today";

const CASES = [
  { name: "review", title: "Look at the calmer layout mockups", heading: "Answered", words: ANSWER_WORDS },
  { name: "question", title: "Where should the filters go?", heading: "Answered", words: ANSWER_WORDS },
  { name: "run", title: "Copy the release assets", heading: "Complete", words: REASON_WORDS },
  { name: "command", title: "Restart the preview server", heading: "Answered", words: ANSWER_WORDS },
] as const;

async function history(page: Page) {
  await page.locator(".command-center-menu > summary").click();
  const disclosure = page.locator(".inbox-history");
  await disclosure.locator("summary").click();
  return disclosure.locator(".inbox-list li");
}

for (const width of [1440, 390]) {
  for (const { name, title, heading, words } of CASES) {
    test(`a ${name} finished with a long ${name === "run" ? "output" : "answer"} says Complete on one line, and History keeps the whole text, at ${width}px`, async ({ page }, testInfo) => {
      // Arrange: the clock holds still so the done card stays to be read.
      await page.setViewportSize({ width, height: 900 });
      await page.clock.install();
      await page.goto("/tests/fixtures/done-line.html");
      await page.waitForFunction(() => "finish" in window);
      await page.getByRole("button", { name: "Open the " + name, exact: true }).click();
      const dialog = page.locator("dialog.question-modal");
      await expect(dialog.getByText(title)).toBeVisible();
      // The page's own time, since a busy machine can run it ahead of the test's.
      await page.clock.pauseAt(await page.evaluate(() => Date.now()) + 5000);

      // Act
      await page.evaluate((which) => window.finish(which), name);

      // Assert
      const done = dialog.locator(".done-card");
      await expect(done.getByRole("heading", { level: 3 })).toHaveText(heading);
      await expect(done).not.toContainText(words);
      const line = done.locator(".received");
      if (name === "run") await expect(line).toHaveCount(0);
      else {
        await expect(line).toHaveText("Complete");
        expect(await line.evaluate((element) => element.getBoundingClientRect().height <= parseFloat(getComputedStyle(element).lineHeight) * 1.5)).toBe(true);
      }
      await page.screenshot({ path: testInfo.outputPath(`done-line-${name}-${width}.png`), animations: "disabled" });

      // Act: one press on its History row.
      await page.clock.resume();
      await dialog.getByRole("button", { name: "Close the Command Center" }).click();
      const row = (await history(page)).filter({ hasText: title });
      await row.getByRole("button", { name: /^Open: / }).click();

      // Assert
      await expect(row.locator(".history-detail")).toContainText(words);
    });
  }
}

for (const width of [1440, 390]) {
  test(`a review card whose sent answer is no longer recorded says so in a short line, without his answer, at ${width}px`, async ({ page }) => {
    // Arrange: the board took his answer but its reply was lost, and by the
    // next snapshot its action has aged out.
    await page.setViewportSize({ width, height: 900 });
    await page.route("**/api/actions", (route) => route.abort("connectionreset"));
    await page.goto("/tests/fixtures/done-line.html");
    await page.waitForFunction(() => "finish" in window);
    await page.getByRole("button", { name: "Open the draft", exact: true }).click();
    const dialog = page.locator("dialog.question-modal");
    await dialog.getByLabel("Your answer").fill(LONG_ANSWER_START);
    await dialog.getByRole("button", { name: "Send answer" }).click();
    await expect(dialog.getByRole("button", { name: "Retry" })).toBeVisible();

    // Act
    await page.evaluate(() => window.finish("draft"));

    // Assert
    const line = dialog.locator(".question-outcome");
    await expect(line).toHaveText("Delivery no longer recorded");
    await expect(line).not.toContainText(ANSWER_WORDS);
  });
}
