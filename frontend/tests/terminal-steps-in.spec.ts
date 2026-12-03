import { expect, openSettings, openTaskList, test, type Page } from "./site";
import { at, box, card, field, NAME, open, openGoblin, pasted, pickStyle, type Relay, snapshot, typed } from "./session-board";

// A screen of the harness's own, a question, a permission prompt, a picker or
// a panel, is drawn in Modern Chat above the box as a list he picks from, and
// answered there with the terminal's own keys: the conversation stays, and
// nothing steps the terminal in by itself (the Overlord, 2026-10-27: "why am
// I getting an answer in terminal? ... all functionality should be available
// in the modern chat"). Nothing in the list or the pane shows the terminal:
// the style menu of the session's picture is the one switch to it and back
// (the Overlord, 2026-11-04). The relay is played (tests/session-board.ts) and
// tells the view what it read of the screen, its panel too, as the
// supervisor's relay does (internal/harness/panel.go).

const terminal = (page: Page) => page.getByRole("textbox", { name: "Terminal input", exact: true });
const messages = (page: Page) => page.getByRole("region", { name: "Messages", exact: true });
const list = (page: Page) => page.getByRole("group", { name: NAME + " asks", exact: true });
const choice = (page: Page, text: string) => list(page).getByRole("button", { name: text, exact: true });
const UP = "\x1b[A", DOWN = "\x1b[B";

// Each harness's own screen as its relay reads it, from the recorded screens
// internal/harness/panel_test.go reads.
const PANELS = {
  claude: { rows: ["Do you want to create nine.txt?"], choices: [{ text: "Yes", number: 1, focused: true }, { text: "Yes, and switch to accept edits", number: 2 }, { text: "No", number: 3 }], hints: [] },
  codex: { rows: ["Hooks need review", "2 hooks are new or changed."], choices: [{ text: "Review hooks", number: 1, focused: true }, { text: "Trust all and continue", number: 2 }, { text: "Continue without trusting (hooks won't run)", number: 3 }], hints: ["Press enter to confirm or esc to go back"] },
  pi: { rows: ["Trust project folder?", "C:\\dev\\app"], choices: [{ text: "Trust", focused: true }, { text: "Trust parent folder (C:\\dev)" }, { text: "Trust (this session only)" }, { text: "Do not trust" }], hints: ["↑↓ navigate enter select escape/ctrl+c cancel"] },
} as const;
// A screen the harness draws while the input it shows is his: the relay
// reports the host's own "his" while its terminal last took his keys, and a
// screen bound to him alone is drawn and answered in Modern Chat.
const asking = (panel: object) => ({ type: "screen", asking: true, open: true, working: false, submission: "his", panel });
const closed = { type: "screen", asking: false, open: false, working: false, submission: "" };

for (const harness of ["claude", "pi", "codex"] as const) {
  test(`${harness} mode and interrupt keys reach the native terminal while the box keeps the keyboard and the draft`, async ({ page }) => {
    const relay = await open(page, snapshot({}, { harness }));
    await openGoblin(page);
    await field(page).fill("keep this draft");
    await field(page).press("Control+End");
    await field(page).press("Control+c");
    await expect.poll(() => typed(relay)).toBe("\x03");
    await expect(field(page)).toHaveValue("keep this draft");
    await field(page).press("Shift+Tab");
    await expect.poll(() => typed(relay)).toBe("\x03\x1b[Z");
    await expect(field(page)).toBeFocused();
    await expect(messages(page)).toBeVisible();
    await expect(field(page)).toHaveValue("keep this draft");
    relay.say({ type: "held", reason: "pipeline owns this task" });
    await field(page).press("Shift+Tab");
    expect(typed(relay)).toBe("\x03\x1b[Z");
  });

  test(`${harness}'s own screen opens in the chat as a list its choices, keys and Send answer`, async ({ page }, testInfo) => {
    // Arrange
    const relay = await open(page, snapshot({}, { harness }));
    await openGoblin(page);
    const panel = PANELS[harness];

    // Act
    relay.say(asking(panel));

    // Assert: the question and every choice, in the chat, the harness's
    // focus marked, the conversation still there and the terminal not in.
    await expect(list(page)).toContainText(panel.rows[0]);
    for (const each of panel.choices) await expect(choice(page, each.text)).toBeVisible();
    await expect(choice(page, panel.choices[0].text)).toHaveAttribute("aria-current", "true");
    await expect(messages(page)).toBeVisible();
    // No button in the list or the pane shows the terminal.
    await expect(page.getByRole("button", { name: "Show the terminal", exact: true })).toHaveCount(0);
    await expect(page.locator(".panel-stage").getByRole("button", { name: /terminal/i })).toHaveCount(0);
    // No row of key chips: the keys are the box's own, and a harness that
    // names a way out gets one plain Cancel.
    await expect(list(page).getByRole("button", { name: /^Press / })).toHaveCount(0);
    await expect(list(page).getByRole("button", { name: "Cancel", exact: true })).toHaveCount(panel.hints.some((hint) => /esc/i.test(hint)) ? 1 : 0);
    await page.screenshot({ path: testInfo.outputPath(`${harness}-panel.png`) });

    // A numbered choice is its digit alone, which the harness takes at once
    // wherever its focus is; one without a number is the arrows from the
    // harness's focus to it, then Enter.
    const third = panel.choices[2];
    const picked = "number" in third ? String(third.number) : DOWN + DOWN + "\r";
    await choice(page, third.text).click();
    await expect.poll(() => typed(relay)).toBe(picked);

    // The click leaves the keyboard in the box, whose empty field hands the
    // screen the terminal's keys, and a number picks.
    await expect(field(page)).toBeFocused();
    for (const key of ["ArrowDown", "ArrowUp", "Escape", "Tab"]) await field(page).press(key);
    const expected = picked + DOWN + UP + "\x1b" + "\t";
    await expect.poll(() => typed(relay)).toBe(expected);
    if ("number" in panel.choices[1]) {
      await field(page).press("2");
      await expect.poll(() => typed(relay)).toBe(expected + "2");
      await expect(field(page)).toHaveValue("");
    }

    // What he writes is pasted into the screen on one line, with no Enter,
    // so no key the list binds acts on it.
    const before = typed(relay);
    await field(page).fill("2 things: use the\nother file");
    await field(page).press("Enter");
    await expect.poll(() => typed(relay)).toBe(before + pasted("2 things: use the other file"));
    await expect(field(page)).toHaveValue("");

    // Once the harness is back at its input line the list goes.
    relay.say(closed);
    await expect(list(page)).toHaveCount(0);
  });
}

test("a held session's open screen offers no list, and Send queues what he wrote", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  const actions: { kind: string; text: string }[] = [];
  await page.route("**/api/actions", (route) => { actions.push(route.request().postDataJSON()); return route.fulfill({ status: 202, json: {} }); });
  await openGoblin(page);
  relay.say({ type: "held", reason: "pipeline owns this task" });
  relay.say(asking(PANELS.claude));

  // Act
  await field(page).fill("yes");
  await field(page).press("Enter");

  // Assert
  await expect.poll(() => actions.map((action) => action.kind + ":" + action.text)).toEqual(["message:yes"]);
  await expect(list(page)).toHaveCount(0);
  expect(typed(relay)).toBe("");
});

// sendFromBox types text into Zeke's box and sends it with Enter, as he does.
async function sendFromBox(page: Page, relay: Relay, text: string) {
  const sent = relay.submissions.length;
  await field(page).fill(text);
  await field(page).press("Enter");
  await expect.poll(() => typed(relay)).toContain(pasted(text) + "\r");
  await expect.poll(() => relay.submissions.length).toBe(sent + 1);
}

test("a picker the box opens despite background work stays in the chat, and goes at the input line", async ({ page }) => {
  // Arrange
  const relay = await open(page, snapshot({}, { runtime: { state: "busy", reason: "Background shell running", at } }));
  await openGoblin(page);
  relay.say(closed);
  await expect(page.locator(".reply-working")).toBeVisible();
  await sendFromBox(page, relay, "/resume");

  // Act
  relay.say(asking({ rows: ["Resume a conversation"], choices: [{ text: "Fix the board", number: 1, focused: true }, { text: "Earlier session", number: 2 }], hints: ["Enter to confirm · Esc to exit"] }));

  // Assert
  await expect(choice(page, "Earlier session")).toBeVisible();
  await expect(messages(page)).toBeVisible();
  await expect(field(page)).toBeFocused();
  await field(page).press("ArrowDown");
  await field(page).press("Enter");
  await expect.poll(() => typed(relay)).toBe(pasted("/resume") + "\r" + DOWN + "\r");
  relay.say(closed);
  await expect(list(page)).toHaveCount(0);
  await expect(messages(page)).toBeVisible();
});

// The Overlord, 2026-10-28, from his phone: "the terminal window that appears
// above chat input on mobile randomly I thought we got rid of that". No
// screen of the harness's own but a real question is drawn above the box: not
// the prompt line read as a screen as a turn ends, not an error, not a screen
// the relay could not read, and not what a reconnect reads first. A message
// written meanwhile waits for the screen to close.
test.describe("on a phone", () => {
  test.use({ viewport: { width: 393, height: 852 }, hasTouch: true, isMobile: true });

  test("turns that finish, fail, wait on a screen it cannot read and reconnect never draw a terminal box above the message box", async ({ page }) => {
    // Arrange: a box drawn for any of them is noted the moment it shows.
    const relay = await open(page);
    await page.route("**/api/actions", (route) => route.fulfill({ status: 202, json: {} }));
    await openGoblin(page);
    await expect(field(page)).toBeVisible();
    await page.evaluate(() => new MutationObserver(() => {
      if (document.querySelector(".harness-panel")) document.body.dataset.terminalBox = "shown";
    }).observe(document.body, { subtree: true, childList: true }));
    const shows = async (fields: object) => {
      relay.say({ ...closed, ...fields });
      if ("open" in fields) await expect(box(page)).toHaveAttribute("data-queues", "");
      else await expect(box(page)).not.toHaveAttribute("data-queues");
    };

    // Act: a turn that finishes, its prompt line read as a screen of its own
    // as the harness redraws it.
    await shows({ working: true, open: true, panel: { rows: [">"], choices: [], hints: [] } });
    await shows({});
    // One that fails, its error in the input line's place.
    await shows({ open: true, panel: { rows: ["API Error: 529 Overloaded"], choices: [], hints: ["esc to dismiss"] } });
    await shows({});
    // One that waits on a screen the relay could not read, and his message
    // written meanwhile.
    await shows({ open: true, panel: {} });
    await field(page).fill("after the screen");
    await field(page).press("Enter");
    // A reconnect, whose first reading is that same screen.
    const views = relay.views;
    relay.drop();
    await expect.poll(() => relay.views).toBeGreaterThan(views);
    await shows({ open: true, panel: {} });

    // Assert: nothing drawn above the box, his message held, never typed.
    await expect(page.locator(".harness-panel")).toHaveCount(0);
    expect(await page.evaluate(() => document.body.dataset.terminalBox)).toBeUndefined();
    expect(typed(relay)).toBe("");
    await expect(page.locator(".messages-view:not([hidden]) [role=log] .queued-message")).toContainText("after the screen");
  });
});

test("Terminal in the style menu shows the terminal of an open screen, and Modern chat returns to the messages with the keyboard in the box and his draft the same", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  await openGoblin(page);
  await field(page).fill("half a thought");
  relay.say(asking(PANELS.claude));
  await expect(list(page)).toBeVisible();
  await pickStyle(page, "Terminal");
  await expect(terminal(page)).toBeFocused();
  await page.keyboard.press("1");

  // Act
  await pickStyle(page, "Modern chat");

  // Assert
  await expect(messages(page)).toBeVisible();
  await expect(field(page)).toBeFocused();
  await expect(field(page)).toHaveValue("half a thought");
  expect(typed(relay)).toBe("1");
});

test("Classic chosen in Settings over the maximized panel after a switch back to Modern chat keeps the keyboard there and types nothing", async ({ page }) => {
  // Arrange: the terminal was shown once and put back behind the messages.
  const relay = await open(page);
  await openGoblin(page);
  relay.say(asking(PANELS.claude));
  await pickStyle(page, "Terminal");
  await expect(terminal(page)).toBeFocused();
  await pickStyle(page, "Modern chat");
  await expect(messages(page)).toBeVisible();
  await page.getByRole("button", { name: "Maximize the panel", exact: true }).click();
  const settings = await openSettings(page);
  const classic = settings.getByRole("radiogroup", { name: "Chat style", exact: true }).getByRole("radio", { name: "Classic", exact: true });

  // Act
  await classic.check();
  await expect(terminal(page)).toBeVisible();
  await page.keyboard.type("x");

  // Assert
  await expect(classic).toBeFocused();
  expect(typed(relay)).toBe("");
});

test("Modern chat in Classic's header saves Modern, so the conversation stays after the switch", async ({ page }) => {
  // Arrange: this browser draws its conversations as Classic, so the panel
  // opens on the harness's terminal alone.
  await page.addInitScript(() => localStorage.setItem("ceo-chat-style", "classic"));
  const relay = await open(page);
  await card(page, NAME).click();
  await expect(page.locator("#panel-title")).toHaveText(NAME);
  await expect(terminal(page)).toBeVisible();

  // Act
  await pickStyle(page, "Modern chat");

  // Assert: he stands in the conversation, and the board keeps Modern from
  // then on, on the same session, with its history and the box ready.
  await expect(messages(page)).toBeVisible();
  await expect(field(page)).toBeFocused();
  await expect(page.getByText("On it.", { exact: true })).toBeVisible();
  expect(await page.evaluate(() => localStorage.getItem("ceo-chat-style")), "Modern chat chose Modern").toBe("modern");
  expect(relay.views, "the session is the one the terminal already kept").toBe(1);
});

test("a phone's tall task panel scrolls, and the conversation returns with its draft", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, snapshot({}, { teardown: Array.from({ length: 80 }, (_, index) => `shell-${index} pid ${index + 1}`) }));
  await openGoblin(page);
  await field(page).fill("Keep this draft while reading the task");

  const header = await openTaskList(page);
  await header.locator(".raw-details > summary").click();

  const task = page.locator(".goblin-panel > .panel-task");
  await expect.poll(() => task.evaluate((element) => element.scrollHeight > element.clientHeight)).toBe(true);
  await task.evaluate((element) => { element.scrollTop = element.scrollHeight; });
  await expect.poll(() => task.evaluate((element) => element.scrollTop)).toBeGreaterThan(0);

  await page.locator(".panel-view-switch").getByRole("button", { name: "Chat", exact: true }).click();
  await expect(messages(page).getByRole("log")).toBeInViewport({ ratio: 1 });
  await expect(messages(page).getByText("On it.", { exact: true })).toBeInViewport({ ratio: 1 });
  await expect(box(page)).toBeInViewport({ ratio: 1 });
  await expect(field(page)).toBeVisible();
  await expect(field(page)).toHaveValue("Keep this draft while reading the task");
  await field(page).click();
  await expect(field(page)).toBeFocused();
});

test("the first terminal request sizes it and later switches keep that size, counted at the relay", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  await openGoblin(page);
  expect(relay.resizes).toEqual([]);
  await expect(page.locator(".xterm")).toHaveCount(0);

  // Act
  await pickStyle(page, "Terminal");
  await expect(terminal(page)).toBeFocused();
  let seen = -1;
  await expect.poll(() => { const isQuiet = relay.resizes.length > 0 && relay.resizes.length === seen; seen = relay.resizes.length; return isQuiet; }, { intervals: [500] }).toBe(true);
  await pickStyle(page, "Modern chat");
  await expect(messages(page)).toBeVisible();
  await pickStyle(page, "Terminal");
  await expect(terminal(page)).toBeFocused();
  await page.waitForTimeout(300);
  await pickStyle(page, "Modern chat");
  await expect(messages(page)).toBeVisible();
  await page.waitForTimeout(300);

  // Assert
  expect(relay.resizes.length).toBe(seen);
  expect(relay.views).toBe(1);
});

for (const [label, width, height] of [["desktop", 1440, 960], ["phone", 390, 844]] as const) {
  test(`an open list leaves the conversation and the box's controls whole, with nothing overlapping, on ${label}`, async ({ page }) => {
    // Arrange: a permission prompt with a long preview.
    await page.setViewportSize({ width, height });
    const relay = await open(page);
    await openGoblin(page);
    const preview = Array.from({ length: 30 }, (_, at) => "  " + (at + 1) + " a line of the file it wants to write");

    // Act
    relay.say(asking({ ...PANELS.claude, rows: ["Create file", "nine.txt", ...preview, "Do you want to create nine.txt?"] }));
    await expect(list(page)).toBeVisible();

    // Assert: the list is the conversation's last message, read in its one
    // scroll and never a scroll of its own (#2223), the conversation keeps its
    // own room above the box's dock, and the box with its controls is on screen.
    const frame = (await page.locator(".messages-view:not([hidden]) .conversation-frame").boundingBox())!;
    const dock = (await page.locator(".messages-view:not([hidden]) .composer-dock").boundingBox())!;
    expect(frame.y + frame.height, "the conversation ends where the dock begins").toBeLessThanOrEqual(dock.y + 0.5);
    expect(frame.height, "the conversation keeps a few lines").toBeGreaterThanOrEqual(80);
    expect(await list(page).evaluate((element) => element.scrollHeight > element.clientHeight)).toBe(false);
    expect(await page.locator(".messages-view:not([hidden]) [role=log]").evaluate((element) => element.scrollHeight > element.clientHeight)).toBe(true);
    for (const control of [box(page).locator(".composer-send"), box(page).getByRole("button", { name: "Change model", exact: true })]) {
      const bounds = (await control.boundingBox())!;
      expect(bounds.y + bounds.height, "the box's controls are inside the window").toBeLessThanOrEqual(height + 0.5);
    }
  });
}

// The Overlord, 2026-12-02: "auto mode and permsiions mode should be a shift
// + tab toggle that chagnes the otulinne color fot eh message input box not a
// seletor" (#3180). The mode the terminal's footer names shows under the box
// in its words and its own colour, the box's edge wears that colour, and
// Shift+Tab in the box or a press on the mode's name steps to the next mode,
// as Shift+Tab does in the terminal.
const MODE_NAMES = { "manual mode": "Manual", "accept edits": "Accept edits", "plan mode": "Plan", "auto mode": "Auto", "don't ask": "Don't ask", "bypass permissions": "Bypass" };
const BACK_TAB = "\x1b[Z";
const shownMode = (page: Page) => box(page).getByRole("button", { name: /^Mode: / });
const edge = (page: Page) => box(page).locator(".composer-input").evaluate((input) => getComputedStyle(input).borderTopColor);

// isPill says whether a control is drawn as a pill: an edge or a fill of its
// own while nothing points at it (#3209: "no pills").
const isPill = (control: Element) => {
  const look = getComputedStyle(control);
  return look.borderTopWidth !== "0px" || look.backgroundColor !== "rgba(0, 0, 0, 0)" || look.backgroundImage !== "none";
};

test("the session's permission mode shows by the box as plain words in its own colour, which the box's edge wears, whoever changed it", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  await openGoblin(page);
  await expect(field(page)).toBeVisible();
  const plain = await edge(page);
  const looks: { name: string; ink: string; edge: string; hasIcon: boolean; isPill: boolean }[] = [];

  // Act: each mode the terminal's footer names, in the order Shift+Tab steps
  // them there.
  for (const [mode, name] of Object.entries(MODE_NAMES)) {
    relay.say({ ...closed, mode });
    await expect(shownMode(page)).toHaveText(name);
    looks.push({
      name: await shownMode(page).getAttribute("aria-label") ?? "",
      ink: await shownMode(page).evaluate((control) => getComputedStyle(control).color),
      edge: await edge(page),
      hasIcon: await shownMode(page).locator("svg, .icon").count() > 0,
      isPill: await shownMode(page).evaluate(isPill),
    });
  }

  // Assert
  expect(looks.map((look) => look.name)).toEqual(Object.values(MODE_NAMES).map((name) => "Mode: " + name));
  for (const look of looks) expect(look.edge, look.name + ": the box's edge wears its colour").toBe(look.ink);
  expect(new Set(looks.map((look) => look.ink)).size, "each mode its own colour").toBe(6);
  expect(looks.map((look) => look.edge), "no mode leaves the plain edge").not.toContain(plain);
  expect(looks.filter((look) => look.hasIcon), "no icon").toEqual([]);
  expect(looks.filter((look) => look.isPill).map((look) => look.name), "plain words, no pill").toEqual([]);
});

test("the mode's name is tinted under the pointer, ringed when the keyboard reaches it, and steps the mode from the keyboard too", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  await openGoblin(page);
  relay.say({ ...closed, mode: "auto mode" });
  await expect(shownMode(page)).toHaveText("Auto");

  // Act and Assert: the pointer over it tints it.
  await shownMode(page).hover();
  await expect.poll(() => shownMode(page).evaluate(isPill), "tinted under the pointer").toBe(true);
  await page.mouse.move(0, 0);
  await expect.poll(() => shownMode(page).evaluate(isPill), "plain again once the pointer leaves").toBe(false);

  // The keyboard reaches it from the box with Tab, and rings it.
  await field(page).focus();
  for (let presses = 0; presses < 12 && !await shownMode(page).evaluate((control) => control === document.activeElement); presses++) await page.keyboard.press("Tab");
  await expect(shownMode(page)).toBeFocused();
  const ring = await shownMode(page).evaluate((control) => ({ style: getComputedStyle(control).outlineStyle, width: parseFloat(getComputedStyle(control).outlineWidth) }));
  expect(ring.style, "the box's focus ring").toBe("solid");
  expect(ring.width, "the box's focus ring").toBeGreaterThan(0);
  await page.keyboard.press("Enter");
  await expect.poll(() => typed(relay)).toBe(BACK_TAB);
});

test("Shift+Tab in the box steps the mode once per press and keeps the keyboard there, Tab leaves the box, and a harness that names no mode keeps the plain edge", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  await openGoblin(page);
  await expect(field(page)).toBeVisible();
  const plain = await edge(page);
  relay.say({ ...closed, mode: "auto mode" });
  await expect(shownMode(page)).toHaveText("Auto");

  // Act
  await field(page).press("Shift+Tab");
  await field(page).press("Shift+Tab");

  // Assert
  await expect.poll(() => typed(relay)).toBe(BACK_TAB.repeat(2));
  await expect(field(page)).toBeFocused();
  await field(page).press("Tab");
  await expect(field(page), "Tab takes the keyboard out of the box").not.toBeFocused();
  relay.say(closed);
  await expect(shownMode(page)).toHaveCount(0);
  expect(await edge(page)).toBe(plain);
  await field(page).press("Shift+Tab");
  await expect.poll(() => typed(relay)).toBe(BACK_TAB.repeat(3));
  await expect(field(page)).toBeFocused();
});

test("a step the terminal does not take says why, from the mode's name as from Shift+Tab", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  await openGoblin(page);
  relay.say({ ...closed, mode: "plan mode" });
  await expect(shownMode(page)).toHaveText("Plan");
  relay.say({ type: "held", reason: "pipeline owns this task" });

  // Act
  await shownMode(page).click();

  // Assert
  await expect(box(page).locator(".composer-banner")).toHaveText("Not sent. The review gate holds this branch, so the terminal takes no keys until it lets go.");
  expect(typed(relay)).toBe("");
});

test.describe("on a phone's touch screen", () => {
  test.use({ viewport: { width: 393, height: 852 }, hasTouch: true, isMobile: true });

  test("a tap on the mode's name by the box, a full 44 px target, steps to the next mode and leaves the keyboard where it was", async ({ page }) => {
    // Arrange
    const relay = await open(page);
    await openGoblin(page);
    relay.say({ ...closed, mode: "accept edits" });
    await expect(shownMode(page)).toHaveText("Accept edits");
    await expect(shownMode(page)).toBeInViewport({ ratio: 1 });
    const target = await shownMode(page).boundingBox();
    expect(target?.height, "a full-size target").toBeGreaterThanOrEqual(44);
    expect(target?.width, "a full-size target").toBeGreaterThanOrEqual(44);
    await field(page).blur();

    // Act and Assert: a tap brings up no keyboard, and one while he writes
    // does not put it away.
    await shownMode(page).tap();
    await expect.poll(() => typed(relay)).toBe(BACK_TAB);
    await expect(field(page)).not.toBeFocused();
    await expect(shownMode(page)).not.toBeFocused();
    await field(page).focus();
    await shownMode(page).tap();
    await expect.poll(() => typed(relay)).toBe(BACK_TAB.repeat(2));
    await expect(field(page)).toBeFocused();
  });
});
