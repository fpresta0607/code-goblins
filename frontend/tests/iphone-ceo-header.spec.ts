import { CEO_DOOR, devices, expect, servePages, test, type Page } from "./site";
import { open } from "./session-board";

// The Overlord, 2026-10-29 about 11:24Z, from his phone, of the CEO's chat in
// Classic with a row of its own for the chat button and Back stacked over the
// CEO's header: "I don't like how it's stacked to have back and then the chat
// button. Especially in classic mode. The back button should definitely be
// slotted in somewhere into the classic and modern view to get back to the
// home screen. You could even just click on the CFO in the top, the CFO
// avatar, and that should take us back to the home screen." Since #1987 the
// picture opens the choice of chat style instead (the Overlord, 2026-11-03:
// "when you click on cfo avatar the dropdown with both options"), so Back is
// the header's way back. On a phone the CEO's Modern chat is Home's (#3391),
// so the Board's button to it opens Home under the top bar. His phone is an
// iPhone, so this runs in WebKit, at the private board's address, since
// WebKit refuses the suite's own port.
const PRIVATE = "https://pc.example.ts.net:4311";
test.use({ ...devices["iPhone 15"], browserName: "webkit", baseURL: PRIVATE });

const pane = (page: Page) => page.locator(".context-pane");
const header = (page: Page) => page.locator(".goblin-panel > .panel-header");

async function openBoard(page: Page, style: "classic" | "modern") {
  await page.addInitScript((chosen) => localStorage.setItem("ceo-chat-style", chosen), style);
  await servePages(page.context(), PRIVATE);
  await open(page);
}

test("on an iPhone the CEO's classic panel has nothing above its header, and Back to Board in it goes back to the board", async ({ page }, testInfo) => {
  // Arrange
  await openBoard(page, "classic");
  await page.locator(".ceo-pin").getByRole("button", { name: CEO_DOOR }).last().tap();
  await expect(header(page).locator("#panel-title")).toHaveText("CEO");
  await expect(page.getByRole("textbox", { name: "Terminal input", exact: true })).toBeVisible();
  const button = header(page).getByRole("button", { name: "Back to Board", exact: true });
  await expect(header(page).getByRole("button", { name: "Chat style", exact: true }).locator(".goblin-avatar")).toBeVisible();

  // Assert: the header is the panel's top, with its way back in it.
  const paneBox = (await pane(page).boundingBox())!;
  const headerBox = (await header(page).boundingBox())!;
  await testInfo.attach("ceo-classic.png", { body: await page.screenshot(), contentType: "image/png" });
  expect(headerBox.y - paneBox.y, "the header's distance from the panel's top").toBeLessThanOrEqual(1);
  await expect(button).toBeInViewport();

  // Act
  await button.tap();

  // Assert
  await expect(pane(page)).toBeHidden();
  await expect(page.locator(".task-board")).toBeVisible();
});

test("on an iPhone the Board's button to the CEO's modern chat opens Home, under the top bar at the top of the screen", async ({ page }, testInfo) => {
  // Arrange
  await openBoard(page, "modern");

  // Act
  await page.locator(".ceo-pin").getByRole("button", { name: "Open the CEO's chat", exact: true }).last().tap();

  // Assert
  await expect(page.getByRole("complementary", { name: "Home" }).getByRole("region", { name: "Messages", exact: true })).toBeVisible();
  await expect(page.locator("#panel-title")).toHaveCount(0);
  await testInfo.attach("ceo-modern.png", { body: await page.screenshot(), contentType: "image/png" });
  expect((await page.locator(".topbar").boundingBox())!.y, "the top bar at the top of the screen").toBeLessThanOrEqual(12);

  // Assert: Home is marked as the view showing.
  await page.locator(".topbar").getByRole("button", { name: "Menu", exact: true }).tap();
  const menu = page.getByRole("menu", { name: "Menu", exact: true });
  await expect(menu.getByRole("menuitem")).toHaveText(["Home", "Board", "Orchestration", "Tasks", "Terminal", "Diagnostics", "Zeke's browser", "Ivy's browser", "Settings"]);
  await expect(menu.getByRole("menuitem", { name: "Home", exact: true })).toHaveAttribute("aria-current", "page");
});
