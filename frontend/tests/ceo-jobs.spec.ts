import { expect, test, type Locator, type Page } from "./site";

// The CEO's long commands run as jobs outside its session (#3216, #3218). A
// job shows where its work is, in plain words, with its command and how to
// end it in a Details fold (#3383): one on a goblin's task as that goblin's
// one status, CEO verification, one that lands a merge train on the train's
// card, and only one on neither, such as a memory sync, as a small card of
// its own. A goblin's card keeps step with the merge train that carries its
// pull request. The supervisor is played by one held snapshot.
const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const APPROVAL = {
  id: "20261203T212955Z-b9aa7c", subject: "root-pocketpiggies-222", limit_seconds: 7200,
  args: ["pipeline", "respond", "root-pocketpiggies-222", "--run", "01M8YW38NK49NGMG5QRD27VAH1", "--action", "approve", "--accept", "docs-name-deleted-script-files,agents-md-drizzle-kit",
    "--accept-reason", "CEO under AFK: both are older doc drift beyond issue 222"],
  started: minutesAgo(12), runner: { pid: 7 }, state: "running", exit: 0,
};
const MERGE = {
  id: "20261203T214000Z-f3ef89", args: ["pr", "train", "C:/dev/PocketPiggies"], limit_seconds: 21600,
  started: minutesAgo(40), runner: { pid: 8 }, state: "ended", ended: minutesAgo(5), exit: 0, outcome: "train PocketPiggies-20261203-214000 landed 2 pull requests",
};
const FAILED = {
  id: "20261203T200000Z-123456", args: ["memory", "sync"], limit_seconds: 1800,
  started: minutesAgo(90), runner: { pid: 9 }, state: "ended", ended: minutesAgo(80), exit: 3, outcome: "memory sync failed: the catalog is locked",
};
const MAX = {
  id: "root-pocketpiggies-222", title: "Fix the setup docs", goblin_name: "Max", goblin_title: "Speed Auditor", project: "PocketPiggies", phase: "blocked",
  gate_step: "review", reason: "Pipeline decision required at review", runtime: { state: "idle" }, pr: "https://github.com/fpresta0607/PocketPiggies/pull/222", verified: false, generation: "root-pocketpiggies-222-1",
};
const REPO = "https://github.com/fpresta0607/PocketPiggies";
const TRAIN = {
  id: "PocketPiggies-20261203-214000", repository: "fpresta0607/PocketPiggies", base: "main", pr: REPO + "/pull/230", state: "landed", runs: 1, started: minutesAgo(38), finished: minutesAgo(5), note: "",
  cars: [{ number: 226, url: REPO + "/pull/226", title: "Keep the desktop preferences", task: "siqshift-filing-simple", state: "landed", note: "", goblin: "Ike", goblin_title: "Chat Conjurer" },
    { number: 228, url: REPO + "/pull/228", title: "Say what the env file holds", task: "pp-env", state: "landed", note: "", goblin: "Karl", goblin_title: "Clock Watcher" }],
};
const CG = "https://github.com/fpresta0607/code-goblins";
const IKE = {
  id: "cg-chat-slash-commands", title: "Slash commands in Modern Chat", goblin_name: "Ike", goblin_title: "Chat Conjurer", project: "code-goblins", phase: "waiting", waiting_on: "ci",
  pr: CG + "/pull/3380", verified: false, generation: "cg-chat-slash-commands-1",
};
const RIDING = {
  id: "code-goblins-20261203-215000", repository: "fpresta0607/code-goblins", base: "main", pr: CG + "/pull/3390", state: "testing", runs: 1, started: minutesAgo(8), finished: "", note: "",
  cars: [{ number: 3380, url: IKE.pr, title: IKE.title, task: IKE.id, state: "riding", note: "", goblin: "Ike", goblin_title: "Chat Conjurer" }],
};
const SNAPSHOT = {
  healthy: true, instance: "fixture", at: new Date().toISOString(), ceo_runs: true, ceo_harness: "claude", revision: 1, attention: [],
  sessions: [{ id: "ceo-1", harness: "claude", role: "ceo", model: "claude-opus-5-5" }],
  tasks: [MAX, IKE], merge_trains: [RIDING, TRAIN], ceo_jobs: [APPROVAL, MERGE, FAILED],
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
  await page.evaluate(() => document.fonts.ready);
}

const goblinCard = (page: Page) => page.locator(".task-card-shell").filter({ hasText: "Max - Speed Auditor" });
const ridingCard = (page: Page) => page.locator(".task-card-shell").filter({ hasText: "Ike - Chat Conjurer" });
const trainCard = (page: Page) => page.locator(".train-card").filter({ hasText: "PocketPiggies into main" });
const ownCard = (page: Page) => page.locator(".ceo-job-card");

// What a card shows with its fold closed: its text without the fold's.
const outsideTheFold = (card: Locator) => card.evaluate((element) => {
  const copy = element.cloneNode(true) as HTMLElement;
  copy.querySelectorAll("details").forEach((fold) => fold.remove());
  return copy.textContent ?? "";
});
const RAW = ["goblins", "--", APPROVAL.id, MERGE.id, FAILED.id, "01M8YW38NK49NGMG5QRD27VAH1", "C:/dev", ";"];

test("a running approval is the goblin's one status, CEO verification, with its command in a fold", async ({ page }) => {
  await open(page);

  const card = goblinCard(page);
  await expect(card).toHaveCount(1);
  await expect(card.locator(".card-status-text")).toHaveText(/^CEO verifying code review, 1[23] min$/);
  await expect(card.locator(".plain-status")).toHaveClass(/phase-pr-pending/);
  await expect(card.locator(".ceo-job-mark")).toHaveCount(1);
  for (const raw of RAW) expect(await outsideTheFold(card)).not.toContain(raw);
  await card.locator(".ceo-job-details summary").click();
  await expect(card.getByRole("button", { name: "Copy the command" })).toBeVisible();
  await expect(card.getByRole("button", { name: "Copy the stop command" })).toBeVisible();
});

test("a goblin whose pull request rides a merge train says so on its card, as the train's card does", async ({ page }) => {
  await open(page);

  const card = ridingCard(page);
  await expect(card.locator(".card-status-text")).toHaveText("On the merge train, CI testing");
  await expect(card.locator(".plain-status")).toHaveClass(/phase-pr-pending/);
  const train = page.locator(".train-card").filter({ hasText: "code-goblins into main" });
  await expect(train.locator(".train-status")).toHaveText("CI tests #3380");
  await expect(train.locator(".train-car")).toContainText("Ike - Chat Conjurer");
});

test("a finished merge says so on its train's card, whose panel its fold does not open", async ({ page }) => {
  await open(page);

  const card = trainCard(page);
  await expect(card).toHaveCount(1);
  const line = card.locator(".ceo-job-line-text");
  await expect(line).toHaveText("CEO landed the merge train 5 minutes ago");
  await expect(card.locator(".ceo-job-line-mark")).not.toHaveClass(/train-/);
  for (const raw of RAW) expect(await outsideTheFold(card)).not.toContain(raw);
  await card.locator(".ceo-job-details summary").click();
  await expect(card.getByRole("button", { name: "Copy the command" })).toBeVisible();
  await expect(card.locator(".train-head")).toHaveAttribute("aria-pressed", "false");
});

test("only a job on no goblin and no train has a card of its own, which says how it ended, its exit in its fold", async ({ page }) => {
  await open(page);

  const card = ownCard(page);
  await expect(card).toHaveCount(1);
  await expect(card.locator(".train-title strong")).toHaveText("Syncing memory");
  await expect(card.locator(".card-repo")).toHaveText("CEO job");
  const status = card.locator(".train-status");
  await expect(status).toHaveText("Failed 1 hour ago");
  await expect(status).toHaveClass(/train-failed/);
  for (const raw of RAW) expect(await outsideTheFold(card)).not.toContain(raw);
  const fold = card.locator(".ceo-job-details");
  await expect(fold.locator("summary")).toHaveText("Details: Syncing memory");
  await fold.locator("summary").click();
  await expect(card.getByRole("button", { name: "Copy the command" })).toBeVisible();
  await expect(fold).toContainText("How it ended" + FAILED.outcome);
  await expect(card.getByRole("button", { name: "Copy the stop command" })).toHaveCount(0);
});

// Pictures of each card a job shows on at a phone's, a tablet's and a
// desktop's width, with its Details closed and open, for the pull request
// that changes how they look.
for (const width of [375, 768, 1440]) {
  test(`pictures of the cards the CEO's jobs show on at ${width} pixels`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 1200 });
    await open(page);

    for (const [name, card] of [["running-approval", goblinCard(page)], ["on-the-train", ridingCard(page)], ["finished-merge", trainCard(page)], ["failed-job", ownCard(page)]] as const) {
      await expect(card).toHaveCount(1);
      await card.scrollIntoViewIfNeeded();
      await card.screenshot({ path: testInfo.outputPath(`${name}-${width}.png`) });
      const fold = card.locator(".ceo-job-details");
      if (await fold.count() === 0) continue;
      // By keys, so the pointer stays off the board and wakes no tip in the picture.
      await fold.locator("summary").press("Enter");
      await fold.locator("summary").blur();
      await expect(fold).toHaveAttribute("open", "");
      await card.screenshot({ path: testInfo.outputPath(`${name}-open-${width}.png`) });
    }
  });
}
