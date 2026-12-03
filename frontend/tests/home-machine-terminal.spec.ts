import { expect, test, type Locator, type Page } from "./site";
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
const row = (page: Page) => page.getByRole("group", { name: "Panels", exact: true });
const add = (page: Page) => page.getByRole("button", { name: "Add", exact: true });
const menu = (page: Page) => page.getByRole("menu", { name: "Add", exact: true });
const rect = async (locator: Locator) => (await locator.boundingBox())!;

async function addTile(page: Page, item: string): Promise<void> {
  await add(page).click();
  await menu(page).getByRole("menuitem", { name: item, exact: true }).click();
}

// His other machines online on his tailnet, as the board lists them, and
// each terminal it was asked to open or end there, played here as the
// supervisor answers them: an open fails with each of failures in turn. The
// board reads the list as Home shows, so the page loads again to read it.
interface MachineCalls { opened: string[]; ended: string[] }

async function hisMachines(page: Page, failures: string[] = []): Promise<MachineCalls> {
  const calls: MachineCalls = { opened: [], ended: [] };
  await page.route("**/api/machine-terminals", (route) => route.fulfill({ json: { machines: ["desktop", "laptop"] } }));
  await page.route("**/api/machine-terminals/*", (route) => {
    const { machine } = route.request().postDataJSON() as { machine: string };
    if (new URL(route.request().url()).pathname.endsWith("/close")) {
      calls.ended.push(machine);
      return route.fulfill({ json: {} });
    }
    calls.opened.push(machine);
    const failure = failures.shift();
    return failure ? route.fulfill({ status: 500, json: { error: failure } }) : route.fulfill({ json: {} });
  });
  await page.reload();
  await expect(box(page, "CEO")).toBeVisible();
  return calls;
}

const machine = (page: Page, name = "laptop") => page.getByRole("region", { name: "Terminal on " + name, exact: true });
const isMachineView = (address: string, name = "laptop") => new URL(address).searchParams.get("machine") === name;

test.describe("on a desktop", () => {
  test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 1440, height: 900 }); });

  test("+ lists a terminal on each of his machines online, and one opens a real terminal there beside the chat, under a bar with its name and Over your tailnet, where what he types goes", async ({ page }) => {
    // Arrange
    const relay = await open(page, snapshot());
    const calls = await hisMachines(page);

    // Act
    await add(page).click();

    // Assert
    await expect(menu(page).getByRole("menuitem")).toHaveText(["Terminal on desktop", "Terminal on laptop", SHARE]);

    // Act
    await menu(page).getByRole("menuitem", { name: "Terminal on laptop", exact: true }).click();

    // Assert
    await expect(machine(page)).toBeVisible();
    expect((await rect(machine(page))).x).toBeGreaterThan((await rect(box(page, "CEO"))).x);
    const bar = machine(page).locator(".screen-bar");
    await expect(bar).toContainText("laptop");
    await expect(bar).toContainText("Over your tailnet");
    await expect(row(page).getByRole("button", { name: "Terminal on laptop", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(machine(page).locator(".xterm-rows")).toContainText("> ready");
    expect(calls.opened).toEqual(["laptop"]);
    await expect.poll(() => relay.addresses.some((address) => isMachineView(address))).toBe(true);

    // Act
    await machine(page).locator(".xterm-screen").click();
    await page.keyboard.type("uptime");

    // Assert
    await expect.poll(() => relay.inputs.filter((input) => isMachineView(input.address)).map((input) => input.text).join("")).toBe("uptime");
  });

  test("a terminal on his laptop is kept across a reload, a press in the row hides it and leaves it running, and End ends it there and closes its tile", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const calls = await hisMachines(page);
    await addTile(page, "Terminal on laptop");
    await expect(machine(page).locator(".xterm-rows")).toContainText("> ready");

    // Act
    await page.reload();

    // Assert
    await expect(machine(page).locator(".xterm-rows")).toContainText("> ready");
    expect(calls.opened).toEqual(["laptop", "laptop"]);

    // Act
    await row(page).getByRole("button", { name: "Terminal on laptop", exact: true }).click();

    // Assert
    await expect(machine(page)).toHaveCount(0);
    expect(calls.ended).toEqual([]);

    // Act
    await addTile(page, "Terminal on laptop");
    await machine(page).getByRole("button", { name: "End the terminal on laptop", exact: true }).click();

    // Assert
    await expect(machine(page)).toHaveCount(0);
    expect(calls.ended).toEqual(["laptop"]);
    await add(page).click();
    await expect(menu(page).getByRole("menuitem", { name: "Terminal on laptop", exact: true })).toBeVisible();
  });

  test("a terminal that could not open says why in its tile, and Try again opens it", async ({ page }) => {
    // Arrange
    await open(page, snapshot());
    const calls = await hisMachines(page, ["This PC has no ssh command to open a terminal on another machine with. Add Windows' OpenSSH Client, then try again."]);

    // Act
    await addTile(page, "Terminal on laptop");

    // Assert
    await expect(machine(page).getByRole("status")).toContainText("This PC has no ssh command");
    await expect(machine(page).locator(".xterm-rows")).toHaveCount(0);

    // Act
    await machine(page).getByRole("button", { name: "Try again", exact: true }).click();

    // Assert
    await expect(machine(page).locator(".xterm-rows")).toContainText("> ready");
    expect(calls.opened).toEqual(["laptop", "laptop"]);
  });
});

test("on a 390 px phone + opens a terminal on his laptop over the chat, and the back arrow returns to the chat and leaves it running", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, snapshot());
  const calls = await hisMachines(page);
  const top = page.locator(".topbar");

  // Act
  await top.getByRole("button", { name: "Add", exact: true }).click();
  await menu(page).getByRole("menuitem", { name: "Terminal on laptop", exact: true }).click();

  // Assert
  await expect(machine(page).locator(".xterm-rows")).toContainText("> ready");
  const shown = await rect(machine(page));
  expect(shown.x).toBeGreaterThanOrEqual(0);
  expect(shown.x + shown.width).toBeLessThanOrEqual(390);

  // Act
  await machine(page).getByRole("button", { name: "Back to the chat", exact: true }).click();

  // Assert
  await expect(machine(page)).toHaveCount(0);
  await expect(box(page, "CEO")).toBeVisible();
  expect(calls.ended).toEqual([]);
});
