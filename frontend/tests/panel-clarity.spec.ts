import { expect, openTaskList, type Page, test } from "./site";
import { events } from "./panel-states";

// The task panel says each thing once, in plain words: one true status in its
// header with one sentence under it, the words that sentence leaves out
// behind Details, and Changes and Workspace closed until opened, with no
// diff read before a file is opened. The tasks are the Overlord's
// 2026-10-05 screenshots, with the words their goblins really wrote.
const PATCH = "@@ -1,3 +1,4 @@\n package lifecycle\n+// resume\n \n func Resume() {}\n";
// An activity line that names its CI log, a link (#2360), and a javascript:
// string that stays words.
const CI_LOG = "https://ci.example.com/runs/9f3c2a1e/log";
const ACTIVITY_LOG = "2026-10-05T16:29:40Z working: the CI log is at " + CI_LOG + "; javascript:alert(1) is not a step";

async function open(page: Page, calls: string[] = []) {
  await page.route("**/api/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname !== "/api/events") calls.push(url.pathname + url.search);
    if (url.pathname === "/api/events") return route.fulfill({ contentType: "text/event-stream", body: events() });
    if (url.pathname === "/api/workspace") return route.fulfill({ json: { project: "code-goblins", repository: "code-goblins", branch: "feat/resume-and-closed-ceo", root: "C:\\dev\\code-goblins\\.worktrees\\gb-cg-goblins-quickstart", harness: "claude", notes: [] } });
    if (url.pathname.endsWith("/files")) return route.fulfill({ json: [{ path: "internal/lifecycle/service.go", status: "modified" }, { path: "frontend/src/workflow.ts", status: "modified" }] });
    if (url.pathname.endsWith("/diff")) return route.fulfill({ json: { path: url.searchParams.get("path"), patch: PATCH, code: "", head: "h", revision: "", fingerprint: "f", binary: false, code_omitted: false } });
    if (url.pathname.endsWith("/activity")) return route.fulfill({ json: [ACTIVITY_LOG, "2026-10-05T16:30:06Z failed: go test ./internal/billing failed at 9f3c2a1e"] });
    return route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
  });
  await page.goto("/");
  await page.getByRole("button", { name: "Board", exact: true }).click();
  await expect(page.locator(".board-column").first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
}

const panel = (page: Page) => page.locator(".goblin-panel");

// A card is found by the start of its title, so a test fails on what it
// checks rather than on finding its card. Its panel holds that title in its
// heading, or on the task line under it for a queued task with no goblin
// named yet, which is headed by its id (#1600); the CEO's panel lists queued
// titles too, so the panel must first be another's.
async function select(page: Page, title: string) {
  // On a phone an open panel covers the board, and Back returns to it.
  const back = page.getByRole("button", { name: "Back to Board", exact: true });
  if (await back.count()) await back.click();
  await page.locator(".task-card").filter({ has: page.locator(".card-title").filter({ hasText: title }) }).first().click();
  await expect(page.locator("#panel-title")).not.toHaveText("CEO");
  await expect(panel(page)).toContainText(title);
  return openTaskList(page);
}

// What a person reads in the panel below its title: the hidden terminal and
// every closed Details are left out, as a browser leaves them out.
const shown = (page: Page) => panel(page).evaluate((region: HTMLElement) => {
  const title = region.querySelector<HTMLElement>(".panel-identity h2")!.innerText;
  return region.innerText.replace(title, "");
});

const STATES = [
  { state: "working", title: "An OpenClaw-style quick start in the goblins command", status: "Working",
    sentence: "334's red run was not a broken merge: every red job except the aggregate was cancelled after 15 minutes without ever getting a runner. It is now on main with build and vet passing and pushed once. 289 and 300 are next, waiting on their local Go runs.",
    raw: "on main 04188dad", isFailure: false, isQuiet: true },
  { state: "waiting on you", title: "SIQstack colors and a clean browser tab for the board", status: "Waiting on you",
    sentence: "The three mockups are on the Scrawl page. Reply build or say what to change.", raw: "waiting on overlord: the three mockups", isFailure: false, isQuiet: false },
  { state: "paused", title: "Memory and subscription dials in one header", status: "Paused until you resume it",
    sentence: "", raw: "Both dials sit in one header at usage-header.tsx. The phone width is next. It stays paused until you resume it.", isFailure: false, isQuiet: false },
  { state: "a pause that did not finish", title: "Paused goblins resume by themselves when the reason for the pause clears", status: "Working",
    sentence: "The pause did not finish, so the goblin is not paused. Its work is kept. Try Pause again.", raw: "context deadline exceeded", isFailure: false, isQuiet: true },
  { state: "failed", title: "PrecisionDocs-AI uses far fewer GitHub Actions minutes", status: "Failed",
    sentence: "Go test billing failed: TestMeteredUsage timed out after 10m0s. Log at report.log.", raw: "failed: go test ./internal/billing failed at 9f3c2a1e", isFailure: true, isQuiet: true },
];

for (const [size, viewport, scale] of [["the Overlord's window", { width: 1707, height: 960 }, 1.5], ["a phone", { width: 390, height: 844 }, 2]] as const) {
  test.describe(`at ${size}`, () => {
    test.use({ viewport, deviceScaleFactor: scale });

    // Under Working and a pause that did not finish the Overlord wants no line
    // (2026-10-05): what it would say is the first thing behind Details. A
    // pause someone asked for that did not finish is no failure of the
    // goblin's (2026-10-07), so it offers no log as a failure does. Paused by
    // you already says what resumes it, so it has no line either, and its
    // Details says what the goblin did last in place of what its pause could
    // not do (2026-10-09).
    test("each panel says its state once, as its one status, with one plain sentence or none, and the words it leaves out behind Details", async ({ page }) => {
      // Arrange
      await open(page);
      for (const { state, title, status, sentence, raw, isFailure, isQuiet } of STATES) {
        // Act
        const detailsHeader = await select(page, title);
        const header = panel(page).locator(".panel-header");
        const text = await shown(page);

        // Assert
        await expect(header.locator("h2"), state).toHaveText(title);
        await expect(detailsHeader.locator(".panel-status"), state).toHaveText(status);
        if (isQuiet || !sentence) await expect(detailsHeader.locator(".panel-activity"), state).toHaveCount(0);
        else await expect(detailsHeader.locator(".panel-activity"), state).toHaveText(sentence);
        expect(text.split(status).length - 1, state + ": the status is said once").toBe(1);
        expect(text, state + ": no raw words outside Details").not.toMatch(/;|\b(?=[0-9a-f]*\d)(?=[0-9a-f]*[a-f])[0-9a-f]{7,40}\b|[A-Za-z]:\\|\/tasktmp\/|deadline|^\s*(working|waiting on|blocked|failed):/im);
        await expect(detailsHeader.getByRole("button", { name: "Open the log" }), state).toHaveCount(isFailure ? 1 : 0);
        await detailsHeader.locator(".raw-details > summary").filter({ hasText: "Details" }).click();
        await expect(detailsHeader.locator(".raw-details-text"), state).toContainText(raw);
        if (state === "paused") await expect(detailsHeader.locator(".raw-details-text"), state).toHaveText(raw);
        if (isQuiet) await expect(detailsHeader.locator(".raw-details-text p").first(), state).toHaveText(sentence);
        await detailsHeader.locator(".raw-details > summary").filter({ hasText: "Details" }).click();
        expect((await panel(page).locator(".lifecycle-details").allInnerTexts()).join(" "), state).not.toMatch(/Failed|Needs attention|Paused at/);
      }
    });

    test("the Tasks list says what a held row waits for in its status, adds no wait line, keeps its chip on one line, and shows its titles without the harness", async ({ page }) => {
      // Arrange
      await open(page);
      const tasks = page.getByRole("region", { name: "Tasks", exact: true });
      const card = (title: string) => tasks.locator(".task-card-shell").filter({ has: page.locator(".card-title").getByText(title, { exact: true }) });
      const blocked = "A very quick tour for new users: how Code Goblins works and how to use the board, on first open";

      // Act
      const next = card("Updates arrive as their own special Overlord command in the Command Center, with one Update button (checksum-verified, safe swap and rollback, goblins untouched, the desktop window too)").locator(".next-chip");

      // Assert: the Overlord, 2026-10-05: "waits for a task doesnt make sens
      // dont ened any addiioantional text", so a waiting card adds no line
      // about its wait. On 2026-10-09 he asked that a row waiting say what
      // for, never Queued alone: its status says it in a few words, in place
      // of Queued.
      // The list runs in start order (2026-10-07, "next up should be at the
      // top of the column"): the one task that can start, then those held,
      // then under Waiting the goblin paused by the Overlord (#3119).
      await expect(tasks.locator(".card-title")).toHaveText([
        "Updates arrive as their own special Overlord command in the Command Center, with one Update button (checksum-verified, safe swap and rollback, goblins untouched, the desktop window too)",
        blocked,
        "The already-pushed skip design for tests-kept and the other open hardening items",
        "Memory and subscription dials in one header",
      ]);
      await expect(tasks.getByRole("region", { name: "Waiting", exact: true }).locator(".card-title")).toHaveText(["Memory and subscription dials in one header"]);
      await expect(card(blocked).locator(".card-status-text")).toHaveText("Waits for 12 GB free");
      await expect(card("The already-pushed skip design for tests-kept and the other open hardening items").locator(".card-status-text")).toHaveText("No task is named \"priority\"");
      await expect(tasks.locator(".card-secondary")).toHaveCount(0);
      await expect(tasks).not.toContainText("cg-hardening retired");
      await expect(tasks).not.toContainText("default first-open layout");
      await expect(next).toHaveText("Next at 5 GB");
      expect(await next.evaluate((chip) => chip.scrollWidth <= chip.clientWidth && chip.getClientRects().length === 1 && chip.getBoundingClientRect().height < 2 * parseFloat(getComputedStyle(chip).lineHeight))).toBe(true);
      await expect(page.locator(".task-board")).not.toContainText("; Claude Code");

      // Act: open the waiting task.
      const detailsHeader = await select(page, blocked);

      // Assert: its status says what it waits for, with no line and nothing
      // folded under it (2026-10-10, "the [More] dropdown is not really
      // necessary"): the CEO's note on the wait is not on the board.
      await expect(detailsHeader.locator(".panel-status")).toHaveText("Waits for 12 GB free");
      await expect(detailsHeader.locator(".panel-activity")).toHaveCount(0);
      await expect(detailsHeader.locator("details")).toHaveCount(0);
      await expect(panel(page)).not.toContainText("default first-open layout");
    });
  });
}

test("opening a task panel reads no diff; Changes reads its files when opened, and a file's diff, and the code that draws one, when that file is opened", async ({ page }) => {
  // Arrange
  const calls: string[] = [];
  const requested: string[] = [];
  page.on("request", (request) => requested.push(new URL(request.url()).pathname));
  await open(page, calls);
  const reads = (kind: string) => calls.filter((call) => call.includes("/" + kind + "?"));
  const diffCode = () => requested.filter((path) => /^\/assets\/DiffView-[^/]*\.js$/.test(path));

  // Act
  await select(page, "An OpenClaw-style quick start in the goblins command");
  await expect(panel(page).getByRole("group", { name: /^Controls for / })).toBeVisible();
  await page.waitForTimeout(500);

  // Assert: nothing about the change set is read while Changes is closed.
  expect(reads("files")).toEqual([]);
  expect(reads("diff")).toEqual([]);
  const changes = panel(page).locator("details.changes-section");
  await expect(changes).not.toHaveAttribute("open");

  // Act: open Changes.
  await changes.locator("> summary").click();

  // Assert: its summary comes first, with the pull request's files on
  // GitHub, and no file is open or read.
  await expect(changes.locator(".section-toolbar p")).toHaveText("Full task changes · 2 files");
  await expect(changes.getByRole("link", { name: "Files on GitHub" })).toHaveAttribute("href", "https://github.com/fpresta0607/code-goblins/pull/334/files");
  await expect(changes.locator("details.file-review[open]")).toHaveCount(0);
  expect(reads("files")).toHaveLength(1);
  expect(reads("diff")).toEqual([]);
  expect(diffCode()).toEqual([]);

  // Act: open one file.
  await changes.locator("details.file-review > summary").filter({ hasText: "frontend/src/workflow.ts" }).click();

  // Assert: only that file's diff is read, and the diff view arrives for it.
  await expect(changes.locator(".diff-view")).toHaveCount(1);
  expect(reads("diff")).toEqual(["/api/tasks/cg-goblins-quickstart/diff?revision=&path=frontend%2Fsrc%2Fworkflow.ts"]);
  expect(diffCode()).toHaveLength(1);
});

test("Workspace and Harness are closed sections like those below them, with a line to the Connectors page between, and Workspace opens on what it showed", async ({ page }) => {
  // Arrange
  await open(page);
  await select(page, "An OpenClaw-style quick start in the goblins command");
  const sections = panel(page).locator(".panel-content > details.disclosure > summary");

  // Assert
  await expect(sections).toHaveText(["Workspace", "Harness", "Changes", "Activity", "History"]);
  await expect(panel(page).locator(".panel-content > details.disclosure[open]")).toHaveCount(0);
  await expect(panel(page).locator(".panel-content > details.harness + button")).toHaveText("Connectors");

  // Act
  await sections.filter({ hasText: "Workspace" }).click();

  // Assert
  const workspace = panel(page).locator("details.workspace-details");
  await expect(workspace.locator("dt")).toHaveText(["Repository", "Branch", "Working folder"]);
  await expect(workspace.locator("dd")).toHaveText(["code-goblins", "feat/resume-and-closed-ceo", "C:\\dev\\code-goblins\\.worktrees\\gb-cg-goblins-quickstart"]);
});

test("a failure's Open the log opens Activity and reads the log", async ({ page }) => {
  // Arrange
  const calls: string[] = [];
  await open(page, calls);
  await select(page, "PrecisionDocs-AI uses far fewer GitHub Actions minutes");

  // Act
  await panel(page).getByRole("button", { name: "Open the log" }).click();

  // Assert
  await expect(panel(page).locator("#task-activity")).toHaveAttribute("open");
  await expect(panel(page).locator(".activity-list")).toContainText("go test ./internal/billing failed");
  const logged = panel(page).locator(".activity-list li").filter({ hasText: "the CI log is at" });
  await expect(logged).toHaveText(ACTIVITY_LOG);
  await expect(logged.getByRole("link")).toHaveText(CI_LOG);
  await expect(logged.getByRole("link")).toHaveAttribute("href", CI_LOG);
  await expect(logged.getByRole("link")).toHaveAttribute("target", "_blank");
  await expect(panel(page).locator('.activity-list a[href^="javascript:"]')).toHaveCount(0);
  expect(calls).toContain("/api/tasks/pd-ci-minutes/activity");
});
