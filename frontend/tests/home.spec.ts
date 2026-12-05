import { chooseView, expect, openSettings, test, type Page } from "./site";
import { at, box, field, GOBLIN, NAME, OTHER, open, PAGE, snapshot } from "./session-board";

// Home (#3053), his focused chat with the CEO and the view the board opens
// on: the CEO's conversation alone in one 720 px column with today's box,
// the CEO in the middle of the top bar as the Board's 2D goblin with the
// word of its state (#3391), and the goblins at work in a row of 3D goblins
// centred under it, one waiting on him in amber (the Overlord, 2026-12-04:
// "In header banner use 2d goblins on in home chat 3d should be use"). The supervisor and the CEO's
// conversation are played by tests/session-board.ts.
test.use({ opensOnBoard: false });

const CEO = { id: "ceo-1", native_id: "n-ceo", harness: "claude", role: "ceo", task_id: "", generation: "ceo-g1", phase: "working" };
const IVY = OTHER.goblin_name + " - " + OTHER.goblin_title;
const DEX = { ...GOBLIN, id: "cg-dex", title: "Taste the tests; Claude Code", goblin_name: "Dex", goblin_title: "Test Taster", generation: "cg-dex-1" };
const RESTING = { ...GOBLIN, id: "cg-rest", title: "Rest a while; Claude Code", goblin_name: "Rex", goblin_title: "Napper", phase: "paused", generation: "cg-rest-1" };
// Ivy's question is an item in his Command Center, so her card reads Waiting
// on you.
const IVY_WAITS = { id: "waiting-cg-other-1", identity: "i".repeat(64), task: OTHER.id, title: "Waiting on you: pick the settings layout", state: "open", created_at: at, updated_at: at };
const board = (dex: object = DEX) => snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [GOBLIN, { ...OTHER, phase: "waiting", waiting_on: "overlord" }, dex, RESTING], reviews: [IVY_WAITS] });

const AMBER = "rgb(243, 197, 120)";
const views = (page: Page) => page.getByRole("group", { name: "Workspace view" });
const home = (page: Page) => page.getByRole("complementary", { name: "Home" });
const crew = (page: Page) => page.getByRole("region", { name: /^(The CEO and the goblins|The goblins) at work$/ });
// Wider than a phone the CEO is in Home's row, named with its state (the
// Overlord, 2026-12-04: "on desktop and tablet width we dont need ceo in the
// header"); on a phone it is in the top bar, with the drop-down of the
// goblins it opens.
const ceo = (page: Page, state: string) => crew(page).getByRole("group", { name: "CEO, " + state, exact: true });
const goblins = (page: Page) => page.getByRole("group", { name: "The goblins", exact: true });
// A phone's top bar draws the CEO as its 2D goblin; Home's row wider than a
// phone as its 3D goblin, its state picture or its loop.
const CEO_PICTURE = ".goblin-avatar.persona-ceo";
const conversation = (page: Page) => home(page).getByRole("region", { name: "Messages", exact: true });
const sidewaysScroll = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth > innerWidth);

test("the board opens on Home: the CEO's conversation alone in one 720 px column with its box, the CEO at the top centre with its state's light and the AFK switch under it, no CEO in the top bar, and the goblins at work either side", async ({ page }, testInfo) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });

  // Act
  await open(page, board());

  // Assert: Home, and nothing of the Board or a goblin's panel.
  await expect(views(page).getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
  await expect(conversation(page)).toContainText("Read the brief");
  await expect(box(page, "CEO")).toBeVisible();
  await expect(page.locator(".task-board")).toBeHidden();
  await expect(page.locator("#panel-title")).toHaveCount(0);
  await expect(box(page, NAME)).toHaveCount(0);

  // Assert: no CEO in the top bar. In Home's row the CEO named with its
  // state, which a light in the corner of its picture shows in place of
  // words, and the AFK switch under it, between the goblins at work, Zeke
  // and Ivy on its left and Dex on its right, each by its name alone, and no
  // paused goblin. AFK is off, so no embers.
  await expect(page.locator(".topbar .ceo-menu")).toHaveCount(0);
  const centre = ceo(page, "Working");
  await expect(centre.locator("p")).toHaveText("CEO");
  const picture = (await centre.locator(".goblin-loop.ceo-working").boundingBox())!;
  expect(picture.width, "the 3D goblin at 96 px").toBe(96);
  const light = (await centre.locator(".status-dot").boundingBox())!;
  expect(light.x + light.width, "the light in the picture's right corner").toBeLessThanOrEqual(picture.x + picture.width);
  expect(light.x).toBeGreaterThan(picture.x + picture.width / 2);
  expect(light.y, "and in its upper half").toBeLessThan(picture.y + picture.height / 2);
  const afk = (await centre.getByRole("switch", { name: "AFK mode", exact: true }).boundingBox())!;
  expect(afk.y, "the AFK switch under the CEO").toBeGreaterThanOrEqual(picture.y + picture.height);
  expect(Math.abs(afk.x + afk.width / 2 - 720), "and centred under it").toBeLessThan(2);
  await expect(crew(page).locator(".home-embers")).toHaveCount(0);
  await expect(crew(page).locator(".home-goblin")).toHaveText(["Zeke", "Ivy", "Dex"]);
  const [zeke, dex, middle] = await Promise.all([crew(page).getByRole("button", { name: "Open " + NAME, exact: true }), crew(page).getByRole("button", { name: /^Open Dex/ }), centre].map(async (part) => (await part.boundingBox())!));
  expect(zeke.x + zeke.width).toBeLessThanOrEqual(middle.x);
  expect(dex.x).toBeGreaterThanOrEqual(middle.x + middle.width);
  expect(Math.abs(middle.x + middle.width / 2 - 720), "the CEO at the top centre").toBeLessThan(2);
  expect((await crew(page).locator(".home-goblin .goblin-loop").first().boundingBox())!.width).toBe(40);

  // Assert: one 720 px column, the box as wide as the conversation.
  const [column, field] = await Promise.all([home(page).locator(".conversation-items"), box(page, "CEO")].map(async (part) => (await part.boundingBox())!));
  expect(column.width).toBeLessThanOrEqual(720);
  expect(field.width).toBeLessThanOrEqual(720);
  // The conversation draws no scroll bar (#3346), so its column sits over
  // the box.
  expect(Math.abs(field.x + field.width / 2 - (column.x + column.width / 2)), "the box under the conversation's column").toBeLessThan(8);
  expect(await sidewaysScroll(page)).toBe(false);
  await page.screenshot({ path: testInfo.outputPath("home-1440.png") });
});

for (const width of [768, 1440]) {
  test(`Home keeps a full roster compact and above the conversation at ${width} px`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 900 });
    const tasks = Array.from({ length: 40 }, (_, index) => ({ ...GOBLIN, id: `crew-${index}`, goblin_name: `Goblin ${index}`, generation: `crew-${index}` }));
    await open(page, snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks }));

    const row = crew(page);
    await expect(row.locator(".home-goblin")).toHaveCount(40);
    const [rowBox, conversationBox, ceoBox] = await Promise.all([row, conversation(page), ceo(page, "Working")].map(async (part) => (await part.boundingBox())!));
    expect(rowBox.height).toBeLessThan(200);
    expect(rowBox.y + rowBox.height).toBeLessThanOrEqual(conversationBox.y);
    expect(Math.abs(ceoBox.x + ceoBox.width / 2 - width / 2)).toBeLessThan(2);
    expect(await sidewaysScroll(page)).toBe(false);
    await page.screenshot({ path: testInfo.outputPath(`full-roster-${width}.png`) });
    for (const side of await row.locator(".home-side").all()) {
      await side.getByRole("button").last().focus();
      await expect(side.getByRole("button").last()).toBeInViewport();
    }
  });
}

test("a phone keeps the crew above the conversation with a full roster", async ({ page }, testInfo) => {
  await page.setViewportSize({ width: 375, height: 812 });
  const tasks = Array.from({ length: 40 }, (_, index) => ({ ...GOBLIN, id: `crew-${index}`, goblin_name: `Goblin ${index}`, generation: `crew-${index}` }));
  await open(page, snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks }));
  const row = crew(page);
  await expect(row.locator(".home-goblin")).toHaveCount(40);
  const [rowBox, conversationBox] = await Promise.all([row, conversation(page)].map(async (part) => (await part.boundingBox())!));
  expect(rowBox.height).toBeLessThan(100);
  expect(rowBox.y + rowBox.height).toBeLessThanOrEqual(conversationBox.y);
  expect(await sidewaysScroll(page)).toBe(false);
  await page.screenshot({ path: testInfo.outputPath("full-roster-375.png") });
  await row.locator(".home-goblin").first().click();
  await expect(box(page, "Goblin 0 - Touch Wrangler")).toBeVisible();
  await page.locator(".topbar").getByRole("button", { name: /^CEO, .*\. The goblins$/ }).click();
  await goblins(page).getByRole("button", { name: /^CEO / }).click();
  await expect(box(page, "CEO")).toBeVisible();
});

// #3188: while the CEO is away from its terminal, as between two of its
// processes, Home says so on its line under the crew, as the CEO's panel says
// it in its header, and once the CEO is back says for a moment, as a note
// rather than trouble, that its chat picked the CEO's session up again.
test("Home says while the CEO is away, and once it is back that its chat picked its session up again", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board());
  await expect(conversation(page)).toContainText("Read the brief");
  const chatState = home(page).locator(".panel-chat-state");
  const away = "The CEO is not running in its terminal now. The chat picks its session up again once it is back.";
  const sayAway = (why: string) => page.evaluate((data) => window.dispatchEvent(new CustomEvent("fixture-messages", { detail: { type: "away", data } })), why);

  // Act: its process ends.
  await sayAway(away);

  // Assert
  await expect(chatState).toHaveText(away);
  await expect(chatState).not.toHaveClass(/is-note/);

  // Act: the next takes its session.
  await sayAway("");

  // Assert
  await expect(chatState).toHaveText("Picked up the session again.");
  await expect(chatState).toHaveClass(/is-note/);
});

// The goblin's picture says what its name says, so two states that read the
// same word show the same picture.
for (const [state, picture, word] of [["started", "thinking", "Starting"], ["idle", "idle", "Waiting for input"], ["done", "done", "Turn finished"], ["stale", "failed", "No fresh evidence"], ["unavailable", "failed", "No fresh evidence"]]) {
  test(`the CEO whose session reads ${state} shows the 3D goblin's ${picture} picture and is named ${word}`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 1440, height: 900 });

    // Act
    await open(page, snapshot({ ceo_session: CEO.id, sessions: [{ ...CEO, runtime: { state, reason: "", at } }], tasks: [GOBLIN] }));

    // Assert
    await expect(ceo(page, word).locator("p")).toHaveText("CEO");
    await expect(ceo(page, word).locator(".ceo-state")).toHaveClass(new RegExp("\\bstate-" + picture + "\\b"));
  });
}

// A CEO that is not running, in a home that never started one or whose CEO
// was closed, is named so with the failed picture, as its deck says no CEO
// is running, never Supervising at work.
for (const [home, fields] of [["that never started one", { ceo_configured: true }], ["whose CEO was closed", { ceo_closed: true }]] as const) {
  test(`in a home ${home} Home's CEO is named Not running with the 3D goblin's failed picture`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 1440, height: 900 });

    // Act
    await open(page, snapshot({ ...fields, ceo_runs: false, ceo_terminal: "", tasks: [GOBLIN] }));

    // Assert
    await expect(ceo(page, "Not running").locator(".ceo-state")).toHaveClass(/\bstate-failed\b/);
    // As on the Board's bar, no AFK switch while AFK is off.
    await expect(page.getByRole("switch", { name: "AFK mode", exact: true })).toHaveCount(0);
  });
}

// What the first-run page reads of this machine before it offers the board.
const SETUP = { home: "C:\\Users\\overlord\\AppData\\Local\\CodeGoblins", agent: "claude", projects_root: "", checkouts: [], agents: [{ id: "claude", name: "Claude Code", recommended: true, note: "the best experience", installed: true, sign_in: "signed_in" }], ceo_runs: false };

test("the first-run page's Open the board without a CEO opens the Board, not Home, and Home then shows its CEO not running with no AFK switch, as the Board's bar does", async ({ page }) => {
  // Arrange: a home that has had no CEO, so the board opens on its first-run
  // page.
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.addInitScript((data) => {
    class FirstSnapshot extends EventTarget {
      constructor() {
        super();
        setTimeout(() => this.dispatchEvent(new MessageEvent("snapshot", { data })));
      }
      close() {}
    }
    Object.defineProperty(window, "EventSource", { value: FirstSnapshot });
  }, JSON.stringify(snapshot({ ceo_runs: false, ceo_terminal: "", ceo_harness: "" })));
  await page.route("**/api/**", (route) => route.fulfill({ status: 404, json: { error: "No fixture for this resource" } }));
  await page.route("**/api/setup?root=*", (route) => route.fulfill({ json: SETUP }));
  await page.goto("/");

  // Act
  await page.getByRole("button", { name: "Open the board without a CEO", exact: true }).click();

  // Assert
  await expect(views(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator(".task-board")).toBeVisible();
  await expect(home(page)).toHaveCount(0);
  await expect(page.getByRole("switch", { name: "AFK mode", exact: true })).toHaveCount(0);

  // Act
  await views(page).getByRole("button", { name: "Home", exact: true }).click();

  // Assert
  await expect(ceo(page, "Not running")).toBeVisible();
  await expect(page.getByRole("switch", { name: "AFK mode", exact: true })).toHaveCount(0);
});

// Home is meant to be as light and fast as Zed (the Overlord, 2 Dec), so it
// loads no view it does not show and hands him the keyboard at once.
test("Home loads no view it does not show: the canvas behind it stays empty and Orchestration's code waits for its tab", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  const fetchedViews: string[] = [];
  page.on("request", (request) => { if (/\/assets\/(Orchestration|Lineage)-[^/]*\.js$/.test(request.url())) fetchedViews.push(request.url()); });

  // Act
  await open(page, board());
  await expect(conversation(page)).toContainText("Read the brief");

  // Assert
  await expect(page.locator(".canvas-region")).toBeHidden();
  await expect(page.locator(".canvas-region")).toBeEmpty();
  expect(fetchedViews).toEqual([]);

  // Act
  await views(page).getByRole("button", { name: "Orchestration", exact: true }).click();

  // Assert
  await expect(page.locator(".orchestration")).toBeVisible();
  expect(fetchedViews).toHaveLength(1);
});

// The Overlord, 2026-12-03, on his phone over the VPN: "reconntecting with no
// home view in phoen vpn pill doesnt look and fomrat correctly make sure its
// minimal and small and centered in screen" (#3360).
for (const [width, height] of [[1440, 900], [768, 1024], [375, 812]]) {
  test(`at ${width} px, until its first snapshot arrives, the board shows one small connection pill centered on the screen under the usual top bar`, async ({ page }, testInfo) => {
    // Arrange: no supervisor answers, so the first snapshot never comes.
    await page.setViewportSize({ width, height });

    // Act
    await page.goto("/");

    // Assert: the one pill, small and in the middle of the screen.
    const pill = page.getByRole("status").filter({ hasText: /^(Connecting|Reconnecting)$/ });
    await expect(pill).toHaveCount(1);
    await expect(page.locator(".topbar").getByRole("status")).toHaveCount(0);
    const shown = (await pill.boundingBox())!;
    expect(Math.abs(shown.x + shown.width / 2 - width / 2), "centered across").toBeLessThanOrEqual(2);
    expect(Math.abs(shown.y + shown.height / 2 - height / 2), "centered down").toBeLessThanOrEqual(2);
    expect(shown.width, "small").toBeLessThanOrEqual(200);
    await expect(home(page)).toBeHidden();
    await expect(page.getByRole("link", { name: "Code Goblins home", exact: true })).toBeVisible();
    await expect(page.locator(".topbar.phone-bar")).toHaveCount(0);
    expect(await sidewaysScroll(page)).toBe(false);
    await page.screenshot({ path: testInfo.outputPath(`home-connecting-${width}.png`) });
  });
}

test("on a desktop Home hands the keyboard to the CEO's box when the board opens and when he comes back from the Board", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });

  // Act
  await open(page, board());

  // Assert
  await expect(field(page, "CEO")).toBeFocused();

  // Act
  await views(page).getByRole("button", { name: "Board", exact: true }).click();
  await expect(page.locator(".task-board")).toBeVisible();
  await views(page).getByRole("button", { name: "Home", exact: true }).click();

  // Assert
  await expect(field(page, "CEO")).toBeFocused();
});

// Home draws the CEO in Modern Chat whatever style the CEO's panel keeps, so
// under Classic, a browser's saved choice, its box takes the keyboard as well.
test.describe("under the Classic chat style", () => {
  test.use({ chatStyle: "classic", hadTour: false });

  test("a desktop user who skipped the tour presses Home and the CEO's box beside its conversation has the keyboard", async ({ page }) => {
    // Arrange: a browser that still owes its tour, which shows the Board with
    // the CEO's terminal beside it.
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.addInitScript(() => localStorage.setItem("ceo-tour", "due"));
    await open(page, board());
    await page.getByRole("dialog").getByRole("button", { name: "Skip the tour" }).click();
    await expect(views(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");

    // Act
    await views(page).getByRole("button", { name: "Home", exact: true }).click();

    // Assert
    await expect(conversation(page)).toContainText("Read the brief");
    await expect(field(page, "CEO")).toBeFocused();
  });

  test("a CEO that starts again while its terminal behind Home holds his typing opens on the Board with the keyboard in the box the hold keeps under that terminal", async ({ page }) => {
    // Arrange: Home with the CEO's turn under way, then its terminal behind
    // the conversation holds his typing, so the box's Stop goes.
    await page.setViewportSize({ width: 1440, height: 900 });
    const relay = await open(page, board());
    await expect(field(page, "CEO")).toBeFocused();
    await expect.poll(() => relay.views).toBeGreaterThan(0);
    relay.say({ type: "screen", asking: false, open: false, working: true });
    const stop = box(page, "CEO").getByRole("button", { name: "Stop", exact: true });
    await expect(stop).toBeVisible();
    relay.say({ type: "held", reason: "pipeline owns this task" });
    await expect(stop).toHaveCount(0);

    // Act: the CEO starts again in its terminal, not registered yet, so the
    // snapshot names no harness for it.
    await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })), { ...board(), revision: 2, ceo_starting: true, ceo_harness: "" });

    // Assert
    await expect(views(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#panel-title")).toHaveText("CEO");
    // A hold keeps Classic's box, which queues his words until it lets go
    // (#3202).
    await expect(page.getByRole("textbox", { name: "Terminal input", exact: true })).toBeVisible();
    await expect(field(page, "CEO")).toBeFocused();
  });
});

test("the switch keys on Home open the Board on the goblin they reach", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board());
  await expect(field(page, "CEO")).toBeFocused();

  // Act
  await page.keyboard.press("Control+Alt+ArrowDown");

  // Assert
  await expect(views(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator("#panel-title")).toHaveText(NAME);
  await expect(page.locator(".task-board")).toBeVisible();
});

test.describe("in Classic", () => {
  test.use({ chatStyle: "classic" });

  test("the switch keys on Home hand the keyboard to the terminal Classic draws for the goblin on the Board", async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 1440, height: 900 });
    await open(page, board());
    await expect(field(page, "CEO")).toBeFocused();

    // Act
    await page.keyboard.press("Control+Alt+ArrowDown");

    // Assert
    await expect(views(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#panel-title")).toHaveText(NAME);
    await expect(page.getByRole("textbox", { name: "Terminal input", exact: true })).toBeFocused();
  });
});

test("a panel he maximized before keeps Home's CEO centred with no column beside it", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.addInitScript(() => {
    localStorage.setItem("ceo-pane-maximized", "true");
    localStorage.setItem("ceo-terminal-maximized", "true");
  });

  // Act
  await open(page, board());

  // Assert
  await expect(conversation(page)).toContainText("Read the brief");
  const centre = (await ceo(page, "Working").boundingBox())!;
  expect(Math.abs(centre.x + centre.width / 2 - 720), "the CEO centred").toBeLessThan(2);
  await expect(page.locator(".panel-side")).toHaveCount(0);
});

test("a Control-click on the brand opens the board in a tab of its own and leaves this one on the Board", async ({ page, context }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board());
  await views(page).getByRole("button", { name: "Board", exact: true }).click();
  await expect(page.locator(".task-board")).toBeVisible();

  // Act
  const [opened] = await Promise.all([context.waitForEvent("page"), page.getByRole("link", { name: "Code Goblins home", exact: true }).click({ modifiers: ["ControlOrMeta"] })]);

  // Assert
  await opened.waitForLoadState();
  expect(opened.url()).toBe(new URL("/", page.url()).href);
  await opened.close();
  await expect(views(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator(".task-board")).toBeVisible();
});

test("on a phone Home hands out no keyboard, since it would cover the conversation", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });

  // Act
  await open(page, board());
  await expect(conversation(page)).toContainText("Read the brief");

  // Assert
  await expect(field(page, "CEO")).toBeVisible();
  await expect(field(page, "CEO")).not.toBeFocused();
});

test("a goblin waiting on him reads its name in amber on Home, a click opens its conversation in Home's column (#3123), Home brings the CEO's conversation back, and the Board then shows the CEO beside it", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board());
  const ivy = crew(page).getByRole("button", { name: "Open " + IVY + ", waiting on you", exact: true });
  await expect(ivy).toHaveCSS("color", AMBER);
  await expect(crew(page).getByRole("button", { name: "Open " + NAME, exact: true })).not.toHaveCSS("color", AMBER);

  // Act
  await ivy.click();

  // Assert
  await expect(views(page).getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
  await expect(box(page, IVY)).toBeVisible();
  await expect(box(page, "CEO")).toHaveCount(0);
  await expect(page.locator("#panel-title")).toHaveCount(0);
  await expect(page.locator(".task-board")).toBeHidden();

  // Act
  await views(page).getByRole("button", { name: "Home", exact: true }).click();

  // Assert
  await expect(conversation(page)).toContainText("Read the brief");
  await expect(box(page, "CEO")).toBeVisible();
  await expect(box(page, IVY)).toHaveCount(0);
  await expect(page.locator("#panel-title")).toHaveCount(0);
  await expect(page.locator(".task-board")).toBeHidden();

  // Act: the Board shows the CEO's panel beside it, as Back does.
  await views(page).getByRole("button", { name: "Board", exact: true }).click();

  // Assert
  await expect(page.locator(".task-board")).toBeVisible();
  await expect(page.locator("#panel-title")).toHaveText("CEO");
});

test("each goblin at work on Home shows its state as a light in its picture's corner and no words under its name, amber when it waits on him, with Working and how long it has worked by its card's clock in its description", async ({ page }) => {
  // Arrange: the board opens half a minute after the goblins started, with
  // Dex blocked on a question for the CEO.
  await page.clock.install({ time: new Date(Date.parse(at) + 30_000) });
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board({ ...DEX, phase: "blocked", reason: "Waiting on the CEO: which test runner?" }));
  const zeke = crew(page).getByRole("button", { name: "Open " + NAME, exact: true });
  const ivy = crew(page).getByRole("button", { name: "Open " + IVY + ", waiting on you", exact: true });
  const dex = crew(page).getByRole("button", { name: "Open Dex - Test Taster", exact: true });
  await expect(crew(page).locator(".home-goblin")).toHaveText(["Zeke", "Ivy", "Dex"]);
  await expect(zeke).toHaveAccessibleDescription("Working");
  await expect(dex).toHaveAccessibleDescription("Waiting on the CEO");
  await expect(ivy.locator(".status-dot")).toHaveCSS("background-color", AMBER);
  await expect(zeke.locator(".status-dot")).not.toHaveCSS("background-color", AMBER);
  for (const goblin of [zeke, ivy, dex]) {
    const [picture, light] = await Promise.all([goblin.locator(".goblin-loop"), goblin.locator(".status-dot")].map(async (part) => (await part.boundingBox())!));
    expect(light.x + light.width / 2, "the light in the picture's right corner").toBeGreaterThan(picture.x + picture.width * 0.75);
    expect(light.y + light.height / 2, "and its top").toBeLessThan(picture.y + picture.height * 0.25);
  }

  // Act
  await page.clock.fastForward("13:30");

  // Assert
  await expect(zeke).toHaveAccessibleDescription("Working 14m");

  // Act
  await page.clock.fastForward("01:00");

  // Assert
  await expect(zeke).toHaveAccessibleDescription("Working 15m");
  await expect(crew(page).locator(".home-goblin")).toHaveText(["Zeke", "Ivy", "Dex"]);
});

// Demon time (#3335): while AFK mode is on, the CEO answers the goblins in
// his place, and Home's crew says so in red: its AFK switch, and the CEO and
// each goblin as their demon time loops (#3354), whose sheets carry their red
// glow and embers, held at rest while they do not work, never a wash behind
// them.
const RED = "rgb(239, 142, 131)";
const AFK_ON = { state: "on", since: at, from: "board", decided: 0, held: [] };

test("with AFK on, Home's crew is in demon time: the CEO and each goblin are their demon time loops, at rest while they wait, with nothing behind them and nothing clipping, rounding or filtering them, and the AFK switch under the CEO is on and red", async ({ page }, testInfo) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });

  // Act
  await open(page, snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [GOBLIN, { ...OTHER, phase: "waiting", waiting_on: "overlord" }, DEX], reviews: [IVY_WAITS], afk: AFK_ON }));

  // Assert
  const afk = ceo(page, "Working").getByRole("switch", { name: "AFK mode", exact: true });
  await expect(afk).toHaveAttribute("aria-checked", "true");
  await expect(afk).toHaveCSS("border-color", RED);
  await expect(afk.locator(".afk-toggle-track")).toHaveCSS("background-color", RED);
  await expect(ceo(page, "Working").locator(".goblin-loop")).toHaveClass("goblin-loop ceo-demon");
  await expect(ceo(page, "Working").locator(".ceo-state")).toHaveCount(0);
  await expect(crew(page).getByRole("button", { name: "Open " + NAME, exact: true }).locator(".goblin-loop")).toHaveClass(/^goblin-loop (builder|reviewer|tester)-demon$/);
  await expect(crew(page).getByRole("button", { name: "Open " + IVY + ", waiting on you", exact: true }).locator(".goblin-loop")).toHaveClass(/^goblin-loop (builder|reviewer|tester)-demon at-rest$/);
  for (const loop of await crew(page).locator(".goblin-loop").all()) {
    await expect(loop).toHaveCSS("filter", "none");
    await expect(loop).toHaveCSS("border-radius", "0px");
    for (const box of [loop, loop.locator("xpath=.."), loop.locator("xpath=../..")]) await expect(box).toHaveCSS("overflow", "visible");
  }
  await expect(crew(page)).toHaveCSS("background-image", "none");
  await expect(crew(page)).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await expect(crew(page).locator(".home-embers")).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath("home-afk-1440.png") });
});

test("with AFK on, a CEO waiting for his next message holds its demon time loop at rest", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });

  // Act
  await open(page, snapshot({ ceo_session: CEO.id, sessions: [{ ...CEO, runtime: { state: "idle", reason: "", at } }], tasks: [GOBLIN], afk: AFK_ON }));

  // Assert
  const picture = ceo(page, "Waiting for input");
  await expect(picture.locator(".goblin-loop")).toHaveClass("goblin-loop ceo-demon at-rest");
  await expect(picture.locator(".goblin-loop")).toHaveCSS("animation-name", "none");
  await expect(picture.locator(".ceo-state")).toHaveCount(0);
});

// A CEO that waits or is not running says so in its amber or red picture,
// which demon time keeps, since that is when the goblins rely on it.
for (const [when, fields, picture] of [
  ["blocked", { ceo_session: CEO.id, sessions: [{ ...CEO, runtime: { state: "blocked", reason: "", at } }] }, "waiting"],
  ["closed", { ceo_closed: true, ceo_runs: false, ceo_terminal: "" }, "failed"],
] as const) {
  test(`with AFK on, a CEO that is ${when} keeps its ${picture} picture rather than its demon time loop`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 1440, height: 900 });

    // Act
    await open(page, snapshot({ ...fields, tasks: [GOBLIN], afk: AFK_ON }));

    // Assert
    const centre = crew(page).getByRole("group", { name: /^CEO, / });
    await expect(centre.locator(".ceo-state")).toHaveClass(new RegExp("\\bstate-" + picture + "\\b"));
    await expect(centre.locator(".goblin-loop")).toHaveCount(0);
    await expect(centre.getByRole("switch", { name: "AFK mode", exact: true })).toHaveAttribute("aria-checked", "true");
  });
}

// The goblins' short loops (#3354): a goblin at work plays its kind's working
// loop while it works, as its light breathes, and shows its still otherwise.
// The builder, reviewer and tester have loops of their own and every other
// kind shows the builder's.
const kind = (id: string, title: string, name: string, phase = "working") => ({ ...GOBLIN, id, title: title + "; Claude Code", goblin_name: name, goblin_title: "Kind", generation: id + "-1", phase });
const KINDS = [kind("cg-bo", "Build the loops", "Bo"), kind("cg-rae", "Review the diff", "Rae"), kind("cg-tess", "Test the keyboard", "Tess", "waiting"), kind("cg-dug", "Hunt the crash", "Dug")];

for (const [when, afk, looks] of [
  ["", { state: "off" }, ["builder-working", "reviewer-working", "tester-still", "builder-working", "ceo-working"]],
  ["with AFK on ", AFK_ON, ["builder-demon", "reviewer-demon", "tester-demon at-rest", "builder-demon", "ceo-demon"]],
] as const) {
  test(`${when}each goblin at work on Home is its kind's ${afk.state === "on" ? "demon time" : "short"} loop, a builder, reviewer or tester its own and any other kind the builder's, ${afk.state === "on" ? "at rest" : "still"} while it waits, and the CEO at work its own`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 1440, height: 900 });

    // Act
    await open(page, snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: KINDS, afk }));

    // Assert
    const loop = (name: string) => crew(page).getByRole("button", { name: "Open " + name + " - Kind", exact: true }).locator(".goblin-loop");
    await expect(crew(page).getByRole("button")).toHaveText(["Bo", "Rae", "Tess", "Dug"]);
    for (const [index, name] of ["Bo", "Rae", "Tess", "Dug"].entries()) await expect(loop(name)).toHaveClass("goblin-loop " + looks[index]);
    await expect(ceo(page, "Working").locator(".goblin-loop")).toHaveClass("goblin-loop " + looks[4]);
    await expect(loop("Bo")).toHaveCSS("animation-name", "goblin-loop-play");
    await expect(loop("Tess")).toHaveCSS("animation-name", "none");
  });
}

test("each light on Home's crew is a small glass bead that breathes slowly while its goblin works and stands steady while it waits, and on a screen set to reduce motion neither the lights nor the goblins' loops move", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [GOBLIN, { ...OTHER, phase: "waiting", waiting_on: "overlord" }], reviews: [IVY_WAITS], afk: AFK_ON }));
  const working = crew(page).getByRole("button", { name: "Open " + NAME, exact: true }).locator(".status-dot");
  const waiting = crew(page).getByRole("button", { name: "Open " + IVY + ", waiting on you", exact: true }).locator(".status-dot");
  const ceoLight = ceo(page, "Working").locator(".status-dot");

  // Assert
  await expect(working).toHaveCSS("animation-name", "home-light");
  await expect(ceoLight).toHaveCSS("animation-name", "home-light");
  await expect(waiting).toHaveCSS("animation-name", "none");
  expect(await working.evaluate((node) => getComputedStyle(node, "::after").backgroundImage)).toContain("radial-gradient");

  // Act
  await page.emulateMedia({ reducedMotion: "reduce" });

  // Assert
  await expect(working).toHaveCSS("animation-name", "none");
  await expect(ceoLight).toHaveCSS("animation-name", "none");
  for (const loop of await page.locator(".goblin-loop").all()) await expect(loop).toHaveCSS("animation-name", "none");
});

test("the AFK switch under Home's CEO asks before AFK goes on, as the Board's does", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board());

  // Act
  await ceo(page, "Working").getByRole("switch", { name: "AFK mode", exact: true }).click();

  // Assert
  const question = page.getByRole("dialog", { name: "Go AFK?", exact: true });
  await expect(question).toBeVisible();

  // Act
  await question.getByRole("button", { name: "Cancel", exact: true }).click();

  // Assert
  await expect(question).toHaveCount(0);
  await expect(page.getByRole("switch", { name: "AFK mode", exact: true })).toHaveAttribute("aria-checked", "false");
});

// On a phone the switch sits in the CEO's drop-down, which scrolls, so what
// it says, a refusal or the words of a switch that cannot be read, is a line
// of the drop-down inside the screen.
for (const [what, afk] of [["a refusal", AFK_ON], ["the words of a switch that cannot be read", { state: "unreadable", since: "", from: "", decided: 0, held: [] }]] as const) {
  test(`on a 390 px phone ${what} of the AFK switch is a line of the CEO's drop-down inside the screen`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width: 390, height: 844 });
    await open(page, snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [GOBLIN], afk }));
    await page.route("**/api/afk", (route) => route.fulfill({ status: 403, json: { error: "Switch AFK in the Code Goblins window." } }));
    await page.locator(".topbar").getByRole("button", { name: /^CEO, .*\. The goblins$/ }).click();
    const dropDown = goblins(page);
    // With AFK on, his first press back offers to turn it off; he stays AFK
    // and is back at the drop-down.
    if (afk.state === "on") await page.getByRole("dialog", { name: "Welcome back", exact: true }).getByRole("button", { name: "Stay AFK", exact: true }).click();

    // Act
    if (afk.state === "on") await dropDown.getByRole("switch", { name: "AFK mode", exact: true }).click();

    // Assert
    const said = afk.state === "on" ? dropDown.getByRole("alert") : dropDown.getByText("Unreadable: a press resets it", { exact: true });
    await expect(said).toBeVisible();
    const [box, shown, afkSwitch] = await Promise.all([said, dropDown, dropDown.getByRole("switch", { name: "AFK mode", exact: true })].map(async (part) => (await part.boundingBox())!));
    expect(box.x, "inside the drop-down").toBeGreaterThanOrEqual(shown.x);
    expect(box.x + box.width, "inside the drop-down").toBeLessThanOrEqual(shown.x + shown.width);
    expect(shown.x + shown.width, "inside the screen").toBeLessThanOrEqual(390);
    expect(box.y, "under the switch").toBeGreaterThanOrEqual(afkSwitch.y + afkSwitch.height);
    expect((await page.locator(".topbar").boundingBox())!.height).toBe(56);
    expect(await sidewaysScroll(page)).toBe(false);
  });
}

test("an empty Home chat says what the goblins should take on, a quick start under the box puts its words in the box with the keyboard after them and sends nothing, and the empty chat of a goblin picked there keeps No messages yet", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  const posts: string[] = [];
  page.on("request", (request) => { if (request.method() === "POST" && new URL(request.url()).pathname === "/api/actions") posts.push(request.postData() ?? ""); });
  const relay = await open(page, board(), undefined, { ...PAGE, messages: [] });
  const greeting = conversation(page).getByText("What should the goblins take on?", { exact: true });
  const starts = home(page).getByRole("group", { name: "Quick starts" });
  await expect(greeting).toBeVisible();
  await expect(conversation(page).getByText("No messages yet", { exact: true })).toHaveCount(0);
  await expect(starts.getByRole("button")).toHaveText(["What waits on me?", "Start a goblin on an issue", "What landed today?"]);
  const [under, composer] = await Promise.all([starts, box(page, "CEO")].map(async (part) => (await part.boundingBox())!));
  expect(under.y, "the quick starts under the box").toBeGreaterThanOrEqual(composer.y + composer.height);

  // Act
  await starts.getByRole("button", { name: "Start a goblin on an issue" }).click();

  // Assert: the words wait in the box for him, and the starts go while it
  // holds words.
  await expect(field(page, "CEO")).toHaveValue("Start a goblin on an issue");
  await expect(field(page, "CEO")).toBeFocused();
  expect(await field(page, "CEO").evaluate((text: HTMLTextAreaElement) => [text.selectionStart, text.selectionEnd])).toEqual([26, 26]);
  await expect(starts).toBeHidden();
  await expect(greeting).toBeVisible();
  expect(relay.typed).toEqual([]);
  expect(posts).toEqual([]);

  // Act
  await field(page, "CEO").fill("");

  // Assert
  await expect(starts).toBeVisible();

  // Act: a start that reaches the box while it holds his words.
  await field(page, "CEO").fill("Ship the fix");
  await page.evaluate(() => window.dispatchEvent(new CustomEvent("ceo-start-message", { detail: "What waits on me?" })));
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));

  // Assert
  expect(await field(page, "CEO").inputValue()).toBe("Ship the fix");

  // Act: the goblin picked there opens its own empty chat in Home's column
  // (#3123).
  await crew(page).getByRole("button", { name: "Open " + NAME, exact: true }).click();

  // Assert
  await expect(box(page, NAME)).toBeVisible();
  await expect(conversation(page).getByText("No messages yet", { exact: true })).toBeVisible();
  await expect(conversation(page).getByText("What should the goblins take on?", { exact: true })).toHaveCount(0);
  await expect(page.getByRole("group", { name: "Quick starts" })).toHaveCount(0);
});

test("Home CEO returns to its chat after picking a goblin", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, board());
  await crew(page).getByRole("button", { name: "Open " + NAME, exact: true }).click();
  await expect(box(page, NAME)).toBeVisible();
  await crew(page).getByRole("button", { name: "Open CEO chat" }).click();
  await expect(box(page, "CEO")).toBeVisible();
});

test("on a phone an empty Home chat has its quick starts under its line, above the box, they give way while the keyboard is in the box, and a tap on one fills the box", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });
  const relay = await open(page, board(), undefined, { ...PAGE, messages: [] });
  const greeting = conversation(page).getByText("What should the goblins take on?", { exact: true });
  const starts = home(page).getByRole("group", { name: "Quick starts" });
  await expect(greeting).toBeVisible();
  await expect(starts).toHaveCount(1);
  const [line, middle, composer] = await Promise.all([greeting, starts, box(page, "CEO")].map(async (part) => (await part.boundingBox())!));
  expect(middle.y, "the quick starts under the line").toBeGreaterThanOrEqual(line.y + line.height);
  expect(middle.y + middle.height, "the quick starts above the box").toBeLessThanOrEqual(composer.y);
  expect(await sidewaysScroll(page)).toBe(false);

  // Act: he puts the keyboard in the box.
  await field(page, "CEO").focus();

  // Assert: the starts give way to it, and come back once it leaves.
  await expect(starts).toBeHidden();
  await expect(greeting).toBeVisible();
  await field(page, "CEO").blur();
  await expect(starts).toBeVisible();

  // Act
  await starts.getByRole("button", { name: "What landed today?" }).click();

  // Assert
  await expect(field(page, "CEO")).toHaveValue("What landed today?");
  await expect(starts).toBeHidden();
  expect(relay.typed).toEqual([]);
});

test("Escape on Home keeps the CEO's conversation, since Home has no panel to close", async ({ page }) => {
  // Arrange
  await open(page, board());
  await expect(conversation(page)).toContainText("Read the brief");

  // Act
  await page.locator("body").press("Escape");

  // Assert
  await expect(conversation(page)).toBeVisible();
  await expect(box(page, "CEO")).toBeVisible();
});

test("on a 390 px phone Home's top bar is one 56 px row, the menu, the CEO in the middle with its state's light, and the Command Center with its count, then the conversation and its box, with no views' navigation", async ({ page }, testInfo) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });

  // Act
  await open(page, board());

  // Assert: the one row, its CEO in the middle of the screen.
  const row = page.locator(".topbar");
  const ceo = row.getByRole("button", { name: "CEO, Working. The goblins", exact: true });
  await expect(ceo).toHaveText("CEO");
  const picture = (await ceo.locator(CEO_PICTURE).boundingBox())!;
  expect(Math.abs(picture.x + picture.width / 2 - 390 / 2), "in the middle").toBeLessThanOrEqual(1);
  const light = (await ceo.locator(".status-dot").boundingBox())!;
  expect(light.x + light.width / 2, "the light in the picture's right corner").toBeGreaterThan(picture.x + picture.width * 0.75);
  expect(light.y + light.height / 2, "and its top").toBeLessThan(picture.y + picture.height * 0.25);
  await expect(row.getByRole("switch", { name: "AFK mode", exact: true }), "the AFK switch is in the CEO's drop-down").toHaveCount(0);
  expect((await row.boundingBox())!.height).toBe(56);
  await expect(row.getByRole("button", { name: "Menu", exact: true })).toBeVisible();
  await expect(row.getByRole("button", { name: "Settings", exact: true }), "Settings is in the menu").toHaveCount(0);
  await expect(row.locator(".command-center-menu summary")).toHaveAccessibleName("Command Center, 1 waiting on you");
  await expect(row.getByRole("group", { name: "Workspace view", exact: true })).toHaveCount(0);
  await expect(crew(page).locator(".home-goblin")).toHaveCount(3);

  // Assert: then the conversation and the box, 12 px in from each side, and
  // no views' navigation under them, since the menu holds the views (the
  // Overlord, 2026-12-04: "dont need bottom nav on codeg oblins mobile").
  await expect(conversation(page)).toContainText("Read the brief");
  const field = (await box(page, "CEO").boundingBox())!;
  expect(field.x).toBe(12);
  expect(390 - field.x - field.width).toBe(12);
  await expect(views(page)).toHaveCount(0);
  expect(await sidewaysScroll(page)).toBe(false);
  await page.screenshot({ path: testInfo.outputPath("home-390.png") });

  // Act: the menu opens the Board.
  await chooseView(page, "Board");

  // Assert
  await expect(page.locator(".task-board")).toBeVisible();
  await expect(views(page)).toHaveCount(0);

  // Act: and Home again.
  await chooseView(page, "Home");

  // Assert
  await expect(ceo).toBeVisible();
  await expect(conversation(page)).toContainText("Read the brief");
  await expect(page.getByRole("textbox", { name: "Message CEO", exact: true })).not.toBeFocused();
});

test("on a phone no views' navigation sits under Home's box, with the keyboard in it or not, since the bar's menu holds the views", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, board());
  await expect(conversation(page)).toContainText("Read the brief");

  // Act
  await page.getByRole("textbox", { name: "Message CEO", exact: true }).focus();

  // Assert
  await expect(views(page)).toHaveCount(0);

  // Act
  await page.getByRole("textbox", { name: "Message CEO", exact: true }).blur();

  // Assert
  await expect(views(page)).toHaveCount(0);
  await expect(page.locator(".topbar").getByRole("button", { name: "Menu", exact: true })).toBeVisible();
});

test("on a phone the Board chosen from the menu after Home came back shows the board, not the CEO's panel", async ({ page }) => {
  // Arrange: Home, the Board, then Home again.
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, board());
  await expect(conversation(page)).toContainText("Read the brief");
  await chooseView(page, "Board");
  await expect(page.locator(".task-board")).toBeVisible();
  await chooseView(page, "Home");
  await expect(conversation(page)).toContainText("Read the brief");

  // Act
  await chooseView(page, "Board");

  // Assert
  await expect(page.locator(".task-board")).toBeVisible();
  await expect(page.locator("#panel-title")).toHaveCount(0);
});

test("on a phone Connectors opens in Settings over Home, and closing Settings leaves Home's conversation and box", async ({ page }) => {
  // Arrange: Home on a phone, whose menu holds the views and Settings and
  // no Connectors, since Connectors is a tab of Settings (#3041).
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, board());
  await expect(conversation(page)).toContainText("Read the brief");
  await page.locator(".topbar").getByRole("button", { name: "Menu", exact: true }).click();
  await expect(page.getByRole("menu", { name: "Menu", exact: true }).getByRole("menuitem")).toHaveText(["Home", "Board", "Orchestration", "Tasks", "Terminal", "Diagnostics", "Zeke's browser", "Ivy's browser", "Dex's browser", "Settings"]);
  await page.keyboard.press("Escape");

  // Act
  const settings = await openSettings(page, "Connectors");
  await expect(settings.getByRole("tabpanel", { name: "Connectors" })).toBeVisible();
  await page.keyboard.press("Escape");

  // Assert
  await expect(settings).toHaveCount(0);
  await expect(conversation(page)).toContainText("Read the brief");
  await expect(box(page, "CEO")).toBeVisible();
});

test("on a phone the Command Center opened from Home's row keeps the CEO's conversation", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, board());
  await expect(conversation(page)).toContainText("Read the brief");

  // Act
  await page.locator(".topbar .command-center-menu > summary").click();

  // Assert
  await expect(page.getByRole("region", { name: "Waiting on you" })).toBeVisible();
  await expect(conversation(page)).toBeVisible();
  await expect(box(page, "CEO")).toBeVisible();
});
