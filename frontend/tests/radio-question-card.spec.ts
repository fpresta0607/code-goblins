import { expect, test, type Locator, type Page } from "./site";

// The owner, 2026-12-03, after one-press answers (#3042, #3106) reached his
// board: "command center cards are not clear selctors no hover and otehr not
// easy to tell i liked the radio look before now we dont even ahve skip or
// edit...bring back the preivosu cards" (#3345), and of its picture: "hvoer
// shold be fro all selections and also repalce numbers with the radio circel
// that". So each choice is a radio again, with no number, and every choice
// lights alike under the pointer, Other too. A press or its number key picks
// a choice and nothing goes until Send decision, so he can change his pick,
// and Skip stays beside it.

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

async function openCard(page: Page, search = "") {
  await page.goto("/tests/fixtures/question-titles.html" + search);
  await page.getByRole("button", { name: "Open the long question", exact: true }).click();
  const card = page.getByRole("dialog").locator(".question-card");
  await expect(card.getByRole("heading", { level: 3 })).toHaveText(TITLE);
  return card;
}

const border = (choice: Locator) => choice.evaluate((element) => getComputedStyle(element).borderTopColor);

for (const [cards, search] of [["one question", "?single"], ["several questions", ""]]) {
  for (const width of [375, 768, 1440]) {
    test(`a card of ${cards} at ${width}px picks a radio, changes it, and sends only on Send decision`, async ({ page }, testInfo) => {
      // Arrange
      await page.setViewportSize({ width, height: 900 });
      const sent = await record(page);
      const card = await openCard(page, search);
      await page.screenshot({ path: testInfo.outputPath(`radio-card-${search ? "one" : "several"}-${width}.png`) });

      // Act
      await card.getByRole("radio", { name: /^Move it/ }).check();
      await card.getByRole("radio", { name: /^Keep 01:00/ }).check();

      // Assert
      await expect(card.getByRole("radio")).toHaveCount(3);
      await expect(card.getByRole("radio", { name: /^Keep 01:00/ })).toBeChecked();
      await expect(card.getByRole("radio", { name: /^Move it/ })).not.toBeChecked();
      await expect(card.getByRole("button", { name: "Skip this card" })).toBeVisible();
      expect(sent).toEqual([]);
      await card.getByRole("button", { name: "Send decision" }).click();
      await expect.poll(() => sent).toEqual([expect.objectContaining({ kind: "ceo_answer", question_id: "nightly-import-slot", answer_kind: "option", text: "Keep 01:00" })]);
    });
  }
}

test("each choice shows a radio and no number, and every choice lights alike under the pointer, Other too", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  const card = await openCard(page);
  const choices = card.locator("fieldset > .question-choice");
  await expect(choices).toHaveText([/^Move it\s*Recommended$/, /^Keep 01:00$/, /^Other\s*Write your own answer\.$/]);
  await page.mouse.move(0, 0);
  const resting = await Promise.all([0, 1, 2].map((at) => border(choices.nth(at))));

  // Act
  const lit: string[] = [];
  for (const at of [0, 1, 2]) {
    await choices.nth(at).hover();
    lit.push(await border(choices.nth(at)));
  }

  // Assert: the recommended choice rests as the others do, and each lights
  // the same way under the pointer.
  expect(new Set(resting).size).toBe(1);
  expect(new Set(lit).size).toBe(1);
  expect(lit[0]).not.toBe(resting[0]);
  await expect(choices.locator(".choice-key")).toHaveCount(0);
  await expect(choices.nth(0).getByRole("radio")).toHaveAttribute("aria-keyshortcuts", "1");
  await expect(choices.nth(1).getByRole("radio")).toHaveAttribute("aria-keyshortcuts", "2");
});

test("key 2 picks the second choice and sends nothing until Send decision", async ({ page }) => {
  // Arrange
  const sent = await record(page);
  const card = await openCard(page);

  // Act
  await page.keyboard.press("2");

  // Assert
  await expect(card.getByRole("radio", { name: /^Keep 01:00/ })).toBeChecked();
  expect(sent).toEqual([]);
  await page.keyboard.press("1");
  await expect(card.getByRole("radio", { name: /^Move it/ })).toBeChecked();
  await card.getByRole("button", { name: "Send decision" }).click();
  await expect.poll(() => sent).toEqual([expect.objectContaining({ question_id: "nightly-import-slot", answer_kind: "option", text: "Move it" })]);
});

test("a number typed in his own words is a word, and those words go on Send decision", async ({ page }) => {
  // Arrange
  const sent = await record(page);
  const card = await openCard(page);
  await card.getByRole("radio", { name: /^Other/ }).check();
  const box = card.getByRole("textbox", { name: "Your written answer" });

  // Act
  await box.fill("Move it to 3");
  await box.press("2");

  // Assert
  await expect(box).toHaveValue("Move it to 32");
  await expect(card.getByRole("radio", { name: /^Other/ })).toBeChecked();
  expect(sent).toEqual([]);
  await card.getByRole("button", { name: "Send decision" }).click();
  await expect.poll(() => sent).toEqual([expect.objectContaining({ question_id: "nightly-import-slot", answer_kind: "other", text: "Move it to 32" })]);
});

test("a number key with a modifier is a plain key and picks nothing", async ({ page }) => {
  // Arrange
  const card = await openCard(page);

  // Act
  await page.keyboard.press("Control+1");
  await page.keyboard.press("Alt+2");

  // Assert
  await expect(card.getByRole("radio")).toHaveCount(3);
  await expect(card.getByRole("radio", { checked: true })).toHaveCount(0);
});

test("a choice picked while the board's connection is down sends nothing, and Send decision waits for it", async ({ page }) => {
  // Arrange
  const sent = await record(page);
  const card = await openCard(page, "?offline");

  // Act
  await card.getByRole("radio", { name: /^Keep 01:00/ }).check();

  // Assert
  await expect(card.getByRole("radio", { name: /^Keep 01:00/ })).toBeChecked();
  await expect(card.getByRole("button", { name: "Send decision" })).toBeDisabled();
  expect(sent).toEqual([]);
});

test("Choose this answer in the image gallery picks that choice, which goes on Send decision", async ({ page }) => {
  // Arrange
  const sent = await record(page);
  const card = await openCard(page, "?images");
  await card.getByRole("button", { name: "View the image for Keep 01:00 full size" }).click();

  // Act
  await page.getByRole("dialog").getByRole("button", { name: "Choose this answer" }).click();

  // Assert
  await expect(card.getByRole("radio", { name: /^Keep 01:00/ })).toBeChecked();
  expect(sent).toEqual([]);
  await card.getByRole("button", { name: "Send decision" }).click();
  await expect.poll(() => sent).toEqual([expect.objectContaining({ question_id: "nightly-import-slot", answer_kind: "option", text: "Keep 01:00" })]);
});

test("a file still being kept for Other holds his pick there, and the gallery offers no choice until it is kept", async ({ page }) => {
  // Arrange: the board holds the upload open until release, as a slow keep does.
  const sent = await record(page);
  let uploads = 0;
  let release = () => {};
  const held = new Promise<void>((resolve) => { release = resolve; });
  await page.route("**/api/composer/file**", async (route) => {
    uploads += 1;
    await held;
    await route.fulfill({ status: 201, json: { path: "C:\\state\\composer-files\\pasted-1.txt" } });
  });
  const card = await openCard(page, "?images");
  await card.getByRole("radio", { name: /^Other/ }).check();
  const chooser = page.waitForEvent("filechooser");
  await card.getByRole("button", { name: "Add files", exact: true }).click();
  await (await chooser).setFiles({ name: "plan.txt", mimeType: "text/plain", buffer: Buffer.from("the plan") });
  await expect.poll(() => uploads).toBe(1);

  // Act
  await card.getByRole("radio", { name: /^Other/ }).focus();
  await page.keyboard.press("2");

  // Assert
  await expect(card.getByRole("radio", { name: /^Keep 01:00/ })).toBeDisabled();
  await expect(card.getByRole("radio", { name: /^Other/ })).toBeChecked();

  // Act
  await card.getByRole("button", { name: "View the image for Keep 01:00 full size" }).click();

  // Assert
  const choose = page.getByRole("dialog").getByRole("button", { name: "Choose this answer" });
  await expect(page.getByRole("dialog").getByRole("group", { name: /^Image 2 of 2/ })).toBeVisible();
  await expect(choose).toHaveCount(0);
  expect(sent).toEqual([]);

  // Act
  release();

  // Assert: once the file is kept, the gallery offers the choice again.
  await expect(choose).toBeVisible();
  expect(sent).toEqual([]);
});
