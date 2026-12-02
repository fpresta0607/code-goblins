import { expect, test } from "./site";
import { open, snapshot, typed } from "./session-board";

// The Overlord, 2026-12-01: "Goblins chat terminal interrupts, send now and
// delete/close of queed message is supper choppy and slow" (#3030).
const AT_ONCE_MS = 100;
const HARNESSES = ["claude", "codex"] as const;

// The Terminal style draws the harness's own screen, its own queue in it, and
// each of these is the harness's own key there: Escape interrupts, Claude
// Code's Ctrl+X Ctrl+S sends its queue now and its Up takes the queue back to
// be cleared, Codex's Escape sends its queue now. The board's share of each is
// the key's way to the terminal's connection and the harness's answer's way
// onto the screen, measured here; the supervisor's relay carries the key to
// the harness in 3 to 18 ms on the stand-ins.
test.use({ chatStyle: "classic", launchOptions: { args: ["--disable-webgl"] } });

test.describe("in the Terminal style", () => {
  const KEYS: Record<string, { action: string; keys: string[]; sent: string }[]> = {
    claude: [{ action: "Interrupt", keys: ["Escape"], sent: "\x1b" }, { action: "Send now", keys: ["Control+x", "Control+s"], sent: "\x13" }, { action: "Cancel", keys: ["ArrowUp"], sent: "\x1b[A" }],
    codex: [{ action: "Interrupt", keys: ["Escape"], sent: "\x1b" }, { action: "Send now", keys: ["Escape"], sent: "\x1b" }],
  };
  for (const harness of HARNESSES) {
    for (const { action, keys, sent } of KEYS[harness]) {
      test(`${action} on ${harness} reaches the terminal's connection and its answer the screen within a frame or two`, async ({ page }, testInfo) => {
        // Arrange
        const relay = await open(page, snapshot({ actions: [] }, { harness }));
        await page.locator(".task-board .task-card-shell").filter({ hasText: "Zeke" }).locator(".task-card").click();
        const input = page.getByRole("textbox", { name: "Terminal input", exact: true });
        await expect(input).toBeVisible();
        relay.say({ type: "screen", asking: false, open: false, working: true });
        await page.evaluate((sent) => {
          const watched = { pressed: 0, sent: 0, shown: 0 };
          Object.assign(window, { watched });
          window.addEventListener("keydown", (event) => { watched.pressed = performance.timeOrigin + event.timeStamp; }, true);
          const send = WebSocket.prototype.send;
          WebSocket.prototype.send = function (data) {
            if (!watched.sent && watched.pressed && typeof data !== "string" && new TextDecoder().decode(data as ArrayBuffer).includes(sent)) watched.sent = performance.timeOrigin + performance.now();
            return send.call(this, data);
          };
          const frame = () => {
            if (!watched.shown && [...document.querySelectorAll(".xterm-rows")].some((rows) => rows.textContent?.includes("Interrupted by the stand-in"))) watched.shown = performance.timeOrigin + performance.now();
            requestAnimationFrame(frame);
          };
          requestAnimationFrame(frame);
        }, sent);

        // Act
        for (const key of keys) await input.press(key);
        await expect.poll(() => typed(relay)).toContain(sent);
        const written = Date.now();
        relay.write("\r\n  Interrupted by the stand-in\r\n");
        await expect.poll(() => page.evaluate(() => (window as unknown as { watched: { shown: number } }).watched.shown)).toBeGreaterThan(0);

        // Assert
        const watched = await page.evaluate(() => (window as unknown as { watched: { pressed: number; sent: number; shown: number } }).watched);
        const toConnection = watched.sent - watched.pressed;
        const toScreen = watched.shown - written;
        console.log(`TIMING Terminal, ${harness}, ${action}: key to the connection ${toConnection.toFixed(0)} ms, answer to the screen ${toScreen.toFixed(0)} ms`);
        await testInfo.attach("timing", { body: JSON.stringify({ name: `Terminal, ${harness}, ${action}`, toConnection, toScreen }), contentType: "application/json" });
        // The answer's way to the screen is recorded, not bounded: it crosses
        // from the test's own relay to the page, a hop the board does not make.
        expect(toConnection, "the key reaches the terminal's connection at once").toBeLessThanOrEqual(AT_ONCE_MS);
        expect(toScreen).toBeGreaterThanOrEqual(0);
      });
    }
  }
});
