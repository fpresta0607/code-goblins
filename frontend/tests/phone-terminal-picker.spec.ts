import { expect, test } from "./site";
import { NAME, box, open } from "./session-board";

// The Overlord, 2026-12-03, on his phone: "Also on mobile if I click ceo in
// header it should open a dropdown menu of all goblin terminals to select and
// displau" (#3353).

const TERMINALS = ["CEO", NAME, "Ivy - Window Painter"];

for (const width of [375, 768]) {
  test.describe(`on a touch screen ${width} wide`, () => {
    test.use({ viewport: { width, height: 812 }, hasTouch: true, isMobile: true });

    test("the CEO's name in the header lists every terminal, the CEO's first, and a pick shows that one", async ({ page }, testInfo) => {
      // Arrange
      await open(page);
      await page.keyboard.press("Control+Alt+1");
      const header = page.locator(".context-pane .panel-header");
      const name = header.getByRole("button", { name: "CEO", exact: true });
      await expect(name).toBeVisible();

      // Act
      await name.tap();

      // Assert: every terminal, the CEO's first and checked, inside the screen.
      const menu = header.getByRole("menu", { name: "Terminals", exact: true });
      await expect(menu.getByRole("menuitemradio")).toHaveText(TERMINALS);
      await expect(menu.getByRole("menuitemradio", { name: "CEO", exact: true })).toHaveAttribute("aria-checked", "true");
      const shown = (await menu.boundingBox())!;
      expect(shown.x).toBeGreaterThanOrEqual(0);
      expect(shown.x + shown.width).toBeLessThanOrEqual(width);
      await page.waitForTimeout(600); // the tap's highlight fades from the picture
      await page.screenshot({ path: testInfo.outputPath(`terminal-picker-${width}.png`) });

      // Act
      await menu.getByRole("menuitemradio", { name: NAME, exact: true }).tap();

      // Assert: his terminal shows, named in the header.
      await expect(menu).toHaveCount(0);
      await expect(page.locator("#panel-title")).toHaveText(NAME);
      await expect(box(page)).toBeVisible();
      await page.screenshot({ path: testInfo.outputPath(`terminal-picked-${width}.png`) });
    });

    test("a press off the list closes it with the terminal unchanged", async ({ page }) => {
      // Arrange
      await open(page);
      await page.keyboard.press("Control+Alt+1");
      const header = page.locator(".context-pane .panel-header");
      await header.getByRole("button", { name: "CEO", exact: true }).tap();
      const menu = header.getByRole("menu", { name: "Terminals", exact: true });
      await expect(menu).toBeVisible();

      // Act
      await page.getByRole("region", { name: "Messages", exact: true }).getByRole("log").tap();

      // Assert
      await expect(menu).toHaveCount(0);
      await expect(page.locator("#panel-title")).toHaveText("CEO");
    });
  });
}

test("on a desk the CEO's name is the header's plain title", async ({ page }) => {
  // Arrange
  await open(page);

  // Act
  await page.keyboard.press("Control+Alt+1");

  // Assert
  const header = page.locator(".context-pane .panel-header");
  await expect(header.locator("#panel-title")).toHaveText("CEO");
  await expect(header.getByRole("button", { name: "CEO", exact: true })).toHaveCount(0);
});
