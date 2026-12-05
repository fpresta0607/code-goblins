import { existsSync, readFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { expect, test as base, type BrowserContext, type Locator, type Page } from "@playwright/test";

export * from "@playwright/test";

// The origin the pages are given: this machine, as the board is really served,
// so it behaves as it does for the Overlord at his PC, and on port 1, which
// Chromium refuses to connect to. A request no test answers therefore fails at
// once and can never reach whatever happens to listen on a port here.
export const ORIGIN = "http://127.0.0.1:1";

// servePages answers a browser context's requests for the board's pages from
// the folder tests/build-site.ts built them into, in place of a web server. No
// request opens a socket, so a connection the machine refuses cannot fail a
// page load. No supervisor runs behind the tests either, so an API request a
// test does not answer itself fails. origin serves the pages under another
// origin too, for a test of the board as another machine sees it. Its browser
// has had the board's quick tour, so no tour covers the board on a first
// open, unless hadTour is false, and draws conversations in the chatStyle it
// chose, where the test saved none of its own, unless chatStyle is null. The
// board opens on Home (#3053), and the specs written before Home test the
// Board and what it opens, so each load of the board opens the Board tab
// first, as he does from the top bar, unless opensOnBoard is false.
export async function servePages(context: BrowserContext, origin = ORIGIN, hadTour = true, chatStyle: string | null = "modern", opensOnBoard = true): Promise<void> {
  const site = process.env.BOARD_TEST_SITE!;
  if (hadTour) await context.addInitScript(() => localStorage.setItem("ceo-tour", "seen"));
  if (opensOnBoard) await context.addInitScript(() => {
    if (!location.protocol.startsWith("http") || location.pathname !== "/") return;
    // The views in the top bar are drawn before the first snapshot arrives,
    // so the Board is open before the board shows anything of the fleet. A
    // phone's bar holds them in its menu (#3391), so there the Board opens
    // from the menu, and the keyboard the menu hands back to its button is
    // let go.
    const views = new MutationObserver(() => {
      const board = [...document.querySelectorAll<HTMLButtonElement>('[aria-label="Workspace view"] button, .topbar [role=menuitem]')].find((button) => button.textContent === "Board");
      if (board) {
        views.disconnect();
        if (board.getAttribute("aria-pressed") === "true") return;
        board.click();
        if (board.getAttribute("role") === "menuitem") (document.activeElement as HTMLElement | null)?.blur();
        return;
      }
      document.querySelector<HTMLButtonElement>('.topbar button[aria-label="Menu"][aria-expanded="false"]')?.click();
    });
    views.observe(document, { childList: true, subtree: true });
  });
  if (chatStyle) await context.addInitScript((style) => { if (location.protocol.startsWith("http") && localStorage.getItem("ceo-chat-style") === null) localStorage.setItem("ceo-chat-style", style); }, chatStyle);
  // Chromium fetches an audio worklet's module past these routes, so the
  // capture worklet dictation records through, which the board serves from
  // its own address, is handed to the page from the build as a blob.
  await context.addInitScript((source) => {
    if (typeof AudioWorklet === "undefined") return;
    const add = AudioWorklet.prototype.addModule;
    AudioWorklet.prototype.addModule = function (url, options) {
      const own = new URL(String(url), location.href).pathname === "/assets/dictation-capture.js";
      return add.call(this, own ? URL.createObjectURL(new Blob([source], { type: "text/javascript" })) : url, options);
    };
  }, readFileSync(path.join(site, "assets", "dictation-capture.js"), "utf8"));
  await context.route(origin + "/**", (route) => {
    const { pathname } = new URL(route.request().url());
    const file = path.join(site, pathname === "/" ? "index.html" : decodeURIComponent(pathname));
    if (!pathname.startsWith("/api/") && existsSync(file)) return route.fulfill({ path: file });
    return route.fulfill({ status: pathname.startsWith("/api/") ? 502 : 404, body: "" });
  });
}

// holdStream gives a page the supervisor's stream as the supervisor serves
// it: one snapshot, on a connection that stays open. A stream answered from a
// route ends as soon as it is read, so the board reconnects for as long as the
// test runs, and its lost-connection banner comes and goes above the board,
// which moves every card under a pointer at rest. A test that points at parts
// one after another, or holds a drag, uses this instead.
export async function holdStream(page: Page, snapshot: unknown): Promise<void> {
  await page.addInitScript((data) => {
    class HeldStream extends EventTarget {
      onerror: (() => void) | null = null;
      constructor() {
        super();
        setTimeout(() => this.dispatchEvent(new MessageEvent("snapshot", { data })));
      }
      close() {}
    }
    Object.defineProperty(window, "EventSource", { value: HeldStream });
  }, JSON.stringify(snapshot));
}

// openBoardPastFirstRun opens the board of a home whose CEO never ran, which
// shows its first-run page once its first snapshot arrives, and goes on to the
// board with Board, as the Overlord does. A click before that snapshot only
// picks the view already shown, and the first-run page then takes the board's
// place, as a loaded runner's late snapshot did (#1348), so the click waits
// for the page.
export async function openBoardPastFirstRun(page: Page): Promise<void> {
  await page.goto("/");
  await expect(page.getByRole("main", { name: "First run" })).toBeVisible();
  await page.getByRole("button", { name: "Board", exact: true }).click();
}

// Outside CI a run shares this machine with the fleet. Windows takes about
// half a minute to release a test's browser process after the test ends, so a
// run holds what its last half minute of tests used: for a fast spec,
// gigabytes. A test therefore starts only once this much memory is free.
const ROOM = 5 * 2 ** 30;

// What a wait for room reads and how long it waits; a test of the wait itself
// replaces them.
export const taskList = (page: Page) => page.locator(".goblin-panel > .panel-task, .panel-side-task")

// openTaskList switches the panel to its task view, as he does with the
// selector at its top, and returns its full header. A queued task has no
// conversation, so its panel is its task view already.
export async function openTaskList(page: Page): Promise<Locator> {
  const place = taskList(page)
  await expect(place).toHaveCount(1);
  const task = page.locator(".panel-view-switch").getByRole("button", { name: "Task", exact: true });
  if (await task.count() && await task.getAttribute("aria-pressed") !== "true") await task.click();
  await expect(place).toBeVisible();
  const sideHeader = place.locator(".panel-header-details");
  const header = await sideHeader.count() ? sideHeader : page.locator(".goblin-panel > .panel-header");
  await expect(header).toHaveCount(1);
  return header;
}

// openChat switches the panel back to its conversation.
export async function openChat(page: Page) {
  await page.locator(".panel-view-switch").getByRole("button", { name: "Chat", exact: true }).click();
  await expect(taskList(page)).toBeHidden();
}

// openSettings opens Settings from the top bar's cog (#3041), or a phone's
// menu at the bar's start (#3391), on its tab: General with the tour and the
// chat style, Connectors, CEO with the CEO's workspace, Dev Drive and harness
// with Restart, or Devices with Remote access. It returns the dialog. A panel
// that fills a phone puts the top bar away, so there it steps back to the
// board first.
export async function openSettings(page: Page, tab: "General" | "Connectors" | "CEO" | "Devices" = "General"): Promise<Locator> {
  const bar = page.locator(".topbar");
  if (!await bar.isVisible()) await page.locator(".context-pane").getByRole("button", { name: /^Back to / }).first().click();
  const menu = bar.getByRole("button", { name: "Menu", exact: true });
  if (await menu.isVisible()) {
    await menu.click();
    await bar.getByRole("menuitem", { name: "Settings", exact: true }).click();
  } else await bar.getByRole("button", { name: "Settings", exact: true }).click();
  const settings = page.getByRole("dialog", { name: "Settings" });
  await expect(settings).toBeVisible();
  await settings.getByRole("tab", { name: tab, exact: true }).click();
  return settings;
}

// openItem opens the Command Center on the waiting item whose row in its
// list reads text, as the Overlord does: nothing opens by itself.
export async function openItem(page: Page, text: string): Promise<void> {
  const menu = page.locator(".command-center-menu");
  if (!await menu.evaluate((element) => (element as HTMLDetailsElement).open)) await menu.locator("> summary").click();
  await menu.locator(".inbox-list li").filter({ hasText: text }).getByRole("button", { name: /^Answer / }).click();
}

// openTerminalAddress points at an address a terminal draws, found by its
// text in the rows xterm's DOM renderer draws in the page, as a person does
// before a click, clicks it, and returns the tab it opened.
export async function openTerminalAddress(page: Page, rows: Locator, address: string): Promise<Page> {
  const point = await rows.evaluate((element, wanted) => {
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const start = node.textContent!.indexOf(wanted);
      if (start < 0) continue;
      const range = document.createRange();
      range.setStart(node, start + 10);
      range.setEnd(node, start + 11);
      const box = range.getBoundingClientRect();
      return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
    }
    return null;
  }, address);
  expect(point, "the terminal draws " + address).not.toBeNull();
  await page.mouse.move(point!.x, point!.y + 60);
  await page.mouse.move(point!.x, point!.y);
  await expect(page.locator(".xterm-cursor-pointer")).toHaveCount(1);
  const [opened] = await Promise.all([page.context().waitForEvent("page"), page.mouse.click(point!.x, point!.y)]);
  await opened.waitForLoadState();
  return opened;
}

// A card that finishes shows its check for three quarters of a second before
// the Command Center moves on, which a loaded machine can let pass between two
// looks, so a board's done cards are recorded as they pass, each as its
// heading and line. Start recording before the act that finishes the card.
export const recordDoneCards = (page: Page) => page.evaluate(() => {
  const seen: string[] = [];
  Object.assign(window, { doneCards: seen });
  new MutationObserver(() => {
    const text = document.querySelector("dialog.question-modal .done-card")?.textContent;
    if (text && !seen.includes(text)) seen.push(text);
  }).observe(document.body, { subtree: true, childList: true, characterData: true });
});
export const doneCards = (page: Page) => page.evaluate(() => (window as unknown as { doneCards: string[] }).doneCards);

export interface Room { free: () => number; limit: number; pause: number; ci: boolean }
const MACHINE: Room = { free: os.freemem, limit: 60_000, pause: 500, ci: !!process.env.CI };

// roomForATest resolves once free memory reaches ROOM and fails when it has
// not within the limit. CI runs nothing beside the tests, so there it never
// waits.
export async function roomForATest({ free, limit, pause, ci }: Room = MACHINE): Promise<void> {
  if (ci) return;
  const deadline = Date.now() + limit;
  while (free() < ROOM) {
    if (Date.now() >= deadline) throw new Error(`Less than 5 GB of memory was free for ${limit / 1000} s, so this test did not start. Free some memory, or run one spec at a time.`);
    await new Promise((resolve) => setTimeout(resolve, pause));
  }
}

// Every test waits for room before it starts. A test's own context has its
// pages served, with hadTour, chatStyle and opensOnBoard passed to servePages;
// a test that opens another context serves that one itself. A test's browser
// chose Modern unless it says otherwise.
// The board's button to the CEO, named for what it opens in the saved chat
// style.
export const CEO_DOOR = /^Open the CEO's (chat|terminal)$/;

// chooseView picks a view from the top bar: from its switch, or on a phone,
// whose bar holds the views not showing in the menu at its start (#3391),
// from that menu, which it closes again when the view already shows, as a
// press on the switch's lit view changes nothing.
export async function chooseView(page: Page, view: string) {
  if (page.viewportSize()!.width > 640) return page.getByRole("group", { name: "Workspace view", exact: true }).getByRole("button", { name: view, exact: true }).click();
  await page.locator(".topbar").getByRole("button", { name: "Menu", exact: true }).click();
  const menu = page.getByRole("menu", { name: "Menu", exact: true });
  await expect(menu).toBeVisible();
  const item = menu.getByRole("menuitem", { name: view, exact: true });
  if (await item.count()) await item.click();
  else await page.keyboard.press("Escape");
}

// openCeoPanel opens the CEO's panel by the Board's button to it. On a phone
// that button opens Home while it opens the CEO's chat (#3391), and the
// CEO's panel shows under Orchestration's graph, so there it opens
// Orchestration from the bar's menu and waits for the graph, which loads
// with its view and moves the panel down once it is drawn.
export async function openCeoPanel(page: Page) {
  const door = page.locator(".ceo-pin").getByRole("button", { name: CEO_DOOR }).last();
  if (page.viewportSize()!.width <= 640 && await door.getAttribute("aria-label") === "Open the CEO's chat") {
    await chooseView(page, "Orchestration");
    await expect(page.getByText("Loading Orchestration", { exact: true })).toHaveCount(0);
  } else await door.click();
  await expect(page.locator("#panel-title")).toHaveText("CEO");
}

export const test = base.extend<{ room: Room; paced: void; hadTour: boolean; chatStyle: string | null; opensOnBoard: boolean; isSteppedIn: boolean }>({
  room: [MACHINE, { option: true }],
  hadTour: [true, { option: true }],
  opensOnBoard: [true, { option: true }],
  chatStyle: ["modern", { option: true }],
  // The stepped-in project's runs draw each fixture's terminal in a Messages
  // view's place (tests/fixtures/stepped-in.tsx).
  isSteppedIn: [false, { option: true }],
  paced: [async ({ room }, use) => {
    await roomForATest(room);
    await use();
  }, { auto: true, timeout: MACHINE.limit + 10_000 }],
  context: async ({ context, hadTour, chatStyle, opensOnBoard, isSteppedIn }, use) => {
    await servePages(context, ORIGIN, hadTour, chatStyle, opensOnBoard);
    // A page with no storage, as about:blank, is left as it is.
    if (isSteppedIn) await context.addInitScript(() => { if (location.protocol.startsWith("http")) sessionStorage.setItem("fixture-stepped-in", "true"); });
    await use(context);
  },
});
