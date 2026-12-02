import { expect, test, type Page } from "./site";

// #3113, the Overlord on 2026-12-02: "compelte command center green text after
// selected answer for scrawl and outputs from terminals or powerhsell run type
// cards sometimes are massive and long run on text gets embeded instead of
// simple concise "Complete"". A card that finished well says Complete on its
// done line, and the whole answer or output stays one press away in History.

// A few words of the fixture's long answer and of its command's long reason.
const ANSWER_WORDS = "keep the header as it is today";
const REASON_WORDS = "chunk-11.js to the release folder";

const CASES = [
  { name: "review", title: "Look at the calmer layout mockups", heading: "Answered", words: ANSWER_WORDS },
  { name: "question", title: "Where should the filters go?", heading: "Answered", words: ANSWER_WORDS },
  { name: "run", title: "Copy the release assets", heading: "Complete", words: REASON_WORDS },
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
      await page.clock.pauseAt(Date.now() + 1000);

      // Act
      await page.evaluate((which) => window.finish(which as "review" | "question" | "run"), name);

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
