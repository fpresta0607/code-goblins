import { doneCards, expect, recordDoneCards, servePages, test, type Locator, type Page, type Route } from "./site";

// The credential card in the Command Center: the Overlord pastes each value,
// and the board stores it in the project's credential scope, one row at a
// time. A value travels only in the body of its row's one save request;
// everything else names names.
const STRIPE = "cred-0123456789abcdef";
const STRIPE_GENERATION = "f".repeat(32);

// A value made at run time, so no literal in the repository looks like a key.
const canary = (prefix = "") => prefix + "canary" + crypto.randomUUID().replaceAll("-", "");

// How a Stripe test secret key starts, which the fixture's format hint for
// STRIPE_SECRET_KEY expects, so a paste of it is stored at once.
const TEST_KEY = "sk" + "_test_";

// What a value field shows for a value: one dot for each character.
const dots = (value: string) => "•".repeat(value.length);

// setByScript puts text in a field the way a script does, as an extension
// that fills forms would: it sets the value and says the field changed. No
// edit comes before it, unlike typing, pasting or Playwright's fill.
const setByScript = (field: Locator, value: string) => field.evaluate((element: HTMLInputElement, text) => {
  element.value = text;
  element.dispatchEvent(new Event("input", { bubbles: true }));
}, value);

interface Sent { path: string; token: string | null; body: unknown }

// answer records each board request the card sends and answers it with the
// next of answers, or 200 naming the names it stored.
async function answer(page: Page, answers: { status: number; json: unknown }[] = []): Promise<Sent[]> {
  const sent: Sent[] = [];
  await page.route("**/api/credentials/**", async (route: Route) => {
    const request = route.request();
    const body = request.postDataJSON();
    sent.push({ path: new URL(request.url()).pathname, token: await request.headerValue("X-CEO-Token"), body });
    await route.fulfill(answers.shift() || { status: 200, json: { id: STRIPE, state: "open", saved: Object.keys(body?.values || {}), replaced: [] } });
  });
  return sent;
}

async function openCard(page: Page, origin = "") {
  await page.goto(origin + "/tests/fixtures/credential-card.html");
  await page.getByRole("button", { name: "Open", exact: true }).click();
  const card = page.getByRole("dialog").locator(`[data-credential-request="${STRIPE}"]`);
  await expect(card).toBeVisible();
  return card;
}

for (const action of ["Grant", "Deny"] as const) {
  test(`a grant request shows its task, service and reason, and ${action} sends only the recorded card action`, async ({ page }, testInfo) => {
    // Arrange
    const sent: Sent[] = [];
    await page.route("**/api/connections/grant", async (route) => {
      const request = route.request();
      sent.push({ path: new URL(request.url()).pathname, token: await request.headerValue("X-CEO-Token"), body: request.postDataJSON() });
      await route.fulfill({ status: 200, json: {} });
    });
    await page.route("**/api/credentials/close", async (route) => {
      const request = route.request();
      sent.push({ path: new URL(request.url()).pathname, token: await request.headerValue("X-CEO-Token"), body: request.postDataJSON() });
      await route.fulfill({ status: 200, json: {} });
    });
    const card = await openCard(page);
    await page.evaluate((id) => window.board?.request(id, { names: [], existing: [], link: "", steps: [], grant_service: "stripe", task_generation: "g1" }), STRIPE);
    await expect(card.getByRole("heading", { name: "Grant stripe to add-billing" })).toBeVisible();
    await expect(card.getByText("Charge test cards in the billing tests")).toBeVisible();
    await expect(card.getByRole("button", { name: "Done", exact: true })).toHaveCount(0);
    expect(sent).toEqual([]);
    await recordDoneCards(page);
    await page.screenshot({ path: testInfo.outputPath("grant-card.png") });

    // Act
    await card.getByRole("button", { name: action, exact: true }).click();
    await expect.poll(() => sent.length).toBe(1);
    await page.evaluate(([id, state]) => window.board?.request(id, { state, closed_at: "2026-10-01T03:10:00Z" }), [STRIPE, action === "Grant" ? "granted" : "dismissed"]);

    // Assert
    expect(sent).toEqual([{ path: action === "Grant" ? "/api/connections/grant" : "/api/credentials/close", token: "fixture-token", body: action === "Grant"
      ? { task: "add-billing", generation: "g1", connection: "service:stripe", action: "grant", request: STRIPE, request_generation: STRIPE_GENERATION }
      : { id: STRIPE, generation: STRIPE_GENERATION, action: "dismiss" } }]);
    await expect.poll(() => doneCards(page)).toContainEqual(expect.stringMatching(action === "Grant" ? /^Granted/ : /^Denied/));
  });
}

test("a refused grant stays open with the reason and can be retried", async ({ page }) => {
  // Arrange
  await page.route("**/api/connections/grant", (route) => route.fulfill({ status: 409, json: { error: "Task restarted or was replaced. Refresh connections." } }));
  const card = await openCard(page);
  await page.evaluate((id) => window.board?.request(id, { names: [], existing: [], link: "", steps: [], grant_service: "stripe", task_generation: "g1" }), STRIPE);

  // Act
  await card.getByRole("button", { name: "Grant", exact: true }).click();

  // Assert
  await expect(card.getByText("Task restarted or was replaced. Refresh connections.")).toBeVisible();
  await expect(card.getByRole("button", { name: "Grant", exact: true })).toBeEnabled();
  await expect(card.getByRole("button", { name: "Deny", exact: true })).toBeEnabled();
});

for (const hasRefreshFailure of [false, true]) {
  test(`a recorded grant stays terminal in History${hasRefreshFailure ? " and keeps its refresh recovery instruction" : ""}`, async ({ page }, testInfo) => {
    // Arrange
    const sent = await answer(page);
    await page.route("**/api/connections/grant", (route) => route.fulfill({ status: 200, json: {} }));
    const card = await openCard(page);
    const reason = hasRefreshFailure ? "spawn: the record of add-billing changed as asked, but its auth.ps1 was not rewritten, so run goblins auth refresh add-billing: task cleanup is in progress" : "";
    await page.evaluate((id) => window.board?.request(id, { names: [], existing: [], link: "", steps: [], grant_service: "stripe", task_generation: "g1", expires_at: new Date(Date.now() + 86400000).toISOString() }), STRIPE);
    await recordDoneCards(page);
    await card.screenshot({ path: testInfo.outputPath("grant-card.png") });

    // Act
    await card.getByRole("button", { name: "Grant", exact: true }).click();
    await page.evaluate(({ id, reason }) => window.board?.request(id, { state: "granted", reason, closed_at: new Date().toISOString() }), { id: STRIPE, reason });

    // Assert
    const outcome = "Granted stripe to add-billing" + (reason ? ". " + reason : "");
    await expect.poll(() => doneCards(page)).toContainEqual(expect.stringContaining("Granted" + outcome));
    await page.getByRole("button", { name: "Close the Command Center" }).click();
    const menu = page.locator(".command-center-menu");
    await menu.locator("> summary").click();
    await menu.getByText("History").click();
    const row = menu.locator(".inbox-history .inbox-list > li").filter({ hasText: "Grant stripe to add-billing" });
    await row.locator(".history-open").click();
    await expect(row.locator(".history-detail > small").first()).toHaveText(outcome);
    const change = row.locator(".history-change");
    await expect(change).toHaveAttribute("aria-disabled", "true");
    await expect(change).toHaveAccessibleDescription("Its service was granted");
    await expect(row.locator(".history-detail")).toContainText("Its service was granted");
    await expect(change).toHaveAccessibleName(/^Nothing to change:/);
    await change.evaluate((element: HTMLButtonElement) => element.click());
    expect(sent).toEqual([]);
    await menu.locator(".command-center-updates").screenshot({ path: testInfo.outputPath("grant-history.png") });
  });
}

// paste puts text on the clipboard and pastes it into a field with Ctrl+V,
// as he does.
async function paste(page: Page, field: Locator, text: string) {
  await page.evaluate((value) => navigator.clipboard.writeText(value), text);
  await field.click();
  await page.keyboard.press("Control+V");
}

test.beforeEach(async ({ context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
});

test("a pasted value is stored at once, going only to the save endpoint with the board's token, and is never shown or logged again", async ({ page }) => {
  // Arrange
  const value = canary(TEST_KEY);
  const logged: string[] = [];
  page.on("console", (entry) => logged.push(entry.text()));
  const elsewhere: string[] = [];
  page.on("request", (request) => { if (!request.url().endsWith("/api/credentials/save")) elsewhere.push(request.url() + " " + (request.postData() || "")); });
  const sent = await answer(page);
  const card = await openCard(page);
  const row = card.locator('[data-credential-name="STRIPE_SECRET_KEY"]');
  let markupWhilePasted = "";
  page.on("request", (request) => { if (request.url().endsWith("/api/credentials/save")) void page.content().then((markup) => { markupWhilePasted = markup; }, () => {}); });

  // Act
  await paste(page, card.getByLabel("Value for STRIPE_SECRET_KEY"), value);

  // Assert
  await expect.poll(() => sent.length).toBe(1);
  expect(sent).toEqual([{ path: "/api/credentials/save", token: "fixture-token", body: { id: STRIPE, generation: STRIPE_GENERATION, values: { STRIPE_SECRET_KEY: value }, replace: [] } }]);
  await expect(row).toHaveAttribute("data-state", "saved");
  await expect(row).toContainText("Stored");
  await expect(row.locator("input")).toHaveCount(0);
  expect(markupWhilePasted).not.toContain(value);
  expect(await page.content()).not.toContain(value);
  expect(logged.join("\n")).not.toContain(value);
  expect(elsewhere.join("\n")).not.toContain(value);
});

test("a value field never holds the value: it shows one dot for each character, and is no password field", async ({ page }) => {
  // Arrange
  const value = canary();
  await answer(page);
  const card = await openCard(page);
  const field = card.getByLabel("Value for STRIPE_SECRET_KEY");

  // Act
  await field.click();
  await page.keyboard.insertText(value);

  // Assert
  await expect(field).toHaveValue(dots(value));
  for (const [attribute, expected] of [["type", "text"], ["autocomplete", "off"], ["spellcheck", "false"]]) await expect(field).toHaveAttribute(attribute, expected);
  for (const attribute of ["name", "id"]) await expect(field).not.toHaveAttribute(attribute);
  await expect(card.getByRole("button", { name: "Store STRIPE_SECRET_KEY" })).toBeEnabled();
});

test("typing, deleting, cutting and replacing a selection edit the hidden value as they would any field, and Enter stores it", async ({ page }) => {
  // Arrange
  const sent = await answer(page);
  const card = await openCard(page);
  const field = card.getByLabel("Value for STRIPE_SECRET_KEY");

  // Act
  await field.click();
  await page.keyboard.type("abcdefgh");
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("Backspace");
  await page.keyboard.press("Home");
  await page.keyboard.press("Delete");
  await page.keyboard.type("Z");
  await page.keyboard.press("Shift+End");
  await page.keyboard.type("9xy");
  await page.keyboard.press("Shift+ArrowLeft");
  await page.keyboard.press("Control+X");
  await page.keyboard.press("Control+Z");
  const shown = await field.inputValue();
  await page.keyboard.press("Enter");

  // Assert
  expect(shown).toBe(dots("Z9x"));
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0].body).toMatchObject({ values: { STRIPE_SECRET_KEY: "Z9x" } });
});

test("copying out of a value field copies dots, never the value", async ({ page }) => {
  // Arrange
  const value = canary();
  await answer(page);
  const card = await openCard(page);
  const field = card.getByLabel("Value for STRIPE_SECRET_KEY");
  await field.click();
  await page.keyboard.insertText(value);

  // Act
  await page.keyboard.press("Control+A");
  await page.keyboard.press("Control+C");

  // Assert
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(dots(value));
});

test("text that reaches a field itself, from a script that sets it or a composition, is taken out of it at once", async ({ page }) => {
  // Arrange
  const value = canary();
  const sent = await answer(page);
  const card = await openCard(page);
  const field = card.getByLabel("Value for STRIPE_SECRET_KEY");
  const devtools = await page.context().newCDPSession(page);

  // Act
  await setByScript(field, value);
  const afterScript = await field.inputValue();
  await field.press("End");
  await devtools.send("Input.imeSetComposition", { text: "e", selectionStart: 1, selectionEnd: 1 });
  await devtools.send("Input.insertText", { text: "é" });
  const afterComposition = await field.inputValue();
  await field.press("Enter");

  // Assert
  expect(afterScript).toBe(dots(value));
  expect(afterComposition).toBe(dots(value + "é"));
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0].body).toMatchObject({ values: { STRIPE_SECRET_KEY: value + "é" } });
});

test("a composition he abandons leaves the value as it was, and a script that sets the field later still replaces all of it", async ({ page }) => {
  // Arrange
  const first = canary();
  const second = canary();
  const sent = await answer(page);
  const card = await openCard(page);
  const field = card.getByLabel("Value for STRIPE_SECRET_KEY");
  const devtools = await page.context().newCDPSession(page);
  await field.click();
  await page.keyboard.insertText(first);

  // Act
  await devtools.send("Input.imeSetComposition", { text: "e", selectionStart: 1, selectionEnd: 1 });
  await devtools.send("Input.imeSetComposition", { text: "", selectionStart: 0, selectionEnd: 0 });
  const afterAbandon = await field.inputValue();
  await setByScript(field, second);
  await field.press("Enter");

  // Assert
  expect(afterAbandon).toBe(dots(first));
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0].body).toMatchObject({ values: { STRIPE_SECRET_KEY: second } });
});

test("a script that leaves dots in a field cannot be read, so the field is emptied and nothing can be stored", async ({ page }) => {
  // Arrange
  const value = canary();
  await answer(page);
  const card = await openCard(page);
  const field = card.getByLabel("Value for STRIPE_SECRET_KEY");
  await field.click();
  await page.keyboard.insertText(value);

  // Act
  await setByScript(field, dots(value) + "tail");

  // Assert
  await expect(field).toHaveValue("");
  await expect(card.getByRole("button", { name: "Store STRIPE_SECRET_KEY" })).toHaveCount(0);
});

test("dots cut out of one value field and pasted into another are refused, and the field says to copy the value again", async ({ page }) => {
  // Arrange
  const value = canary();
  const sent = await answer(page);
  const card = await openCard(page);
  const first = card.getByLabel("Value for STRIPE_SECRET_KEY");
  const second = card.getByLabel("Value for STRIPE_WEBHOOK_SECRET");
  await first.click();
  await page.keyboard.insertText(value);

  // Act
  await page.keyboard.press("Control+A");
  await page.keyboard.press("Control+X");
  await second.click();
  await page.keyboard.press("Control+V");

  // Assert
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(dots(value));
  await expect(second).toHaveValue("");
  await expect(card.getByText("That paste was the hidden dots, not the value.", { exact: true })).toBeVisible();
  expect(sent).toEqual([]);
});

test("a name the scope already holds is replaced only once he confirms, and the pasted value waits in its field meanwhile", async ({ page }) => {
  // Arrange
  const value = canary();
  const sent = await answer(page);
  const card = await openCard(page);
  const field = card.getByLabel("Value for STRIPE_WEBHOOK_SECRET");
  await expect(card.locator('[data-credential-name="STRIPE_WEBHOOK_SECRET"]')).toHaveAttribute("data-state", "held");

  // Act
  await paste(page, field, value);
  const question = page.getByRole("dialog", { name: "Replace a stored credential?" });
  await expect(question).toContainText("STRIPE_WEBHOOK_SECRET already has a value for precisiondocs");
  await question.getByRole("button", { name: "Cancel" }).click();
  const afterCancel = sent.length;
  await expect(field).toHaveValue(dots(value));
  await card.getByRole("button", { name: "Store STRIPE_WEBHOOK_SECRET" }).click();
  await page.getByRole("dialog", { name: "Replace a stored credential?" }).getByRole("button", { name: "Replace and save" }).click();

  // Assert
  expect(afterCancel).toBe(0);
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0].body).toEqual({ id: STRIPE, generation: STRIPE_GENERATION, values: { STRIPE_WEBHOOK_SECRET: value }, replace: ["STRIPE_WEBHOOK_SECRET"] });
});

test("when the board finds a name stored since the card last looked, the card asks before replacing it", async ({ page }) => {
  // Arrange
  const value = canary();
  const sent = await answer(page, [{ status: 409, json: { error: "STRIPE_SECRET_KEY already holds a value for precisiondocs; confirm replacing it.", existing: ["STRIPE_SECRET_KEY"] } }]);
  const card = await openCard(page);

  // Act
  await card.getByLabel("Value for STRIPE_SECRET_KEY").fill(value);
  await card.getByLabel("Value for STRIPE_SECRET_KEY").press("Enter");
  await page.getByRole("dialog", { name: "Replace a stored credential?" }).getByRole("button", { name: "Replace and save" }).click();

  // Assert
  await expect.poll(() => sent.length).toBe(2);
  expect(sent.map((request) => request.body)).toEqual([
    { id: STRIPE, generation: STRIPE_GENERATION, values: { STRIPE_SECRET_KEY: value }, replace: [] },
    { id: STRIPE, generation: STRIPE_GENERATION, values: { STRIPE_SECRET_KEY: value }, replace: ["STRIPE_SECRET_KEY"] },
  ]);
});

// The live STRIPE_TEST_SECRET_KEY once arrived as a single character and
// still showed stored: the board now refuses a value of the wrong shape.
test("a value the board refuses says why on its row, which stays open with its field empty and no check", async ({ page }) => {
  // Arrange
  const refusal = "STRIPE_SECRET_KEY does not start with sk_ or rk_, so it is not a Stripe secret key. Nothing was stored.";
  const sent = await answer(page, [{ status: 400, json: { error: refusal } }]);
  const card = await openCard(page);
  const row = card.locator('[data-credential-name="STRIPE_SECRET_KEY"]');

  // Act
  await paste(page, card.getByLabel("Value for STRIPE_SECRET_KEY"), canary(TEST_KEY));

  // Assert
  await expect.poll(() => sent.length).toBe(1);
  await expect(row.getByRole("alert")).toHaveText(refusal);
  await expect(row).toHaveAttribute("data-state", "needed");
  await expect(card.getByLabel("Value for STRIPE_SECRET_KEY")).toHaveValue("");
  await expect(row.getByRole("img", { name: "Not stored yet" })).toBeVisible();
});

test("a pasted value its format hint warns about waits for his Enter instead of storing at once", async ({ page }) => {
  // Arrange
  const sent = await answer(page);
  const card = await openCard(page);
  const field = card.getByLabel("Value for STRIPE_SECRET_KEY");

  // Act
  await paste(page, field, canary("sk" + "_live_"));
  await expect(card.locator('[data-credential-name="STRIPE_SECRET_KEY"] .credential-warning')).toHaveText(/use a restricted rk_live_ key/);
  const beforeEnter = sent.length;
  await field.press("Enter");

  // Assert
  expect(beforeEnter).toBe(0);
  await expect.poll(() => sent.length).toBe(1);
});

// CEO decision 3624: Run and the card behave the same.
test("Run opens a terminal on this PC for the names the scope does not hold, and asks before one that types a stored name", async ({ page }) => {
  // Arrange
  const sent = await answer(page);
  const card = await openCard(page);

  // Act
  const lines = await card.locator(".credential-terminal code").allTextContents();
  await card.getByRole("button", { name: "Run in a terminal on this PC" }).click();
  await expect.poll(() => sent.length).toBe(1);
  await page.evaluate((id) => window.board?.request(id, { saved: ["STRIPE_SECRET_KEY"], typed: ["STRIPE_SECRET_KEY"] }), STRIPE);
  await card.getByRole("button", { name: "Run in a terminal on this PC" }).click();
  await page.getByRole("dialog", { name: "Replace a stored credential?" }).getByRole("button", { name: "Replace and run" }).click();

  // Assert
  expect(lines).toEqual(["goblins auth store --project precisiondocs STRIPE_SECRET_KEY"]);
  await expect.poll(() => sent.length).toBe(2);
  expect(sent.map((request) => [request.path, request.body])).toEqual([
    ["/api/credentials/terminal", { id: STRIPE, generation: STRIPE_GENERATION, replace: [] }],
    ["/api/credentials/terminal", { id: STRIPE, generation: STRIPE_GENERATION, replace: ["STRIPE_WEBHOOK_SECRET"] }],
  ]);
});

test("while the request's terminal is open the card says so and takes no value or second terminal", async ({ page }) => {
  // Arrange
  await answer(page);
  const card = await openCard(page);

  // Act
  await page.evaluate((id) => window.board?.runs([{ id: "credential-1", identity: "c".repeat(64), title: "Type STRIPE_SECRET_KEY", shell: "powershell", state: "running", created_at: "2026-10-01T03:10:00Z", credential_request: id, credential_names: ["STRIPE_SECRET_KEY"] }]), STRIPE);

  // Assert
  await expect(card.getByRole("status")).toContainText("A terminal is open on this PC");
  await expect(card.getByLabel("Value for STRIPE_SECRET_KEY")).toBeDisabled();
  await expect(card.getByRole("button", { name: "Run in a terminal on this PC" })).toBeDisabled();
});

// The terminal runs on the card itself, where he types each value, on the
// board on this PC.
test("the request's terminal runs on its card, where he types each value", async ({ page }) => {
  // Arrange
  const views: string[] = [];
  await page.routeWebSocket("**/api/terminal/native?*", (socket) => {
    views.push(socket.url());
    socket.send(JSON.stringify({ type: "history", bytes: 0 }));
  });
  await answer(page);
  const card = await openCard(page);

  // Act
  await page.evaluate((id) => window.board?.runs([{ id: "credential-1", identity: "c".repeat(64), title: "Type STRIPE_SECRET_KEY", shell: "powershell", state: "running", terminal: true, created_at: "2026-10-01T03:10:00Z", credential_request: id, credential_names: ["STRIPE_SECRET_KEY"] }]), STRIPE);

  // Assert
  await expect(card.locator(".credential-terminal-open")).toContainText("Type each value in the terminal below");
  await expect(card.getByRole("region", { name: "Terminal of Type STRIPE_SECRET_KEY" })).toBeVisible();
  await expect.poll(() => views.map((url) => new URL(url).searchParams.get("run"))).toContain("credential-1");
  await expect(card.getByLabel("Value for STRIPE_SECRET_KEY")).toBeDisabled();
});

// Whether he pasted each value in the card or typed them in its terminal,
// the request closes once every value is stored, and the card finishes as
// every other command does: it says so and the next item follows by itself.
for (const route of ["card", "terminal"] as const) {
  test("once every value is stored in the " + route + " the Command Center says Stored and moves on by itself, never leaving a card whose only way on is Skip", async ({ page }) => {
    // Arrange
    await answer(page);
    const card = await openCard(page);
    await recordDoneCards(page);

    // Act
    if (route === "card") await paste(page, card.getByLabel("Value for STRIPE_SECRET_KEY"), canary(TEST_KEY));
    else await page.evaluate((id) => window.board?.runs([{ id: "credential-1", identity: "c".repeat(64), title: "Type STRIPE_SECRET_KEY", shell: "powershell", state: "running", created_at: "2026-10-01T03:10:00Z", credential_request: id, credential_names: ["STRIPE_SECRET_KEY"] }]), STRIPE);
    await page.evaluate(([id, typed]) => {
      window.board?.runs([]);
      window.board?.request(id, { state: "saved", saved: ["STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"], replaced: ["STRIPE_WEBHOOK_SECRET"], typed: typed ? ["STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"] : [], closed_at: "2026-10-01T03:20:00Z" });
    }, [STRIPE, route === "terminal"] as const);

    // Assert
    await expect.poll(() => doneCards(page)).toContainEqual(expect.stringMatching(/^Stored.*Saved STRIPE_SECRET_KEY and STRIPE_WEBHOOK_SECRET for precisiondocs/));
    await expect(page.getByRole("dialog").locator('[data-credential-request="cred-fedcba9876543210"]')).toBeVisible();
    await expect(card).toHaveCount(0);
  });
}

// "we just has a an issue where enter and replace of as ecret with two keys
// completed the card with one key still elft" (the Overlord, 2026-12-01,
// #3029). Enter in one key's field saves that key alone, and the card stays
// open, naming the key still needed, whether he saved the new key first or
// replaced the stored one first, until the board says both are saved.
for (const first of ["new", "replace"] as const) {
  test("a two-key card stays open after Enter " + (first === "new" ? "on its new key" : "replaces its stored key") + ", names the key still needed, and finishes only once both are saved", async ({ page }) => {
    // Arrange
    const sent = await answer(page);
    const card = await openCard(page);
    await recordDoneCards(page);
    const [name, other] = first === "new" ? ["STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"] : ["STRIPE_WEBHOOK_SECRET", "STRIPE_SECRET_KEY"];
    const replaced = first === "replace" ? ["STRIPE_WEBHOOK_SECRET"] : [];
    await expect(card.locator(".credential-still-needed")).toHaveCount(0);

    // Act
    await card.getByLabel("Value for " + name).click();
    await page.keyboard.insertText(canary(TEST_KEY));
    await card.getByLabel("Value for " + name).press("Enter");
    if (first === "replace") await page.getByRole("dialog", { name: "Replace a stored credential?" }).getByRole("button", { name: "Replace and save" }).click();
    await expect.poll(() => sent.length).toBe(1);
    await page.evaluate(([id, saved, replace]) => window.board?.request(id, { saved, replaced: replace }), [STRIPE, [name], replaced] as const);

    // Assert
    expect(Object.keys((sent[0].body as { values: Record<string, string> }).values)).toEqual([name]);
    await expect(card.locator(`[data-credential-name="${name}"]`)).toHaveAttribute("data-state", "saved");
    await expect(card.locator(`[data-credential-name="${other}"]`)).toHaveAttribute("data-state", other === "STRIPE_WEBHOOK_SECRET" ? "held" : "needed");
    await expect(card.getByLabel("Value for " + other)).toBeEditable();
    await expect(card.locator(".credential-still-needed")).toHaveText("Still needed: " + other);
    expect(await doneCards(page)).toEqual([]);

    // Act: the other key, then the board's word that both are saved.
    await paste(page, card.getByLabel("Value for " + other), canary(other === "STRIPE_WEBHOOK_SECRET" ? "whsec" + "_" : TEST_KEY));
    if (first === "new") await page.getByRole("dialog", { name: "Replace a stored credential?" }).getByRole("button", { name: "Replace and save" }).click();
    await expect.poll(() => sent.length).toBe(2);
    await expect(card).toBeVisible();
    await page.evaluate((id) => window.board?.request(id, { state: "saved", saved: ["STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"], replaced: ["STRIPE_WEBHOOK_SECRET"], closed_at: "2026-10-01T03:20:00Z" }), STRIPE);

    // Assert
    await expect.poll(() => doneCards(page)).toContainEqual(expect.stringMatching(/^Stored.*Saved STRIPE_SECRET_KEY and STRIPE_WEBHOOK_SECRET for precisiondocs/));
    await expect(card).toHaveCount(0);
  });
}

// A key stored after the card was filed, as the card's copied goblins auth
// store line does without telling the board, counts as done: its row says it
// was stored outside the card, no Replace is asked, and saving the other key
// finishes the card (#3029).
test("a two-key card filed with neither key held counts a key stored outside it as done, and finishes once the other is saved", async ({ page }) => {
  // Arrange
  const sent = await answer(page);
  const card = await openCard(page);
  await recordDoneCards(page);
  await page.evaluate((id) => window.board?.request(id, { existing: [], held: [] }), STRIPE);

  // Act: the board finds the secret key stored after filing.
  await page.evaluate((id) => window.board?.request(id, { existing: ["STRIPE_SECRET_KEY"] }), STRIPE);

  // Assert
  await expect(card.locator('[data-credential-name="STRIPE_SECRET_KEY"]')).toHaveAttribute("data-state", "saved");
  await expect(card.locator('[data-credential-name="STRIPE_SECRET_KEY"]')).toContainText("stored outside the card");
  await expect(card.locator(".credential-still-needed")).toHaveText("Still needed: STRIPE_WEBHOOK_SECRET");

  // Act
  const value = canary("whsec" + "_");
  await paste(page, card.getByLabel("Value for STRIPE_WEBHOOK_SECRET"), value);
  await expect.poll(() => sent.length).toBe(1);
  await page.evaluate((id) => window.board?.request(id, { state: "saved", saved: ["STRIPE_WEBHOOK_SECRET"], closed_at: "2026-10-01T03:20:00Z" }), STRIPE);

  // Assert
  expect(sent[0].body).toEqual({ id: STRIPE, generation: STRIPE_GENERATION, values: { STRIPE_WEBHOOK_SECRET: value }, replace: [] });
  await expect(page.getByRole("dialog", { name: "Replace a stored credential?" })).toHaveCount(0);
  await expect.poll(() => doneCards(page)).toContainEqual(expect.stringMatching(/^Stored.*Saved STRIPE_WEBHOOK_SECRET for precisiondocs/));
});

// A fetch never replaces a stored key, so once the only keys still needed are
// ones the scope held before, the card hides Fetch it for me: he pastes the
// new value and confirms Replace (CEO decision 1030723).
test("a two-key card hides Fetch it for me once only its stored key is still needed, and takes that key by paste and Replace", async ({ page }) => {
  // Arrange
  const sent = await answer(page);
  const card = await openCard(page);
  const fetch = card.locator(".credential-fetch");
  await page.evaluate((id) => window.board?.request(id, { fetch: { provider: "Stripe", login: "PrecisionDocs", names: ["STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET"], state: "", reason: "" } }), STRIPE);
  await expect(fetch.getByRole("button", { name: "Fetch it for me" })).toBeVisible();

  // Act: the fetch stores the new key and leaves the stored one.
  await page.evaluate((id) => window.board?.request(id, { saved: ["STRIPE_SECRET_KEY"], fetched: ["STRIPE_SECRET_KEY"] }), STRIPE);

  // Assert
  await expect(fetch).toHaveCount(0);
  await expect(card.locator('[data-credential-name="STRIPE_WEBHOOK_SECRET"]')).toHaveAttribute("data-state", "held");
  await expect(card.locator(".credential-still-needed")).toHaveText("Still needed: STRIPE_WEBHOOK_SECRET");

  // Act
  const value = canary("whsec" + "_");
  await paste(page, card.getByLabel("Value for STRIPE_WEBHOOK_SECRET"), value);
  await page.getByRole("dialog", { name: "Replace a stored credential?" }).getByRole("button", { name: "Replace and save" }).click();

  // Assert
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0].body).toEqual({ id: STRIPE, generation: STRIPE_GENERATION, values: { STRIPE_WEBHOOK_SECRET: value }, replace: ["STRIPE_WEBHOOK_SECRET"] });
});

test("a board opened from another machine shows no value field and no Run, only the commands to copy", async ({ page }) => {
  // Arrange: the board takes values only under 127.0.0.1, localhost or ::1,
  // and this origin is none of them.
  const elsewhere = "https://board.test";
  await servePages(page.context(), elsewhere);
  await answer(page);

  // Act
  const card = await openCard(page, elsewhere);

  // Assert
  await expect(card).toContainText("Values can only be typed on the board on your PC");
  await expect(card.locator("input")).toHaveCount(0);
  await expect(card.getByRole("button", { name: "Run in a terminal on this PC" })).toHaveCount(0);
  await expect(card.getByRole("button", { name: "Copy the commands" })).toBeVisible();
  await expect(card.locator('[data-credential-name="STRIPE_WEBHOOK_SECRET"]')).toContainText("Stored before: saving replaces it");
});

// The Overlord, 2026-10-29, with a picture of a grant card on his phone: "I
// should be allowed to grant service access from my phone and command center,
// shouldn't just be from the PC." He chose to allow it as it is. On his phone,
// at its width and off the PC, a service grant card offers Grant and Deny,
// and a card that asks for typed values still keeps them to the PC.
test("a phone off the PC grants or denies a service, and still types no values", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });
  const elsewhere = "https://board.test";
  await servePages(page.context(), elsewhere);
  await answer(page);
  const granted: unknown[] = [];
  await page.route("**/api/connections/grant", (route) => { granted.push(route.request().postDataJSON()); return route.fulfill({ status: 200, json: {} }); });
  const card = await openCard(page, elsewhere);
  await expect(card).toContainText("Values can only be typed on the board on your PC");

  // Act
  await page.evaluate((id) => window.board?.request(id, { names: [], plain: [], existing: [], link: "", steps: [], grant_service: "stripe", task_generation: "g1" }), STRIPE);

  // Assert
  await expect(card.getByRole("heading", { name: "Grant stripe to add-billing" })).toBeVisible();
  await expect(card.locator(".credential-remote")).toHaveCount(0);
  await expect(card.getByRole("button", { name: "Deny", exact: true })).toBeEnabled();
  const grant = card.getByRole("button", { name: "Grant", exact: true });
  await expect(grant).toBeEnabled();
  await expect(grant).toBeInViewport();

  // Act
  await grant.click();

  // Assert
  await expect.poll(() => granted).toEqual([{ task: "add-billing", generation: "g1", connection: "service:stripe", action: "grant", request: STRIPE, request_generation: STRIPE_GENERATION }]);
});

test("the header gives the steps to get the values numbered in order, the page to open first, each starting with a capital", async ({ page }) => {
  // Arrange
  await answer(page);

  // Act
  const card = await openCard(page);
  const list = card.getByRole("list", { name: "How to get them" });
  const steps = list.getByRole("listitem");

  // Assert
  await expect(steps).toHaveText(["Open dashboard.stripe.com/test/apikeys", "Sign in to the shop's Stripe account", "Reveal the test secret key and copy it"]);
  expect(await list.evaluate((element) => [element.tagName, getComputedStyle(element).listStyleType])).toEqual(["OL", "decimal"]);
  await expect(steps.first().getByRole("link")).toHaveAttribute("href", "https://dashboard.stripe.com/test/apikeys");
});

test("a card says where its values go and which services also read a row, and a stored row says how it was stored", async ({ page }) => {
  // Arrange
  await answer(page);
  const card = await openCard(page);
  const row = card.locator('[data-credential-name="STRIPE_SECRET_KEY"]');
  await expect(card.locator(".credential-where")).toHaveText("Goes to the precisiondocs vault for its goblins");
  await expect(row.locator(".credential-readers")).toHaveText("Also read by the stripe service");
  await expect(row.getByRole("img", { name: "Not stored yet" })).toBeVisible();
  await expect(card.getByLabel("Value for STRIPE_WEBHOOK_SECRET")).toHaveAttribute("placeholder", "Paste a new one to replace it");

  // Act
  await page.evaluate((id) => window.board?.request(id, { saved: ["STRIPE_SECRET_KEY"], typed: ["STRIPE_SECRET_KEY"] }), STRIPE);

  // Assert
  await expect(row).toHaveAttribute("data-state", "saved");
  await expect(row.locator(".credential-stored")).toContainText("Stored");
  await expect(row.locator(".credential-stored .muted")).toHaveText("typed in the terminal");
  await expect(row.locator("input")).toHaveCount(0);
});

test("a request whose values also go to an env file says so above its rows", async ({ page }) => {
  // Arrange
  await answer(page);
  await openCard(page);

  // Act
  await page.getByRole("dialog").getByRole("button", { name: "Back", exact: true }).click();
  const where = page.getByRole("dialog").locator('[data-credential-request="cred-fedcba9876543210"] .credential-where');

  // Assert
  await expect(where).toHaveText("Goes to the precisiondocs vault for its goblins, and into .env.docker.local");
});

test("an expired request says it is closed, with why beside it, takes nothing, and names no key still needed", async ({ page }) => {
  // Arrange: one of its two keys saved, so the open card names the other.
  await answer(page);
  const card = await openCard(page);
  await page.evaluate((id) => window.board?.request(id, { saved: ["STRIPE_SECRET_KEY"] }), STRIPE);
  await expect(card.locator(".credential-still-needed")).toHaveText("Still needed: STRIPE_WEBHOOK_SECRET");

  // Act
  await page.evaluate((id) => window.board?.request(id, { state: "expired", reason: "Nobody saved it within 24 hours.", closed_at: "2026-10-02T03:00:00Z" }), STRIPE);

  // Assert
  await expect(card.locator(".credential-outcome strong")).toHaveText("Closed");
  await expect(card.locator(".credential-outcome .muted")).toHaveText("Nobody saved it within 24 hours.");
  await expect(card.locator("input")).toHaveCount(0);
  await expect(card.getByRole("button", { name: "Run in a terminal on this PC" })).toHaveCount(0);
  await expect(card.locator(".credential-still-needed")).toHaveCount(0);
});

// He had to scroll a five column table that was clipped at his window: the
// card is now a Name and a Value column and nothing else.
for (const [size, viewport, scale] of [["his window", { width: 1707, height: 1067 }, 1.5], ["a phone's width", { width: 390, height: 844 }, 3]] as const) {
  test.describe(size, () => {
    test.use({ viewport, deviceScaleFactor: scale });

    test("at " + size + " the table is a Name and a Value column that fits the card with nothing cut off and no sideways scrolling", async ({ page }) => {
      // Arrange
      await answer(page);

      // Act
      const card = await openCard(page);
      const fit = await card.evaluate((element) => {
        const box = element.getBoundingClientRect();
        const table = element.querySelector("table")!;
        const inside = (part: Element) => { const own = part.getBoundingClientRect(); return own.left >= box.left - 0.5 && own.right <= box.right + 0.5; };
        const dialog = element.closest("dialog")!;
        return {
          headers: [...table.querySelectorAll("thead th")].map((header) => header.textContent),
          cells: [...table.querySelectorAll("tbody tr")].map((row) => row.children.length),
          scrolls: dialog.scrollWidth > dialog.clientWidth || element.scrollWidth > element.clientWidth,
          clipped: [...table.querySelectorAll("tbody th, tbody td, input")].filter((part) => !inside(part) || part.scrollWidth > part.clientWidth + 1).length,
        };
      });

      // Assert
      expect(fit.headers).toEqual(["Name", "Value"]);
      expect(fit.cells).toEqual([2, 2]);
      expect(fit.scrolls).toBe(false);
      expect(fit.clipped).toBe(0);
      await expect(card).not.toContainText(/Saved to|Used for|Get it here|Each value is saved only/i);
    });
  });
}

// The theme of 1 October 2026 dropped tokens the card still read, and its
// borders and backgrounds went with them without a test saying so.
test("every style token the card reads is one the board's theme defines", async ({ page }) => {
  // Arrange
  await answer(page);
  const card = await openCard(page);

  // Act
  const tokens = await card.evaluate((element) => {
    const defined = getComputedStyle(element);
    const sheet = [...document.styleSheets].find((candidate) => [...candidate.cssRules].some((rule) => rule.cssText.includes(".credential-table")));
    const read = new Set<string>();
    for (const rule of sheet?.cssRules || []) for (const found of rule.cssText.matchAll(/var\((--[\w-]+)/g)) read.add(found[1]);
    return { read: read.size, missing: [...read].filter((token) => !defined.getPropertyValue(token).trim()) };
  });

  // Assert
  expect(tokens.read).toBeGreaterThan(5);
  expect(tokens.missing).toEqual([]);
});
