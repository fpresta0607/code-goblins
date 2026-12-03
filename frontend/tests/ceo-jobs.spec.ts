import { expect, test, type Page } from "./site";

// The CEO's long commands run as jobs outside its session (#3216, #3218): a
// running one shows in In progress with its age and how to end it, an ended
// one in Completed with how it ended. The supervisor is played by one held
// snapshot.
const RUNNING = {
  id: "20261202T232000Z-abcdef", args: ["pr", "train", "code-goblins"], limit_seconds: 21600,
  started: new Date(Date.now() - 12 * 60_000).toISOString(), runner: { pid: 7 }, state: "running", exit: 0,
};
const ENDED = {
  id: "20261202T220000Z-123456", args: ["memory", "sync"], limit_seconds: 1800,
  started: new Date(Date.now() - 90 * 60_000).toISOString(), runner: { pid: 8 }, state: "ended",
  ended: new Date(Date.now() - 80 * 60_000).toISOString(), exit: 3, outcome: "memory sync failed: the catalog is locked",
};
const SNAPSHOT = {
  healthy: true, instance: "fixture", ceo_runs: true, ceo_harness: "claude", revision: 1, attention: [],
  sessions: [{ id: "ceo-1", harness: "claude", role: "ceo", model: "claude-opus-5-5" }],
  tasks: [], ceo_jobs: [RUNNING, ENDED],
};

async function open(page: Page) {
  await page.addInitScript((data) => {
    class HeldStream extends EventTarget {
      onerror: unknown = null;
      constructor() { super(); setTimeout(() => this.dispatchEvent(new MessageEvent("snapshot", { data }))); }
      close() {}
    }
    Object.defineProperty(window, "EventSource", { value: HeldStream });
  }, JSON.stringify(SNAPSHOT));
  await page.route("**/api/**", (route) => route.fulfill({ status: 404, json: { error: "No fixture for this resource" } }));
  await page.goto("/");
  await expect(page.locator(".board-column").first()).toBeVisible();
}

const column = (page: Page, name: string) => page.locator(".board-column").filter({ has: page.getByRole("heading", { name: new RegExp("^" + name) }) });

test("a running CEO job shows in In progress with its age and how to end it", async ({ page }) => {
  await open(page);

  const running = column(page, "In progress").locator(".ceo-job-card");
  await expect(running).toHaveCount(1);
  await expect(running).toContainText("goblins pr train code-goblins");
  await expect(running.locator(".train-status")).toHaveText(/^Running for 1[23]m \d+s$/);
  await expect(running.locator(".train-status")).toHaveClass(/train-pending/);
  await expect(running.locator("code")).toHaveText("goblins job stop " + RUNNING.id);
  await expect(column(page, "In progress").locator(".column-empty")).toHaveCount(0);
});

test("an ended CEO job shows in Completed with how it ended and no way to end it", async ({ page }) => {
  await open(page);

  const ended = column(page, "Completed").locator(".ceo-job-card");
  await expect(ended).toHaveCount(1);
  await expect(ended).toContainText("goblins memory sync");
  const status = ended.locator(".train-status");
  await expect(status).toHaveText("Ended with exit 3, 1 hour ago");
  await expect(status).toHaveClass(/train-failed/);
  await expect(status).toHaveAttribute("data-tip", ENDED.outcome);
  await expect(ended.locator("code")).toHaveCount(0);
});
