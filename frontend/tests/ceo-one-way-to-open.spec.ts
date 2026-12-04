import { CEO_DOOR, expect, holdStream, openBoardPastFirstRun, openItem, test, type Page } from "./site";

// The Overlord, 2026-12-02, back on his board after a restart: "in the header
// banner, you have a reopen the CEO ... there's like three places to open the
// CEO once you've gotten back into CodeGoblins". After a restart the board
// shows one way to open the CEO, which opens it once, and none to open it
// again while it runs or while a start already brings it back (#3207).

// Every control that opens or reopens the CEO.
const OPENS_CEO = new RegExp(`${CEO_DOOR.source}|^Open CEO$|^Reopen the CEO$`);
const signedIn = new Date(Date.now() - 60_000).toISOString();
const base = {
  healthy: true, instance: "restart", revision: 1, attention: [], afk: { state: "off" }, ceo_configured: true, ceo_harness: "claude",
  tasks: [], questions: [], reviews: [], runs: [], credentials: [], actions: [],
};
const closed = { ...base, ceo_runs: false, ceo_closed: true, ceo_opening: false, ceo_terminal: "" };
const comingBack = { ...closed, ceo_opening: true, comeback: { signed_in: signedIn, ceo: { id: "ceo", state: "waiting", reason: "" }, goblins: [] } };
const running = { ...base, ceo_runs: true, ceo_closed: false, ceo_opening: false, ceo_terminal: "ceo", comeback: { signed_in: signedIn, ceo: { id: "ceo", state: "back", reason: "" }, goblins: [] } };

// Opens the Board on snapshot with its panel closed, as he may have left it,
// and returns the paths of the board's posts and a way to send the next
// snapshot.
async function open(page: Page, snapshot: object) {
  await page.addInitScript((first) => {
    class HeldStream extends EventTarget {
      onerror: unknown = null;
      constructor() {
        super();
        setTimeout(() => this.dispatchEvent(new MessageEvent("snapshot", { data: first })));
        window.addEventListener("next-snapshot", (event) => {
          if (event instanceof CustomEvent) this.dispatchEvent(new MessageEvent("snapshot", { data: JSON.stringify(event.detail) }));
        });
      }
      close() {}
    }
    Object.defineProperty(window, "EventSource", { value: HeldStream });
  }, JSON.stringify(snapshot));
  const posted: string[] = [];
  await page.route("**/api/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (route.request().method() === "POST") posted.push(path);
    if (path === "/api/ceo/reopen") return route.fulfill({ json: { reopened: true } });
    return route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
  });
  await page.goto("/");
  await page.getByRole("button", { name: "Board", exact: true }).click();
  await expect(page.getByRole("group", { name: "CEO" })).toBeVisible();
  const closePanel = page.getByRole("button", { name: "Close panel", exact: true });
  if (await closePanel.isVisible()) await closePanel.click();
  await expect(page.locator(".context-pane")).toBeHidden();
  const next = (later: object) => page.evaluate((detail) => window.dispatchEvent(new CustomEvent("next-snapshot", { detail })), later);
  return { posted, next };
}

const opensCeo = (page: Page) => page.getByRole("button", { name: OPENS_CEO });
// The top bar's button opens a selection's details, never the CEO's panel.
const openDetails = (page: Page) => page.getByRole("button", { name: "Open details" });

test("while a start brings the CEO back after a restart, the board says it is starting and offers no way to open it again", async ({ page }, testInfo) => {
  // Act
  await open(page, comingBack);

  // Assert
  const bar = page.getByRole("group", { name: "CEO" });
  await expect(bar.locator("p")).toHaveText("The CEO is starting.");
  await expect(opensCeo(page)).toHaveCount(0);
  await expect(openDetails(page)).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath("ceo-coming-back.png") });
});

test("while a start brings the CEO back, Home reads Starting and the CEO's slot says it is starting", async ({ page }) => {
  // Arrange
  await open(page, comingBack);

  // Act
  await page.getByRole("button", { name: "Home", exact: true }).click();

  // Assert
  await expect(page.locator(".topbar").getByRole("button", { name: "CEO, Starting. The goblins", exact: true })).toBeVisible();
  await expect(page.locator(".terminal-empty p")).toHaveText("The CEO is starting.");
});

test("a closed CEO nothing brings back has one way to open it, which opens it once", async ({ page }, testInfo) => {
  // Arrange
  const { posted, next } = await open(page, closed);
  await expect(opensCeo(page)).toHaveCount(1);
  await expect(openDetails(page)).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath("ceo-closed.png") });

  // Act
  await page.getByRole("button", { name: "Reopen the CEO" }).click();
  await next({ ...closed, revision: 2, ceo_opening: true });

  // Assert
  await expect(page.getByRole("group", { name: "CEO" }).locator("p")).toHaveText("The CEO is starting.");
  await expect(page.getByRole("button", { name: "Reopen the CEO" })).toHaveCount(0);
  expect(posted).toEqual(["/api/ceo/reopen"]);
});

test("a Reopen he pressed keeps saying it is under way while its start runs, and shows its refusal", async ({ page }) => {
  // Arrange
  const { next } = await open(page, closed);
  let answer: (status: number, body: object) => void = () => { throw new Error("the reopen has not been asked"); };
  await page.route("**/api/ceo/reopen", (route) => new Promise<void>((resolve) => {
    answer = (status, body) => { void route.fulfill({ status, json: body }).then(resolve); };
  }));
  await page.getByRole("button", { name: "Reopen the CEO" }).click();

  // Act: his own start holds the CEO's launch lock, so the next snapshot
  // says a start is under way.
  await next({ ...closed, revision: 2, ceo_opening: true });

  // Assert
  await expect(page.getByRole("button", { name: "Reopening the CEO…" })).toBeDisabled();

  // Act
  answer(409, { error: "the CEO could not be reopened: claude is not on PATH" });

  // Assert
  await expect(page.locator(".ceo-pin .notice")).toHaveText("The CEO could not be reopened: claude is not on PATH.");
  await expect(opensCeo(page)).toHaveCount(0);
});

test("a CEO that runs after a restart has one way to open it on the Board, its bar's button, and none to reopen it", async ({ page }, testInfo) => {
  // Arrange
  await open(page, running);
  await expect(opensCeo(page)).toHaveCount(1);
  await expect(openDetails(page)).toHaveCount(0);
  await page.screenshot({ path: testInfo.outputPath("ceo-running.png") });

  // Act
  await opensCeo(page).click();

  // Assert
  await expect(page.locator("#panel-title")).toHaveText("CEO");
});

// A CEO the comeback brings back, and one whose terminal is up before it
// registers, when the supervisor has not yet taken the item back.
const starting = { ...base, ceo_runs: true, ceo_starting: true, ceo_closed: false, ceo_opening: false, ceo_terminal: "ceo" };
for (const [when, snapshot] of [["while a start already brings it back", comingBack], ["while the CEO is starting", starting]] as const) {
  test(`the item that says the supervisor stopped bringing the CEO back offers no Reopen ${when}`, async ({ page }) => {
    // Arrange
    const title = "The CEO did not come back after its terminal ended with exit code 1: claude is not on PATH. Reopen the CEO once you have looked?";
    const item = {
      id: "ceo-stopped-0123456789abcdef", identity: "f".repeat(64), title, shell: "powershell", admin: false,
      command: "# This item reopens the CEO with the board's Reopen the CEO, never as a command.\n", cwd: "C:\\CodeGoblins",
      state: "ready", created_at: new Date().toISOString(), expires_at: new Date(Date.now() + 86400000).toISOString(), ceo_stopped: true,
    };
    await open(page, { ...snapshot, runs: [item] });

    // Act
    await openItem(page, title);

    // Assert
    const card = page.getByRole("dialog").locator("article").filter({ hasText: title });
    await expect(card.getByRole("heading", { name: title })).toBeVisible();
    await expect(card.getByRole("button", { name: /Reopen/ })).toHaveCount(0);
    await expect(card.getByText("The CEO is starting.", { exact: true })).toBeVisible();
  });
}

test("a home's first CEO that a start already brings up is said to be starting, with no Start the CEO", async ({ page }) => {
  // Arrange
  await holdStream(page, { ...base, ceo_configured: false, ceo_runs: false, ceo_closed: false, ceo_opening: true, ceo_terminal: "" });
  await page.route("**/api/**", (route) => route.fulfill({ status: 404, json: { error: "No fixture for this resource" } }));

  // Act
  await openBoardPastFirstRun(page);

  // Assert
  await expect(page.getByRole("group", { name: "CEO" }).locator("p")).toHaveText("The CEO is starting.");
  await expect(page.getByRole("button", { name: /^Start the CEO$|^Reopen the CEO$/ })).toHaveCount(0);
});
