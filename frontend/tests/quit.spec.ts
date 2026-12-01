import { CEO_DOOR, expect, servePages, test, type Page } from "./site";

// The Overlord, 2026-12-01: "need an immediate easier way to quit goblins".
// The line under the CEO's header row offers Quit on the board on the PC
// itself, never on his private board, as Restart PC is offered, and only on
// a board that owns a fleet. The supervisor is played here: snapshots on a
// stream the test moves on, and what the board sends is collected.
const PRIVATE_BOARD = "https://my-desktop.example.ts.net:4311";
const BOARD = { healthy: true, instance: "fixture", revision: 1, attention: [], tasks: [], afk: { state: "off" }, ceo_runs: true, ceo_harness: "claude", sessions: [{ id: "ceo-1", harness: "claude", role: "ceo" }] };
const REPORT = "Paused for the quit: first-goblin. Ended 41 processes: 22 goblins.exe, 12 claude.exe and 7 node.exe. Free memory went from 3.1 GB to 19.7 GB, so 16.6 GB came back. When you open Code Goblins again, each goblin paused for the quit resumes where it stopped.";

interface Sent { body: unknown; token: string }

// open shows the CEO's panel of a board with snapshot, on this PC or, with
// origin, as a phone sees the private board, and collects each press of Quit
// the board sends, which refusal refuses as the supervisor would.
async function open(page: Page, snapshot: object, { origin = "", refusal = "" } = {}) {
  const sent: Sent[] = [];
  await page.addInitScript((data) => {
    class LiveStream extends EventTarget {
      onerror: (() => void) | null = null;
      constructor() {
        super();
        Object.assign(window, { pushSnapshot: (next: string) => this.dispatchEvent(new MessageEvent("snapshot", { data: next })) });
        setTimeout(() => this.dispatchEvent(new MessageEvent("snapshot", { data })));
      }
      close() {}
    }
    Object.defineProperty(window, "EventSource", { value: LiveStream });
  }, JSON.stringify({ ...BOARD, ...snapshot }));
  await page.route("**/api/**", (route) => route.fulfill({ status: 404, json: { error: "No fixture for this resource" } }));
  await page.route("**/api/quit", (route) => {
    sent.push({ body: route.request().postDataJSON(), token: route.request().headers()["x-ceo-token"] });
    return refusal ? route.fulfill({ status: 403, json: { error: refusal } }) : route.fulfill({ status: 202, json: { state: "quitting" } });
  });
  if (origin) {
    await servePages(page.context(), origin);
    await page.goto(origin + "/");
  } else await page.goto("/");
  await page.locator(".ceo-pin").getByRole("button", { name: CEO_DOOR }).last().click();
  await expect(page.locator(".panel-header #panel-title")).toHaveText("CEO");
  const push = (next: object) => page.evaluate((data) => (window as unknown as { pushSnapshot: (data: string) => void }).pushSnapshot(data), JSON.stringify({ ...BOARD, revision: 2, ...next }));
  return { sent, push, line: page.locator(".ceo-header-line") };
}

for (const [width, height] of [[1280, 800], [390, 844]]) {
  test.describe(`at ${width} px`, () => {
    test.use({ viewport: { width, height } });

    test("Quit asks once, his yes asks the supervisor once, and the line says what the quit did", async ({ page }, testInfo) => {
      // Arrange
      const { sent, push, line } = await open(page, { quittable: true });
      const quit = line.getByRole("button", { name: "Quit Code Goblins" });
      await expect(quit).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);

      // Act: he presses it, reads the question, and says yes.
      await quit.click();
      const dialog = page.getByRole("dialog", { name: "Quit Code Goblins?" });
      await expect(dialog).toBeVisible();
      await dialog.screenshot({ path: testInfo.outputPath(`quit-question-${width}.png`) });
      await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
      await expect(dialog).toContainText("A quit ends every process Code Goblins started, and nothing else.");
      await expect(dialog.getByRole("listitem")).toHaveText([
        "The CEO is told first.",
        "Every working goblin writes its handoff and pauses until Code Goblins opens again.",
        "Every process Code Goblins started ends: the goblins' terminals and the CEO's, the gate daemon and its agents, test and build runs, and WSL work only goblins started.",
        "It says what ended and how much memory came back. When you open Code Goblins again, the CEO and the goblins come back by themselves.",
      ]);
      await dialog.getByRole("button", { name: "Quit", exact: true }).click();

      // Assert: one request, the line says it quits while the supervisor
      // does, and then what the quit did.
      await expect(dialog).toBeHidden();
      await expect.poll(() => sent).toEqual([{ body: {}, token: "fixture" }]);
      await push({ quittable: true, quit: { state: "quitting", at: "2026-12-01T17:30:00Z", freed_bytes: 0 } });
      await expect(line.getByRole("button", { name: "Quitting…" })).toBeDisabled();
      await push({ quittable: true, quit: { state: "ended", at: "2026-12-01T17:31:00Z", freed_bytes: 17825792000, report: REPORT } });
      await expect(line.getByRole("status")).toHaveText(REPORT);
      await page.locator(".goblin-panel").screenshot({ path: testInfo.outputPath(`quit-report-${width}.png`) });
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
    });
  });
}

// A board that owns no fleet, as an example board or one off Windows, and
// his private board, which is not on the PC, offer no Quit.
for (const [name, snapshot, origin] of [["a board with no fleet", {}, ""], ["his private board", { quittable: true }, PRIVATE_BOARD]] as const) {
  test(`${name} never offers Quit`, async ({ page }) => {
    // Arrange and act
    const { line } = await open(page, snapshot, { origin });

    // Assert
    await expect(page.locator(".panel-header #panel-title")).toHaveText("CEO");
    await expect(line.getByRole("button", { name: "Quit Code Goblins" })).toHaveCount(0);
  });
}

test("Cancel sends nothing, and a press the supervisor refuses says so under the button and quits nothing", async ({ page }) => {
  // Arrange
  const { sent, line } = await open(page, { quittable: true }, { refusal: "Press Quit in the Code Goblins window on this PC." });
  const dialog = page.getByRole("dialog", { name: "Quit Code Goblins?" });

  // Act: he cancels once, then says yes.
  await line.getByRole("button", { name: "Quit Code Goblins" }).click();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await line.getByRole("button", { name: "Quit Code Goblins" }).click();
  await dialog.getByRole("button", { name: "Quit", exact: true }).click();

  // Assert
  await expect(dialog).toBeHidden();
  await expect(line.locator(".notice")).toHaveText("Press Quit in the Code Goblins window on this PC.");
  await expect(line.getByRole("button", { name: "Quit Code Goblins" })).toBeEnabled();
  expect(sent).toHaveLength(1);
});
