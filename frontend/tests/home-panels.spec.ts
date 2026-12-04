import { expect, test, type Locator, type Page } from "./site";
import { at, box, card, field, GOBLIN, NAME, OTHER, open, snapshot } from "./session-board";

// Home's panels (#3125, #3121, #3123): a row under the top bar opens Tasks,
// Terminal and Diagnostics, which sit in a grid on the right of the chat on a
// desktop with every edge dragging, and one at a time over the chat on a
// phone; a goblin picked in Home's crew or in Diagnostics opens its
// conversation in Home's own column. The supervisor and the conversations are
// played by tests/session-board.ts.
test.use({ opensOnBoard: false });

const GB = 1024 ** 3;
const CEO = { id: "ceo-1", native_id: "n-ceo", harness: "claude", role: "ceo", task_id: "", generation: "ceo-g1", phase: "working" };
const QUEUED = { ...GOBLIN, id: "cg-queued", title: "Sort the spoons; Claude Code", goblin_name: "", goblin_title: "", phase: "queued", generation: "" };
const RESTING = { ...GOBLIN, id: "cg-rest", title: "Rest a while; Claude Code", goblin_name: "Rex", goblin_title: "Napper", phase: "paused", generation: "cg-rest-1" };
const MEMORY = { available: 9 * GB, total: 32 * GB, commit_available: 20 * GB, commit_limit: 48 * GB, floor: 4 * GB, next: 5 * GB, paged_pool: GB, nonpaged_pool: GB, pool_line: 7 * GB };
const GUARD = { at: "2026-10-22T09:12:00", available: 3 * GB, commit_available: 5 * GB, floor: 4 * GB, action: "it paused Rex Napper" };
// The home's drive alone, with free disk well above its floor.
const DISK = { drive: "C:", free: 74 * GB, total: 953 * GB, floor: 15 * GB, wake: 10 * GB, drives: [{ drive: "C:", free: 74 * GB, total: 953 * GB }] };
// A reply whose command drives the goblin's own browser, and what that
// browser's screen says as it connects.
const BROWSING_REPLY = { id: "reply-1", seq: 1, at, kind: "reply", blocks: [
  { kind: "call", call_id: "browser-1", tool: "Bash", subject: "chrome-devtools-axi screenshot --output shot.png", state: "done", result: "saved shot.png" },
] };
const BROWSING_ROWS = { conversation: "fixture-conversation", more: false, messages: [{ id: "prompt-0", seq: 0, at, kind: "prompt", source: "overlord", text: "Check the sign-in page" }, BROWSING_REPLY] };
const SCREEN_STATE = { type: "state", is_driven: false, can_drive: true, title: "Sign in", host: "shop.example.com", has_page: true, can_go_back: false, steps: [], is_stepping: false };

// One child of a goblin's tree, as Orchestration's fleet tree reads it.
const child = (fields: Record<string, unknown>) => ({
  id: "child", kind: "gate", group: "", parent: "", label: "no-mistakes run", detail: "", task: "", state: "working", model: "",
  started: at, last_activity: at, finished: "", last_line: "", memory: 0, source_updated_at: at, fetched_at: at, ...fields,
});
const tree = (task: { id: string; generation: string }, children: object[]) => ({
  task_id: task.id, generation: task.generation, harness: "claude", memory: 0, own_memory: 0, conversation_at: at,
  children, line_place: 0, unread: [], source_updated_at: at, fetched_at: at,
});
const FAILED_GATE = child({ id: "gate-1", kind: "gate", state: "failed", finished: at });
const SILENT_HELPER = child({ id: "helper-1", kind: "helper", label: "Ivy Jr.", state: "silent" });

const board = (fields: Record<string, unknown> = {}) => snapshot({
  ceo_session: CEO.id, sessions: [CEO], memory: { ...MEMORY, guard: GUARD },
  tasks: [{ ...GOBLIN, tree: tree(GOBLIN, [FAILED_GATE]) }, { ...OTHER, tree: tree(OTHER, [SILENT_HELPER]) }, QUEUED, RESTING], ...fields,
});

const views = (page: Page) => page.getByRole("group", { name: "Workspace view" });
const row = (page: Page) => page.getByRole("group", { name: "Panels", exact: true });
const toggle = (page: Page, name: string) => row(page).getByRole("button", { name, exact: true });
const panel = (page: Page, name: string) => page.getByRole("region", { name, exact: true });
const home = (page: Page) => page.getByRole("complementary", { name: "Home" });
const crew = (page: Page) => page.getByRole("region", { name: "The CEO and the goblins at work" });
const edge = (page: Page, name: string) => page.getByRole("separator", { name, exact: true });
const panelView = (page: Page, name: "Chat" | "Task" | "Screen") => page.getByRole("group", { name: "Panel view", exact: true }).getByRole("button", { name, exact: true });
const rect = async (locator: Locator) => (await locator.boundingBox())!;

// Drags a divider by its middle by dx and dy, in a few moves.
async function drag(page: Page, divider: Locator, dx: number, dy: number) {
  const { x, y, width, height } = await rect(divider);
  await page.mouse.move(x + width / 2, y + height / 2);
  await page.mouse.down();
  await page.mouse.move(x + width / 2 + dx, y + height / 2 + dy, { steps: 6 });
  await page.mouse.up();
}

test.describe("on a desktop", () => {
  test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 1440, height: 900 }); });

  test("Home's panel row sits under the top bar, apart from the views, and opens and closes Tasks, Terminal and Diagnostics", async ({ page }) => {
    // Arrange
    await open(page, board());
    await expect(home(page)).toBeVisible();

    // Assert: the row under the top bar, its buttons not among the views, + last.
    await expect(row(page).getByRole("button")).toHaveText(["Tasks", "Terminal", "Diagnostics", ""]);
    await expect(row(page).getByRole("button").last()).toHaveAccessibleName("Add");
    await expect(views(page).getByRole("button", { name: "Tasks" })).toHaveCount(0);
    expect((await rect(row(page))).y).toBeGreaterThanOrEqual((await rect(page.locator(".topbar"))).y + (await rect(page.locator(".topbar"))).height - 1);
    for (const name of ["Tasks", "Terminal", "Diagnostics"]) await expect(toggle(page, name)).toHaveAttribute("aria-pressed", "false");

    for (const name of ["Tasks", "Terminal", "Diagnostics"]) {
      // Act
      await toggle(page, name).click();

      // Assert
      await expect(toggle(page, name)).toHaveAttribute("aria-pressed", "true");
      await expect(panel(page, name)).toBeVisible();

      // Act
      await toggle(page, name).click();

      // Assert
      await expect(toggle(page, name)).toHaveAttribute("aria-pressed", "false");
      await expect(panel(page, name)).toHaveCount(0);
    }
  });

  test("the grid keeps the 720 px column in the middle with no panel, puts one panel on the right of the chat, a second under it and a third in a second column", async ({ page }) => {
    // Arrange
    await open(page, board());
    const column = await rect(home(page).locator(".conversation-items"));
    expect(Math.abs(column.x + column.width / 2 - 720), "the chat in the middle").toBeLessThan(12);

    // Act
    await toggle(page, "Tasks").click();

    // Assert: the chat on the left, Tasks the whole right side.
    const [chat, tasks, space] = await Promise.all([rect(home(page)), rect(panel(page, "Tasks")), rect(page.locator(".workspace"))]);
    expect(chat.x).toBeCloseTo(space.x, 0);
    expect(chat.x + chat.width).toBeLessThanOrEqual(tasks.x);
    expect(tasks.x + tasks.width).toBeCloseTo(space.x + space.width, 0);
    expect(tasks.height).toBeGreaterThan(600);

    // Act
    await toggle(page, "Terminal").click();

    // Assert: Terminal under Tasks.
    const [upper, lower] = await Promise.all([rect(panel(page, "Tasks")), rect(panel(page, "Terminal"))]);
    expect(lower.x).toBeCloseTo(upper.x, 0);
    expect(lower.y).toBeGreaterThanOrEqual(upper.y + upper.height);
    expect(lower.width).toBeCloseTo(upper.width, 0);

    // Act
    await toggle(page, "Diagnostics").click();

    // Assert: Diagnostics a second column beside the two, as tall as both.
    const [first, second, third] = await Promise.all([rect(panel(page, "Tasks")), rect(panel(page, "Terminal")), rect(panel(page, "Diagnostics"))]);
    expect(third.x).toBeGreaterThanOrEqual(first.x + first.width);
    expect(third.y).toBeCloseTo(first.y, 0);
    expect(third.y + third.height).toBeCloseTo(second.y + second.height, 0);
    expect(third.x + third.width).toBeCloseTo(space.x + space.width, 0);
  });

  test("every edge drags by pointer and by the arrow keys, the chat keeps its minimum width, and a reload keeps the panels and their sizes", async ({ page }) => {
    // Arrange
    await open(page, board());
    for (const name of ["Tasks", "Terminal", "Diagnostics"]) await toggle(page, name).click();
    const grid = edge(page, "Resize the panels");
    const columns = edge(page, "Resize the panel columns");
    const stack = edge(page, "Resize the stacked panels");
    await expect(stack).toHaveAttribute("aria-orientation", "horizontal");
    const panels = page.locator(".home-panels");
    const width = async () => (await rect(panels)).width;
    const middle = async (divider: Locator) => { const { x, y, width, height } = await rect(divider); return { x: x + width / 2, y: y + height / 2 }; };

    // Act: the chat's edge, by pointer, far enough that the columns have room
    // to move either way.
    const from = await middle(grid);
    await drag(page, grid, -200, 0);

    // Assert: the grid's edge where the pointer let it go.
    expect(Math.abs((await rect(panels)).x - (from.x - 200))).toBeLessThan(2);

    // Act: by key.
    const dragged = await width();
    await grid.focus();
    await page.keyboard.press("ArrowRight");

    // Assert
    expect(Math.abs(await width() - (dragged - 48))).toBeLessThan(2);

    // Act: the column edge.
    const fromColumn = await middle(columns);
    await drag(page, columns, -60, 0);

    // Assert
    expect(Math.abs((await rect(panel(page, "Diagnostics"))).x - (fromColumn.x - 60))).toBeLessThan(2);

    // Act
    const diagnostics = (await rect(panel(page, "Diagnostics"))).width;
    await columns.focus();
    await page.keyboard.press("ArrowLeft");

    // Assert
    expect(Math.abs((await rect(panel(page, "Diagnostics"))).width - (diagnostics + 48))).toBeLessThan(2);

    // Act: the stacked edge.
    const fromStack = await middle(stack);
    await drag(page, stack, 0, -80);

    // Assert
    expect(Math.abs((await rect(panel(page, "Terminal"))).y - (fromStack.y - 80))).toBeLessThan(2);

    // Act
    const terminal = (await rect(panel(page, "Terminal"))).height;
    await stack.focus();
    await page.keyboard.press("ArrowUp");

    // Assert
    expect(Math.abs((await rect(panel(page, "Terminal"))).height - (terminal + 48))).toBeLessThan(2);

    // Act: a reload.
    const kept = { width: await width(), diagnostics: (await rect(panel(page, "Diagnostics"))).width, terminal: (await rect(panel(page, "Terminal"))).height };
    await page.reload();

    // Assert
    for (const name of ["Tasks", "Terminal", "Diagnostics"]) await expect(toggle(page, name)).toHaveAttribute("aria-pressed", "true");
    await expect(panel(page, "Diagnostics")).toBeVisible();
    expect(Math.abs(await width() - kept.width)).toBeLessThan(4);
    expect(Math.abs((await rect(panel(page, "Diagnostics"))).width - kept.diagnostics)).toBeLessThan(4);
    expect(Math.abs((await rect(panel(page, "Terminal"))).height - kept.terminal)).toBeLessThan(4);

    // Act: the chat's edge dragged as far left as it goes.
    await drag(page, edge(page, "Resize the panels"), -1200, 0);

    // Assert
    expect((await rect(home(page))).width).toBeGreaterThanOrEqual(420);
  });

  test("Tasks on Home is the Board's Tasks panel, Up next, Waiting and Scheduled, without the meters, which Diagnostics holds, and a card opens its task on the Board", async ({ page }) => {
    // Arrange
    await open(page, board());

    // Act
    await toggle(page, "Tasks").click();

    // Assert
    await expect(panel(page, "Tasks").getByRole("region", { name: "Up next" })).toContainText("Sort the spoons");
    await expect(panel(page, "Tasks").getByRole("region", { name: "Waiting" })).toContainText("Rex");
    await expect(panel(page, "Tasks").getByRole("group", { name: "Memory" })).toHaveCount(0);

    // Act
    await toggle(page, "Diagnostics").click();

    // Assert
    await expect(panel(page, "Diagnostics").getByRole("group", { name: "Memory" })).toBeVisible();
    await expect(page.getByRole("group", { name: "Memory" })).toHaveCount(1);

    // Act
    await panel(page, "Tasks").getByRole("region", { name: "Waiting" }).getByText("Rex").click();

    // Assert
    await expect(views(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator(".task-board")).toBeVisible();
  });

  test("Terminal shows the terminal of the conversation in the chat column, the one the box sends through, without connecting again", async ({ page }) => {
    // Arrange
    const relay = await open(page, board());
    await expect(box(page, "CEO")).toBeVisible();
    await expect.poll(() => relay.views).toBeGreaterThan(0);
    const views = relay.views;

    // Act
    await toggle(page, "Terminal").click();

    // Assert
    await expect(panel(page, "Terminal").locator(".terminal-deck .xterm")).toBeVisible();
    await expect(panel(page, "Terminal").getByRole("region", { name: "CEO terminal", exact: true })).toBeVisible();
    expect(relay.addresses.every((address) => new URL(address).searchParams.has("ceo")), "only the CEO's terminal connected").toBe(true);
    await expect(box(page, "CEO")).toBeVisible();

    // Act
    await toggle(page, "Terminal").click();
    await toggle(page, "Terminal").click();
    await expect(panel(page, "Terminal").locator(".terminal-deck .xterm")).toBeVisible();

    // Assert
    expect(relay.views, "the terminal moved, it did not connect again").toBe(views);
  });

  test("Diagnostics shows the machine meters, each goblin's failed or silent helper, job or gate run, and the memory guard's last action, and its code arrives when it first opens", async ({ page }) => {
    // Arrange
    const fetched: string[] = [];
    page.on("request", (request) => { if (/\/assets\/diagnostics-panel-[^/]*\.js$/.test(request.url())) fetched.push(request.url()); });
    await open(page, board());
    await expect(home(page)).toBeVisible();
    expect(fetched, "no Diagnostics code before it opens").toEqual([]);

    // Act
    await toggle(page, "Diagnostics").click();

    // Assert
    const diagnostics = panel(page, "Diagnostics");
    await expect(diagnostics.getByRole("group", { name: "Memory" })).toBeVisible();
    const looks = diagnostics.getByRole("list", { name: "Needs a look" }).getByRole("button");
    await expect(looks).toHaveCount(2);
    await expect(looks.nth(0)).toContainText("Zeke");
    await expect(looks.nth(0)).toContainText("Gate run");
    await expect(looks.nth(0)).toContainText(/failed .* ago/);
    await expect(looks.nth(1)).toContainText("Ivy");
    await expect(looks.nth(1)).toContainText("Helper goblin");
    await expect(looks.nth(1)).toContainText(/silent for /);
    await expect(diagnostics).toContainText("The memory guard last acted at 09:12 with 3.0 GB free: it paused Rex Napper.");
    expect(fetched).toHaveLength(1);

    // Act
    await looks.nth(0).click();

    // Assert: the goblin opens on Home.
    await expect(views(page).getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(box(page, NAME)).toBeVisible();
    await expect(field(page, NAME)).toBeFocused();
  });

  for (const [what, fields, line] of [
    ["nothing failed and the guard has not acted", { memory: MEMORY, tasks: [GOBLIN, OTHER] }, "Nothing needs a look."],
    ["no machine reading has arrived", { memory: null, disk: null, tasks: [GOBLIN, OTHER] }, "No reading of the machine has arrived."],
  ] as const) {
    test(`Diagnostics says so in one line when ${what}`, async ({ page }) => {
      // Arrange
      await open(page, board(fields));

      // Act
      await toggle(page, "Diagnostics").click();

      // Assert
      await expect(panel(page, "Diagnostics")).toContainText(line);
      await expect(panel(page, "Diagnostics").getByRole("list", { name: "Needs a look" })).toHaveCount(0);
    });
  }

  test("Diagnostics shows the disk meter alone when the machine's disk was read and its memory was not", async ({ page }) => {
    // Arrange
    await open(page, board({ memory: null, disk: DISK, tasks: [GOBLIN, OTHER] }));

    // Act
    await toggle(page, "Diagnostics").click();

    // Assert
    const diagnostics = panel(page, "Diagnostics");
    await expect(diagnostics.getByRole("group", { name: "Disk" })).toContainText("74.0 GB");
    await expect(diagnostics.getByRole("group", { name: "Memory" })).toHaveCount(0);
    await expect(diagnostics).not.toContainText("No reading of the machine has arrived.");
  });

  test("a drag of one of Home's edges marks the workspace as resizing until it is let go", async ({ page }) => {
    // Arrange
    await open(page, board());
    for (const name of ["Tasks", "Terminal", "Diagnostics"]) await toggle(page, name).click();
    const { x, y, width, height } = await rect(edge(page, "Resize the stacked panels"));
    await page.mouse.move(x + width / 2, y + height / 2);

    // Act
    await page.mouse.down();
    await page.mouse.move(x + width / 2, y + height / 2 - 40, { steps: 4 });

    // Assert
    await expect(page.locator(".workspace")).toHaveClass(/\bresizing\b/);

    // Act
    await page.mouse.up();

    // Assert
    await expect(page.locator(".workspace")).not.toHaveClass(/\bresizing\b/);
  });

  test("a goblin picked in Home's crew opens its conversation in Home's column with the keyboard in its box, the Terminal panel follows it, and the CEO in the header's drop-down brings the CEO's conversation back", async ({ page }) => {
    // Arrange
    const fetchedViews: string[] = [];
    page.on("request", (request) => { if (/\/assets\/(Orchestration|Lineage)-[^/]*\.js$/.test(request.url())) fetchedViews.push(request.url()); });
    const relay = await open(page, board());
    await toggle(page, "Terminal").click();
    await expect(panel(page, "Terminal").locator(".xterm")).toBeVisible();

    // Act
    await crew(page).getByRole("button", { name: "Open " + NAME, exact: true }).click();

    // Assert
    await expect(views(page).getByRole("button", { name: "Home", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(box(page, NAME)).toBeVisible();
    await expect(box(page, "CEO")).toHaveCount(0);
    await expect(field(page, NAME)).toBeFocused();
    await expect(crew(page).getByRole("button", { name: "Open " + NAME, exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect.poll(() => relay.addresses.some((address) => new URL(address).searchParams.get("task") === GOBLIN.id), { message: "the goblin's own terminal in the panel" }).toBe(true);
    await expect(page.locator(".task-board")).toHaveCount(0);

    // Act
    await page.locator(".topbar").getByRole("button", { name: /^CEO, .*\. The goblins$/ }).click();
    await page.getByRole("group", { name: "The goblins", exact: true }).getByRole("button", { name: /^CEO\b/ }).click();

    // Assert
    await expect(box(page, "CEO")).toBeVisible();
    await expect(box(page, NAME)).toHaveCount(0);
    await expect(field(page, "CEO")).toBeFocused();
    expect(fetchedViews).toEqual([]);
  });

  test("a Task view chosen on the Board leaves Home's column on the conversation, the CEO's and a goblin's picked there, and the Board keeps that view", async ({ page }) => {
    // Arrange
    await open(page, board());
    await views(page).getByRole("button", { name: "Board", exact: true }).click();
    await card(page, NAME).click();
    await panelView(page, "Task").click();
    await expect(panelView(page, "Task")).toHaveAttribute("aria-pressed", "true");

    // Act
    await views(page).getByRole("button", { name: "Home", exact: true }).click();

    // Assert
    await expect(box(page, "CEO")).toBeVisible();

    // Act
    await crew(page).getByRole("button", { name: "Open " + NAME, exact: true }).click();

    // Assert
    await expect(box(page, NAME)).toBeVisible();
    await expect(field(page, NAME)).toBeFocused();

    // Act
    await views(page).getByRole("button", { name: "Board", exact: true }).click();

    // Assert
    await expect(page.locator("#panel-title")).toHaveText(NAME);
    await expect(panelView(page, "Task")).toHaveAttribute("aria-pressed", "true");
  });

  test("a picked goblin's browser row opens its Screen view on the Board, with the keyboard in it", async ({ page }) => {
    // Arrange
    await page.routeWebSocket("**/api/screen?*", (socket) => socket.send(JSON.stringify(SCREEN_STATE)));
    await open(page, board({ tasks: [{ ...GOBLIN, browser: true }, OTHER] }), undefined, BROWSING_ROWS);
    await crew(page).getByRole("button", { name: "Open " + NAME, exact: true }).click();
    const call = page.getByRole("log", { name: "Messages of " + NAME }).locator("details.message-call", { hasText: "chrome-devtools-axi screenshot" });
    if (await call.getAttribute("open") === null) await call.locator("> summary").click();

    // Act
    await call.getByRole("button", { name: "Open screen", exact: true }).click();

    // Assert
    await expect(views(page).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(page.locator("#panel-title")).toHaveText(NAME);
    await expect(panelView(page, "Screen")).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByRole("region", { name: NAME + "'s browser", exact: true })).toBeFocused();
  });
});

test.describe("on a desktop in Classic", () => {
  test.use({ chatStyle: "classic" });
  test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 1440, height: 900 }); });

  test("a goblin picked in Home's crew opens in Modern chat with the keyboard in its box, and no terminal in Home's column", async ({ page }) => {
    // Arrange
    await open(page, board());
    await expect(field(page, "CEO")).toBeFocused();

    // Act
    await crew(page).getByRole("button", { name: "Open " + NAME, exact: true }).click();

    // Assert
    await expect(home(page).getByRole("region", { name: "Messages", exact: true })).toBeVisible();
    await expect(box(page, NAME)).toBeVisible();
    await expect(field(page, NAME)).toBeFocused();
    await expect(home(page).getByRole("textbox", { name: "Terminal input", exact: true })).toBeHidden();
  });
});

test.describe("on a 390 px phone", () => {
  test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 390, height: 844 }); });
  // The phone keeps the chat as Home's main view, and + in its top row opens
  // the panels over it (#3208).
  const openOver = async (page: Page, name: string) => {
    await page.locator(".topbar").getByRole("button", { name: "Add", exact: true }).click();
    await page.getByRole("menu", { name: "Add", exact: true }).getByRole("menuitem", { name, exact: true }).click();
  };

  test("+ in the top row opens one panel at a time over the chat under the row, and its back arrow returns to the chat", async ({ page }) => {
    // Arrange
    await open(page, board());
    await expect(home(page)).toBeVisible();
    await expect(row(page)).toHaveCount(0);

    // Act
    await openOver(page, "Tasks");

    // Assert
    const [tasks, top, space] = await Promise.all([rect(panel(page, "Tasks")), rect(page.locator(".topbar")), rect(page.locator(".workspace"))]);
    expect(tasks.x).toBeCloseTo(space.x, 0);
    expect(tasks.width).toBeCloseTo(space.width, 0);
    expect(tasks.y).toBeGreaterThanOrEqual(top.y + top.height - 1);
    await expect(box(page, "CEO")).toBeHidden();

    // Act
    await openOver(page, "Diagnostics");

    // Assert
    await expect(panel(page, "Diagnostics")).toBeVisible();
    await expect(panel(page, "Tasks")).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)).toBe(false);

    // Act
    await panel(page, "Diagnostics").getByRole("button", { name: "Back to the chat", exact: true }).click();

    // Assert
    await expect(panel(page, "Diagnostics")).toHaveCount(0);
    await expect(box(page, "CEO")).toBeVisible();
  });

  test("a goblin picked in Diagnostics opens its conversation on Home with no keyboard, and the CEO in the header's drop-down brings the CEO's back", async ({ page }) => {
    // Arrange
    await open(page, board());
    await openOver(page, "Diagnostics");

    // Act
    await panel(page, "Diagnostics").getByRole("list", { name: "Needs a look" }).getByRole("button").first().click();

    // Assert
    await expect(panel(page, "Diagnostics")).toHaveCount(0);
    await expect(box(page, NAME)).toBeVisible();
    await expect(field(page, NAME)).not.toBeFocused();

    // Act
    await page.locator(".topbar").getByRole("button", { name: /^CEO, .*\. The goblins$/ }).click();
    await page.getByRole("group", { name: "The goblins", exact: true }).getByRole("button", { name: /^CEO\b/ }).click();

    // Assert
    await expect(box(page, "CEO")).toBeVisible();
    await expect(box(page, NAME)).toHaveCount(0);
  });
});
