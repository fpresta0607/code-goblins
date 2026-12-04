import { CEO_DOOR, expect, holdStream, openSettings, type Page, test } from "./site";

// The DOM renderer makes terminal output observable in headless screenshots.
test.use({ launchOptions: { args: ["--disable-webgl"] } });

// The Overlord, 2026-10-02, with a screenshot of his own board: "make sure
// that when you open the Code Goblins board for the first time, or any type of
// the Code Goblins app or UI for the first time, the default window is what
// you're seeing now on my screen, which would be the CFO terminal open and
// then the board on the left hand side." So the first time a browser shows the
// board of a home whose CEO runs, it opens on the Board with the CEO's
// panel beside it, not maximized, and the keyboard in it: since design A (the
// Overlord's choice on 2026-10-22) a Claude Code CEO's panel opens on its
// Messages view, whose box types into the CEO's terminal laid out behind it.
// What he arranges afterwards is kept, and a browser that already keeps a
// layout has had its first open.
const since = "2026-09-30T20:00:00Z";
const task = (id: string, phase: string, fields: Record<string, unknown> = {}) => ({ id, title: id, project: "code-goblins", phase, verified: false, generation: id + "-1", since, ...fields });
const TASKS = [
  task("queued-one", "queued", { generation: "", brief: true }),
  task("working-one", "working", { backend: "native" }),
  task("finished:done-one", "done", { archived: true, merged: true, verified: true, generation: "", branch: "fix/done-one" }),
];
const running = { healthy: true, instance: "fixture", ceo_runs: true, ceo_terminal: "ceo", ceo_harness: "claude", revision: 1, attention: [], tasks: TASKS };

// open holds the supervisor's stream and answers each terminal's size claim
// with a repaint. kept is what the browser already keeps, set before load.
async function open(page: Page, snapshot: Record<string, unknown> = running, kept: Record<string, string> = {}) {
  const typed: string[] = [];
  await page.addInitScript((entries: Record<string, string>) => {
    for (const [key, value] of Object.entries(entries)) localStorage.setItem(key, value);
  }, kept);
  await holdStream(page, snapshot);
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/setup") await route.fulfill({ json: { home: "C:\\Users\\franco\\AppData\\Local\\CodeGoblins", agent: "claude", projects_root: "", checkouts: [], agents: [{ id: "claude", name: "Claude Code", recommended: true, note: "the best experience", installed: true, sign_in: "signed_in" }], ceo_runs: false } });
    else if (path === "/api/setup/start") await route.fulfill({ json: { started: true } });
    else await route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
  });
  await page.routeWebSocket("**/api/terminal/native?*", (socket) => {
    socket.send(JSON.stringify({ type: "history", bytes: 0 }));
    socket.send(JSON.stringify({ type: "size", cols: 60, rows: 20 }));
    socket.onMessage((data) => {
      if (typeof data !== "string") { typed.push(data.toString("utf8")); return; }
      const command: unknown = JSON.parse(data);
      if (typeof command === "object" && command !== null && "type" in command && command.type === "resize" && "cols" in command && "rows" in command) {
        socket.send(JSON.stringify({ type: "size", cols: command.cols, rows: command.rows }));
        socket.send(Buffer.from("\x1b[2J\x1b[HREADY\r\n"));
      }
    });
  });
  await page.goto("/");
  return typed;
}

const board = (page: Page) => page.getByRole("main", { name: "Board" });
const panel = (page: Page) => page.getByRole("complementary", { name: "Task review" });
const terminalInput = (page: Page) => page.getByRole("textbox", { name: "Terminal input", exact: true });
const ceoBox = (page: Page) => page.getByRole("textbox", { name: "Message CEO", exact: true });
const columns = (page: Page) => page.locator(".task-board").evaluate((element) => getComputedStyle(element).gridTemplateColumns.split(" ").length);

test("a failed first Start keeps its error and selection while configuration snapshots change", async ({ page }, testInfo) => {
  // Arrange
  const initial = { ...running, ceo_runs: false, ceo_terminal: "", ceo_harness: "", ceo_configured: false };
  await page.addInitScript((snapshot) => {
    class HeldStream extends EventTarget {
      onerror: unknown = null;
      constructor() {
        super();
        setTimeout(() => this.dispatchEvent(new MessageEvent("snapshot", { data: JSON.stringify(snapshot) })));
        window.addEventListener("setup-snapshot", (event) => {
          if (event instanceof CustomEvent) this.dispatchEvent(new MessageEvent("snapshot", { data: JSON.stringify(event.detail) }));
        });
      }
      close() {}
    }
    Object.defineProperty(window, "EventSource", { value: HeldStream });
  }, initial);
  await page.route("**/api/**", (route) => route.fulfill({ status: 404, json: { error: "No fixture for this resource" } }));
  await page.route("**/api/setup?*", (route) => route.fulfill({ json: {
    home: "C:\\fixture", agent: "claude", projects_root: "", checkouts: [], ceo_runs: false,
    agents: [{ id: "claude", name: "Claude Code", recommended: true, installed: true, sign_in: "signed_in" }, { id: "codex", name: "Codex", recommended: false, installed: true, sign_in: "signed_in" }],
  } }));
  let release = () => {};
  const pending = new Promise<void>((resolve) => { release = resolve; });
  await page.route("**/api/setup/start", async (route) => {
    await pending;
    await route.fulfill({ status: 500, json: { error: "The chosen CEO could not start" } });
  });
  await page.goto("/");
  await page.getByRole("tab", { name: "Codex", exact: true }).click();
  await page.getByRole("textbox", { name: "Projects folder" }).fill("C:\\chosen-projects");

  // Act
  await page.getByRole("button", { name: "Start the CEO" }).click();
  await page.evaluate((snapshot) => window.dispatchEvent(new CustomEvent("setup-snapshot", { detail: snapshot })), { ...initial, ceo_configured: true, revision: 2 });

  // Assert
  await expect(page.getByRole("button", { name: "Starting the CEO…" })).toBeDisabled();
  const rejected = page.waitForResponse("**/api/setup/start");
  release();
  await rejected;
  await expect(page.locator(".first-run-actions .notice")).toHaveText("The chosen CEO could not start.");
  await page.evaluate((snapshot) => window.dispatchEvent(new CustomEvent("setup-snapshot", { detail: snapshot })), { ...initial, revision: 3 });
  await expect(page.locator(".first-run-actions .notice")).toHaveText("The chosen CEO could not start.");
  await expect(page.getByRole("tab", { name: "Codex", exact: true })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("textbox", { name: "Projects folder" })).toHaveValue("C:\\chosen-projects");
  await expect(page.getByRole("button", { name: "Start the CEO" })).toBeEnabled();
  await page.locator(".first-run").screenshot({ path: testInfo.outputPath("first-start-failed.png") });

  await page.route("**/api/setup/start", async (route) => {
    expect(route.request().postDataJSON()).toEqual({ root: "", agent: "codex" });
    await route.fulfill({ json: { started: true } });
  });
  await page.getByRole("button", { name: "Start the CEO" }).click();
  await expect(board(page)).toBeVisible();
  await expect(page.getByRole("heading", { name: "Start Code Goblins" })).toHaveCount(0);
});

test("reopening a configured home with no registered CEO stays on the board and can retry", async ({ page }) => {
  // Arrange
  const setupRequests: string[] = [];
  const reopenRequests: { token: string | null; body: string | null }[] = [];
  page.on("request", (request) => {
    if (new URL(request.url()).pathname.startsWith("/api/setup")) setupRequests.push(request.url());
  });
  await open(page, { ...running, ceo_runs: false, ceo_terminal: "", ceo_harness: "", ceo_configured: true });
  await page.route("**/api/ceo/reopen", async (route) => {
    reopenRequests.push({ token: await route.request().headerValue("X-CEO-Token"), body: route.request().postData() });
    return route.fulfill({ status: 500, json: { error: "The CEO could not be reopened" } });
  });

  // Act
  await expect(board(page)).toBeVisible();
  await page.getByRole("button", { name: "Reopen the CEO" }).click();

  // Assert
  await expect(page.locator(".ceo-pin .notice")).toHaveText("The CEO could not be reopened.");
  await expect(page.getByRole("button", { name: "Reopen the CEO" })).toBeEnabled();
  expect(reopenRequests).toEqual([{ token: "fixture", body: "{}" }]);
  await page.reload();
  await expect(board(page)).toBeVisible();
  await expect(page.getByRole("button", { name: "Reopen the CEO" })).toBeEnabled();
  await expect(page.getByRole("heading", { name: "Start Code Goblins" })).toHaveCount(0);
  expect(setupRequests).toEqual([]);
});

test("reopening with the saved CEO running keeps the board and its Restart control in Settings", async ({ page }) => {
  // Arrange
  const setupRequests: string[] = [];
  page.on("request", (request) => {
    if (new URL(request.url()).pathname.startsWith("/api/setup")) setupRequests.push(request.url());
  });
  await open(page, { ...running, ceo_configured: true }, { "ceo-first-open": "shown", "ceo-pane-width": "650" });

  // Act
  await page.reload();
  const settings = await openSettings(page, "CEO");

  // Assert
  await expect(board(page)).toBeVisible();
  await expect(settings.getByRole("button", { name: "Restart the CEO" })).toBeEnabled();
  await expect(page.getByRole("heading", { name: "Start Code Goblins" })).toHaveCount(0);
  expect(setupRequests).toEqual([]);
});

// Every setting is two presses from any view the top bar shows (#3041), first
// run too: the cog opens Settings over the first-run screen, with Connectors
// one tab press away and no tour, which lights a board first run does not
// show, and closing it leaves first run as it was.
for (const width of [1440, 390]) {
  test(`in first run the cog opens Settings without the tour and with Connectors a tab away, and closing it leaves first run as it was, at ${width}px`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 900 });
    await open(page, { ...running, ceo_runs: false, ceo_terminal: "", ceo_harness: "" });
    await expect(page.getByRole("heading", { name: "Start Code Goblins" })).toBeVisible();
    const views = page.getByRole("group", { name: "Workspace view" }).getByRole("button");
    const cog = page.getByRole("button", { name: "Settings", exact: true });
    const settings = page.getByRole("dialog", { name: "Settings" });

    // Act
    await cog.click();

    // Assert: General, without the tour, the chat style still there.
    await expect(settings.getByRole("tab", { name: "General", exact: true })).toHaveAttribute("aria-selected", "true");
    await expect(settings.getByRole("radiogroup", { name: "Chat style" })).toBeVisible();
    await expect(settings.getByRole("button", { name: "Replay the tour" })).toHaveCount(0);

    // Act
    await settings.getByRole("tab", { name: "Connectors", exact: true }).click();

    // Assert
    await expect(settings.getByRole("tabpanel", { name: "Connectors" })).toBeVisible();

    // Act
    await page.keyboard.press("Escape");

    // Assert: first run, unchanged, with the keyboard on the cog.
    await expect(settings).toHaveCount(0);
    await expect(cog).toBeFocused();
    await expect(page.getByRole("main", { name: "First run" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Start Code Goblins" })).toBeVisible();
    // A phone's views are in the bar's menu (#3391).
    if (width > 640) {
      await expect(views).toHaveCount(3);
      for (const [index, name] of ["Home", "Board", "Orchestration"].entries()) await expect(views.nth(index)).toHaveAccessibleName(name);
      for (const view of await views.all()) await expect(view).toHaveAttribute("aria-pressed", "false");
    } else await expect(page.locator(".topbar").getByRole("button", { name: "Menu", exact: true })).toBeVisible();
    await expect(page.locator("dialog.quick-tour")).toHaveCount(0);
  });
}

// On a phone the bar's menu holds the views (#3391), first run too, where
// none shows, so it offers all three, as the views' navigation at the foot of
// the screen did before it went (the Overlord, 2026-12-04: "dont need bottom
// nav on codeg oblins mobile"), and the Board leaves first run.
test("in first run on a phone the bar's menu offers Home, Board and Orchestration, and the Board leaves first run", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, { ...running, ceo_runs: false, ceo_terminal: "", ceo_harness: "" });
  await expect(page.getByRole("heading", { name: "Start Code Goblins" })).toBeVisible();
  const menu = page.locator(".topbar").getByRole("button", { name: "Menu", exact: true });

  // Act
  await menu.click();

  // Assert
  const items = page.getByRole("menu", { name: "Menu", exact: true }).getByRole("menuitem");
  await expect(items).toHaveText(["Home", "Board", "Orchestration"]);

  // Act
  await items.filter({ hasText: "Board" }).click();

  // Assert
  await expect(page.getByRole("main", { name: "First run" })).toHaveCount(0);
  await expect(page.locator(".task-board")).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), "no sideways scroll").toBe(false);
});

// besideTheBoard is the default view: the Board with the CEO's panel on its
// Chat view, its messages, to the right of it, neither covering the other,
// its terminal connected behind the messages with nothing drawn until it is
// asked for (issue 1597).
async function besideTheBoard(page: Page) {
  await expect(page.getByRole("group", { name: "Workspace view" }).getByRole("button", { name: "Board" })).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator("#panel-title")).toHaveText("CEO");
  await expect(page.getByRole("button", { name: "Maximize the panel" })).toBeVisible();
  await expect(board(page)).toBeVisible();
  await expect(ceoBox(page)).toBeVisible();
  await expect(page.locator(".terminal-view:not(.staged)")).toHaveCount(1);
  await expect(page.getByText("Connecting to the terminal", { exact: true })).toHaveCount(0);
  await expect(page.locator(".xterm")).toHaveCount(0);
  const [left, right] = [(await board(page).boundingBox())!, (await panel(page).boundingBox())!];
  expect(left.x + left.width).toBeLessThanOrEqual(right.x);
  expect(Math.abs(left.y - right.y)).toBeLessThan(2);
}

// The desktop window, where he works, is 1707 CSS pixels wide at device scale
// 1.5 (maximized on a 2560 by 1600 screen at 150 percent). There and on any
// window wider than 1410 pixels the panel yields, so the kanban keeps its
// three columns; a narrower window still shows both, with the board stacked.
for (const [name, viewport, scale, wantColumns] of [
  ["the desktop window", { width: 1707, height: 960 }, 1.5, 3],
  ["a full HD browser", { width: 1920, height: 1080 }, 1, 3],
  ["a small laptop", { width: 1280, height: 800 }, 1, 1],
] as const) {
  test.describe(`in ${name}`, () => {
    test.use({ viewport, deviceScaleFactor: scale });

    test("the first open shows the board with the CEO's panel beside it and the keyboard in its box, which types into its terminal", async ({ page }, testInfo) => {
      // Act
      const typed = await open(page);

      // Assert
      await besideTheBoard(page);
      await expect(ceoBox(page)).toBeFocused();
      await page.keyboard.type("help");
      await page.keyboard.press("Enter");
      await expect.poll(() => typed.join("")).toBe("help\r");
      expect(await columns(page)).toBe(wantColumns);
      await page.screenshot({ path: testInfo.outputPath("first-open.png") });
    });
  });
}

test.describe("in the desktop window", () => {
  test.use({ viewport: { width: 1707, height: 960 }, deviceScaleFactor: 1.5 });

  test("a second open opens nothing by itself, and the terminal he opens is still beside the board", async ({ page }) => {
    // Arrange
    await open(page);
    await besideTheBoard(page);

    // Act
    await page.reload();

    // Assert: the board as it opened before this change, with nothing chosen.
    await expect(page.getByRole("heading", { name: "Review the work" })).toBeVisible();
    await expect(terminalInput(page)).toHaveCount(0);

    // Act
    await page.getByRole("button", { name: CEO_DOOR }).first().click();

    // Assert
    await besideTheBoard(page);
  });

  test("a browser that keeps a layout keeps its own: nothing opens by itself, and its width and maximize choice hold", async ({ page }) => {
    // Arrange: a width he dragged and a terminal he maximized, kept before
    // any first open was recorded.
    await open(page, running, { "ceo-pane-width": "520", "ceo-terminal-maximized": "true" });

    // Assert
    await expect(page.getByRole("heading", { name: "Review the work" })).toBeVisible();
    await expect(terminalInput(page)).toHaveCount(0);
    expect(Math.round((await panel(page).boundingBox())!.width)).toBe(520);

    // Act
    await page.getByRole("button", { name: CEO_DOOR }).first().click();

    // Assert: maximized, as he left it.
    await expect(page.getByRole("button", { name: "Restore the panel" })).toBeVisible();
    await expect(board(page)).toBeHidden();
    expect(await page.evaluate(() => [localStorage.getItem("ceo-pane-width"), localStorage.getItem("ceo-terminal-maximized")])).toEqual(["520", "true"]);
  });

  test("a goblin's terminal he never sized opens beside the board too", async ({ page }) => {
    // Arrange
    await open(page);
    await besideTheBoard(page);

    // Act
    await page.locator(".task-card").filter({ hasText: "working-one" }).click();

    // Assert
    await expect(page.locator("#panel-title")).toHaveText("working-one");
    await expect(page.getByRole("button", { name: "Maximize the panel" })).toBeVisible();
    await expect(board(page)).toBeVisible();
  });

  test("with no CEO the first-run page comes first, and Start lands on the board with the CEO's terminal beside it", async ({ page }) => {
    // Arrange
    await open(page, { ...running, ceo_runs: false, ceo_terminal: "", ceo_harness: "" });
    await expect(page.getByRole("heading", { name: "Start Code Goblins" })).toBeVisible();

    // Act
    await page.getByRole("button", { name: "Start the CEO" }).click();

    // Assert: the CEO's panel on its Terminal view beside the board; the
    // snapshot here never shows the CEO running, so its terminal has no
    // screen yet.
    await expect(page.locator("#panel-title")).toHaveText("CEO");
    await expect(page.getByRole("group", { name: "Workspace view" }).getByRole("button", { name: "Board" })).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByRole("button", { name: "Maximize the panel" })).toBeVisible();
    await expect(board(page)).toBeVisible();
    const [left, right] = [(await board(page).boundingBox())!, (await panel(page).boundingBox())!];
    expect(left.x + left.width).toBeLessThanOrEqual(right.x);
  });
});

// A window too narrow for two columns, a phone's, shows the board or an open
// panel across the whole screen, one at a time. The first open there shows
// the board alone, with the CEO's terminal a tap away on its bar, and leaves
// the keyboard and the scroll where they are.
test.describe("in a narrow window", () => {
  test.use({ viewport: { width: 390, height: 800 } });

  test("the first open shows the board alone, with the CEO's terminal a tap away and the keyboard left alone", async ({ page }, testInfo) => {
    // Act
    await open(page);

    // Assert
    await expect(page.locator(".task-card").first()).toBeVisible();
    await expect(board(page)).toBeInViewport();
    await expect(page.locator("#panel-title")).toHaveCount(0);
    await expect(terminalInput(page)).toHaveCount(0);
    await expect(page.getByRole("button", { name: CEO_DOOR }).first()).toBeVisible();
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
    await page.screenshot({ path: testInfo.outputPath("first-open-narrow.png") });
  });
});
