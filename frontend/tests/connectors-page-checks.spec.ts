import { bigFleet, fleet, item, level, minutesBefore, NOW, play, supervisorWith, type Json, type ProjectJson, type Supervisor } from "./connectors-supervisor";
import { expect, test, type Locator, type Page } from "./site";

// What the Connectors page asks the supervisor and when, and what it does with
// what he presses (#2902, #3021): it reads the saved snapshot once on open and
// sends no post; searching asks nothing; a refresh shows Rechecking and then
// the new time; a level past its life is Stale; a level being checked is read
// every 2 s up to a limit; Connect, Disconnect and a repair post what he
// chose; a project's browser logins are signed out of or forgotten only once
// asked; and the first view of a fleet the size of today's draws in under a
// second. The page stands alone here in the board's canvas, and the
// supervisor is played. Where the board is wide the places connectors live
// stand at the page's left; on a phone the list is the home and each place
// opens from it.
type Goblins = [string, string, string][];

async function open(page: Page, supervisor: Supervisor, width = 1440, goblins?: Goblins): Promise<Locator> {
  await page.setViewportSize({ width, height: 1400 });
  await page.clock.install({ time: Date.parse(NOW) });
  await play(page, supervisor);
  await page.goto("/tests/fixtures/connectors-page.html" + (goblins ? "?goblins=" + encodeURIComponent(JSON.stringify(goblins)) : ""));
  const main = page.getByRole("main", { name: "Connectors" });
  await expect(main.getByRole("heading", { name: "Connectors", exact: true })).toBeVisible();
  await expect(main.locator(".connector-section").first()).toBeVisible();
  return main;
}

const tree = (main: Locator) => main.getByRole("navigation", { name: "Where connectors live" });
const section = (main: Locator, title: string) => main.getByRole("region", { name: title, exact: true });
const names = (scope: Locator) => scope.locator(".connector-open");
const quiet = (scope: Locator) => scope.locator(".connector-quiet");
const back = (main: Locator) => main.locator(".connector-back");
const view = (main: Locator, name: string) => main.getByRole("region", { name: name + " view", exact: true });
const status = (main: Locator) => main.locator(".connectors-status");
const stale = (main: Locator) => main.locator(".connector-quiet", { hasText: "Stale" });
const isWideAt = (width: number) => width >= 900;

// A place of the home's lists, opened from the tree where the page is wide and
// by its list's Show all on a phone.
async function openPlace(main: Locator, width: number, title: string) {
  if (isWideAt(width)) await tree(main).getByRole("button", { name: new RegExp("^" + title) }).click();
  else await section(main, title).getByRole("button", { name: /^Show all/ }).click();
}

// A project, from the tree where the page is wide and from the home's list of
// projects on a phone.
async function openProject(main: Locator, width: number, name: string) {
  if (isWideAt(width)) await tree(main).getByRole("button", { name: new RegExp("^" + name + ", ") }).click();
  else await section(main, "Projects").getByRole("button", { name, exact: true }).click();
  await expect(main.getByRole("heading", { name, level: 3 })).toBeVisible();
}

// Back up, a place at a time, to the home.
async function goHome(main: Locator) {
  while (await back(main).count() > 0) await back(main).click();
}

// A goblin, through its project.
async function openGoblin(main: Locator, width: number, project: string, name: string) {
  await openProject(main, width, project);
  await section(main, "Goblins").getByRole("button", { name, exact: true }).click();
  await expect(main.getByRole("heading", { name, level: 3 })).toBeVisible();
}

// A connector's detail view, opened from the list a place shows it in.
async function openDetail(main: Locator, list: string, name: string, at = 0) {
  await names(section(main, list)).filter({ hasText: new RegExp("^" + name + "$") }).nth(at).click();
  await expect(main.getByRole("article", { name })).toBeVisible();
}

const ZEKE = "Zeke - Touch Wrangler", IVY = "Ivy - Window Painter";
const WIDTHS = [1440, 390];

for (const width of WIDTHS) {
  test(`opening the page reads the saved snapshot once and posts nothing, and searching, moving between places and opening a detail ask nothing more, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    expect(supervisor.requests).toEqual(["GET /api/connectors"]);

    // Act: search, then move through the places and a detail, and let a long time pass.
    await main.getByRole("searchbox", { name: "Search connectors" }).fill("supabase");
    await expect(section(main, "Projects")).toBeVisible();
    await main.getByRole("searchbox", { name: "Search connectors" }).fill("");
    await openPlace(main, width, "This PC");
    await back(main).click();
    await openGoblin(main, width, "acme", ZEKE);
    await openDetail(main, "Its session", "Acme Search");
    await page.clock.runFor(10 * 60_000);

    // Assert: one read, no post, no check started by any of it.
    expect(supervisor.requests).toEqual(["GET /api/connectors"]);
    expect(supervisor.posts).toEqual([]);
  });

  test(`a refresh posts the level and shows Rechecking until its check ends, then the new time, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.view.machine.checked_at = minutesBefore(30);
    for (const each of supervisor.view.machine.items) each.checked_at = minutesBefore(30);
    const main = await open(page, supervisor, width);
    await openPlace(main, width, "This PC");
    const cli = section(main, "Command-line tools");
    await expect(main.locator(".connector-checked")).toContainText("Checked 30 minutes ago");
    await expect(quiet(cli).first()).toHaveText("Verified · Command-line tool");

    // Act
    await main.getByRole("button", { name: "Refresh this PC" }).click();

    // Assert: the machine's rows say so while it is checked, and none can be refreshed again.
    expect(supervisor.posts).toEqual([{ path: "/api/connectors/refresh", token: "connectors-proof", body: { level: "machine", scope: "" } }]);
    await expect(quiet(cli)).toHaveText(["Rechecking · Command-line tool", "Rechecking · Command-line tool", "Rechecking · Command-line tool"]);
    await expect(main.locator(".connector-checked")).toContainText("Rechecking in the background");
    await expect(main.getByRole("button", { name: "Refresh this PC" })).toBeDisabled();
    await expect(status(main)).toHaveText("Rechecking in the background...");

    // Act: the check ends.
    supervisor.settle("machine", "", minutesBefore(0));
    await expect.poll(async () => { await page.clock.runFor(2000); return quiet(cli).first().textContent(); }).toBe("Verified · Command-line tool");

    // Assert
    await expect(main.locator(".connector-checked")).toContainText("Checked just now");
    await expect(main.getByRole("button", { name: "Refresh this PC" })).toBeEnabled();
    await expect(status(main)).toHaveText("Checked 1 hour ago");
    expect(supervisor.posts).toHaveLength(1);
  });

  test(`a row's menu refreshes its own project, and a goblin's row has no refresh of its own, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    await openProject(main, width, "globex");

    // Act
    await main.getByRole("button", { name: "More for Supabase" }).click();
    await page.getByRole("menuitem", { name: "Refresh" }).click();

    // Assert
    expect(supervisor.posts).toEqual([{ path: "/api/connectors/refresh", token: "connectors-proof", body: { level: "project", scope: "globex" } }]);
    await expect(quiet(section(main, "Connectors"))).toHaveText("Rechecking · Service");
    await expect(main.getByRole("button", { name: "More for Supabase" })).toHaveCount(1);
    await main.getByRole("button", { name: "More for Supabase" }).click();
    await expect(page.getByRole("menuitem")).toHaveText(["Remove"]);
    await page.keyboard.press("Escape");

    // Act: a goblin.
    await goHome(main);
    await openGoblin(main, width, "acme", ZEKE);

    // Assert: what its record names can be removed from it, but no row refreshes the goblin.
    await main.getByRole("button", { name: "More for Acme Docs" }).click();
    await expect(page.getByRole("menuitem")).toHaveText(["Remove"]);
    await page.keyboard.press("Escape");
    await expect(main.getByRole("button", { name: "More for GitHub" })).toHaveCount(0);
    await expect(main.locator(".connector-row").getByRole("button", { name: /^Refresh / })).toHaveCount(0);
  });

  // A check is trusted for its level's life: a project's for an hour, this PC's
  // and the account's for six, and a goblin is read from its record, so never.
  test(`a level past its life is marked Stale, and one inside it or never trusted for a life is not, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const age = (level: { items: { checked_at?: unknown }[]; checked_at: string }, minutes: number) => { level.checked_at = minutesBefore(minutes); for (const each of level.items) each.checked_at = minutesBefore(minutes); };
    age(supervisor.view.machine, 361);
    age(supervisor.view.projects[0], 59);
    age(supervisor.view.projects[1], 61);
    age(supervisor.view.goblins[0], 100_000);

    // Act
    const main = await open(page, supervisor, width);
    await openPlace(main, width, "This PC");

    // Assert: this PC, six hours and a minute old.
    await expect(stale(main)).toHaveCount(6);
    await expect(stale(main).first()).toHaveText("Verified · Stale · Command-line tool");

    // Act
    await back(main).click();
    await openPlace(main, width, "Your Claude and Codex");

    // Assert: your own Claude, checked with it.
    await expect(stale(main)).toHaveCount(1);
    await expect(stale(main)).toHaveText("Not given · Stale · Claude account");

    // Act
    await back(main).click();
    await openPlace(main, width, "Projects");

    // Assert: a project of 61 minutes is Stale, one of 59 is not.
    await expect(quiet(main.locator(".connector-row").filter({ hasText: "globex" }))).toHaveText("1 to look at · Stale · 1 connector · 1 goblin");
    await expect(stale(main.locator(".connector-row").filter({ hasText: "acme" }))).toHaveCount(0);

    // Act
    await main.locator(".connector-row").filter({ hasText: "globex" }).getByRole("button", { name: "globex", exact: true }).click();

    // Assert: its connectors are as old as it, and its detail view says so.
    await expect(quiet(section(main, "Connectors"))).toHaveText("Missing · Stale · Service");
    await openDetail(main, "Connectors", "Supabase");
    await expect(main.getByRole("region", { name: "Details" }).getByText("1 hour ago · Stale", { exact: true })).toBeVisible();

    // Act
    await goHome(main);
    await openGoblin(main, width, "acme", ZEKE);

    // Assert: a goblin read long ago is never Stale.
    await expect(main.locator(".connector-row")).toHaveCount(3);
    await expect(stale(main)).toHaveCount(0);
  });

  test(`a goblin whose server failed to load shows it in Needs a look, on its node and in its own view, and a goblin that records nothing says so, at ${width}px`, async ({ page }) => {
    // Arrange
    const main = await open(page, fleet(), width);

    // Assert: Needs a look names the server and its goblin.
    await expect(section(main, "Needs a look").getByRole("button", { name: "Acme Docs, " + ZEKE + " in acme", exact: true })).toBeVisible();
    if (isWideAt(width)) {
      await expect(tree(main).locator(".connector-node.is-goblin")).toHaveText([ZEKE, IVY]);
      await expect(tree(main).locator(".connector-node.is-goblin .connector-dot")).toHaveCount(1);
      await expect(tree(main).getByRole("button", { name: ZEKE + ", needs a look" })).toBeVisible();
    }

    // Act
    await openGoblin(main, width, "acme", ZEKE);

    // Assert: its own view names the server first, from its record, and the reason is in the server's detail view.
    const session = section(main, "Its session");
    await expect(names(session)).toHaveText(["Acme Docs", "Acme Search"]);
    await expect(quiet(session).first()).toHaveText("Failed to load · MCP server");
    await expect(session.locator(".connector-quiet.is-trouble")).toHaveCount(1);
    await openDetail(main, "Its session", "Acme Docs");
    await expect(main.getByRole("article", { name: "Acme Docs" }).locator(".connector-fields").first()).toContainText("StatusFailed to load: Connection closed");
    await expect(main.getByRole("article", { name: "Acme Docs" }).getByRole("region", { name: "Details" }).getByText("Its session record", { exact: true })).toBeVisible();

    // Act
    await goHome(main);
    await openGoblin(main, width, "globex", IVY);

    // Assert
    await expect(main.getByText("Codex does not record which servers loaded", { exact: false })).toBeVisible();
    await expect(section(main, "Its session").getByText("Its session has recorded no servers yet.", { exact: true })).toBeVisible();
    await expect(section(main, "Given from globex").getByText("It is given none of them.", { exact: true })).toBeVisible();
  });

  test(`Connect gives a goblin a service and Disconnect takes it back from the service's detail view, each posting the grant and then reading the snapshot again, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    await openProject(main, width, "acme");
    await openDetail(main, "Connectors", "Supabase", 0);
    const goblins = main.getByRole("region", { name: "Goblins" });
    let release = () => {};
    supervisor.held = new Promise<void>((resolve) => { release = resolve; });
    const readsBefore = supervisor.reads;

    // Assert: the goblin of the project is named, not given it.
    await expect(quiet(goblins)).toHaveText("Not given");

    // Act
    await goblins.getByRole("button", { name: "Connect Supabase to " + ZEKE }).click();

    // Assert: the grant waits on the supervisor, and nothing else can be pressed meanwhile.
    await expect(goblins.getByRole("button", { name: "Connect Supabase to " + ZEKE })).toBeDisabled();
    await expect(main.getByRole("button", { name: "Remove Supabase, acme" })).toBeDisabled();
    expect(supervisor.posts).toEqual([{ path: "/api/connections/grant", token: "connectors-proof", body: { task: "cg-touch", generation: "cg-touch-1", connection: "service:supabase", action: "grant" } }]);
    release();
    await expect(goblins.getByRole("button", { name: "Disconnect Supabase from " + ZEKE })).toBeEnabled();
    await expect(quiet(goblins)).toHaveText("Has it");
    expect(supervisor.reads).toBe(readsBefore + 1);

    // Act: another service of the project, taken back.
    await back(main).click();
    await openDetail(main, "Connectors", "GitHub");
    await main.getByRole("region", { name: "Goblins" }).getByRole("button", { name: "Disconnect GitHub from " + ZEKE }).click();

    // Assert
    await expect(main.getByRole("region", { name: "Goblins" }).getByRole("button", { name: "Connect GitHub to " + ZEKE })).toBeEnabled();
    expect(supervisor.posts[1]).toEqual({ path: "/api/connections/grant", token: "connectors-proof", body: { task: "cg-touch", generation: "cg-touch-1", connection: "service:github", action: "revoke" } });
  });

  test(`Connect on a goblin's own row of its project's MCP server gives it the server, and the goblin then carries it, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    await openGoblin(main, width, "acme", ZEKE);
    await section(main, "Not given").getByRole("button", { name: "Supabase and 1 more" }).click();

    // Act: the server, the second of the two not given.
    await openDetail(main, "Not given", "Supabase", 1);
    await expect(main.getByRole("article", { name: "Supabase" }).locator(".connector-detail-title .connector-quiet")).toContainText("MCP server");
    await main.getByRole("article", { name: "Supabase" }).locator(".connector-detail-actions").getByRole("button", { name: "Connect Supabase to " + ZEKE }).click();

    // Assert
    await expect(main.getByRole("article", { name: "Supabase" }).locator(".connector-detail-actions").getByRole("button", { name: "Disconnect Supabase from " + ZEKE })).toBeEnabled();
    expect(supervisor.posts).toEqual([{ path: "/api/connections/grant", token: "connectors-proof", body: { task: "cg-touch", generation: "cg-touch-1", connection: "mcp:supabase", action: "grant" } }]);

    // Act
    await back(main).click();

    // Assert: it is carried now, and no longer listed with what it is not given.
    await expect(names(section(main, "Given from acme"))).toHaveText(["GitHub", "Supabase"]);
    await expect(names(section(main, "Not given"))).toHaveCount(0);
    await expect(section(main, "Not given").getByRole("button", { name: "Supabase", exact: true })).toBeVisible();
  });

  test(`a Connect the supervisor refuses is said beside the page and leaves the service not given, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.refuses = "The goblin restarted.";
    const main = await open(page, supervisor, width);
    await openProject(main, width, "acme");
    await openDetail(main, "Connectors", "Supabase", 0);
    const connect = main.getByRole("region", { name: "Goblins" }).getByRole("button", { name: "Connect Supabase to " + ZEKE });

    // Act
    await connect.click();

    // Assert
    await expect(main.locator(".connectors-page > .notice")).toHaveText("The goblin restarted.");
    await expect(connect).toBeEnabled();
  });

  test(`a fix posts the project, the connection and the action to the connectors endpoint, shows the repair notice, and reads the snapshot again when its run ends, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.repaired = { message: "Store card is ready in the Command Center.", run_id: "fix-run-1" };
    const main = await open(page, supervisor, width);
    await openProject(main, width, "globex");
    await openDetail(main, "Connectors", "Supabase");
    const readsBefore = supervisor.reads;

    // Act
    await main.getByRole("button", { name: "Store SUPABASE_KEY from clipboard" }).click();

    // Assert
    await expect(page).toHaveTitle("run:fix-run-1");
    expect(supervisor.posts).toEqual([{ path: "/api/connectors/fix", token: "connectors-proof", body: { project: "globex", connection: "service:supabase", action: "store:SUPABASE_KEY" } }]);
    const notice = main.locator(".connector-notice");
    await expect(notice).toContainText("Store card is ready in the Command Center.");
    await expect(notice.getByRole("button", { name: "Open repair card" })).toBeVisible();
    await expect(notice.getByRole("link", { name: "Open sign-in" })).toHaveCount(0);
    await page.evaluate(() => { document.title = ""; });
    await notice.getByRole("button", { name: "Open repair card" }).click();
    await expect(page).toHaveTitle("run:fix-run-1");
    const afterFix = supervisor.reads;
    expect(afterFix).toBe(readsBefore + 1);

    // Act: the repair's run ends, which the board's snapshot says.
    await page.evaluate(() => (window as unknown as { finishRepair: (id: string) => void }).finishRepair("fix-run-1"));

    // Assert
    await expect.poll(() => supervisor.reads).toBe(afterFix + 1);
  });

  test(`a sign-in repair opens its page, a repair the supervisor refuses is said in a few words, and coming back rechecks that project once for each sign-in, at ${width}px`, async ({ page, context }) => {
    // Arrange
    await context.route("https://example.invalid/**", (route) => route.fulfill({ body: "Scratch sign-in", contentType: "text/html" }));
    const supervisor = fleet();
    supervisor.refuses = "The project changed.";
    const main = await open(page, supervisor, width);
    await openProject(main, width, "globex");
    await openDetail(main, "Connectors", "Supabase");
    const signIn = main.getByRole("button", { name: "Sign in to Supabase" });
    const rechecks = () => supervisor.posts.filter((post) => post.path === "/api/connectors/refresh");
    const returnToBoard = () => page.evaluate(() => { window.dispatchEvent(new Event("focus")); window.dispatchEvent(new Event("focus")); });

    // Act: refused.
    await signIn.click();

    // Assert
    await expect(main.locator(".connectors-page > .notice")).toHaveText("The project changed.");
    await returnToBoard();
    expect(rechecks()).toEqual([]);

    // Act: allowed, and the Overlord signs in and returns twice.
    supervisor.refuses = "";
    supervisor.repaired = { url: "https://example.invalid/login", message: "Complete sign-in, then come back." };
    const opened = page.waitForEvent("popup");
    await signIn.click();
    const popup = await opened;
    await expect(popup).toHaveURL("https://example.invalid/login");
    await popup.close();
    await returnToBoard();

    // Assert
    await expect(main.getByRole("link", { name: "Open sign-in" })).toHaveAttribute("rel", "noreferrer");
    await expect.poll(() => rechecks().length).toBe(1);
    expect(rechecks()[0]).toEqual({ path: "/api/connectors/refresh", token: "connectors-proof", body: { level: "project", scope: "globex" } });
    await returnToBoard();
    expect(rechecks()).toHaveLength(1);

    // Act: the notice's Open sign-in link opens the page again, and he comes back.
    const reopened = page.waitForEvent("popup");
    await main.getByRole("link", { name: "Open sign-in" }).click();
    await (await reopened).close();
    await returnToBoard();

    // Assert: that project is rechecked once more.
    await expect.poll(() => rechecks().length).toBe(2);
    expect(rechecks()[1]).toEqual({ path: "/api/connectors/refresh", token: "connectors-proof", body: { level: "project", scope: "globex" } });
  });

  test(`a level being checked is read every 2 seconds until it ends, and then the page asks nothing more, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.view.projects[0].checking = true;
    const main = await open(page, supervisor, width);
    await openPlace(main, width, "Projects");
    const acme = main.locator(".connector-row").filter({ hasText: "acme" });
    await expect(quiet(acme)).toHaveText("Rechecking · 3 connectors · 1 goblin");
    await expect(status(main)).toHaveText("Rechecking in the background...");

    // Act: it is read again while it is checked.
    await expect.poll(async () => { await page.clock.runFor(2000); return supervisor.reads; }).toBeGreaterThanOrEqual(3);

    // Act: the check ends.
    supervisor.settle("project", "acme", minutesBefore(0));
    await expect.poll(async () => { await page.clock.runFor(2000); return quiet(acme).textContent(); }).toBe("3 connectors · 1 goblin");

    // Assert
    await expect(status(main)).toHaveText(/^Checked /);
    const settled = supervisor.reads;
    await page.clock.runFor(10 * 60_000);
    expect(supervisor.reads).toBe(settled);
  });

  test(`a check that never ends is read 30 more times and then left, and the page says it is still checking, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.view.machine.checking = true;

    // Act
    const main = await open(page, supervisor, width);
    await expect.poll(async () => { await page.clock.runFor(2000); return supervisor.reads; }, { intervals: [50], timeout: 25_000 }).toBe(31);

    // Assert
    await expect(status(main)).toHaveText("Still checking.Read again");
    await page.clock.runFor(10 * 60_000);
    expect(supervisor.reads).toBe(31);

    // Act: reading again by hand reads once more, and the check has ended.
    supervisor.view.machine.checking = false;
    await main.getByRole("button", { name: "Read again" }).click();

    // Assert
    await expect.poll(() => supervisor.reads).toBe(32);
    await expect(status(main)).toHaveText(/^Checked /);
  });
}

test("when the board's goblins change the snapshot is read again, and a snapshot that cannot be read is named to the CEO once and says so without an alert", async ({ page }) => {
  // Arrange
  const supervisor = fleet();
  await open(page, supervisor);
  expect(supervisor.reads).toBe(1);

  // Act: every goblin restarts on a new session.
  await page.evaluate(() => (window as unknown as { restartGoblins: () => void }).restartGoblins());

  // Assert
  await expect.poll(() => supervisor.reads).toBe(2);

  // Arrange
  const broken = fleet();
  broken.isUnreadable = true;
  const second = await page.context().newPage();
  await play(second, broken);

  // Act
  await second.goto("/tests/fixtures/connectors-page.html");

  // Assert
  await expect(second.getByText("Connectors unavailable")).toBeVisible();
  await expect.poll(() => broken.reports.map((report) => report.where)).toEqual(["reading the connectors"]);
  await expect(second.getByRole("alert")).toHaveCount(0);
  expect(broken.reads).toBe(1);
});

for (const width of WIDTHS) {
  test(`rows that open are buttons the keyboard reaches with Tab, and going back puts the focus on the row it came from, at ${width}px`, async ({ page }) => {
    // Arrange
    const main = await open(page, fleet(), width);
    if (isWideAt(width)) await tree(main).getByRole("button", { name: "Projects", exact: true }).focus();
    else await section(main, "Projects").getByRole("button", { name: /^Show all/ }).focus();

    // Act: Enter on Projects opens it, and Tab reaches the first row.
    await page.keyboard.press("Enter");
    await expect(view(main, "Projects")).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(main.getByRole("button", { name: "acme", exact: true }).last()).toBeFocused();
    await page.keyboard.press("Enter");

    // Assert: the new view takes the focus.
    await expect(view(main, "acme")).toBeFocused();

    // Act: back up with the keyboard.
    await back(main).focus();
    await page.keyboard.press("Enter");

    // Assert: the way back lands on the node or row it came down by.
    if (isWideAt(width)) await expect(tree(main).getByRole("button", { name: "acme, 3", exact: true })).toBeFocused();
    else await expect(main.getByRole("button", { name: "acme", exact: true })).toBeFocused();
  });

  test(`a row's menu opens with the keyboard on its first choice, moves with the arrows, and Escape closes it onto its button, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    const more = section(main, "Needs a look").getByRole("button", { name: "More for ACME_API_KEY, This PC" });
    await more.focus();

    // Act
    await page.keyboard.press("Enter");

    // Assert
    await expect(page.getByRole("menuitem")).toHaveText(["Refresh", "Remove"]);
    await expect(page.getByRole("menuitem", { name: "Refresh" })).toBeFocused();

    // Act
    await page.keyboard.press("ArrowDown");

    // Assert
    await expect(page.getByRole("menuitem", { name: "Remove" })).toBeFocused();

    // Act
    await page.keyboard.press("Escape");

    // Assert
    await expect(page.getByRole("menu")).toHaveCount(0);
    await expect(more).toBeFocused();
    expect(supervisor.posts).toEqual([]);
  });
}

const own = { id: "stripe-acme", provider: "Stripe", account: "Acme", projects: ["acme"], signed_in: true, signed_in_at: minutesBefore(120), used_at: minutesBefore(5), signs_out_after_fetch: false, in_use: false };
const shared = { id: "stripe-globex", provider: "Stripe", account: "Globex", projects: ["globex", "acme"], signed_in: false, used_at: minutesBefore(72 * 60), signs_out_after_fetch: true, in_use: false };

for (const viewport of [{ width: 1280, height: 1400 }, { width: 390, height: 844 }]) {
  test("a project lists its browser logins, signs out of one and forgets another only once asked, at width " + viewport.width, async ({ page }, testInfo) => {
    // Arrange
    const supervisor = fleet();
    supervisor.view.projects[0].browser_logins = [own, shared];
    const main = await open(page, supervisor, viewport.width);
    await page.setViewportSize(viewport);
    await openProject(main, viewport.width, "acme");

    // Assert
    const list = page.getByRole("list", { name: "Browser logins" });
    await expect(list.getByRole("listitem")).toHaveCount(2);
    const acme = list.getByRole("listitem").filter({ hasText: "Stripe · Acme" });
    const globex = list.getByRole("listitem").filter({ hasText: "Stripe · Globex" });
    await expect(acme.locator(".connector-logo img")).toHaveAttribute("src", /^\/assets\/stripe-[\w-]{8}\.svg$/);
    await expect(acme.getByText("Signed in", { exact: true })).toBeVisible();
    await expect(acme.getByText("For acme. You signed in 2 hours ago, last used 5 minutes ago.", { exact: true })).toBeVisible();
    await expect(globex.getByText("Signed out", { exact: true })).toBeVisible();
    await expect(globex.getByText("For globex and acme. It signs out after each fetch, so each fetch brings the sign-in card. Last used 3 days ago.", { exact: true })).toBeVisible();
    await expect(globex.getByRole("button", { name: "Sign out of Stripe · Globex" })).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
    await page.screenshot({ path: testInfo.outputPath("browser-logins-" + viewport.width + ".png") });

    // Act
    await acme.getByRole("button", { name: "Sign out of Stripe · Acme" }).click();

    // Assert: it acts through the project's goblin.
    await expect(acme.getByText("Signed out", { exact: true })).toBeVisible();
    expect(supervisor.posts).toEqual([{ path: "/api/browser-logins/sign-out", token: "connectors-proof", body: { task: "cg-touch", generation: "cg-touch-1", login: "stripe-acme" } }]);

    // Act: Forget asks first, and Cancel leaves the login as it is.
    const forget = globex.getByRole("button", { name: "Forget Stripe · Globex" });
    await forget.click();
    const dialog = page.getByRole("dialog", { name: "Forget this login?" });

    // Assert
    await expect(dialog).toContainText("Stripe · Globex. Its browser profile is deleted, so the next fetch for globex and acme asks you to sign in again. Your Stripe account and its keys are not touched.");
    await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toHaveCount(0);
    await expect(forget).toBeFocused();
    expect(supervisor.posts).toHaveLength(1);

    // Act
    await forget.click();
    await page.getByRole("dialog", { name: "Forget this login?" }).getByRole("button", { name: "Forget" }).click();

    // Assert
    await expect(globex).toHaveCount(0);
    expect(supervisor.posts[1]).toEqual({ path: "/api/browser-logins/forget", token: "connectors-proof", body: { task: "cg-touch", generation: "cg-touch-1", login: "stripe-globex" } });
  });
}

test("the question to forget a login goes when the goblin it would act through restarts, and nothing is forgotten", async ({ page }) => {
  // Arrange
  const supervisor = fleet();
  supervisor.view.projects[0].browser_logins = [own];
  const main = await open(page, supervisor);
  await openProject(main, 1440, "acme");
  await page.getByRole("button", { name: "Forget Stripe · Acme" }).click();
  const dialog = page.getByRole("dialog", { name: "Forget this login?" });
  await expect(dialog).toBeVisible();

  // Act: the goblin restarts on a new session.
  supervisor.view.goblins[0].generation = "cg-touch-2";
  await page.evaluate(() => (window as unknown as { restartGoblins: () => void }).restartGoblins());

  // Assert
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("dialog:modal")).toHaveCount(0);
  await expect(page.getByRole("list", { name: "Browser logins" }).getByRole("listitem")).toHaveCount(1);
  expect(supervisor.posts).toEqual([]);
});

for (const width of WIDTHS) {
  test(`a login whose browser is in use waits for it to close, and a project with no goblin running cannot act on its logins, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.view.projects[0].browser_logins = [{ ...own, in_use: true }];
    supervisor.view.projects.push({ name: "initech", path: "C:/work/initech", browser_logins: [own], ...level([]) });
    const main = await open(page, supervisor, width);

    // Act
    await openProject(main, width, "acme");

    // Assert
    const login = page.getByRole("list", { name: "Browser logins" }).getByRole("listitem");
    await expect(login).toContainText("In use by a fetch, a goblin or a sign-in window");
    await expect(login.getByRole("button", { name: "Sign out of Stripe · Acme" })).toBeDisabled();
    await expect(login.getByRole("button", { name: "Forget Stripe · Acme" })).toBeDisabled();

    // Act
    await goHome(main);
    await openProject(main, width, "initech");

    // Assert
    await expect(main.getByText("Sign out and Forget need a goblin running in this project.")).toBeVisible();
    await expect(page.getByRole("button", { name: "Forget Stripe · Acme" })).toBeDisabled();
  });
}

// busy, whose nine private services include two missing, and late, each with
// a goblin, listed after four projects without one.
function crowd(): Supervisor {
  const project = (name: string, items: Json[] = []): ProjectJson => ({ name, path: "C:/work/" + name, browser_logins: [], ...level(items) });
  const goblin = (task: string, name: string) => ({ task, generation: task + "-1", project: name, harness: "claude", is_confirmed: true, ...level([]) });
  const services = Array.from({ length: 9 }, (_, at) => item("project", "service", "service", "service-" + (at + 1), at + 1 === 3 || at + 1 === 8 ? "missing" : "set"));
  return supervisorWith({
    machine: level([item("pc", "cli", "cli", "gh", "verified")]),
    projects: [project("alpha"), project("beta"), project("gamma"), project("delta"), project("busy", services), project("late")],
    goblins: [goblin("g-busy", "busy"), goblin("g-late", "late")],
  });
}
const CROWD: Goblins = [["g-busy", "Bram", "Busy Bee"], ["g-late", "Lark", "Late Riser"]];

// The board's amber, as the fill of the small dot that marks something to look at.
const amberOf = (page: Page) => page.evaluate(() => {
  const probe = document.createElement("i");
  probe.style.backgroundColor = "var(--amber)";
  document.body.append(probe);
  const { backgroundColor } = getComputedStyle(probe);
  probe.remove();
  return backgroundColor;
});

for (const width of WIDTHS) {
  test(`a project lists the connectors that need a look first and folds the rest past eight, which unfold, and what needs a look is marked amber, at ${width}px`, async ({ page }) => {
    // Arrange
    const main = await open(page, crowd(), width, CROWD);
    const amber = await amberOf(page);

    // Assert: something needs a look, so a small amber dot marks it on the home, and on the tree where it stands beside the page.
    await expect(section(main, "Needs a look").locator(".connector-dot").first()).toHaveCSS("background-color", amber);
    await expect(names(section(main, "Needs a look"))).toHaveText(["Service 3", "Service 8"]);
    if (isWideAt(width)) await expect(tree(main).getByRole("button", { name: /^Needs a look, 2/ }).locator(".connector-dot")).toHaveCSS("background-color", amber);

    // Act
    await openProject(main, width, "busy");

    // Assert: the two missing first, then six quiet ones, and the last folded into one line.
    const connectors = section(main, "Connectors");
    await expect(names(connectors)).toHaveText(["Service 3", "Service 8", "Service 1", "Service 2", "Service 4", "Service 5", "Service 6", "Service 7"]);
    await expect(quiet(connectors)).toHaveText(["Missing · Service", "Missing · Service", "Set · Service", "Set · Service", "Set · Service", "Set · Service", "Set · Service", "Set · Service"]);
    await expect(connectors.locator(".connector-quiet.is-trouble")).toHaveCount(2);

    // Act
    await connectors.getByRole("button", { name: "Service 9", exact: true }).click();

    // Assert
    await expect(names(connectors)).toHaveText(["Service 3", "Service 8", "Service 1", "Service 2", "Service 4", "Service 5", "Service 6", "Service 7", "Service 9"]);
  });

  test(`the home lists the projects with a goblin first, one line for the rest opens the Projects place, and nothing to look at shows no Needs a look, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = crowd();
    for (const each of supervisor.view.projects[4].items) each.status = "set";
    const main = await open(page, supervisor, width, CROWD);

    // Assert: nothing needs a look, so nothing says so.
    await expect(section(main, "Needs a look")).toHaveCount(0);
    await expect(main.locator(".connector-quiet.is-trouble")).toHaveCount(0);
    await expect(main.locator(".connector-node .connector-dot")).toHaveCount(0);
    if (isWideAt(width)) {
      await expect(tree(main).getByRole("button", { name: /^Needs a look/ })).toHaveCount(0);
      await expect(tree(main).locator(".connector-tree-project > .connector-node")).toHaveText(["busy9", "late0", "alpha0", "beta0"]);
      await expect(tree(main).locator(".connector-node.is-goblin")).toHaveText(["Bram - Busy Bee", "Lark - Late Riser"]);
      await expect(tree(main).locator(".connector-node.is-more")).toHaveText("2 more");
    } else {
      await expect(names(section(main, "Projects"))).toHaveText(["busy", "late", "alpha"]);
      await expect(section(main, "Projects").getByRole("button", { name: "beta, gamma and delta" })).toBeVisible();
    }

    // Act
    if (isWideAt(width)) await tree(main).getByRole("button", { name: "2 more", exact: true }).click();
    else await section(main, "Projects").getByRole("button", { name: "Show all 6" }).click();

    // Assert
    await expect(view(main, "Projects")).toBeFocused();
    await expect(names(section(main, "Every project"))).toHaveText(["busy", "late", "alpha", "beta", "gamma", "delta"]);
  });
}

// The Overlord's page was slow because it checked every goblin on open. The
// first view of a fleet the size of today's, 22 goblins in 22 projects and
// about 400 items, draws from the saved snapshot in under a second, measured
// in the page from the start of the navigation to the first row on screen.
for (const width of WIDTHS) {
  test(`the first view of a snapshot the size of today's fleet draws its first row in under a second from the start of the navigation, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    const supervisor = bigFleet();
    const items = supervisor.view.machine.items.length + supervisor.view.projects.reduce((sum, project) => sum + project.items.length, 0) + supervisor.view.goblins.reduce((sum, goblin) => sum + goblin.items.length, 0);
    expect(supervisor.view.goblins).toHaveLength(22);
    expect(supervisor.view.projects).toHaveLength(22);
    expect(items).toBeGreaterThanOrEqual(400);
    await page.setViewportSize({ width, height: 1400 });
    await play(page, supervisor);
    await page.addInitScript(() => {
      new MutationObserver((_, observer) => {
        if (!document.querySelector(".connector-row")) return;
        (window as unknown as { firstRowAt: number }).firstRowAt = performance.now();
        observer.disconnect();
      }).observe(document, { childList: true, subtree: true });
    });
    const goblins: Goblins = supervisor.view.goblins.map((goblin, at) => [goblin.task, "Goblin " + (at + 1), "Fleet Member"]);

    // Act
    await page.goto("/tests/fixtures/connectors-page.html?goblins=" + encodeURIComponent(JSON.stringify(goblins)));
    await expect(page.locator(".connector-row").first()).toBeVisible();
    const firstRowAt = await page.evaluate(() => (window as unknown as { firstRowAt: number }).firstRowAt);

    // Assert
    console.log(`first view at ${width}px: ${firstRowAt.toFixed(0)} ms from the start of the navigation to the first row, for ${items} items`);
    testInfo.annotations.push({ type: "first view", description: `${firstRowAt.toFixed(0)} ms for ${items} items` });
    expect(firstRowAt).toBeLessThan(1000);
    expect(supervisor.requests).toEqual(["GET /api/connectors"]);
  });
}
