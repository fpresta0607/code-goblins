import { expect, test, type Page, type TestInfo } from "./site";
import { box, card, field, GOBLIN, NAME, open, openGoblin, OTHER, PAGE, reportSession, snapshot, typed, type Relay } from "./session-board";

// The Overlord, 2026-12-01: "Goblins chat terminal interrupts, send now and
// delete/close of queed message is supper choppy and slow" (#3030). Each of
// those presses showed nothing until the supervisor had answered it and the
// board's next snapshot or the session's record had caught up, then changed
// in steps: Cancel greyed its row's buttons, took them away once answered,
// and took the row away only with the snapshot; Send now greyed its button
// and changed nothing else until the harness took the message; Stop changed
// nothing until the session's record said the turn ended. Each press now
// shows its result in the frame after it, holds it while the supervisor and
// the harness work, and settles on what they say, with no step back.
//
// The supervisor here answers in the time it took on the stand-in harnesses
// (internal/supervisor's fixtures, 2026-12-01: Send now on a message Claude
// Code holds 61 ms, Cancel of one 438 ms, a message the board holds 7 ms),
// or is held busy, as a press is while it waits out a delivery's try for up
// to 10 s. The stand-in harness takes HARNESS_MS to show in its record what
// a key did, as a turn takes to stop.
const AT_ONCE_MS = 100;
// How long a Send now the supervisor took reads Sending while its message
// still waits (queued-presses.ts).
const SEND_NOW_SETTLE_MS = 2000;
// How long Stop reads Stopping after his last press while the turn runs on
// (stopping-turns.ts).
const STOP_WAIT_MS = 4000;
const ANSWER_MS: Record<string, { now: number; withdraw: number }> = { claude: { now: 61, withdraw: 438 }, codex: { now: 12, withdraw: 7 } };
const HARNESS_MS = 600;
const HARNESSES = ["claude", "codex"] as const;

const SINCE = "2026-10-22T09:01:00Z";
const words = "hold the merge until the gate lets go";
// A message his goblin's harness holds in its own queue, typed into its turn,
// which Claude Code and Codex both take at once on their send-now key.
const held = (fields: Record<string, unknown> = {}) => ({
  id: "q1", kind: "message", task_id: GOBLIN.id, generation: GOBLIN.generation, status: "running", text: words,
  message: "Queued in the goblin's session. The goblin takes it at its next tool call, or as its current turn ends.",
  awaiting: { task: GOBLIN.id, since: SINCE, is_held: true }, can_send_now: false, send_now_why: "", created_at: SINCE, updated_at: SINCE, ...fields,
});
// A message the board still holds, which Codex gives back to no key, so
// Cancel acts on it only while the board holds it.
const boardHeld = (fields: Record<string, unknown> = {}) => held({ status: "queued", awaiting: undefined, message: "Queued for " + GOBLIN.id + ".", can_send_now: true, ...fields });
// A message the board typed that its harness never took, which the board
// still holds as Not sent.
const unsent = () => held({ status: "failed", awaiting: undefined, message: "Not sent. It was typed for " + GOBLIN.id + " and never submitted.", updated_at: "2026-10-22T09:01:05Z" });
const IVY = OTHER.goblin_name + " - " + OTHER.goblin_title;

// Looks is what the watched parts showed, each frame it changed, from his
// press: the time since the press and a line per part.
type Look = { at: number; look: string };

// watch reads, every frame from now on, what parts show of a queued row, the
// box's send button, the conversation's working row and its Interrupted row,
// and notes the time of his next press, a pointer or a key.
async function watch(page: Page) {
  await page.evaluate(() => {
    const visible = (selector: string) => [...document.querySelectorAll<HTMLElement>(selector)].find((element) => element.getClientRects().length);
    const look = () => {
      const row = visible(".messages-view:not([hidden]) [data-queued='q1'], .composer [data-queued='q1']");
      const rowLook = row ? [
        (row.querySelector(".queued-state, .queued-line")?.textContent ?? "").trim(),
        Number(getComputedStyle(row.querySelector(".queued-bubble, .composer-sent-text") ?? row).opacity) < 1 ? "dim" : "solid",
        ...[...row.querySelectorAll<HTMLButtonElement>(".queued-actions button")].map((button) => button.getAttribute("aria-label") + (button.disabled || button.getAttribute("aria-disabled") === "true" ? " off" : "")),
      ].join(", ") : "gone";
      const send = visible(".composer .composer-send");
      const working = visible(".messages-view:not([hidden]) .reply-working");
      const word = working?.querySelector(".working-word > span")?.textContent ?? "";
      const prompt = [...document.querySelectorAll(".messages-view:not([hidden]) .message-prompt")].some((element) => element.textContent?.includes("hold the merge until the gate lets go"));
      return [`row: ${rowLook}`, `send: ${send ? send.getAttribute("aria-label") + ((send as HTMLButtonElement).disabled ? " off" : "") : "none"}`,
        `working: ${working ? word.replace(/…$/, "") : "none"}`, `interrupted: ${!!visible(".messages-view:not([hidden]) .message-interrupt")}`, `his row: ${prompt}`].join(" | ");
    };
    const watched = { pressed: 0, looks: [] as { at: number; look: string }[] };
    Object.assign(window, { watched });
    const press = (event: Event) => { if (!watched.pressed) watched.pressed = event.timeStamp; };
    window.addEventListener("pointerdown", press, true);
    window.addEventListener("keydown", press, true);
    let last = look();
    watched.looks.push({ at: 0, look: last });
    const frame = () => {
      const now = look();
      if (now !== last && watched.pressed) watched.looks.push({ at: performance.now() - watched.pressed, look: now });
      last = now;
      requestAnimationFrame(frame);
    };
    requestAnimationFrame(frame);
  });
}

const looks = (page: Page): Promise<Look[]> => page.evaluate(() => (window as unknown as { watched: { looks: Look[] } }).watched.looks);

// timing is what a press showed and when: its first change, the first look
// that holds its result, and the look it settled on, with every look between.
function timing(seen: Look[], isResult: (look: string) => boolean) {
  const [before, ...after] = seen;
  const result = after.find((each) => isResult(each.look));
  return { first: after[0]?.at ?? NaN, result: result?.at ?? NaN, settled: after.at(-1)?.at ?? NaN, steps: after.length, before: before.look, looks: after };
}

// record attaches what a press showed, by its name, for the pull request's
// table of before and after.
async function record(testInfo: TestInfo, name: string, measured: ReturnType<typeof timing>) {
  const line = `${name}: first change ${measured.first.toFixed(0)} ms, result ${measured.result.toFixed(0)} ms, settled ${measured.settled.toFixed(0)} ms, ${measured.steps} steps`;
  console.log("TIMING " + line);
  await testInfo.attach("timing", { body: JSON.stringify({ name, ...measured }, null, 2), contentType: "application/json" });
}

// noStepBack says no look came back after it had given way to another: what
// he pressed never showed its result and then took it back.
function noStepBack(measured: ReturnType<typeof timing>) {
  const shown = [measured.before, ...measured.looks.map((each) => each.look)];
  for (const [at, look] of shown.entries()) expect(shown.slice(at + 1).filter((later, index) => later === look && shown[at + index] !== look), `${look} came back`).toEqual([]);
}

// supervisor answers each press after its time, or once the test lets it
// when its time is a promise, as a busy supervisor does, publishing first
// what it changed, as the supervisor publishes its snapshot before it answers.
type Answer = { after: number | Promise<void>; publish?: object; refusal?: string };
async function supervisor(page: Page, answer: (body: { kind: string; target: string }) => Answer) {
  const posts: { kind: string; target: string }[] = [];
  await page.route("**/api/actions", async (route) => {
    const body = route.request().postDataJSON() as { kind: string; target: string };
    posts.push({ kind: body.kind, target: body.target });
    const { after, publish, refusal } = answer(body);
    await (typeof after === "number" ? new Promise((resolve) => setTimeout(resolve, after)) : after);
    if (publish) await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })), publish);
    await route.fulfill(refusal ? { status: 409, json: { error: refusal } } : { status: 202, json: { status: "sending" } });
  });
  return posts;
}

// busy is a supervisor's answer held until let goes.
function busy() {
  let go = () => {};
  const answered = new Promise<void>((resolve) => { go = resolve; });
  return { answered, go: () => go() };
}

// letGo lets a held answer go and waits for it to arrive, so the snapshot the
// supervisor publishes before it answers never reaches a page the test has
// already closed.
async function letGo(page: Page, held: ReturnType<typeof busy>) {
  const answered = page.waitForResponse("**/api/actions");
  held.go();
  await answered;
}

// takes has the stand-in harness take his message into its turn, as its
// record then shows, and the board settle it.
async function takes(page: Page) {
  await page.evaluate((data) => window.dispatchEvent(new CustomEvent("fixture-messages", { detail: { type: "page", data } })),
    { ...PAGE, messages: [...PAGE.messages, { id: "m9", seq: 9, at: "2026-10-22T09:05:00Z", kind: "prompt", source: "overlord", text: words }] });
}

// interrupted has the stand-in harness end its turn on the Escape it was
// sent, as its screen and record then show.
async function interrupted(page: Page, relay: Relay) {
  relay.say({ type: "screen", asking: false, open: false, working: false });
  await reportSession(page, { state: "ended" });
  await page.evaluate((data) => window.dispatchEvent(new CustomEvent("fixture-messages", { detail: { type: "page", data } })),
    { ...PAGE, messages: [...PAGE.messages, { id: "m9", seq: 9, at: "2026-10-22T09:05:00Z", kind: "interrupt", text: "[Request interrupted by user]" }] });
}

async function openOn(page: Page, harness: string, actions: object[]): Promise<Relay> {
  const relay = await open(page, snapshot({ actions }, { harness }));
  await openGoblin(page);
  relay.say({ type: "screen", asking: false, open: false, working: true });
  return relay;
}

const row = (page: Page) => page.locator(".messages-view:not([hidden]) [data-queued='q1']");

test.describe("in Modern Chat", () => {
  for (const harness of HARNESSES) {
    test(`Cancel of a queued message on ${harness} takes it away in the frame he presses, before the supervisor answers, and it never comes back`, async ({ page }, testInfo) => {
      // Arrange: Claude Code gives its queue back on its own key, which the
      // supervisor presses and waits to see; Codex gives back none, so the
      // message is one the board still holds.
      const action = harness === "claude" ? held() : boardHeld();
      await openOn(page, harness, [action]);
      const posts = await supervisor(page, () => ({ after: ANSWER_MS[harness].withdraw, publish: snapshot({ revision: 2, actions: [] }, { harness }) }));
      await expect(row(page).getByRole("button", { name: "Cancel", exact: true })).toBeEnabled();
      await watch(page);

      // Act
      await row(page).getByRole("button", { name: "Cancel", exact: true }).click();
      await expect.poll(() => posts.length).toBe(1);
      await expect(row(page)).toHaveCount(0);
      await page.waitForTimeout(ANSWER_MS[harness].withdraw + 300);

      // Assert
      const measured = timing(await looks(page), (look) => look.startsWith("row: gone"));
      await record(testInfo, `Modern Chat, ${harness}, Cancel`, measured);
      expect(measured.result, "the first frame after the press shows it").toBe(measured.first);
      expect(measured.result, "within about 100 ms of the press").toBeLessThanOrEqual(AT_ONCE_MS);
      noStepBack(measured);
      expect(measured.looks.at(-1)?.look).toMatch(/^row: gone/);
      expect(posts).toEqual([{ kind: "message_withdraw", target: "q1" }]);
    });

    test(`Send now on a message ${harness} holds reads Sending in the frame he presses, and turns into his row once the harness takes it`, async ({ page }, testInfo) => {
      // Arrange
      await openOn(page, harness, [held()]);
      const posts = await supervisor(page, () => ({ after: ANSWER_MS[harness].now,
        publish: snapshot({ revision: 2, actions: [held({ message: "Typed while it was working and sent now.", updated_at: "2026-10-22T09:01:05Z" })] }, { harness }) }));
      await watch(page);

      // Act
      await row(page).getByRole("button", { name: "Send now", exact: true }).click();
      await expect.poll(() => posts.length).toBe(1);
      await page.waitForTimeout(HARNESS_MS);
      await takes(page);
      await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })),
        snapshot({ revision: 3, actions: [held({ status: "succeeded", awaiting: undefined, updated_at: "2026-10-22T09:01:06Z" })] }, { harness }));
      await expect(row(page)).toHaveCount(0);
      await page.waitForTimeout(300);

      // Assert
      const measured = timing(await looks(page), (look) => !look.startsWith("row: Queued"));
      await record(testInfo, `Modern Chat, ${harness}, Send now`, measured);
      expect(measured.result, "the first frame after the press shows it").toBe(measured.first);
      expect(measured.result, "within about 100 ms of the press").toBeLessThanOrEqual(AT_ONCE_MS);
      expect(measured.looks[0]?.look).toMatch(/^row: Sending, solid, Send now off/);
      noStepBack(measured);
      expect(measured.looks.at(-1)?.look).toMatch(/^row: gone .* his row: true$/);
      expect(posts).toEqual([{ kind: "message_now", target: "q1" }]);
    });

    test(`Stop on ${harness}'s turn reads Stopping in the frame he presses, presses Escape once for a double click, and settles when the turn ends`, async ({ page }, testInfo) => {
      // Arrange
      const relay = await openOn(page, harness, []);
      await reportSession(page, { state: "running" });
      const stop = box(page).getByRole("button", { name: "Stop", exact: true });
      await expect(stop).toBeVisible();
      await expect(page.locator(".reply-working")).toBeVisible();
      await watch(page);

      // Act: a double click while the harness stops.
      await stop.dblclick();
      await expect.poll(() => typed(relay)).toBe("\x1b");
      await page.waitForTimeout(HARNESS_MS);
      await interrupted(page, relay);
      await expect(page.locator(".message-interrupt")).toBeVisible();
      await expect(page.locator(".reply-working")).toHaveCount(0);
      await page.waitForTimeout(300);

      // Assert
      const measured = timing(await looks(page), (look) => !/send: Stop( |$)/.test(look) && !/working: (?!Stopping|none)/.test(look));
      await record(testInfo, `Modern Chat, ${harness}, Interrupt`, measured);
      expect(measured.result, "the first frame after the press shows it").toBe(measured.first);
      expect(measured.result, "within about 100 ms of the press").toBeLessThanOrEqual(AT_ONCE_MS);
      expect(measured.looks[0]?.look).toMatch(/send: Stopping off \| working: Stopping/);
      noStepBack(measured);
      expect(measured.looks.at(-1)?.look).toMatch(/send: Send off \| working: none \| interrupted: true/);
      expect(typed(relay), "one Escape for the double click").toBe("\x1b");
    });
  }

  test("Send now on a message the board holds reads Sending from his press on, as the board's own copy then says, and never Queued again while it waits or the board tries it", async ({ page }) => {
    // Arrange: the board types it at its session's next safe moment, which
    // has not come yet.
    await openOn(page, "codex", [boardHeld()]);
    const posts = await supervisor(page, () => ({ after: ANSWER_MS.codex.now, publish: snapshot({ revision: 2, actions: [boardHeld({ sent_now: true, updated_at: "2026-10-22T09:01:05Z" })] }, { harness: "codex" }) }));
    await watch(page);

    // Act: the board's try starts after the press's own while ran out.
    await row(page).getByRole("button", { name: "Send now", exact: true }).click();
    await expect.poll(() => posts.length).toBe(1);
    await page.waitForTimeout(SEND_NOW_SETTLE_MS + 500);
    await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })),
      snapshot({ revision: 3, actions: [boardHeld({ sent_now: true, status: "running", updated_at: "2026-10-22T09:01:06Z" })] }, { harness: "codex" }));
    await page.waitForTimeout(300);

    // Assert
    const measured = timing(await looks(page), (look) => look.startsWith("row: Sending"));
    expect(measured.result, "the first frame after the press shows it").toBe(measured.first);
    expect(measured.result, "within about 100 ms of the press").toBeLessThanOrEqual(AT_ONCE_MS);
    noStepBack(measured);
    expect(measured.looks.at(-1)?.look).toMatch(/^row: Sending, solid, Send now off, Edit, Cancel \|/);
    expect(posts).toEqual([{ kind: "message_now", target: "q1" }]);
  });

  test("a Send now the supervisor took gives way at once to a snapshot that says the message was not sent, with Send now his again", async ({ page }) => {
    // Arrange
    await openOn(page, "claude", [held()]);
    const posts = await supervisor(page, () => ({ after: ANSWER_MS.claude.now }));
    const answer = page.waitForResponse("**/api/actions");
    const pressed = Date.now();
    await row(page).getByRole("button", { name: "Send now", exact: true }).click();
    await answer;
    await page.waitForTimeout(100);

    // Act
    await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })), snapshot({ revision: 2, actions: [unsent()] }, { harness: "claude" }));

    // Assert: well before the press's own while, which starts at the answer,
    // runs out.
    const shown = page.locator(".messages-view:not([hidden]) .queued-message.pane[data-queued='q1']");
    await expect(shown.locator(".queued-state")).toHaveText("Not sent");
    expect(Date.now() - pressed, "the snapshot settles the press, not its while").toBeLessThan(SEND_NOW_SETTLE_MS);
    await expect(shown.getByRole("button", { name: "Send now", exact: true })).toBeEnabled();
    expect(posts).toEqual([{ kind: "message_now", target: "q1" }]);
  });

  test("Cancel of a message its harness holds keeps it gone while the session's record still lists it after the board let it go", async ({ page }) => {
    // Arrange
    await openOn(page, "claude", [held()]);
    const posts = await supervisor(page, () => ({ after: ANSWER_MS.claude.withdraw, publish: snapshot({ revision: 2, actions: [] }, { harness: "claude" }) }));
    await page.evaluate((data) => window.dispatchEvent(new CustomEvent("fixture-messages", { detail: { type: "messages", data } })),
      { conversation: PAGE.conversation, messages: null, waiting: [{ id: "w1", at: SINCE, source: "overlord", text: words, action: "q1" }] });
    const rows = page.locator(".messages-view:not([hidden]) .conversation [data-queued]");
    await expect(rows).toHaveCount(1);
    await expect(row(page).locator(".queued-state")).toHaveText("Queued");

    // Act
    await row(page).getByRole("button", { name: "Cancel", exact: true }).click();
    await expect.poll(() => posts).toEqual([{ kind: "message_withdraw", target: "q1" }]);
    await page.waitForTimeout(ANSWER_MS.claude.withdraw + 300);

    // Assert
    await expect(rows).toHaveCount(0);
  });

  test("a turn that ends after his Stop gives Stop back at once, so the next turn's Stop presses Escape inside Stop's while", async ({ page }) => {
    // Arrange
    const relay = await openOn(page, "claude", []);
    await reportSession(page, { state: "running" });
    const stop = box(page).getByRole("button", { name: "Stop", exact: true });
    await stop.click();
    const pressed = Date.now();
    await expect(box(page).getByRole("button", { name: "Stopping", exact: true })).toBeDisabled();

    // Act: the turn ends, and the next one starts.
    await reportSession(page, { state: "ended" });
    await expect(box(page).getByRole("button", { name: "Send", exact: true })).toBeVisible();
    await reportSession(page, { state: "running" });

    // Assert
    await expect(stop).toBeEnabled();
    expect(Date.now() - pressed, "Stop came back before its own while ran out").toBeLessThan(STOP_WAIT_MS);
    await stop.click();
    await expect.poll(() => typed(relay)).toBe("\x1b\x1b");
  });

  test("Stop still reads Stopping when he comes back from another goblin while the turn stops, so a click there presses no second Escape", async ({ page }) => {
    // Arrange
    const relay = await openOn(page, "claude", []);
    await reportSession(page, { state: "running" });
    await box(page).getByRole("button", { name: "Stop", exact: true }).click();
    const pressed = Date.now();
    await expect.poll(() => typed(relay)).toBe("\x1b");

    // Act: to Ivy and back while Zeke's harness stops.
    await card(page, IVY).click();
    await expect(page.locator("#panel-title")).toHaveText(IVY);
    await card(page, NAME).click();
    await expect(page.locator("#panel-title")).toHaveText(NAME);

    // Assert
    await expect(box(page).getByRole("button", { name: "Stopping", exact: true })).toBeDisabled();
    expect(Date.now() - pressed, "back inside Stop's while").toBeLessThan(STOP_WAIT_MS);
    expect(typed(relay)).toBe("\x1b");
  });

  test("a turn that ends while he is at another goblin gives Stop back when he comes back, so the next turn's Stop presses Escape inside Stop's while", async ({ page }) => {
    // Arrange
    const relay = await openOn(page, "claude", []);
    await reportSession(page, { state: "running" });
    const stop = box(page).getByRole("button", { name: "Stop", exact: true });
    await stop.click();
    const pressed = Date.now();
    await expect.poll(() => typed(relay)).toBe("\x1b");

    // Act: to Ivy, where Zeke's turn ends unseen, and back as the next one
    // starts.
    await card(page, IVY).click();
    await expect(page.locator("#panel-title")).toHaveText(IVY);
    await reportSession(page, { state: "ended" });
    await card(page, NAME).click();
    await expect(page.locator("#panel-title")).toHaveText(NAME);
    await expect(box(page).getByRole("button", { name: "Send", exact: true })).toBeVisible();
    await reportSession(page, { state: "running" });

    // Assert
    await expect(stop).toBeEnabled();
    expect(Date.now() - pressed, "Stop came back before its own while ran out").toBeLessThan(STOP_WAIT_MS);
    await stop.click();
    await expect.poll(() => typed(relay)).toBe("\x1b\x1b");
  });

  test("Stop on a compaction between turns still reads Stopping when he comes back from another goblin while it compacts, so a click there presses no second Escape", async ({ page }) => {
    // Arrange: Claude Code's hooks say it compacts while the stream says its
    // turn ended.
    const session = "claude/goblin-session";
    const relay = await open(page, snapshot({ sessions: [{ id: session, native_id: "goblin-session", harness: "claude", role: "goblin", task_id: GOBLIN.id, generation: GOBLIN.generation, phase: "settled", updated_at: "2026-10-22T09:05:00Z", is_compacting: true }] }, { phase: "settled", harness: "claude", session }));
    await openGoblin(page);
    await reportSession(page, { state: "ended" });
    await box(page).getByRole("button", { name: "Stop", exact: true }).click();
    const pressed = Date.now();
    await expect.poll(() => typed(relay)).toBe("\x1b");

    // Act: to Ivy and back while it still compacts, as long as the stream
    // takes to say the turn ended.
    await card(page, IVY).click();
    await expect(page.locator("#panel-title")).toHaveText(IVY);
    await card(page, NAME).click();
    await expect(page.locator("#panel-title")).toHaveText(NAME);
    await expect(page.locator(".messages-view:not([hidden]) .reply-working")).toBeVisible();
    await page.waitForTimeout(300);

    // Assert
    await expect(box(page).getByRole("button", { name: "Stopping", exact: true })).toBeDisabled();
    expect(Date.now() - pressed, "back inside Stop's while").toBeLessThan(STOP_WAIT_MS);
    expect(typed(relay)).toBe("\x1b");
  });
});

// pressAndLook presses the button named name on queued row id from the page
// itself and reads that row before the browser draws its next frame: React
// draws what a click changed in the microtask after it, as a real click's
// returns, and painted says whether the browser drew a frame in between,
// which it must not have.
const pressAndLook = (page: Page, id: string, name: string) => page.evaluate(async ({ id, name }) => {
  let painted = false;
  requestAnimationFrame(() => { painted = true; });
  const watched = (window as unknown as { watched?: { pressed: number } }).watched;
  if (watched && !watched.pressed) watched.pressed = performance.now();
  const shown = () => [...document.querySelectorAll<HTMLElement>(`.messages-view:not([hidden]) [data-queued='${id}']`)].find((element) => element.getClientRects().length);
  shown()!.querySelector<HTMLButtonElement>(`button[aria-label='${name}']`)!.click();
  await Promise.resolve();
  const row = shown();
  return { painted, state: row ? row.querySelector(".queued-state")?.textContent ?? "" : "gone" };
}, { id, name });

test.describe("while the supervisor is busy", () => {
  const second = held({ id: "q2", text: "then push the branch", created_at: "2026-10-22T09:02:00Z", updated_at: "2026-10-22T09:02:00Z", awaiting: { task: GOBLIN.id, since: "2026-10-22T09:02:00Z", is_held: true } });

  test("his Cancel takes the row away in the frame he presses, and another row's Send now and the box answer at once while it waits", async ({ page }) => {
    // Arrange: the supervisor waits out a delivery's try before it takes the
    // Cancel up.
    await openOn(page, "claude", [held(), second]);
    const cancel = busy();
    const posts = await supervisor(page, (body) => body.kind === "message_withdraw"
      ? { after: cancel.answered, publish: snapshot({ revision: 3, actions: [{ ...second, message: "Typed while it was working and sent now.", updated_at: "2026-10-22T09:02:05Z" }] }) }
      : { after: ANSWER_MS.claude.now, publish: snapshot({ revision: 2, actions: [held(), { ...second, message: "Typed while it was working and sent now.", updated_at: "2026-10-22T09:02:05Z" }] }) });
    await expect(row(page)).toBeVisible();
    await watch(page);

    // Act and Assert: gone in the frame he presses, with no answer yet.
    expect(await pressAndLook(page, "q1", "Cancel")).toEqual({ painted: false, state: "gone" });

    // Act and Assert: the rest of the chat is his meanwhile.
    expect(await pressAndLook(page, "q2", "Send now")).toEqual({ painted: false, state: "Sending" });
    await field(page).fill("and tell me when it is merged");
    await expect(field(page)).toHaveValue("and tell me when it is merged");
    await expect.poll(() => posts).toEqual([{ kind: "message_withdraw", target: "q1" }, { kind: "message_now", target: "q2" }]);

    // Act: the supervisor answers at last.
    await letGo(page, cancel);
    await page.waitForTimeout(500);

    // Assert: it never came back.
    const measured = timing(await looks(page), (look) => look.startsWith("row: gone"));
    expect([...new Set(measured.looks.map((each) => each.look.split(" | ")[0]))]).toEqual(["row: gone"]);
  });

  test("Up in the empty box while his Cancel waits brings back what he sent before, never the message he cancelled", async ({ page }) => {
    // Arrange
    await openOn(page, "claude", [held()]);
    const cancel = busy();
    const posts = await supervisor(page, () => ({ after: cancel.answered, publish: snapshot({ revision: 2, actions: [] }) }));
    await row(page).getByRole("button", { name: "Cancel", exact: true }).click();
    await expect(row(page)).toHaveCount(0);

    // Act
    await field(page).press("ArrowUp");

    // Assert
    await expect(field(page)).toHaveValue("Read the brief");
    await expect(field(page)).toBeEnabled();
    expect(posts).toEqual([{ kind: "message_withdraw", target: "q1" }]);
    await letGo(page, cancel);
  });

  test("his Cancel of a message that was not sent takes it out of the box's own list too, before the supervisor answers", async ({ page }) => {
    // Arrange
    await openOn(page, "claude", [unsent()]);
    const cancel = busy();
    const posts = await supervisor(page, () => ({ after: cancel.answered, publish: snapshot({ revision: 2, actions: [] }) }));
    const list = box(page).locator(".composer-sent");
    await expect(list.locator("[data-queued='q1'] .queued-line")).toHaveText("Not sent");

    // Act
    await page.locator(".messages-view:not([hidden]) .queued-message.pane[data-queued='q1']").getByRole("button", { name: "Cancel", exact: true }).click();
    await expect.poll(() => posts).toEqual([{ kind: "message_withdraw", target: "q1" }]);

    // Assert: gone from the conversation and the box, with no answer yet.
    await expect(page.locator("[data-queued='q1']")).toHaveCount(0);
    await expect(list).toHaveCount(0);
    await letGo(page, cancel);
  });

  for (const press of ["Cancel", "Send now"] as const) {
    test(`a ${press} the supervisor refuses after a wait puts the message back as it was, with why over the box`, async ({ page }) => {
      // Arrange
      const refusal = "It was already typed into " + GOBLIN.id + "'s turn.";
      await openOn(page, "claude", [held()]);
      const answer = busy();
      const posts = await supervisor(page, () => ({ after: answer.answered, refusal }));
      await expect(row(page)).toBeVisible();

      // Act
      const shown = await pressAndLook(page, "q1", press);
      answer.go();

      // Assert: shown at once, then back with every control, never lost.
      expect(shown).toEqual({ painted: false, state: press === "Cancel" ? "gone" : "Sending" });
      await expect(box(page).locator(".composer-banner")).toHaveText(refusal);
      await expect(row(page).locator(".queued-state")).toHaveText("Queued");
      for (const name of ["Send now", "Edit", "Cancel"]) await expect(row(page).getByRole("button", { name, exact: true })).toBeEnabled();
      expect(posts).toEqual([{ kind: press === "Cancel" ? "message_withdraw" : "message_now", target: "q1" }]);
    });
  }

  // A Send now the supervisor took reads Sending for its while, then, with
  // the board's copy changed as its harness's key did not have it taken,
  // Queued with Send now again (queued-presses.ts). A Cancel of it refused
  // puts the message back as that Send now would have left it by then.
  for (const { when, isLate, look } of [
    { when: "inside", isLate: false, look: /^row: Sending, solid, Send now off, Edit, Cancel \|/ },
    { when: "after", isLate: true, look: /^row: Queued, dim, Send now, Edit, Cancel \|/ },
  ]) {
    test(`a Cancel refused ${when} the while of a Send now the supervisor took puts the message back as that Send now left it`, async ({ page }) => {
      // Arrange
      const refusal = "It was already typed into " + GOBLIN.id + "'s turn.";
      await openOn(page, "claude", [held()]);
      const cancel = busy();
      const posts = await supervisor(page, (body) => body.kind === "message_now" ? { after: ANSWER_MS.claude.now } : { after: cancel.answered, refusal });
      await watch(page);
      const answer = page.waitForResponse("**/api/actions");
      await row(page).getByRole("button", { name: "Send now", exact: true }).click();
      await answer;

      // Act
      await row(page).getByRole("button", { name: "Cancel", exact: true }).click();
      await expect(row(page)).toHaveCount(0);
      if (isLate) {
        await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })),
          snapshot({ revision: 2, actions: [held({ message: "Typed while it was working and sent now.", updated_at: "2026-10-22T09:01:05Z" })] }));
        await page.waitForTimeout(SEND_NOW_SETTLE_MS + 300);
      }
      cancel.go();

      // Assert
      await expect(box(page).locator(".composer-banner")).toHaveText(refusal);
      await expect.poll(async () => (await looks(page)).at(-1)?.look).toMatch(look);
      expect(posts).toEqual([{ kind: "message_now", target: "q1" }, { kind: "message_withdraw", target: "q1" }]);
    });
  }

  test("his Cancel of the only message in an empty conversation shows the conversation empty, before the supervisor answers", async ({ page }) => {
    // Arrange
    await open(page, snapshot({ actions: [held()] }), undefined, { ...PAGE, messages: [] });
    await openGoblin(page);
    const cancel = busy();
    const posts = await supervisor(page, () => ({ after: cancel.answered, publish: snapshot({ revision: 2, actions: [] }) }));
    const empty = page.locator(".messages-view:not([hidden]) .messages-empty");
    await expect(row(page)).toBeVisible();
    await expect(empty).toHaveCount(0);

    // Act
    await row(page).getByRole("button", { name: "Cancel", exact: true }).click();
    await expect.poll(() => posts).toEqual([{ kind: "message_withdraw", target: "q1" }]);

    // Assert
    await expect(empty).toHaveText("No messages yet");
    await letGo(page, cancel);
  });

  test("a harness that does not stop its turn gives Stop back once its while to stop is up, and a second Stop presses Escape again", async ({ page }) => {
    // Arrange
    const relay = await openOn(page, "claude", []);
    await reportSession(page, { state: "running" });
    const stop = box(page).getByRole("button", { name: "Stop", exact: true });

    // Act
    await stop.click();

    // Assert: Stopping, and nothing it does keeps the box from him.
    await expect(box(page).getByRole("button", { name: "Stopping", exact: true })).toBeDisabled();
    await field(page).fill("why did it not stop");
    await expect(field(page)).toHaveValue("why did it not stop");
    await field(page).fill("");
    await expect(stop).toBeEnabled({ timeout: 10_000 });
    await stop.click();
    await expect.poll(() => typed(relay)).toBe("\x1b\x1b");
  });
});
