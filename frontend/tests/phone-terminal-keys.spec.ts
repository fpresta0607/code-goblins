import { devices, expect, test, type Page } from "./site";

// The Overlord, 2026-12-03, from his phone: "Also in terminal classic doesn't
// have enough keyboard controls for escape" (#3323). A phone's keyboard has
// no Escape, Tab or arrows, so on a touch screen a terminal has a row of them
// under its screen, Escape first, each sending what the typed key sends.

test.use({ ...devices["Pixel 7"], launchOptions: { args: ["--disable-webgl"] } });

// openTerminal opens a terminal of backend and returns what reached its
// program. A screen that asks for application cursor keys sends its arrows
// as SS3, as a full-screen program's menu does.
async function openTerminal(page: Page, backend: "native" | "herdr", isApplicationCursor = false): Promise<() => string> {
  const inputs: Buffer[] = [];
  const screen = "\x1b[2J\x1b[H$ " + (isApplicationCursor ? "\x1b[?1h" : "");
  await page.addInitScript(() => localStorage.setItem("ceo-voice-hint-v1", "dismissed"));
  if (backend === "native") {
    await page.routeWebSocket("**/api/terminal/native?*", (socket) => {
      socket.send(JSON.stringify({ type: "history", bytes: 0 }));
      socket.send(Buffer.from(screen));
      socket.onMessage((data) => { if (typeof data !== "string") inputs.push(data); });
    });
  } else {
    await page.addInitScript((bytes) => {
      const originalFetch = window.fetch;
      window.fetch = (resource, options) => {
        if (resource !== "/api/terminal/stream") return originalFetch(resource, options);
        const body = JSON.parse(String(options?.body));
        const encoder = new TextEncoder();
        return Promise.resolve(new Response(new ReadableStream({ start(controller) {
          controller.enqueue(encoder.encode(JSON.stringify({ type: "terminal.ready", lease: body.control ? "sized" : "observed", identity: "proof" }) + "\n"));
          controller.enqueue(encoder.encode(JSON.stringify({ type: "terminal.frame", encoding: "ansi", seq: 1, full: true, width: 40, height: 20, bytes }) + "\n"));
          options?.signal?.addEventListener("abort", () => controller.close(), { once: true });
        } })));
      };
    }, Buffer.from(screen).toString("base64"));
    await page.route("**/api/terminal/input", async (route) => {
      const { command, seq } = route.request().postDataJSON();
      if (command.type === "terminal.input") inputs.push(Buffer.from(command.text));
      await route.fulfill({ json: { seq } });
    });
    await page.route("**/api/terminal/history", (route) => route.fulfill({ json: { text: "$", agent: "claude" } }));
  }
  await page.goto("/tests/fixtures/terminal-input.html?harness=claude#" + backend);
  await expect(page.getByText("Connecting", { exact: true })).toHaveCount(0);
  await expect(page.getByText("Connecting to the terminal", { exact: true })).toHaveCount(0);
  return () => Buffer.concat(inputs).toString("utf8");
}

const keyRow = (page: Page) => page.getByRole("group", { name: "Terminal keys", exact: true });

for (const backend of ["native", "herdr"] as const) {
  test.describe(backend + " terminal on a phone", () => {
    test("the key row's Escape, first in the row, reaches the terminal", async ({ page }) => {
      // Arrange
      const typed = await openTerminal(page, backend);
      await expect(keyRow(page).getByRole("button").first()).toHaveAccessibleName("Escape");

      // Act
      await keyRow(page).getByRole("button", { name: "Escape", exact: true }).tap();

      // Assert
      await expect.poll(typed).toBe("\x1b");
    });

    for (const [key, sent, isApplicationCursor] of [
      ["Tab", "\t", false],
      ["Shift+Tab", "\x1b[Z", false],
      ["Ctrl+C", "\x03", false],
      ["Up", "\x1b[A", false],
      ["Down", "\x1bOB", true],
    ] as const) {
      test(`the key row's ${key} sends what the typed key sends${isApplicationCursor ? " to a program in application cursor mode" : ""}`, async ({ page }) => {
        // Arrange
        const typed = await openTerminal(page, backend, isApplicationCursor);

        // Act
        await keyRow(page).getByRole("button", { name: key, exact: true }).tap();

        // Assert
        await expect.poll(typed).toBe(sent);
      });
    }

    test("a press of the key row leaves the keyboard on the terminal", async ({ page }) => {
      // Arrange
      await openTerminal(page, backend);
      const input = page.getByRole("textbox", { name: "Terminal input", exact: true });
      await page.locator(".terminal-surface:not(.away) .xterm-screen").first().tap();
      await expect(input).toBeFocused();

      // Act
      await keyRow(page).getByRole("button", { name: "Escape", exact: true }).tap();

      // Assert
      await expect(input).toBeFocused();
    });
  });
}

test.describe("at a desk", () => {
  test.use({ hasTouch: false, isMobile: false, viewport: { width: 1440, height: 900 } });

  test("a mouse and keyboard get no key row", async ({ page }) => {
    // Act
    await openTerminal(page, "native");

    // Assert
    await expect(keyRow(page)).toHaveCount(0);
  });
});
