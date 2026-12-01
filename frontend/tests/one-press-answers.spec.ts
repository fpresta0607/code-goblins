import { expect, test, type Page } from "./site";

// #3042, from the Overlord's yes of 2026-12-01: a question card took two
// presses, a choice and then Send decision. Each choice is now a button that
// sends it, the recommended one the lantern button, and keys 1 to 4 answer
// the card in his view. His own words keep their box, dictation and Send.

const TITLE = "Move the nightly import to 02:00 so it no longer runs into the database backups?";

// record answers every action the card sends, as the supervisor queues it.
async function record(page: Page) {
  const sent: Record<string, unknown>[] = [];
  await page.route("**/api/actions", async (route) => {
    const body = route.request().postDataJSON() as Record<string, unknown>;
    sent.push(body);
    await route.fulfill({ status: 202, json: { ...body, status: "queued" } });
  });
  return sent;
}

async function openCard(page: Page) {
  await page.goto("/tests/fixtures/question-titles.html");
  await page.getByRole("button", { name: "Open the long question", exact: true }).click();
  const card = page.getByRole("dialog").locator(".question-card");
  await expect(card.getByRole("heading", { level: 3 })).toHaveText(TITLE);
  return card;
}

for (const width of [1440, 390]) {
  test(`one press of a choice sends it and the card closes at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    const sent = await record(page);
    const card = await openCard(page);
    await page.screenshot({ path: testInfo.outputPath(`one-press-card-${width}.png`) });

    // Act
    await card.getByRole("button", { name: "Move it Recommended", exact: true }).click();

    // Assert
    await expect.poll(() => sent).toEqual([expect.objectContaining({ kind: "ceo_answer", question_id: "nightly-import-slot", answer_kind: "option", text: "Move it" })]);
    await expect(page.getByRole("dialog").getByRole("heading", { level: 3, name: TITLE })).toHaveCount(0);
    await expect(card.getByRole("button", { name: "Send decision" })).toHaveCount(0);
  });
}

test("the recommended choice is the card's lantern button and leads the list", async ({ page }) => {
  // Arrange
  const card = await openCard(page);

  // Act
  const choices = card.locator("fieldset > button.question-choice");

  // Assert
  await expect(choices).toHaveText([/^Move it\s*Recommended$/, /^Keep 01:00$/, /^Other\s*Write your own answer\.$/]);
  await expect(choices.first()).toHaveClass(/\bprimary\b/);
  await expect(choices.nth(1)).not.toHaveClass(/\bprimary\b/);
  await expect(choices.first()).toHaveAttribute("aria-keyshortcuts", "1");
  // Each keyed choice shows its key where its radio was.
  expect(await choices.locator(".choice-key").evaluateAll((marks) => marks.map((mark) => getComputedStyle(mark, "::before").content))).toEqual(['"1"', '"2"']);
});

test("key 2 sends the second choice of the card in view", async ({ page }) => {
  // Arrange
  const sent = await record(page);
  await openCard(page);

  // Act
  await page.keyboard.press("2");

  // Assert
  await expect.poll(() => sent).toEqual([expect.objectContaining({ question_id: "nightly-import-slot", answer_kind: "option", text: "Keep 01:00" })]);
});

test("a number typed in his own words is a word, and those words still need Send", async ({ page }) => {
  // Arrange
  const sent = await record(page);
  const card = await openCard(page);
  await card.getByRole("button", { name: /^Other/ }).click();
  const box = card.getByRole("textbox", { name: "Your written answer" });

  // Act
  await box.fill("Move it to 3");
  await box.press("2");

  // Assert
  await expect(box).toHaveValue("Move it to 32");
  expect(sent).toEqual([]);
  await card.getByRole("button", { name: "Send decision" }).click();
  await expect.poll(() => sent).toEqual([expect.objectContaining({ question_id: "nightly-import-slot", answer_kind: "other", text: "Move it to 32" })]);
});
