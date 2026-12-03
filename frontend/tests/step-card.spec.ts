import { devices, doneCards, expect, recordDoneCards, servePages, test, type Page, type Route, type WebSocketRoute } from "./site";

// The one card a goblin sends when its browser work reaches a step only the
// Overlord can take: the exact page to open, or the goblin's own browser,
// whose screen he takes control of on the card, the fewest steps, only the
// inputs he enters, and Done, with Close on every card.
const CLICKS = "cred-1111111111111111";
const INPUTS = "cred-2222222222222222";
const WINDOW = "cred-3333333333333333";
const REFERENCE_CARD = "cred-4444444444444444";

interface Sent { path: string; token: string | null; body: Record<string, unknown> }

// answer records each board request a card sends and answers it as the
// supervisor does.
async function answer(page: Page): Promise<Sent[]> {
  const sent: Sent[] = [];
  await page.route("**/api/credentials/**", async (route: Route) => {
    const request = route.request();
    const body = request.postDataJSON() as Record<string, unknown>;
    sent.push({ path: new URL(request.url()).pathname, token: await request.headerValue("X-CEO-Token"), body });
    const values = Object.keys((body.values as Record<string, string> | undefined) || {});
    await route.fulfill({ status: 200, json: { id: body.id, state: "open", saved: values.filter((name) => name !== "ACCOUNT_EMAIL"), received: values.filter((name) => name === "ACCOUNT_EMAIL"), replaced: [] } });
  });
  return sent;
}

async function openCard(page: Page, id: string, origin = "") {
  await page.goto(origin + "/tests/fixtures/step-card.html");
  await page.getByRole("button", { name: "Open " + id, exact: true }).click();
  const card = page.getByRole("dialog").locator(`[data-credential-request="${id}"]`);
  await expect(card).toBeVisible();
  return card;
}

const setCard = (page: Page, id: string, changes: Record<string, unknown>) => page.evaluate(([card, update]) => window.stepBoard?.request(card as string, update as Record<string, unknown>), [id, changes] as const);

test("a card of clicks opens the exact page, numbers its steps, asks for nothing, and Done closes it with the board's token", async ({ page }) => {
  // Arrange
  const sent = await answer(page);
  const card = await openCard(page, CLICKS);
  await recordDoneCards(page);
  const steps = card.getByRole("list", { name: "What to do" }).getByRole("listitem");
  await expect(steps).toHaveText(["Open shop.example.com/signup", "Prove you are a human", "Create the account with the shop's email", "Accept the terms"]);
  await expect(steps.first().getByRole("link")).toHaveAttribute("href", "https://shop.example.com/signup");

  // Act
  await card.getByRole("button", { name: "Done" }).click();
  await expect.poll(() => sent.length).toBe(1);
  await setCard(page, CLICKS, { state: "done", closed_at: "2026-10-14T23:45:00Z" });

  // Assert
  expect(sent).toEqual([{ path: "/api/credentials/close", token: "fixture-token", body: { id: CLICKS, generation: "a".repeat(32), action: "done" } }]);
  await expect.poll(() => doneCards(page)).toContainEqual(expect.stringMatching(/^Done.*Its goblin goes on now/));
});

test("the card of clicks shows its heading, link and steps and no value table before Done", async ({ page }) => {
  // Arrange
  await answer(page);

  // Act
  const card = await openCard(page, CLICKS);

  // Assert
  await expect(card.getByRole("heading", { name: "Create the shop's test account" })).toBeVisible();
  await expect(card.getByRole("list", { name: "What to do" }).getByRole("link")).toHaveAttribute("href", "https://shop.example.com/signup");
  await expect(card.locator("table")).toHaveCount(0);
  await expect(card.locator("input")).toHaveCount(0);
  await expect(card.getByRole("button", { name: "Done" })).toBeEnabled();
});

// The Overlord, 2026-10-15: "there should be an exit or close button and an
// other enter command or text about a command when exited", and later that
// day that it belongs at the bottom, beside the decision buttons. The card it
// leaves names the command to give the value later, or to bring it back.
test("Skip beside the decision buttons skips a card from any board and leaves the command to give the value later", async ({ page }) => {
  // Arrange: a board opened from another machine.
  const elsewhere = "https://board.test";
  await servePages(page.context(), elsewhere);
  const sent = await answer(page);
  const card = await openCard(page, INPUTS, elsewhere);
  await recordDoneCards(page);
  const skip = card.locator(".card-actions").getByRole("button", { name: "Skip this card" });

  // Act
  await skip.click();
  await expect.poll(() => sent.length).toBe(1);
  await setCard(page, INPUTS, { state: "dismissed", closed_at: "2026-10-14T23:45:00Z" });

  // Assert
  expect(sent[0]).toEqual({ path: "/api/credentials/close", token: "fixture-token", body: { id: INPUTS, generation: "b".repeat(32), action: "dismiss" } });
  await expect.poll(() => doneCards(page)).toContainEqual(expect.stringMatching(/^Closed.*goes on without it\. Give it later: goblins auth store --project acme-shop SHOP_API_TOKEN/));
});

test("a closed card with nothing secret to give later says how to bring it back", async ({ page }) => {
  // Arrange
  await answer(page);
  const card = await openCard(page, CLICKS);
  await recordDoneCards(page);

  // Act
  await card.getByRole("button", { name: "Skip this card" }).click();
  await setCard(page, CLICKS, { state: "dismissed", closed_at: "2026-10-14T23:45:00Z" });

  // Assert
  await expect.poll(() => doneCards(page)).toContainEqual(expect.stringMatching(/^Closed.*Bring it back: goblins auth request --reopen cred-1111111111111111/));
});

test("each input shows by its label: a plain value is typed in the open and sent to the goblin, a secret stays hidden", async ({ page }) => {
  // Arrange
  const sent = await answer(page);
  const card = await openCard(page, INPUTS);
  const email = "shop-owner@example.com";

  // Act
  await card.getByLabel("The account's email", { exact: true }).fill(email);
  await card.getByLabel("The account's email", { exact: true }).press("Enter");
  await expect.poll(() => sent.length).toBe(1);

  // Assert
  await expect(card.getByRole("heading", { name: "Enter 2 values for acme-shop" })).toBeVisible();
  await expect(card.locator('[data-credential-name="ACCOUNT_EMAIL"] th')).toContainText("The account's email");
  await expect(card.locator('[data-credential-name="SHOP_API_TOKEN"] th')).toContainText("The API token from Settings");
  expect(sent[0]).toEqual({ path: "/api/credentials/save", token: "fixture-token", body: { id: INPUTS, generation: "b".repeat(32), values: { ACCOUNT_EMAIL: email }, replace: [] } });
  await expect(card.locator('[data-credential-name="ACCOUNT_EMAIL"]')).toHaveAttribute("data-state", "saved");
  await expect(card.locator('[data-credential-name="ACCOUNT_EMAIL"]')).toContainText("Sent");
  await expect(card.getByLabel("Value for SHOP_API_TOKEN")).toHaveAttribute("type", "text");
  await expect(card.getByRole("button", { name: "Done" })).toHaveCount(0);
});

test("Take control opens the goblin's own browser at the page, whose screen the card then shows with no window on his desktop", async ({ page }) => {
  // Arrange
  const sent = await answer(page);
  const views: string[] = [];
  await page.routeWebSocket("**/api/screen?*", (socket) => {
    views.push(socket.url());
    socket.send(JSON.stringify({ type: "state", is_driven: true, can_drive: true, title: "Sign in", host: "shop.example.com", has_page: true, can_go_back: false, steps: [], is_stepping: false }));
  });
  const card = await openCard(page, WINDOW);
  await expect(card.getByRole("list", { name: "What to do" }).getByRole("listitem").first()).toHaveText("Press Take control below");

  // Act
  await card.getByRole("button", { name: "Take control", exact: true }).click();
  await expect.poll(() => sent.length).toBe(1);
  await setCard(page, WINDOW, { window_state: "requested" });
  await expect(card.locator(".step-window")).toContainText("Opening Sign the shop up for the test account's browser at the page.");
  await expect(card.getByRole("button", { name: "Take control", exact: true })).toBeDisabled();
  await setCard(page, WINDOW, { window_state: "open" });

  // Assert
  expect(sent[0]).toEqual({ path: "/api/credentials/window", token: "fixture-token", body: { id: WINDOW, generation: "c".repeat(32) } });
  await expect(card.locator(".step-window")).toContainText("Take the step on Sign the shop up for the test account's screen below, then press Hand back or Done.");
  await expect(card.getByRole("region", { name: "Sign the shop up for the test account's browser" })).toBeVisible();
  const handBack = card.getByRole("button", { name: "Hand back", exact: true });
  await expect(handBack).toBeVisible();
  // The card draws Hand back in the font of the Screen tab's, the board's
  // own primary button, never the card's lantern font (decision 1019951).
  expect(await handBack.evaluate((element) => getComputedStyle(element).fontFamily + " " + getComputedStyle(element).fontWeight))
    .toBe(await page.evaluate(() => getComputedStyle(document.body).fontFamily + " 700"));
  await expect(card.getByRole("button", { name: "Take control", exact: true })).toHaveCount(0);
  await expect.poll(() => views.length).toBe(1);
  expect(Object.fromEntries(new URL(views[0]).searchParams)).toEqual({ task: "shop-signup", generation: "1", token: "fixture-token" });
  await expect(card.getByRole("list", { name: "What to do" }).getByRole("link")).toHaveCount(0);
});

// He takes a sign-in step from his phone, on his private board, so a step
// card's Take control drives the goblin's browser there as on the PC (CEO
// decision 1028736), and a finger swiped up its screen scrolls the page down
// as the wheel does, as he reads further down a sign-in page, and leaves the
// board under it where it was, while a tap still clicks and a swipe never
// does (#2900).
test.describe("on his private board at phone width", () => {
  const { viewport, userAgent, deviceScaleFactor, isMobile, hasTouch } = devices["Pixel 7"];
  test.use({ viewport, userAgent, deviceScaleFactor, isMobile, hasTouch });

  test("Take control drives the goblin's browser, and a swipe up its screen scrolls the page down while a tap still clicks", async ({ page }) => {
    // Arrange
    const board = "https://pc.example.ts.net:4311";
    await servePages(page.context(), board);
    const sent = await answer(page);
    const views: WebSocketRoute[] = [];
    const said: Record<string, unknown>[] = [];
    await page.routeWebSocket("**/api/screen?*", (socket) => {
      views.push(socket);
      socket.onMessage((data) => { said.push(JSON.parse(String(data)) as Record<string, unknown>); });
      socket.send(JSON.stringify({ type: "state", is_driven: true, can_drive: true, title: "Sign in", host: "shop.example.com", has_page: true, can_go_back: false, steps: [], is_stepping: false }));
    });
    const card = await openCard(page, WINDOW, board);
    const take = card.getByRole("button", { name: "Take control", exact: true });

    // Act: he takes control, and the card shows the browser he drives.
    await expect(take).toBeVisible();
    await take.click();
    await expect.poll(() => sent.length).toBe(1);
    await setCard(page, WINDOW, { window_state: "open" });
    await expect.poll(() => views.length).toBe(1);
    const frame = await page.evaluate(() => {
      const canvas = document.createElement("canvas");
      canvas.width = 1280;
      canvas.height = 800;
      const context = canvas.getContext("2d")!;
      context.fillStyle = "#f4f1e8";
      context.fillRect(0, 0, 1280, 800);
      return canvas.toDataURL("image/jpeg").split(",")[1];
    });
    views[0].send(JSON.stringify({ type: "frame", data: frame, width: 1280, height: 800 }));
    const screen = card.getByRole("application");
    await expect(screen).toBeVisible();
    await screen.scrollIntoViewIfNeeded();

    // Act: one finger swipes up 40% of the screen's height.
    const box = (await screen.boundingBox())!;
    const x = box.x + box.width / 2, from = box.y + box.height * 0.7, to = box.y + box.height * 0.3;
    const touch = await page.context().newCDPSession(page);
    await touch.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x, y: from }] });
    for (let step = 1; step <= 10; step++) await touch.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x, y: from + (to - from) * step / 10 }] });
    await touch.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });

    // Assert: the page is sent the wheel that scrolls 40% of its 800 pixels
    // down, and no click, and the board under the screen did not move.
    expect(sent[0]).toEqual({ path: "/api/credentials/window", token: "fixture-token", body: { id: WINDOW, generation: "c".repeat(32) } });
    const scrolled = () => said.filter((message) => message.type === "mouse" && message.event === "mouseWheel").reduce((sum, message) => sum + Number(message.delta_y), 0);
    await expect.poll(scrolled).toBeGreaterThan(300);
    expect(scrolled()).toBeLessThan(340);
    expect(said.filter((message) => message.event === "mousePressed")).toEqual([]);
    expect((await screen.boundingBox())!.y).toBeCloseTo(box.y, 0);

    // Act: one finger taps the screen a quarter of the way across, half way
    // down.
    await touch.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: box.x + box.width / 4, y: box.y + box.height / 2 }] });
    await touch.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });

    // Assert: the tap is the one click the page is sent, where it was drawn.
    const clicks = () => said.filter((message) => message.event === "mousePressed" || message.event === "mouseReleased");
    await expect.poll(() => clicks().length).toBe(2);
    const [pressed, released] = clicks();
    expect(pressed).toMatchObject({ event: "mousePressed", button: "left", click_count: 1 });
    expect(released).toMatchObject({ event: "mouseReleased", button: "left", click_count: 1 });
    for (const click of [pressed, released]) {
      expect(click.x as number).toBeCloseTo(320, -1);
      expect(click.y as number).toBeCloseTo(400, -1);
    }
  });
});

// The Overlord, 2026-10-21, of a plain field that refused a client ID: "this
// is not a secret this is the client id, won't let me add it in command
// center input, fix for future sessions". The warning stays, with one tap to
// say the value is no secret and send it anyway.
const KEY_REFUSAL = { status: 400, json: { error: "MADE_UP_ACCOUNT_REF looks like a key, and this field sends its value to the goblin as plain text. Nothing was sent. If it is meant to be public, say so below. A secret goes only in a hidden field.", looks_like_key: true } };
const SECRET_REFUSAL = { status: 400, json: { error: "MADE_UP_ACCOUNT_REF holds a secret key, and this field sends its value to the goblin as plain text. Nothing was sent. A secret goes only in a hidden field." } };
const REFERENCE = "Zk3Qx9Lm2Vb7" + "Nc4Rt8Wy1Hs5" + "Jd6Fg0A";

test("a plain value refused as a key keeps its warning and offers to send it anyway, saying it is no secret", async ({ page }) => {
  // Arrange
  const sent: Sent[] = [];
  const answers = [KEY_REFUSAL, { status: 200, json: { id: REFERENCE_CARD, state: "open", saved: [], received: ["MADE_UP_ACCOUNT_REF"], replaced: [] } }];
  await page.route("**/api/credentials/**", async (route: Route) => {
    sent.push({ path: new URL(route.request().url()).pathname, token: await route.request().headerValue("X-CEO-Token"), body: route.request().postDataJSON() as Record<string, unknown> });
    await route.fulfill(answers.shift()!);
  });
  const card = await openCard(page, REFERENCE_CARD);
  const field = card.getByLabel("The account reference", { exact: true });
  const row = card.locator('[data-credential-name="MADE_UP_ACCOUNT_REF"]');

  // Act
  await field.fill(REFERENCE);
  await field.press("Enter");
  await expect(row.getByRole("alert")).toContainText("looks like a key, and this field sends its value to the goblin as plain text");
  await row.getByRole("button", { name: "It is not a secret: send it anyway" }).click();
  await expect.poll(() => sent.length).toBe(2);

  // Assert
  expect(sent[0].body).toEqual({ id: REFERENCE_CARD, generation: "d".repeat(32), values: { MADE_UP_ACCOUNT_REF: REFERENCE }, replace: [] });
  expect(sent[1].body).toEqual({ id: REFERENCE_CARD, generation: "d".repeat(32), values: { MADE_UP_ACCOUNT_REF: REFERENCE }, replace: [], not_secret: ["MADE_UP_ACCOUNT_REF"] });
  await expect(row).toContainText("Sent");
  await expect(row.getByRole("button", { name: "It is not a secret: send it anyway" })).toHaveCount(0);
});

test("a refusal that is not about a key offers no way past it, and typing again takes the offer away", async ({ page }) => {
  // Arrange
  const answers = [{ status: 400, json: { error: "MADE_UP_ACCOUNT_REF is empty." } }, KEY_REFUSAL];
  await page.route("**/api/credentials/**", (route: Route) => route.fulfill(answers.shift()!));
  const card = await openCard(page, REFERENCE_CARD);
  const field = card.getByLabel("The account reference", { exact: true });
  const row = card.locator('[data-credential-name="MADE_UP_ACCOUNT_REF"]');
  const offer = row.getByRole("button", { name: "It is not a secret: send it anyway" });

  // Act
  await field.fill("anything");
  await field.press("Enter");
  await expect(row.getByRole("alert")).toContainText("is empty");

  // Assert
  await expect(offer).toHaveCount(0);
  await field.press("Enter");
  await expect(offer).toBeVisible();
  await field.fill(REFERENCE + "x");
  await expect(offer).toHaveCount(0);
});

for (const [where, viewport] of [["in his window", { width: 1707, height: 1067 }], ["on a phone", { width: 390, height: 844 }]] as const) {
  // The Overlord, 2026-11-04: "the button saying send anyways is not a secret
  // was way off on the formatting. Like it had a bunch of extra space."
  test(`the refusal and its offer sit under the field ${where}, with no stray space`, async ({ page }, testInfo) => {
    // Arrange
    await page.route("**/api/credentials/**", (route: Route) => route.fulfill(KEY_REFUSAL));
    await page.setViewportSize(viewport);
    const card = await openCard(page, REFERENCE_CARD);
    const field = card.getByLabel("The account reference", { exact: true });
    const row = card.locator('[data-credential-name="MADE_UP_ACCOUNT_REF"]');
    const offer = row.getByRole("button", { name: "It is not a secret: send it anyway" });

    // Act
    await field.fill(REFERENCE);
    await field.press("Enter");
    await expect(offer).toBeVisible();
    await offer.scrollIntoViewIfNeeded();
    await card.screenshot({ path: testInfo.outputPath(`refusal-${viewport.width}.png`) });

    // Assert
    const [input, refusal, button] = await Promise.all([field.boundingBox(), row.getByRole("alert").boundingBox(), offer.boundingBox()]);
    const cell = await row.locator("td").evaluate((element) => { const box = element.getBoundingClientRect(); const style = getComputedStyle(element); return { right: box.right - parseFloat(style.paddingRight), bottom: box.bottom - parseFloat(style.paddingBottom) }; });
    expect(Math.abs(refusal!.x - input!.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(button!.x - input!.x)).toBeLessThanOrEqual(1);
    expect(refusal!.y - (input!.y + input!.height)).toBeLessThanOrEqual(8);
    expect(button!.y - (refusal!.y + refusal!.height)).toBeGreaterThanOrEqual(4);
    expect(button!.y - (refusal!.y + refusal!.height)).toBeLessThanOrEqual(8);
    expect(button!.height).toBeLessThanOrEqual(46);
    expect(button!.x + button!.width).toBeLessThanOrEqual(cell.right + 1);
    expect(cell.bottom - (button!.y + button!.height)).toBeLessThanOrEqual(1);
    const offCentre = await offer.evaluate((element) => {
      const range = document.createRange();
      range.selectNodeContents(element);
      const words = range.getBoundingClientRect();
      const box = element.getBoundingClientRect();
      return { down: Math.abs(words.top + words.bottom - box.top - box.bottom) / 2, across: Math.abs(words.left + words.right - box.left - box.right) / 2 };
    });
    expect(offCentre.down).toBeLessThanOrEqual(1.5);
    expect(offCentre.across).toBeLessThanOrEqual(1.5);
  });

  test(`a secret key's refusal says so under the field ${where}, and offers no way past it`, async ({ page }, testInfo) => {
    // Arrange
    await page.route("**/api/credentials/**", (route: Route) => route.fulfill(SECRET_REFUSAL));
    await page.setViewportSize(viewport);
    const card = await openCard(page, REFERENCE_CARD);
    const field = card.getByLabel("The account reference", { exact: true });
    const row = card.locator('[data-credential-name="MADE_UP_ACCOUNT_REF"]');

    // Act
    await field.fill(REFERENCE);
    await field.press("Enter");
    await expect(row.getByRole("alert")).toContainText("holds a secret key");
    await card.screenshot({ path: testInfo.outputPath(`secret-refusal-${viewport.width}.png`) });

    // Assert
    const [input, refusal] = await Promise.all([field.boundingBox(), row.getByRole("alert").boundingBox()]);
    expect(Math.abs(refusal!.x - input!.x)).toBeLessThanOrEqual(1);
    expect(refusal!.y - (input!.y + input!.height)).toBeLessThanOrEqual(8);
    await expect(row.getByRole("button", { name: "It is not a secret: send it anyway" })).toHaveCount(0);
  });

  test(`each step card fits ${where} with nothing cut off`, async ({ page }, testInfo) => {
    // Arrange
    await answer(page);
    await page.setViewportSize(viewport);

    for (const id of [CLICKS, INPUTS, WINDOW]) {
      // Act
      const card = await openCard(page, id);

      // Assert
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      await page.screenshot({ path: testInfo.outputPath(`step-card-${id.slice(-4)}-${viewport.width}.png`) });
      await card.locator(".credential-heading").hover();
      await page.mouse.wheel(0, 4000);
      await expect(card.getByRole("button", { name: "Something else?" })).toBeInViewport();
      expect(await card.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
      await page.screenshot({ path: testInfo.outputPath(`step-card-${id.slice(-4)}-${viewport.width}-end.png`) });
    }
  });
}

// The Overlord, 2026-10-17: "i sent a question from something else and it
// said in yellow text your words goes to... it should complete as sent".
test("his words from Something else? complete the step card as Sent, and History shows them with no warning", async ({ page }, testInfo) => {
  // Arrange
  await page.setViewportSize({ width: 1707, height: 1067 });
  const sent = await answer(page);
  const card = await openCard(page, INPUTS);
  await recordDoneCards(page);

  // Act
  await card.locator(".card-actions").getByRole("button", { name: "Something else?" }).click();
  const note = page.getByRole("dialog", { name: "Something else?" });
  await note.getByLabel("Your note").fill("which plan?");
  await note.getByRole("button", { name: "Send", exact: true }).click();
  await expect.poll(() => sent.length).toBe(1);
  await setCard(page, INPUTS, { state: "answered", reason: "which plan?", closed_at: "2026-10-14T23:45:00Z" });

  // Assert
  expect(sent[0]).toMatchObject({ path: "/api/credentials/close", body: { id: INPUTS, generation: "b".repeat(32), action: "answer", text: "which plan?" } });
  await expect(note).toBeHidden();
  await expect.poll(() => doneCards(page)).toContainEqual(expect.stringMatching(/^SentYou wrote: which plan\?/));
  await page.getByRole("button", { name: "Close the Command Center" }).click();
  const menu = page.locator(".command-center-menu");
  await menu.locator("> summary").click();
  await expect(menu.getByRole("region", { name: "Waiting on you" }).locator(".inbox-list li").filter({ hasText: "for acme-shop" })).toHaveCount(0);
  await menu.getByText("History").click();
  const row = menu.locator(".inbox-history .inbox-list > li").filter({ hasText: "for acme-shop" });
  await row.locator(".history-open").click();
  await expect(row.locator(".history-mark")).toHaveAttribute("aria-label", "You wrote: which plan?");
  await expect(row.locator(".history-detail > small").first()).toHaveText("You wrote: which plan?");
  await expect(page.locator(".notice")).toHaveCount(0);
  await menu.locator(".command-center-updates").screenshot({ path: testInfo.outputPath("step-card-answer-history.png") });
});

test("a refused answer from Something else? stays in his window in full, with his words, and no note on the card", async ({ page }) => {
  // Arrange
  const refusal = "Your answer goes to the goblin, so it is a few words of at most 4000 characters and holds no key. Nothing was sent.";
  await page.route("**/api/credentials/close", (route) => route.fulfill({ status: 400, json: { error: refusal } }));
  const card = await openCard(page, INPUTS);

  // Act
  await card.locator(".card-actions").getByRole("button", { name: "Something else?" }).click();
  const note = page.getByRole("dialog", { name: "Something else?" });
  await note.getByLabel("Your note").fill("which plan?");
  await note.getByRole("button", { name: "Send", exact: true }).click();

  // Assert
  await expect(note.getByRole("status").filter({ hasText: refusal })).toHaveText(refusal);
  await expect(note.getByLabel("Your note")).toHaveValue("which plan?");
  await expect(note.getByRole("button", { name: "Send", exact: true })).toBeEnabled();
  await expect(card.locator(".card-actions > .notice")).toHaveCount(0);
});
