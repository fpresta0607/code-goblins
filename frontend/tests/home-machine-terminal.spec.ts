import { expect, test, type Locator, type Page, type WebSocketRoute } from "./site";
import { box, open, snapshot } from "./session-board";

// A real terminal on another of his machines as a tile on Home (#3208): +
// lists a terminal on each of his machines his tailnet has online, and one
// opens the board's ssh to it, drawn by the board's own terminal view. The
// supervisor's list, its open and End, and the terminal's relay are played
// here.
test.use({ opensOnBoard: false });
// xterm draws in the DOM, where a test reads it, without WebGL.
test.use({ launchOptions: { args: ["--disable-webgl"] } });

const SHARE = "Share a window or screen";
const PROMPT = "owner@laptop:~$ ";
const REFUSED = "The terminal on laptop ended. ssh could not connect: Connection refused";
const row = (page: Page) => page.getByRole("group", { name: "Panels", exact: true });
const add = (page: Page) => page.getByRole("button", { name: "Add", exact: true });
const menu = (page: Page) => page.getByRole("menu", { name: "Add", exact: true });
const rect = async (locator: Locator) => (await locator.boundingBox())!;
const machine = (page: Page, name = "laptop") => page.getByRole("region", { name: "Terminal on " + name, exact: true });
const screenText = (page: Page) => machine(page).locator(".xterm-rows");

async function addTile(page: Page, item: string): Promise<void> {
  await add(page).click();
  await menu(page).getByRole("menuitem", { name: item, exact: true }).click();
}

// What the supervisor was asked of his other machines, played here: listed
// is his machines online on his tailnet, an open fails with each of failures
// in turn, each view of a machine's terminal is kept in views, which a test
// ends, and what he typed there in typed, and reports where each thing the
// board told the CEO happened.
interface Machines { listed: string[]; failures: string[]; opened: string[]; ended: string[]; views: WebSocketRoute[]; typed: string; reports: string[] }

// hisMachines plays the supervisor for his other machines, then loads the
// page again, since the board reads the list as Home shows.
async function hisMachines(page: Page, failures: string[] = []): Promise<Machines> {
  const machines: Machines = { listed: ["desktop", "laptop"], failures, opened: [], ended: [], views: [], typed: "", reports: [] };
  await page.route("**/api/machine-terminals", (route) => route.fulfill({ json: { machines: machines.listed } }));
  await page.route("**/api/machine-terminals/*", (route) => {
    const { machine: name } = route.request().postDataJSON() as { machine: string };
    if (new URL(route.request().url()).pathname.endsWith("/close")) {
      machines.ended.push(name);
      return route.fulfill({ json: {} });
    }
    machines.opened.push(name);
    const failure = machines.failures.shift();
    return failure ? route.fulfill({ status: 500, json: { error: failure } }) : route.fulfill({ json: {} });
  });
  await page.route("**/api/ceo/report", (route) => {
    machines.reports.push((route.request().postDataJSON() as { where: string }).where);
    return route.fulfill({ status: 202, json: { reported: true } });
  });
  // A view of the laptop's terminal replays its prompt as history, and each
  // size it asks for is taken and the prompt redrawn at it, as a shell does.
  await page.routeWebSocket((url) => url.searchParams.get("machine") === "laptop", (socket) => {
    machines.views.push(socket);
    socket.send(JSON.stringify({ type: "history", bytes: Buffer.byteLength(PROMPT) }));
    socket.send(Buffer.from(PROMPT));
    socket.onMessage((data) => {
      if (typeof data !== "string") {
        machines.typed += data.toString("utf8");
        return;
      }
      const sent = JSON.parse(data) as { type?: string; cols?: number; rows?: number };
      if (sent.type !== "resize") return;
      socket.send(JSON.stringify({ type: "size", cols: sent.cols, rows: sent.rows }));
      socket.send(Buffer.from("\r\x1b[K" + PROMPT));
    });
  });
  await page.reload();
  await expect(box(page, "CEO")).toBeVisible();
  return machines;
}

test.describe("on a desktop", () => {
  test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 1440, height: 900 }); });

  test("+ lists a terminal on each of his machines online, and one opens a real terminal there beside the chat, under a bar with its name and Over your tailnet, where what he types goes", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const machines = await hisMachines(page);

    // Act
    await add(page).click();

    // Assert
    await expect(menu(page).getByRole("menuitem")).toHaveText(["Zeke's browser", "Ivy's browser", "Terminal on desktop", "Terminal on laptop", SHARE]);

    // Act
    await menu(page).getByRole("menuitem", { name: "Terminal on laptop", exact: true }).click();

    // Assert
    await expect(screenText(page)).toContainText(PROMPT.trim());
    await expect(machine(page).getByText("Connecting to the terminal")).toHaveCount(0);
    await expect(machine(page).locator(".xterm-screen")).toBeVisible();
    expect((await rect(machine(page))).x).toBeGreaterThan((await rect(box(page, "CEO"))).x);
    const bar = machine(page).locator(".screen-bar");
    await expect(bar).toContainText("laptop");
    await expect(bar).toContainText("Over your tailnet");
    await expect(bar.locator(".screen-dot.live")).toHaveCount(1);
    await expect(row(page).getByRole("button", { name: "Terminal on laptop", exact: true })).toHaveAttribute("aria-pressed", "true");
    expect(machines.opened).toEqual(["laptop"]);

    // Act
    await machine(page).locator(".xterm-screen").click();
    await page.keyboard.type("uptime");

    // Assert
    await expect.poll(() => machines.typed).toBe("uptime");
  });

  test("a terminal on his laptop is kept across a reload without taking the keyboard, a press in the row hides it and leaves it running, and End ends it there and closes its tile", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const machines = await hisMachines(page);
    await addTile(page, "Terminal on laptop");
    await expect(screenText(page)).toContainText(PROMPT.trim());

    // Act
    await page.reload();

    // Assert
    await expect(screenText(page)).toContainText(PROMPT.trim());
    await expect(machine(page).locator(":focus")).toHaveCount(0);
    expect(machines.opened).toEqual(["laptop", "laptop"]);

    // Act
    await row(page).getByRole("button", { name: "Terminal on laptop", exact: true }).click();

    // Assert
    await expect(machine(page)).toHaveCount(0);
    expect(machines.ended).toEqual([]);

    // Act
    await addTile(page, "Terminal on laptop");
    await machine(page).getByRole("button", { name: "End the terminal on laptop", exact: true }).click();

    // Assert
    await expect(machine(page)).toHaveCount(0);
    expect(machines.ended).toEqual(["laptop"]);
    await add(page).click();
    await expect(menu(page).getByRole("menuitem", { name: "Terminal on laptop", exact: true })).toBeVisible();
  });

  test("a terminal that ended keeps its last screen and says why in ssh's words, tells the CEO nothing, and Open again opens a new one with the keyboard in it", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const machines = await hisMachines(page);
    await addTile(page, "Terminal on laptop");
    await expect(screenText(page)).toContainText(PROMPT.trim());
    // The replayed prompt is written while the view is still staged, and a
    // view that closes before it is shown is covered by design, so the
    // terminal ends only once its screen shows.
    await expect(machine(page).locator(".xterm-screen")).toBeVisible();

    // Act
    machines.views[0].close({ code: 1000, reason: REFUSED });

    // Assert
    await expect(machine(page)).toContainText(REFUSED);
    await expect(screenText(page)).toContainText(PROMPT.trim());
    await expect(machine(page).locator(".xterm-screen")).toBeVisible();
    const bar = machine(page).locator(".screen-bar");
    await expect(bar.locator(".screen-dot.live")).toHaveCount(0);
    expect(machines.reports).not.toContain("the terminal on laptop");

    // Act
    await bar.getByRole("button", { name: "Open the terminal on laptop again", exact: true }).click();

    // Assert
    await expect.poll(() => machines.views.length).toBe(2);
    await expect(machine(page)).not.toContainText(REFUSED);
    await expect(bar.getByRole("button", { name: "Open the terminal on laptop again", exact: true })).toHaveCount(0);
    await expect(machine(page).locator(":focus")).toHaveCount(1);
    expect(machines.opened).toEqual(["laptop", "laptop"]);
  });

  test("End pressed while a terminal on his laptop opens ends it only once it has opened, so no ssh is left running there", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const machines = await hisMachines(page);
    let finishOpening = () => {};
    const isOpening = new Promise<void>((resolve) => { finishOpening = resolve; });
    const asked: string[] = [];
    await page.route("**/api/machine-terminals/*", async (route) => {
      const action = new URL(route.request().url()).pathname.endsWith("/close") ? "close" : "open";
      asked.push(action);
      if (action === "open") await isOpening;
      await route.fallback();
    });
    await addTile(page, "Terminal on laptop");
    await expect(machine(page).getByText("Opening a terminal on laptop")).toBeVisible();

    // Act: watch for End from before the press, since an End that does not
    // wait goes out during it.
    const closing = page.waitForRequest((request) => request.url().endsWith("/api/machine-terminals/close"), { timeout: 1000 }).then(() => true, () => false);
    await machine(page).getByRole("button", { name: "End the terminal on laptop", exact: true }).click();
    const isClosedWhileOpening = await closing;
    finishOpening();

    // Assert
    expect(isClosedWhileOpening).toBe(false);
    await expect(machine(page)).toHaveCount(0);
    expect(asked).toEqual(["open", "close"]);
    expect(machines.opened).toEqual(["laptop"]);
    expect(machines.ended).toEqual(["laptop"]);
  });

  test("a terminal on his laptop is kept while his machines are still being read, so a tile opened meanwhile does not drop it", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const machines = await hisMachines(page);
    await addTile(page, "Terminal on laptop");
    await expect(screenText(page)).toContainText(PROMPT.trim());
    let finishReading = () => {};
    const isReading = new Promise<void>((resolve) => { finishReading = resolve; });
    await page.route("**/api/machine-terminals", async (route) => {
      await isReading;
      await route.fallback();
    });
    await page.reload();
    await expect(box(page, "CEO")).toBeVisible();

    // Act
    await row(page).getByRole("button", { name: "Tasks", exact: true }).click();
    finishReading();

    // Assert
    await expect(screenText(page)).toContainText(PROMPT.trim());
    await expect(row(page).getByRole("button", { name: "Tasks", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(row(page).getByRole("button", { name: "Terminal on laptop", exact: true })).toHaveAttribute("aria-pressed", "true");
    expect(machines.ended).toEqual([]);
  });

  test("a terminal that could not open says why in its tile, and Try again opens it", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const machines = await hisMachines(page, ["Your tailnet could not be read: Tailscale is stopped"]);

    // Act
    await addTile(page, "Terminal on laptop");

    // Assert
    await expect(machine(page).getByRole("status")).toContainText("Your tailnet could not be read: Tailscale is stopped");
    await expect(screenText(page)).toHaveCount(0);

    // Act
    await machine(page).getByRole("button", { name: "Try again", exact: true }).click();

    // Assert
    await expect(screenText(page)).toContainText(PROMPT.trim());
    expect(machines.opened).toEqual(["laptop", "laptop"]);
  });

  test("a terminal tile of a machine his tailnet no longer lists online is not shown, nor opened", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const machines = await hisMachines(page);
    await addTile(page, "Terminal on laptop");
    await expect(screenText(page)).toContainText(PROMPT.trim());
    machines.listed = ["desktop"];

    // Act
    await page.reload();
    await expect(box(page, "CEO")).toBeVisible();
    await add(page).click();

    // Assert
    await expect(menu(page).getByRole("menuitem")).toHaveText(["Zeke's browser", "Ivy's browser", "Terminal on desktop", SHARE]);
    await expect(machine(page)).toHaveCount(0);
    expect(machines.opened).toEqual(["laptop"]);
  });
});

test("on a 390 px phone the header's menu opens a terminal on his laptop over the chat, and the back arrow returns to the chat and leaves it running", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, snapshot());
  const machines = await hisMachines(page);
  const top = page.locator(".topbar");

  // Act
  await top.getByRole("button", { name: "Menu", exact: true }).click();
  await page.getByRole("menu", { name: "Menu", exact: true }).getByRole("menuitem", { name: "Terminal on laptop", exact: true }).click();

  // Assert
  await expect(screenText(page)).toContainText(PROMPT.trim());
  const shown = await rect(machine(page));
  expect(shown.x).toBeGreaterThanOrEqual(0);
  expect(shown.x + shown.width).toBeLessThanOrEqual(390);

  // Act
  await machine(page).getByRole("button", { name: "Back to the chat", exact: true }).click();

  // Assert
  await expect(machine(page)).toHaveCount(0);
  await expect(box(page, "CEO")).toBeVisible();
  expect(machines.ended).toEqual([]);
});
