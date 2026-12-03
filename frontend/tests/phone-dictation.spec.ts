import { expect, servePages, test, type Page } from "./site";
import { recordingBegins } from "./dictation-hold";
import { box, field, open, typed } from "./session-board";

// The Overlord, 2026-12-03, from his iPhone's Home Screen app over the private
// board, with a picture of the CEO's message box saying "The browser's
// question about the microphone closed before it was answered. Hold
// Ctrl+Shift+Space again and choose Allow when it asks.": "Mobile tap to speak
// won't work in chat!! FYI make sure command cards with [instructions] come in
// steps not block of text always!" (#3322). An iPhone says prompt of every
// site left on Ask, so its refusal read as a question closed unanswered, and
// the note named keys a phone does not have, in one block of text. A phone
// reaches the board at its private HTTPS address, never on this PC.

const PRIVATE = "https://pc.example.ts.net:4311";

test.use({
  baseURL: PRIVATE, viewport: { width: 390, height: 844 }, deviceScaleFactor: 3, hasTouch: true, isMobile: true,
  permissions: ["microphone"],
  launchOptions: { args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream", "--autoplay-policy=no-user-gesture-required"] },
});

// openCEO opens the board at the private address, as a Home Screen app when
// isApp, and the CEO's message box.
async function openCEO(page: Page, isApp: boolean) {
  await servePages(page.context(), PRIVATE);
  await page.context().grantPermissions(["microphone"], { origin: PRIVATE });
  if (isApp) await page.addInitScript(() => Object.defineProperty(navigator, "standalone", { configurable: true, value: true }));
  const relay = await open(page);
  await page.keyboard.press("Control+Alt+1");
  await expect(field(page, "CEO")).toBeVisible();
  return relay;
}

test("on a phone at the private address, a tap on the CEO box's microphone listens and the next adds what was said", async ({ page }, testInfo) => {
  // Arrange
  const relay = await openCEO(page, true);
  const composer = box(page, "CEO");

  // Act
  const begun = recordingBegins(page);
  await composer.getByRole("button", { name: "Dictate", exact: true }).tap();
  const listening = composer.getByRole("button", { name: "Stop dictating", exact: true });
  await expect(listening).toHaveAttribute("aria-pressed", "true");
  await begun;
  await page.waitForTimeout(1200);
  await page.screenshot({ path: testInfo.outputPath("phone-composer-listening.png") });
  await listening.tap();

  // Assert
  await expect(field(page, "CEO")).toHaveValue("rebase onto main");
  expect(typed(relay)).toBe("");
});

test("on a phone, Speech history says to tap the microphone, in numbered steps, with no keys", async ({ page }) => {
  // Arrange
  await page.route("**/api/dictations", (route) => route.fulfill({ json: { messages: [] } }));
  await openCEO(page, true);

  // Act
  await box(page, "CEO").getByRole("button", { name: "Speech history", exact: true }).tap();

  // Assert
  const footer = page.getByRole("dialog", { name: "Speech history" }).locator(".voice-footer");
  await expect(footer).toContainText("1. Tap the microphone. 2. Speak. 3. Tap it again.");
  await expect(footer).not.toContainText("Ctrl");
});

for (const [where, isApp, expected] of [
  ["the Home Screen app", true, ["The phone did not let the Code Goblins app use the microphone.", "1. Open the phone's app switcher.", "2. Swipe Code Goblins away to close it.", "3. Open Code Goblins again from your Home Screen.", "4. Tap the microphone, then choose Allow when the phone asks."]],
  ["a phone's browser", false, ["The microphone is blocked for the board.", "1. Open the browser's settings for this website.", "2. Set Microphone to Allow.", "3. Tap the microphone again."]],
] as const) {
  test(`a microphone the phone refuses in ${where} says how to allow it there, in numbered steps, with no keys`, async ({ page }, testInfo) => {
    // Arrange: the phone refuses without asking and says prompt, as an iPhone
    // does of a site left on Ask.
    await openCEO(page, isApp);
    await page.evaluate(() => {
      navigator.mediaDevices.getUserMedia = async () => { throw new DOMException("The request is not allowed by the user agent or the platform in the current context, possibly because the user denied permission.", "NotAllowedError"); };
      const query = navigator.permissions.query.bind(navigator.permissions);
      navigator.permissions.query = async (descriptor) => descriptor.name === "microphone" ? { name: "microphone", state: "prompt" } as unknown as PermissionStatus : query(descriptor);
    });

    // Act
    await box(page, "CEO").getByRole("button", { name: "Dictate", exact: true }).tap();

    // Assert: each step shows on a line of its own, and the box is idle.
    const banner = page.locator(".composer-banner");
    await expect(banner).toHaveText(expected.join("\n"));
    expect((await banner.innerText()).split("\n")).toEqual([...expected]);
    await expect(banner).not.toContainText("Ctrl");
    await expect(box(page, "CEO").getByRole("button", { name: "Dictate", exact: true })).toHaveAttribute("aria-pressed", "false");
    await page.screenshot({ path: testInfo.outputPath("phone-microphone-refused.png") });
  });
}
