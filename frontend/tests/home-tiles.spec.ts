import { expect, test, type Locator, type Page, type WebSocketRoute } from "./site";
import { box, GOBLIN, open, OTHER, snapshot } from "./session-board";

// Home's tiles (#3208): + in Home's row is a menu of the tiles it can add, a
// goblin's browser among them, whose tile shows its Screen view under a
// browser's own toolbar with the goblin's steps under the page, and full
// screen gives that page all of Home. On a phone the header's menu opens one
// tile at a time over the chat. A window, tab or screen of this PC tiles in
// through the browser's share picker. The supervisor's screen relay and the
// share picker are played here.
test.use({ opensOnBoard: false });

const STEPS = [{ number: 1, words: "Opened shop.example.test" }, { number: 2, words: "Pressed Checkout" }, { number: 3, words: "Typed in Full name" }];
const STATE = { type: "state", is_driven: false, can_drive: true, title: "Checkout", host: "shop.example.test", has_page: true, can_go_back: false, steps: STEPS, is_stepping: true };
const BROWSING = snapshot({}, { browser: true });

// relayScreens plays the supervisor's screen relay: each view it opens is
// told the browser's state, and tell changes it for the newest view.
async function relayScreens(page: Page): Promise<{ tell: (changes: Record<string, unknown>) => void }> {
  let newest: WebSocketRoute | null = null;
  let state: Record<string, unknown> = STATE;
  await page.routeWebSocket("**/api/screen?*", (socket) => {
    newest = socket;
    socket.send(JSON.stringify(state));
  });
  return {
    tell: (changes) => {
      state = { ...state, ...changes };
      newest?.send(JSON.stringify(state));
    },
  };
}

const row = (page: Page) => page.getByRole("group", { name: "Panels", exact: true });
const add = (page: Page) => page.getByRole("button", { name: "Add", exact: true });
const menu = (page: Page) => page.getByRole("menu", { name: "Add", exact: true });
const phoneMenu = (page: Page) => page.getByRole("menu", { name: "Menu", exact: true });
const tile = (page: Page, name = "Zeke") => page.getByRole("region", { name: name + "'s browser", exact: true });
const steps = (page: Page) => page.getByRole("list", { name: "Zeke's steps", exact: true }).getByRole("listitem");
const panel = (page: Page, name: string) => page.getByRole("region", { name, exact: true });
const rect = async (locator: Locator) => (await locator.boundingBox())!;

async function addTile(page: Page, item: string): Promise<void> {
  await add(page).click();
  await menu(page).getByRole("menuitem", { name: item, exact: true }).click();
}

// The browser's share picker as sharePicker plays it: each pick gives a
// stream of a 640 by 400 picture shared as surface, kept in picked, unless
// fails names the error it throws instead.
interface Picker { picker: { picked: MediaStream[]; surface: string; fails: string } }

async function sharePicker(page: Page): Promise<void> {
  await page.addInitScript(() => {
    const picker: Picker["picker"] = { picked: [], surface: "window", fails: "" };
    (window as unknown as Picker).picker = picker;
    navigator.mediaDevices.getDisplayMedia = async () => {
      if (picker.fails) throw new DOMException("The picker failed", picker.fails);
      const canvas = document.createElement("canvas");
      canvas.width = 640;
      canvas.height = 400;
      const paint = canvas.getContext("2d")!;
      paint.fillStyle = "#2b6";
      paint.fillRect(0, 0, 640, 400);
      const stream = canvas.captureStream(5);
      const [track] = stream.getVideoTracks();
      const settings = track.getSettings();
      track.getSettings = () => ({ ...settings, displaySurface: picker.surface });
      picker.picked.push(stream);
      return stream;
    };
  });
}

const SHARE = "Share a window or screen";
const shared = (page: Page, name = "Your window") => page.getByRole("region", { name, exact: true });
const sharedTracks = (page: Page) => page.evaluate(() => (window as unknown as Picker).picker.picked.map((stream) => stream.getVideoTracks()[0].readyState));

test.describe("on a desktop", () => {
  test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 1440, height: 900 }); });

  test("+ is a menu of each goblin's browser and Share a window or screen with no word Tile, and a goblin's browser opens beside the chat under a browser's toolbar with its steps, the newest underway", async ({ page }) => {
    // Arrange
    const relay = await relayScreens(page);
    await open(page, BROWSING);

    // Act
    await add(page).click();

    // Assert
    await expect(menu(page).getByRole("menuitem")).toHaveText(["Zeke's browser", "Ivy's browser", SHARE]);
    await expect(row(page)).not.toContainText(/tile/i);
    await expect(menu(page)).not.toContainText(/tile/i);

    // Act
    await menu(page).getByRole("menuitem", { name: "Zeke's browser", exact: true }).click();

    // Assert: beside the chat, under a toolbar that names the goblin, the host and its step.
    await expect(tile(page)).toBeVisible();
    await expect(box(page, "CEO")).toBeVisible();
    expect((await rect(tile(page))).x).toBeGreaterThan((await rect(box(page, "CEO"))).x);
    const bar = tile(page).locator(".screen-bar");
    await expect(bar).toContainText("Zeke");
    await expect(bar.locator(".screen-address")).toHaveText("shop.example.test");
    await expect(bar).toContainText("Step 3");
    await expect(bar.getByRole("button", { name: "Take control", exact: true })).toBeVisible();
    for (const name of ["Full screen", "Open Zeke's browser on the Board", "Close Zeke's browser"]) await expect(bar.getByRole("button", { name, exact: true })).toBeVisible();
    await expect(row(page).getByRole("button", { name: "Zeke's browser", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(steps(page)).toHaveText(STEPS.map((step) => step.words));
    await expect(steps(page).last()).toHaveAttribute("aria-current", "step");
    await expect(steps(page).first()).not.toHaveAttribute("aria-current");

    // Act: a step arrives, and later the goblin is done with its browser.
    relay.tell({ steps: [...STEPS, { number: 4, words: "Typed in Street address" }] });

    // Assert
    await expect(steps(page)).toHaveCount(4);
    await expect(steps(page).last()).toHaveText("Typed in Street address");
    await expect(steps(page).last()).toHaveAttribute("aria-current", "step");
    await expect(steps(page).nth(2)).not.toHaveAttribute("aria-current");

    // Act
    relay.tell({ is_stepping: false });

    // Assert
    await expect(steps(page).last()).not.toHaveAttribute("aria-current");
    await expect(add(page)).toBeVisible();
    await add(page).click();
    await expect(menu(page).getByRole("menuitem")).toHaveText(["Ivy's browser", SHARE]);
  });

  test("full screen gives a goblin's page all of Home with its steps at its side, and the same button, Escape or another tile opened brings the tile back", async ({ page }) => {
    // Arrange
    await relayScreens(page);
    await open(page, BROWSING);
    await addTile(page, "Zeke's browser");
    const fullScreen = tile(page).getByRole("button", { name: "Full screen", exact: true });

    // Act
    await fullScreen.click();

    // Assert
    await expect(fullScreen).toHaveAttribute("aria-pressed", "true");
    await expect(box(page, "CEO")).toBeHidden();
    const [shown, space] = await Promise.all([rect(tile(page)), rect(page.locator(".workspace"))]);
    expect(shown.x).toBeCloseTo(space.x, 0);
    expect(shown.width).toBeCloseTo(space.width, 0);
    const [stage, list] = await Promise.all([rect(tile(page).locator(".screen-stage")), rect(page.getByRole("list", { name: "Zeke's steps", exact: true }))]);
    expect(list.x).toBeGreaterThanOrEqual(stage.x + stage.width - 1);

    // Act
    await fullScreen.click();

    // Assert
    await expect(fullScreen).toHaveAttribute("aria-pressed", "false");
    await expect(box(page, "CEO")).toBeVisible();

    // Act
    await fullScreen.click();
    await expect(box(page, "CEO")).toBeHidden();
    await page.keyboard.press("Escape");

    // Assert
    await expect(box(page, "CEO")).toBeVisible();
    await expect(tile(page)).toBeVisible();

    // Act
    await fullScreen.click();
    await expect(box(page, "CEO")).toBeHidden();
    await row(page).getByRole("button", { name: "Tasks", exact: true }).click();

    // Assert
    await expect(fullScreen).toHaveAttribute("aria-pressed", "false");
    await expect(panel(page, "Tasks")).toBeVisible();
    await expect(box(page, "CEO")).toBeVisible();
  });

  test("the steps keep where he scrolled them while the goblin's browser tells the same steps, and bring a new step into sight", async ({ page }) => {
    // Arrange
    const many = Array.from({ length: 12 }, (_, at) => ({ number: at + 1, words: "Pressed Item " + (at + 1) }));
    const relay = await relayScreens(page);
    await open(page, BROWSING);
    await addTile(page, "Zeke's browser");
    relay.tell({ steps: many });
    const list = page.getByRole("list", { name: "Zeke's steps", exact: true });
    await expect(steps(page)).toHaveCount(12);
    await expect.poll(() => list.evaluate((element) => element.scrollHeight - element.clientHeight - element.scrollTop)).toBeLessThan(2);
    await list.evaluate((element) => { element.scrollTop = 0; });

    // Act
    relay.tell({ is_stepping: false });

    // Assert
    await expect(steps(page).last()).not.toHaveAttribute("aria-current");
    expect(await list.evaluate((element) => element.scrollTop)).toBe(0);

    // Act
    relay.tell({ steps: [...many, { number: 13, words: "Opened shop.example.test" }], is_stepping: true });

    // Assert
    await expect(steps(page)).toHaveCount(13);
    await expect.poll(() => list.evaluate((element) => element.scrollHeight - element.clientHeight - element.scrollTop)).toBeLessThan(2);
  });

  test("a goblin's browser tile is kept across a reload and closes from its own Close or the row", async ({ page }) => {
    // Arrange
    await relayScreens(page);
    await open(page, BROWSING);
    await addTile(page, "Zeke's browser");

    // Act
    await page.reload();

    // Assert
    await expect(tile(page)).toBeVisible();
    expect(await page.evaluate(() => localStorage.getItem("ceo-home-panels"))).toBe("browser:" + GOBLIN.id);

    // Act
    await tile(page).getByRole("button", { name: "Close Zeke's browser", exact: true }).click();

    // Assert
    await expect(tile(page)).toHaveCount(0);

    // Act
    await addTile(page, "Zeke's browser");
    await row(page).getByRole("button", { name: "Zeke's browser", exact: true }).click();

    // Assert
    await expect(tile(page)).toHaveCount(0);
    expect(await page.evaluate(() => localStorage.getItem("ceo-home-panels"))).toBe("");
  });

  test("Open on the Board opens the goblin's Screen view in its panel on the Board", async ({ page }) => {
    // Arrange
    await relayScreens(page);
    await open(page, BROWSING);
    await addTile(page, "Zeke's browser");

    // Act
    await tile(page).getByRole("button", { name: "Open Zeke's browser on the Board", exact: true }).click();

    // Assert
    await expect(page.getByRole("group", { name: "Workspace view" }).getByRole("button", { name: "Board", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(page.getByRole("group", { name: "Panel view", exact: true }).getByRole("button", { name: "Screen", exact: true })).toHaveAttribute("aria-pressed", "true");
  });

  test("a goblin whose browser is not open has a tile that says so under the same toolbar", async ({ page }) => {
    // Arrange
    await open(page, snapshot());

    // Act
    await addTile(page, "Ivy's browser");

    // Assert
    await expect(tile(page, "Ivy")).toContainText("Ivy's browser is not open. It opens when Ivy uses its browser.");
    await expect(tile(page, "Ivy").getByRole("button", { name: "Close Ivy's browser", exact: true })).toBeVisible();
  });

  test("a fourth tile closes the one opened first", async ({ page }) => {
    // Arrange
    await relayScreens(page);
    await open(page, BROWSING);
    for (const name of ["Tasks", "Terminal", "Diagnostics"]) await row(page).getByRole("button", { name, exact: true }).click();

    // Act
    await addTile(page, "Zeke's browser");

    // Assert
    await expect(panel(page, "Tasks")).toHaveCount(0);
    await expect(panel(page, "Terminal")).toBeVisible();
    await expect(panel(page, "Diagnostics")).toBeVisible();
    await expect(tile(page)).toBeVisible();
    await expect(steps(page)).toHaveCount(3);
  });

  test("a browser tile shows all its steps, and folds them to the newest once another tile stacks under it", async ({ page }) => {
    // Arrange
    await relayScreens(page);
    await open(page, BROWSING);
    await addTile(page, "Zeke's browser");
    await expect(steps(page)).toHaveCount(3);

    // Act
    await row(page).getByRole("button", { name: "Tasks", exact: true }).click();

    // Assert: the steps before the newest are out of sight, and out of the list a reader hears.
    await expect(steps(page)).toHaveText(["Typed in Full name"]);
    await expect(tile(page).locator(".screen-steps > li")).toHaveCount(3);
  });

  test("Home's tiles wear a bar for a head over the panel's surface, with 8 px corners and no border, the row's open button is filled, and the chat has less room above it and fades under the crew", async ({ page }) => {
    // Arrange
    await open(page, snapshot());

    // Act
    await row(page).getByRole("button", { name: "Tasks", exact: true }).click();

    // Assert
    const tasks = panel(page, "Tasks");
    await expect(tasks.locator(".tile-bar")).toContainText("Tasks");
    await expect(tasks.locator(".tile-bar").getByRole("button", { name: "Close Tasks", exact: true })).toBeVisible();
    const look = await tasks.evaluate((element) => { const style = getComputedStyle(element); return { border: style.borderTopWidth, corner: style.borderTopLeftRadius, surface: style.backgroundColor }; });
    expect(look).toEqual({ border: "0px", corner: "8px", surface: "rgb(13, 19, 23)" });
    await page.mouse.move(0, 0);
    await expect.poll(() => row(page).getByRole("button", { name: "Tasks", exact: true }).evaluate((element) => { const style = getComputedStyle(element); return { fill: style.backgroundColor, ring: style.borderTopWidth }; }))
      .toEqual({ fill: "rgba(237, 244, 243, 0.08)", ring: "0px" });
    expect(await page.locator(".home-crew").evaluate((element) => getComputedStyle(element).paddingTop)).toBe("0px");
    expect(await page.locator(".context-pane.home .conversation").evaluate((element) => getComputedStyle(element).maskImage)).toContain("linear-gradient");

    // Act
    await tasks.getByRole("button", { name: "Close Tasks", exact: true }).click();

    // Assert
    await expect(tasks).toHaveCount(0);
  });

  test("the settings button shows a gear with teeth", async ({ page }) => {
    // Arrange
    await open(page, snapshot());

    // Act
    const gear = page.locator(".topbar").getByRole("button", { name: "Settings", exact: true }).locator("path");

    // Assert
    await expect(gear).toHaveAttribute("d", /^M10\.26 5\.01L10\.5 2\.52h3/);
  });
});

test.describe("a window shared from this PC", () => {
  test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 1440, height: 900 }); });

  test("Share a window or screen tiles the window picked beside the chat, live under a bar with its name and Sharing, full screen gives it all of Home, and Stop sharing closes the tile and ends the share", async ({ page }) => {
    // Arrange
    await sharePicker(page);
    await open(page, snapshot());

    // Act
    await addTile(page, SHARE);

    // Assert
    await expect(shared(page)).toBeVisible();
    expect((await rect(shared(page))).x).toBeGreaterThan((await rect(box(page, "CEO"))).x);
    const bar = shared(page).locator(".screen-bar");
    await expect(bar).toContainText("Your window");
    await expect(bar).toContainText("Sharing");
    await expect(row(page).getByRole("button", { name: "Your window", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect.poll(() => shared(page).locator("video").evaluate((video: HTMLVideoElement) => video.srcObject === (window as unknown as Picker).picker.picked[0] ? video.videoWidth : 0)).toBe(640);

    // Act
    await bar.getByRole("button", { name: "Full screen", exact: true }).click();

    // Assert
    await expect(box(page, "CEO")).toBeHidden();
    const [tile, space] = await Promise.all([rect(shared(page)), rect(page.locator(".workspace"))]);
    expect(tile.width).toBeCloseTo(space.width, 0);

    // Act
    await bar.getByRole("button", { name: "Full screen", exact: true }).click();
    await bar.getByRole("button", { name: "Stop sharing your window", exact: true }).click();

    // Assert
    await expect(shared(page)).toHaveCount(0);
    await expect(row(page).getByRole("button", { name: "Your window", exact: true })).toHaveCount(0);
    await expect(box(page, "CEO")).toBeVisible();
    expect(await sharedTracks(page)).toEqual(["ended"]);
  });

  test("a window he stops sharing from the browser leaves its tile and the row", async ({ page }) => {
    // Arrange
    await sharePicker(page);
    await open(page, snapshot());
    await addTile(page, SHARE);
    await expect(shared(page)).toBeVisible();

    // Act
    await page.evaluate(() => (window as unknown as Picker).picker.picked[0].getVideoTracks()[0].dispatchEvent(new Event("ended")));

    // Assert
    await expect(shared(page)).toHaveCount(0);
    await expect(row(page).getByRole("button", { name: "Your window", exact: true })).toHaveCount(0);
    await expect(box(page, "CEO")).toBeVisible();
  });

  test("each window and screen shared is named apart, a fourth tile stops sharing the one it closes, and a reload ends every share", async ({ page }) => {
    // Arrange
    await sharePicker(page);
    await open(page, snapshot());

    // Act
    await addTile(page, SHARE);
    await addTile(page, SHARE);
    await page.evaluate(() => { (window as unknown as Picker).picker.surface = "monitor"; });
    await addTile(page, SHARE);

    // Assert
    for (const name of ["Your window", "Your window 2", "Your screen"]) await expect(shared(page, name)).toBeVisible();

    // Act
    await row(page).getByRole("button", { name: "Tasks", exact: true }).click();

    // Assert
    await expect(shared(page)).toHaveCount(0);
    await expect(panel(page, "Tasks")).toBeVisible();
    expect(await sharedTracks(page)).toEqual(["ended", "live", "live"]);

    // Act
    await page.reload();

    // Assert
    await expect(panel(page, "Tasks")).toBeVisible();
    await expect(page.locator(".home-panel")).toHaveCount(1);
    await expect(row(page).getByRole("button", { name: /^Your / })).toHaveCount(0);
  });

  test("a cancelled or refused picker adds no tile and says beside the row that nothing was shared, in the browser's words", async ({ page }) => {
    // Arrange
    await sharePicker(page);
    await open(page, snapshot());
    await page.evaluate(() => { (window as unknown as Picker).picker.fails = "NotAllowedError"; });

    // Act
    await addTile(page, SHARE);

    // Assert
    await expect(row(page).getByRole("status")).toHaveText("Nothing was shared: The picker failed.");
    await expect(page.locator(".home-panel")).toHaveCount(0);
    expect(await page.evaluate(() => (window as unknown as Picker).picker.picked.length)).toBe(0);

    // Act
    await page.evaluate(() => { (window as unknown as Picker).picker.fails = "NotReadableError"; });
    await addTile(page, SHARE);

    // Assert
    await expect(row(page).getByRole("status")).toHaveText("Nothing was shared: The picker failed.");
    await expect(page.locator(".home-panel")).toHaveCount(0);
  });

  test("+ offers no share where the browser cannot share", async ({ page }) => {
    // Arrange
    await page.addInitScript(() => { Reflect.deleteProperty(MediaDevices.prototype, "getDisplayMedia"); });
    await open(page, snapshot());

    // Act
    await add(page).click();

    // Assert
    await expect(menu(page).getByRole("menuitem")).toHaveText(["Zeke's browser", "Ivy's browser"]);
  });
});

test.describe("on a 390 px phone", () => {
  test.beforeEach(async ({ page }) => { await page.setViewportSize({ width: 390, height: 844 }); });

  test("the header's menu, after the views, opens Tasks, Terminal, Diagnostics or a goblin's browser over the chat, with a back arrow to the chat, and the header holds no +", async ({ page }) => {
    // Arrange
    await relayScreens(page);
    await open(page, BROWSING);
    const top = page.locator(".topbar");

    // Assert
    await expect(top.getByRole("button", { name: /^CEO, .*\. The goblins$/ })).toBeVisible();
    await expect(top.locator(".home-ceo")).toHaveCount(0);
    await expect(top.getByRole("button", { name: "Add", exact: true })).toHaveCount(0);
    await expect(row(page)).toHaveCount(0);

    // Act
    await top.getByRole("button", { name: "Menu", exact: true }).click();

    // Assert
    await expect(phoneMenu(page).getByRole("menuitem")).toHaveText(["Board", "Orchestration", "Tasks", "Terminal", "Diagnostics", "Zeke's browser", "Ivy's browser", "What's new", "Settings"]);
    const shownMenu = await rect(phoneMenu(page));
    expect(shownMenu.x).toBeGreaterThanOrEqual(0);
    expect(shownMenu.x + shownMenu.width).toBeLessThanOrEqual(390);

    // Act
    await phoneMenu(page).getByRole("menuitem", { name: "Zeke's browser", exact: true }).click();

    // Assert
    await expect(tile(page)).toBeVisible();
    await expect(box(page, "CEO")).toBeHidden();
    await expect(steps(page).last()).toHaveText("Typed in Full name");
    expect(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)).toBe(false);

    // Act
    await tile(page).getByRole("button", { name: "Back to the chat", exact: true }).click();

    // Assert
    await expect(tile(page)).toHaveCount(0);
    await expect(box(page, "CEO")).toBeVisible();
  });
});

test("a goblin no longer on the board takes its browser tile with it, which then counts toward no limit", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await relayScreens(page);
  await open(page, BROWSING);
  for (const name of ["Tasks", "Terminal"]) await row(page).getByRole("button", { name, exact: true }).click();
  await addTile(page, "Zeke's browser");

  // Act
  await page.evaluate((detail) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail })), snapshot({ tasks: [OTHER] }));

  // Assert
  await expect(tile(page)).toHaveCount(0);
  await expect(box(page, "CEO")).toBeVisible();

  // Act
  await row(page).getByRole("button", { name: "Diagnostics", exact: true }).click();

  // Assert
  for (const name of ["Tasks", "Terminal", "Diagnostics"]) await expect(panel(page, name)).toBeVisible();
  expect(await page.evaluate(() => localStorage.getItem("ceo-home-panels"))).toBe("Tasks,Terminal,Diagnostics");
});
