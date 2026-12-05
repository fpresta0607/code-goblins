import { fleet, NOW, play, type Supervisor } from "./connectors-supervisor";
import { expect, holdStream, openSettings, openTaskList, taskList, test, type Locator, type Page } from "./site";

// The Connectors page (#3021, after the tree of #3010 and the drill-down of
// #2902), laid out as the connector pages of Claude, Cursor and Codex are:
// each connector one row of its logo, its name and one quiet line, its details
// in a detail view the row opens, a search box over every connector with an
// empty state, and Discover for adding. Where the page is wide the places
// connectors live stay at its left; on a phone the list is the home and each
// place opens as its own page. One page in the board, reached from Settings,
// whose supervisor is played here.
const goblin = (id: string, name: string, title: string, project: string) => ({
  id, title: "A made-up task of " + name, goblin_name: name, goblin_title: title, project, phase: "working", verified: false,
  generation: id + "-1", harness: "claude", model: "claude-opus-5-5", effort: "xhigh", backend: "native", since: "2026-11-10T09:00:00Z",
});
const BOARD = {
  instance: "fixture", healthy: true, revision: 1, ceo_runs: true, ceo_terminal: "ceo", ceo_terminal_since: "2026-11-10T09:00:00Z", ceo_harness: "claude",
  sessions: [{ id: "ceo-1", harness: "claude", role: "ceo", model: "claude-opus-5-5" }],
  tasks: [goblin("cg-touch", "Zeke", "Touch Wrangler", "acme"), goblin("cg-other", "Ivy", "Window Painter", "globex")],
};
const ZEKE = "Zeke - Touch Wrangler", IVY = "Ivy - Window Painter";

// The Connectors page is Settings' Connectors tab (#3041), opened from the
// top bar's cog, or a phone's menu.
const connectorsTab = (page: Page) => page.getByRole("dialog", { name: "Settings" }).getByRole("tabpanel", { name: "Connectors" });
async function openFromSettings(page: Page): Promise<Locator> {
  await openSettings(page, "Connectors");
  return connectorsTab(page);
}

// The board, with the Connectors page opened from Settings.
async function open(page: Page, supervisor: Supervisor, width: number): Promise<Locator> {
  await page.setViewportSize({ width, height: 1100 });
  await page.clock.install({ time: Date.parse(NOW) });
  await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
  await holdStream(page, BOARD);
  await play(page, supervisor);
  await page.goto("/");
  const main = await openFromSettings(page);
  await expect(main.getByRole("heading", { name: "Connectors", exact: true })).toBeAttached();
  await expect(main.getByRole("status").first()).toContainText("Checked");
  return main;
}

const tree = (main: Locator) => main.getByRole("navigation", { name: "Where connectors live" });
const section = (main: Locator, title: string) => main.getByRole("region", { name: title, exact: true });
const names = (scope: Locator) => scope.locator(".connector-open");
const quiet = (scope: Locator) => scope.locator(".connector-quiet");
const search = (main: Locator) => main.getByRole("searchbox", { name: "Search connectors" });
const back = (main: Locator) => main.locator(".connector-back");

// A place of the home's lists, opened from the tree where the page is wide
// and by its list's Show all on a phone.
async function openPlace(main: Locator, isWide: boolean, title: string) {
  if (isWide) await tree(main).getByRole("button", { name: new RegExp("^" + title) }).click();
  else await section(main, title).getByRole("button", { name: /^Show all/ }).click();
}

// A project, from the tree where the page is wide and from the home's list of
// projects on a phone.
async function openProject(main: Locator, isWide: boolean, project: string) {
  if (isWide) await tree(main).getByRole("button", { name: new RegExp("^" + project + ", ") }).click();
  else await section(main, "Projects").getByRole("button", { name: project, exact: true }).click();
}

// Nothing on the page is wider than its place, none of its words is small and
// no connector's name is cut short.
async function expectFits(page: Page, main: Locator) {
  await page.evaluate(() => document.fonts.ready);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), "the page does not scroll sideways").toBe(true);
  expect(await main.evaluate((element) => element.scrollWidth <= element.clientWidth), "the canvas does not scroll sideways").toBe(true);
  const small = await main.locator(".connectors-page").evaluate((element) => [...element.querySelectorAll("h2, h3, h4, p, span, strong, button, input, li, small, b, dt, dd, code")]
    .filter((node) => node.textContent?.trim() && parseFloat(getComputedStyle(node).fontSize) < 16).map((node) => node.textContent));
  expect(small).toEqual([]);
  const cut = await main.locator(".connector-open").evaluateAll((buttons) => buttons.filter((button) => button.getClientRects().length > 0 && button.scrollWidth > button.clientWidth + 1).map((button) => button.textContent));
  expect(cut, "no row's name is cut short").toEqual([]);
}

for (const width of [1440, 390]) {
  const isWide = width === 1440;

  test(`the home lists each connector as a row of its name and one quiet line, with what needs a look first, and the places beside it or below it, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    const main = await open(page, fleet(), width);
    const look = section(main, "Needs a look");

    // Assert: the page's head, with when the oldest check ended and the way to add.
    await expect(main.getByRole("heading", { name: "Connectors", exact: true })).toBeAttached();
    await expect(main.getByRole("status").first()).toHaveText("Checked 1 hour ago");
    await expect(main.getByRole("button", { name: "Add", exact: true })).toBeVisible();

    // Assert: what needs a look comes first, each row naming where it lives, in proper case.
    await expect(names(look)).toHaveText(["Google Cloud CLI", "ACME_API_KEY", "Supabase", "Acme Docs"]);
    await expect(look.getByRole("button", { name: "Supabase, globex", exact: true })).toBeVisible();
    await expect(quiet(look)).toHaveText(["Not checked · This PC", "Every goblin has it · This PC", "Missing · Stale · globex", "Failed to load · " + ZEKE + " in acme"]);

    // Assert: this PC and your own Claude and Codex show their first rows, the rest folded into one line.
    const pc = section(main, "This PC");
    await expect(names(pc)).toHaveText(["GitHub CLI", "Vercel CLI", "Google Cloud CLI"]);
    await expect(quiet(pc)).toHaveText(["Verified · Command-line tool", "Installed · Command-line tool", "Not checked · Command-line tool"]);
    await expect(pc.getByRole("button", { name: /^Show all 6/ })).toBeVisible();
    await expect(pc.getByRole("button", { name: "ACME_API_KEY, Claude in Chrome and Claude Code" })).toBeVisible();
    await expect(names(section(main, "Your Claude and Codex"))).toHaveText(["Supabase"]);
    await expect(quiet(section(main, "Your Claude and Codex"))).toHaveText(["Not given · Claude account"]);

    // Assert: where the page is wide the places are beside it, and on a phone they are below it, with Discover last.
    if (isWide) {
      await expect(tree(main).getByRole("button", { name: "All, 16" })).toHaveAttribute("aria-current", "location");
      await expect(tree(main).getByRole("button", { name: /^Needs a look, 4/ })).toBeVisible();
      await expect(tree(main).getByRole("button", { name: "This PC, 6" })).toBeVisible();
      await expect(tree(main).getByRole("button", { name: "Your Claude and Codex, 1" })).toBeVisible();
      await expect(tree(main).getByRole("button", { name: "acme, 3", exact: true })).toBeVisible();
      await expect(tree(main).getByRole("button", { name: "globex, 1, needs a look" })).toBeVisible();
      await expect(tree(main).getByRole("button", { name: ZEKE + ", needs a look" })).toBeVisible();
      await expect(tree(main).getByRole("button", { name: IVY, exact: true })).toBeVisible();
      await expect(tree(main).getByRole("button", { name: "Discover", exact: true })).toBeVisible();
      await expect(section(main, "Projects")).toBeHidden();
    } else {
      await expect(tree(main)).toBeHidden();
      await expect(names(section(main, "Projects"))).toHaveText(["acme", "globex"]);
      await expect(quiet(section(main, "Projects"))).toHaveText(["3 connectors · 1 goblin", "1 to look at · Stale · 1 connector · 1 goblin"]);
      await expect(main.getByRole("button", { name: "Discover connectors you can add" })).toBeVisible();
    }
    await expectFits(page, main);
    await page.screenshot({ path: testInfo.outputPath(`connectors-home-${width}.png`) });
  });

  test(`the journey goes from what needs a look to this PC, your Claude and Codex, a project and a goblin, back by its button, and removes a service, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    const view = (title: string) => main.getByRole("region", { name: title + " view", exact: true });
    const sections = main.locator(".connector-section-head h3");

    // Act: what needs a look.
    await openPlace(main, isWide, "Needs a look");

    // Assert: every item in trouble from every place, each saying where it lives, and the way back.
    await expect(names(section(main, "Needs a look"))).toHaveText(["Google Cloud CLI", "ACME_API_KEY", "Supabase", "Acme Docs"]);
    await expect(back(main)).toHaveText("Connectors");
    if (isWide) await expect(tree(main).getByRole("button", { name: /^Needs a look, 4/ })).toHaveAttribute("aria-current", "location");
    else await expect(tree(main)).toBeHidden();
    await expectFits(page, main);
    await page.screenshot({ path: testInfo.outputPath(`connectors-look-${width}.png`) });

    // Act: back to the home, then this PC.
    await back(main).click();
    await openPlace(main, isWide, "This PC");

    // Assert: what every goblin gets, in its groups.
    await expect(main.getByRole("heading", { name: "This PC", level: 3 })).toBeVisible();
    await expect(main.locator(".connector-checked")).toContainText("Checked 4 minutes ago");
    await expect(sections).toHaveText(["Command-line tools", "Harness sign-ins", "User environment credentials", "Built in to every goblin"]);
    await expect(names(section(main, "Command-line tools"))).toHaveText(["GitHub CLI", "Vercel CLI", "Google Cloud CLI"]);
    await expect(quiet(section(main, "Command-line tools"))).toHaveText(["Verified · Command-line tool", "Installed · Command-line tool", "Not checked · Command-line tool"]);
    await expect(names(section(main, "Harness sign-ins"))).toHaveText(["Claude Code"]);
    await expect(names(section(main, "User environment credentials"))).toHaveText(["ACME_API_KEY"]);
    await expect(names(section(main, "Built in to every goblin"))).toHaveText(["Claude in Chrome"]);
    await expectFits(page, main);
    await page.screenshot({ path: testInfo.outputPath(`connectors-pc-${width}.png`) });

    // Act: back by the button, which lands on the place's node where the tree stands beside the page, else on the home.
    await back(main).click();

    // Assert
    if (isWide) await expect(tree(main).getByRole("button", { name: "This PC, 6" })).toBeFocused();
    else await expect(view("All connectors")).toBeFocused();

    // Act: your own Claude and Codex.
    await openPlace(main, isWide, "Your Claude and Codex");

    // Assert: what only your own sessions load.
    await expect(sections).toHaveText(["Your Claude account"]);
    await expect(names(section(main, "Your Claude account"))).toHaveText(["Supabase"]);
    await expect(quiet(section(main, "Your Claude account"))).toHaveText(["Not given · Claude account"]);

    // Act: the projects.
    await back(main).click();
    await openPlace(main, isWide, "Projects");

    // Assert: each project once, those with a goblin first, with how much it holds.
    await expect(names(section(main, "Every project"))).toHaveText(["acme", "globex"]);
    await expect(quiet(section(main, "Every project"))).toHaveText(["3 connectors · 1 goblin", "1 to look at · Stale · 1 connector · 1 goblin"]);

    // Act: a project.
    await section(main, "Every project").getByRole("button", { name: "acme", exact: true }).click();

    // Assert: its connectors, trouble first, and the goblins running in it.
    await expect(back(main)).toHaveText("Projects");
    await expect(main.getByRole("heading", { name: "acme", level: 3 })).toBeVisible();
    await expect(main.locator(".connector-checked")).toContainText("Checked 4 minutes ago");
    await expect(main.getByRole("button", { name: "Refresh acme" })).toBeVisible();
    await expect(names(section(main, "Connectors"))).toHaveText(["GitHub", "Supabase", "Supabase"]);
    await expect(quiet(section(main, "Connectors"))).toHaveText(["Verified · Service", "Set · Service", "Not given · MCP server"]);
    await expect(names(section(main, "Goblins"))).toHaveText([ZEKE]);
    await expect(quiet(section(main, "Goblins"))).toHaveText(["1 server failed to load · Carries 1 · Claude"]);
    if (isWide) await expect(tree(main).getByRole("button", { name: "acme, 3", exact: true })).toHaveAttribute("aria-current", "location");
    await expectFits(page, main);
    await page.screenshot({ path: testInfo.outputPath(`connectors-project-${width}.png`) });

    // Act: a goblin.
    await section(main, "Goblins").getByRole("button", { name: ZEKE, exact: true }).click();

    // Assert: it is read from its own session record, and goes back to its project.
    await expect(back(main)).toHaveText("acme");
    await expect(main.getByRole("heading", { name: ZEKE, level: 3 })).toBeVisible();
    await expect(sections).toHaveText(["Its session", "Given from acme", "Not given"]);
    await expect(names(section(main, "Its session"))).toHaveText(["Acme Docs", "Acme Search"]);
    await expect(quiet(section(main, "Its session"))).toHaveText(["Failed to load · MCP server", "Loaded · MCP server"]);
    await expect(names(section(main, "Given from acme"))).toHaveText(["GitHub"]);
    await expect(quiet(section(main, "Given from acme"))).toHaveText(["Carried · Service"]);
    await expect(names(section(main, "Not given"))).toHaveCount(0);
    await expect(main.getByRole("button", { name: "Refresh " + ZEKE })).toBeVisible();
    await expect(main.locator(".connector-row").getByRole("button", { name: /^Refresh / })).toHaveCount(0);
    await expectFits(page, main);
    await page.screenshot({ path: testInfo.outputPath(`connectors-goblin-${width}.png`) });

    // Act: what it is not given unfolds.
    await section(main, "Not given").getByRole("button", { name: "Supabase and 1 more" }).click();

    // Assert
    await expect(quiet(section(main, "Not given"))).toHaveText(["Not given · Service", "Not given · MCP server"]);

    // Act: back up a step at a time.
    await back(main).click();

    // Assert: the way back lands on the row or node it came down by.
    await expect(back(main)).toHaveText("Projects");
    if (isWide) await expect(tree(main).getByRole("button", { name: ZEKE + ", needs a look" })).toBeFocused();
    else await expect(names(section(main, "Goblins")).first()).toBeFocused();

    // Act
    await back(main).click();
    await back(main).click();
    expect(supervisor.posts).toEqual([]);

    // Act: remove the project's missing service from Needs a look, confirming what it changes.
    await openPlace(main, isWide, "Needs a look");
    await section(main, "Needs a look").getByRole("button", { name: "More for Supabase, globex" }).click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    const confirm = page.getByRole("dialog", { name: "Remove Supabase?" });
    await expect(confirm).toContainText("Takes the service supabase out of globex's auth.json");
    await page.screenshot({ path: testInfo.outputPath(`connectors-remove-${width}.png`) });
    await confirm.getByRole("button", { name: "Remove", exact: true }).click();

    // Assert: the one service is removed and leaves the list and the tree's count, the rest stay.
    await expect(confirm).toBeHidden();
    await expect(names(section(main, "Needs a look"))).toHaveText(["Google Cloud CLI", "ACME_API_KEY", "Acme Docs"]);
    if (isWide) await expect(tree(main).getByRole("button", { name: /^Needs a look, 3/ })).toBeVisible();
    expect(supervisor.posts.map((post) => [post.path, post.token, post.body])).toEqual([["/api/connectors/remove", "fixture", { level: "project", project: "globex", task: "", generation: "", connection: "service:supabase" }]]);
  });

  test(`a row opens its detail view, with what the row no longer spells out, and going back lands on the row, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    const detail = main.getByRole("article", { name: "Supabase" });

    // Act
    await section(main, "Needs a look").getByRole("button", { name: "Supabase, globex", exact: true }).click();

    // Assert: its name, one quiet line, the repairs it offers and Refresh.
    await expect(detail.getByRole("heading", { name: "Supabase", level: 3 })).toBeVisible();
    await expect(detail.locator(".connector-detail-title .connector-quiet")).toHaveText("Missing · Service · globex");
    await expect(detail.getByRole("button", { name: "Store SUPABASE_KEY from clipboard" })).toBeVisible();
    await expect(detail.getByRole("button", { name: "Sign in to Supabase" })).toBeVisible();
    await expect(detail.getByRole("button", { name: "Refresh Supabase" })).toBeEnabled();
    await expect(back(main)).toHaveText("Connectors");

    // Assert: its status, then the details of where it was read from, who gets it and what it points at.
    await expect(detail.locator(".connector-fields").first()).toContainText("StatusMissing: SUPABASE_KEY is not stored.");
    const details = detail.getByRole("region", { name: "Details" });
    await expect(details.locator("dt")).toHaveText(["Who gets it", "Points at", "Last checked", "Credential names"]);
    await expect(details.locator("dd").nth(0)).toHaveText("Goblins of globex, when granted");
    await expect(details.locator("dd").nth(1)).toHaveText("Supabase project …q7wk");
    await expect(details.locator("dd").nth(2)).toHaveText("1 hour ago · Stale");
    await expect(details.getByRole("list", { name: "Credential names of Supabase" }).locator("li")).toHaveText(["SUPABASE_KEYNot set"]);
    await expect(detail.getByRole("button", { name: "Remove Supabase, globex" })).toBeVisible();
    await expectFits(page, main);
    await page.screenshot({ path: testInfo.outputPath(`connectors-detail-${width}.png`) });

    // Act: back by the button.
    await back(main).click();

    // Assert: the way back lands on the row it came from, and nothing was asked of the supervisor.
    await expect(section(main, "Needs a look").getByRole("button", { name: "Supabase, globex", exact: true })).toBeFocused();
    expect(supervisor.posts).toEqual([]);
  });

  test(`a detail view shows a connector's first tools and a repository server and a service with its credential names, at ${width}px`, async ({ page }) => {
    // Arrange: a goblin's server with more tools than the detail shows at first.
    const supervisor = fleet();
    supervisor.view.goblins[0].items[1].tools = ["search_pages", "read_page", "list_spaces", "get_comments", "create_page", "update_page", "delete_page", "move_page"];
    const main = await open(page, supervisor, width);
    await openProject(main, isWide, "acme");
    await section(main, "Goblins").getByRole("button", { name: ZEKE, exact: true }).click();

    // Act
    await section(main, "Its session").getByRole("button", { name: "Acme Search", exact: true }).click();
    const detail = main.getByRole("article", { name: "Acme Search" });

    // Assert: six tools, then Show all, which shows the rest.
    await expect(detail.getByLabel("Tools of Acme Search")).toHaveText("Search pages, Read page, List spaces, Get comments, Create page, Update page");
    await expect(detail.getByRole("heading", { name: "Acme Search", level: 3 })).toBeVisible();
    await expect(detail.locator(".connector-detail-title .connector-quiet")).toHaveText("Loaded · MCP server · " + ZEKE + " in acme");
    await expect(detail.getByRole("region", { name: "Details" }).locator("dd").first()).toHaveText("Its session record");
    await detail.getByRole("button", { name: "Show all 8" }).click();
    await expect(detail.getByLabel("Tools of Acme Search")).toHaveText(/Delete page, Move page$/);
    await expect(detail.getByRole("button", { name: "Show all 8" })).toHaveCount(0);
    await expect(back(main)).toHaveText(ZEKE);
    // A server its session loaded is not one the supervisor removes, so neither its detail nor its row offers Remove.
    await expect(detail.getByRole("button", { name: /^Remove/ })).toHaveCount(0);
    await back(main).click();
    await expect(main.getByRole("button", { name: "More for Acme Search" })).toHaveCount(0);
    expect(supervisor.posts).toEqual([]);
  });

  test(`a goblin opens from where it is listed and the way back lands on it, at ${width}px`, async ({ page }) => {
    // Arrange
    const main = await open(page, fleet(), width);

    // Act
    if (isWide) await tree(main).getByRole("button", { name: IVY, exact: true }).click();
    else {
      await openProject(main, isWide, "globex");
      await section(main, "Goblins").getByRole("button", { name: IVY, exact: true }).click();
    }

    // Assert: the goblin's view takes the focus, and says what its session did not record.
    await expect(main.getByRole("region", { name: IVY + " view" })).toBeFocused();
    await expect(main.getByRole("heading", { name: IVY, level: 3 })).toBeVisible();
    await expect(main.getByText("Codex does not record which servers loaded", { exact: false })).toBeVisible();
    await expect(section(main, "Its session").getByText("Its session has recorded no servers yet.", { exact: true })).toBeVisible();
    await expect(section(main, "Given from globex").getByText("It is given none of them.", { exact: true })).toBeVisible();
    await expect(back(main)).toHaveText("globex");
    if (isWide) await expect(tree(main).getByRole("button", { name: IVY, exact: true })).toHaveAttribute("aria-current", "location");
    else await expect(tree(main)).toBeHidden();

    // Act: across to another project from the tree where the page is wide, then back to the goblin's own project.
    if (isWide) {
      await tree(main).getByRole("button", { name: "acme, 3", exact: true }).click();
      await expect(main.getByRole("region", { name: "acme view" })).toBeFocused();
      await tree(main).getByRole("button", { name: IVY, exact: true }).click();
    }
    await back(main).click();

    // Assert: the way back lands on the goblin it went down by.
    if (isWide) await expect(tree(main).getByRole("button", { name: IVY, exact: true })).toBeFocused();
    else await expect(section(main, "Goblins").getByRole("button", { name: IVY, exact: true })).toBeFocused();
  });

  test(`a search finds connectors in every place as he types, grouped by where they live with their project or goblin, and each result opens its detail view, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    const readsBefore = supervisor.reads;

    // Act
    await search(main).fill("supabase");

    // Assert: your Claude's connector, each project's service and server, and the goblin's, under where they live.
    await expect(main.getByRole("heading", { name: "Search", level: 3 })).toBeVisible();
    await expect(main.locator(".connector-section-head h3")).toHaveText(["Your Claude and Codex", "Projects", "Goblins"]);
    await expect(names(section(main, "Projects"))).toHaveText(["Supabase", "Supabase", "Supabase"]);
    await expect(quiet(section(main, "Projects"))).toHaveText(["Set · acme", "Not given · acme", "Missing · Stale · globex"]);
    await expect(section(main, "Projects").getByRole("button", { name: "Supabase, globex", exact: true })).toBeVisible();
    await expect(quiet(section(main, "Goblins"))).toHaveText(["Not given · " + ZEKE + " in acme", "Not given · " + ZEKE + " in acme"]);
    await expect(back(main)).toHaveCount(0);
    await expectFits(page, main);
    await page.screenshot({ path: testInfo.outputPath(`connectors-search-${width}.png`) });

    // Act: a word that every place holds.
    await search(main).fill("acme");

    // Assert
    await expect(main.locator(".connector-section-head h3")).toHaveText(["This PC", "Projects", "Goblins"]);
    await expect(names(section(main, "This PC"))).toHaveText(["ACME_API_KEY"]);
    await expect(names(section(main, "Projects"))).toHaveCount(3);
    await expect(names(section(main, "Goblins"))).toHaveCount(5);

    // Act: several words, in any order.
    await search(main).fill("globex  supabase");

    // Assert
    await expect(names(main.locator(".connector-section"))).toHaveText(["Supabase"]);

    // Act: a result opens its detail view, and the search ends.
    await section(main, "Projects").getByRole("button", { name: "Supabase, globex", exact: true }).click();

    // Assert
    await expect(search(main)).toHaveValue("");
    await expect(main.getByRole("article", { name: "Supabase" })).toBeVisible();

    // Act: words nothing holds.
    await search(main).fill("zapier");

    // Assert: the empty state says so, and offers Discover.
    const nothing = main.locator(".connector-nothing");
    await expect(nothing).toContainText("Nothing matched “zapier”");
    await expect(nothing.getByRole("button", { name: "Search Discover instead" })).toBeVisible();
    await expect(main.locator(".connector-section")).toHaveCount(0);
    await page.screenshot({ path: testInfo.outputPath(`connectors-search-empty-${width}.png`) });

    // Act
    await nothing.getByRole("button", { name: "Search Discover instead" }).click();

    // Assert: Discover opens with the same search, and the saved snapshot answered all of it.
    await expect(search(main)).toHaveValue("zapier");
    await expect(main.getByRole("heading", { name: "Discover", level: 3 })).toBeVisible();
    await expect(main.getByText("Nothing to add matched “zapier”.", { exact: true })).toBeVisible();
    expect(supervisor.reads).toBe(readsBefore);
    expect(supervisor.posts).toEqual([]);
  });

  test(`Add and Discover open the place for adding connectors, and the way back leads home, at ${width}px`, async ({ page }) => {
    // Arrange
    const main = await open(page, fleet(), width);

    // Act
    await main.getByRole("button", { name: "Add", exact: true }).click();

    // Assert
    await expect(main.getByRole("heading", { name: "Discover", level: 3 })).toBeVisible();
    await expect(back(main)).toHaveText("Connectors");
    if (isWide) await expect(tree(main).getByRole("button", { name: "Discover", exact: true })).toHaveAttribute("aria-current", "location");

    // Act: home, then Discover from where the page offers it.
    await back(main).click();
    if (isWide) await tree(main).getByRole("button", { name: "Discover", exact: true }).click();
    else await main.getByRole("button", { name: "Discover connectors you can add" }).click();

    // Assert
    await expect(main.getByRole("heading", { name: "Discover", level: 3 })).toBeVisible();
  });

  test(`Discover lists the catalog and what one project has that another lacks, narrowed by kind and search, and Add asks where before it posts, at ${width}px`, async ({ page }, testInfo) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    const offered = () => main.getByRole("list", { name: "Connectors you can add" }).locator(".connector-row-text strong");
    const kinds = main.getByRole("group", { name: "Kind of connector" });
    const question = page.getByRole("dialog", { name: /^Add / });

    // Act
    await main.getByRole("button", { name: "Add", exact: true }).click();

    // Assert: the catalog's Stripe and Sentry, and acme's GitHub service and Supabase server, which globex lacks; both projects have the Supabase service.
    await expect(offered()).toHaveText(["GitHub", "Sentry", "Stripe", "Supabase"]);
    await expect(main.locator(".connector-row .connector-quiet")).toHaveText(["Service · In acme", "MCP server · mcp.sentry.dev", "Service", "MCP server · In acme"]);
    await expect(kinds.getByRole("button", { name: "All", exact: true })).toHaveAttribute("aria-pressed", "true");
    await expect(main.getByRole("group", { name: "Harness or account" })).toHaveCount(0);
    await expectFits(page, main);
    await page.screenshot({ path: testInfo.outputPath(`connectors-discover-${width}.png`) });

    // Act and Assert: one kind, then a search, then a search nothing holds.
    await kinds.getByRole("button", { name: "MCP servers", exact: true }).click();
    await expect(offered()).toHaveText(["Sentry", "Supabase"]);
    await kinds.getByRole("button", { name: "All", exact: true }).click();
    await search(main).fill("STRIPE_secret");
    await expect(offered()).toHaveText(["Stripe"]);
    await search(main).fill("zapier");
    await expect(main.getByText("Nothing to add matched “zapier”.", { exact: true })).toBeVisible();
    await search(main).fill("");

    // Act: Add a catalog service, to the project chosen in its question.
    await main.getByRole("button", { name: "Add Stripe, Service", exact: true }).click();

    // Assert: it asks which project, says what Add will change, and posts nothing yet.
    await expect(question.getByRole("heading", { name: "Add Stripe?" })).toBeVisible();
    await expect(question.getByRole("button", { name: "Cancel" })).toBeFocused();
    await expect(question.getByRole("combobox", { name: "Project" }).locator("option")).toHaveText(["acme", "globex"]);
    await expect(question).toContainText("Add declares Stripe in acme's auth.json, from the catalog. Then store STRIPE_SECRET_KEY from its row.");
    await page.screenshot({ path: testInfo.outputPath(`connectors-add-${width}.png`) });
    expect(supervisor.posts).toEqual([]);

    // Act: Escape closes the question alone, and Settings, the page's place, stays.
    await page.keyboard.press("Escape");

    // Assert
    await expect(question).toHaveCount(0);
    await expect(main.getByRole("button", { name: "Add Stripe, Service", exact: true })).toBeVisible();

    // Act
    await main.getByRole("button", { name: "Add Stripe, Service", exact: true }).click();
    await question.getByRole("combobox", { name: "Project" }).selectOption("globex");
    await question.getByRole("button", { name: "Add", exact: true }).click();

    // Assert: the one post, the new row's words, and Stripe still offered to acme.
    await expect(question).toHaveCount(0);
    await expect(main.getByRole("status").filter({ hasText: "Added Stripe to globex." })).toBeVisible();
    expect(supervisor.posts.map((post) => [post.path, post.body, post.token])).toEqual([["/api/connectors/add", { project: "globex", connection: "service:stripe", from: "" }, "fixture"]]);
    await expect(offered()).toHaveText(["GitHub", "Sentry", "Stripe", "Supabase"]);

    // Act: a server, copied from acme to globex, the one project that lacks it.
    await main.getByRole("button", { name: "Add Supabase, MCP server · In acme", exact: true }).click();

    // Assert: no project to choose, and the words say a pull request does it.
    await expect(question.getByRole("combobox")).toHaveCount(0);
    await expect(question).toContainText("Goblins get MCP servers from globex's .mcp.json, a file of its repository, so Add asks the CEO to add Supabase there through a pull request, its entry copied from acme's .mcp.json.");
    await question.getByRole("button", { name: "Add", exact: true }).click();
    await expect(main.getByRole("status").filter({ hasText: "Asked the CEO to add Supabase to globex's .mcp.json." })).toBeVisible();
    expect(supervisor.posts.at(-1)?.body).toEqual({ project: "globex", connection: "mcp:supabase", from: "acme" });

    // Act: a refusal.
    supervisor.refuses = "globex's auth.json could not be read, so nothing was added.";
    await main.getByRole("button", { name: "Add GitHub, Service · In acme", exact: true }).click();
    await question.getByRole("button", { name: "Add", exact: true }).click();

    // Assert: it says why in the question, which stays, with only Close.
    await expect(question.getByRole("alert")).toHaveText("Nothing changed: globex's auth.json could not be read, so nothing was added.");
    await expect(question.getByRole("button", { name: "Add", exact: true })).toHaveCount(0);
    await question.getByRole("button", { name: "Close" }).click();
    await expect(question).toHaveCount(0);
    await expect(main.getByRole("button", { name: "Add GitHub, Service · In acme", exact: true })).toBeFocused();

    // Act: the same Add, accepted, which leaves no project lacking GitHub.
    supervisor.refuses = "";
    await main.getByRole("button", { name: "Add GitHub, Service · In acme", exact: true }).click();
    await question.getByRole("button", { name: "Add", exact: true }).click();

    // Assert: its plus button is gone, so focus goes to the view, not the page's body.
    await expect(main.getByRole("status").filter({ hasText: "Added GitHub to globex." })).toBeVisible();
    await expect(offered()).toHaveText(["Sentry", "Stripe", "Supabase"]);
    await expect(main.getByRole("region", { name: "Discover view" })).toBeFocused();
  });

  test(`the harness switch narrows the page to one harness or account, OpenRouter keys among them, at ${width}px`, async ({ page }) => {
    // Arrange: Codex signed in with a server of its own, and an OpenRouter key on this PC and in acme.
    const supervisor = fleet();
    supervisor.view.machine.items.push(
      { id: "harness:codex", level: "account", group: "harness", kind: "harness", name: "codex", status: "verified", checked_at: NOW },
      { id: "codex:notes", level: "account", group: "user_config", kind: "mcp", name: "notes", status: "set", source: "~/.codex/config.toml", checked_at: NOW },
      { id: "credential:OPENROUTER_API_KEY", level: "pc", group: "environment", kind: "credential", name: "OPENROUTER_API_KEY", status: "set", checked_at: NOW },
    );
    supervisor.view.projects[0].items.push({ id: "service:openrouter", level: "project", group: "service", kind: "service", name: "openrouter", status: "set", credentials: [{ name: "OPENROUTER_API_KEY", is_resolved: true }], checked_at: NOW });
    const main = await open(page, supervisor, width);
    const harnesses = main.getByRole("group", { name: "Harness or account" });

    // Assert: one choice for each harness and account the page holds, All chosen.
    await expect(harnesses.getByRole("button")).toHaveText(["All", "Claude", "Codex", "OpenRouter"]);
    await expect(harnesses.getByRole("button", { name: "All" })).toHaveAttribute("aria-pressed", "true");

    // Act
    await harnesses.getByRole("button", { name: "OpenRouter" }).click();

    // Assert: only the OpenRouter keys, and the tree counts only them.
    await expect(harnesses.getByRole("button", { name: "OpenRouter" })).toHaveAttribute("aria-pressed", "true");
    await expect(main.locator(".connector-section-head h3")).toHaveText(["This PC", "Projects"]);
    await expect(section(main, "This PC").locator(".connector-open")).toHaveText(["OPENROUTER_API_KEY"]);
    await expect(quiet(section(main, "Projects"))).toHaveText(["Set · acme"]);
    if (isWide) {
      await expect(tree(main).getByRole("button", { name: "All, 2", exact: true })).toBeVisible();
      await tree(main).getByRole("button", { name: /^acme, 1/ }).click();
      await expect(section(main, "Connectors").locator(".connector-open")).toHaveText(["OpenRouter"]);
    }

    // Act: Codex.
    await harnesses.getByRole("button", { name: "Codex" }).click();
    if (isWide) await tree(main).getByRole("button", { name: /^All, / }).click();

    // Assert: its sign-in and its own server, with nothing that needs a look.
    await expect(section(main, "This PC").locator(".connector-open")).toHaveText(["Codex"]);
    await expect(section(main, "Your Claude and Codex").locator(".connector-open")).toHaveText(["Notes"]);
    await expect(section(main, "Needs a look")).toHaveCount(0);
    await expectFits(page, main);
  });

  test(`each goblin wears its picture from the board in the tree, its project's list and a connector's detail view, at ${width}px`, async ({ page }) => {
    // Arrange
    const main = await open(page, fleet(), width);

    // Act
    await openProject(main, isWide, "acme");

    // Assert
    if (isWide) await expect(tree(main).locator(".connector-node.is-goblin .goblin-avatar")).toHaveCount(2);
    await expect(section(main, "Goblins").locator(".connector-row .goblin-avatar")).toHaveCount(1);
    await expect(section(main, "Goblins").locator(".connector-row .connector-initial")).toHaveCount(0);

    // Act: acme's Supabase service, which Zeke can be given.
    await section(main, "Connectors").getByRole("button", { name: "Supabase", exact: true }).first().click();

    // Assert
    await expect(main.getByRole("region", { name: "Goblins", exact: true }).locator(".goblin-avatar")).toHaveCount(1);
  });

  test(`a goblin's task panel holds no connectors panel, and its Connectors line opens Settings on the page, at ${width}px`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 1100 });
    await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
    await holdStream(page, BOARD);
    await play(page, fleet());
    await page.goto("/");

    // Act
    await page.locator(".task-card").filter({ hasText: "Zeke" }).first().click();
    await openTaskList(page);

    // Assert
    await expect(taskList(page).locator(".panel-content > details.disclosure > summary")).toHaveText(["Workspace", "Harness", "Changes", "Activity", "History"]);
    await expect(page.locator("details.connections, .connections-panel, .connector-card")).toHaveCount(0);
    await expect(page.getByRole("region", { name: "Connections" })).toHaveCount(0);

    // Act
    await taskList(page).getByRole("button", { name: "Connectors", exact: true }).click();

    // Assert: Settings, open on its Connectors tab.
    await expect(page.getByRole("dialog", { name: "Settings" }).getByRole("tab", { name: "Connectors" })).toHaveAttribute("aria-selected", "true");
    await expect(connectorsTab(page).getByRole("searchbox", { name: "Search connectors" })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);

    // Act
    await page.keyboard.press("Escape");

    // Assert: the task panel as it was, with the keyboard back on its line.
    await expect(page.getByRole("dialog", { name: "Settings" })).toHaveCount(0);
    await expect(taskList(page).getByRole("button", { name: "Connectors", exact: true })).toBeFocused();
  });
}

// The top bar's switch once had a third view, Connectors, and at 320px it was
// wider than the bar, so the whole board scrolled sideways. Settings' cog
// took its place (#3041), and on a phone it is now in the menu at the bar's
// start, with the views at the foot of the screen (#3391).
for (const width of [320, 360]) {
  test(`the top bar's menu and the views fit a ${width}px screen, each name whole`, async ({ page }) => {
    // Arrange
    await page.setViewportSize({ width, height: 800 });
    await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
    await holdStream(page, BOARD);
    await play(page, fleet());
    await page.goto("/");
    const views = page.getByRole("group", { name: "Workspace view" });
    for (const [index, name] of ["Home", "Board", "Orchestration"].entries()) await expect(views.getByRole("button").nth(index)).toHaveAccessibleName(name);
    const menu = page.locator(".topbar").getByRole("button", { name: "Menu", exact: true });
    await expect(menu).toBeInViewport({ ratio: 1 });
    await page.evaluate(() => document.fonts.ready);

    // Act
    await menu.click();

    // Assert
    const items = page.getByRole("menu", { name: "Menu", exact: true });
    await expect(items.getByRole("menuitem")).toHaveText(["Home", "Orchestration", "What's new", "Settings"]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), "the board does not scroll sideways").toBe(true);
    for (const part of [views, items]) await expect(part).toBeInViewport({ ratio: 1 });
    const cut = await items.evaluate((list) => [...list.querySelectorAll("[role=menuitem]")].filter((item) => {
      const words = document.createRange();
      words.selectNodeContents(item);
      return words.getBoundingClientRect().width > item.clientWidth + 0.5;
    }).map((item) => item.textContent));
    expect(cut).toEqual([]);
  });
}

for (const width of [1440, 390]) {
  test(`with no goblin running the page still shows this PC and every project from the saved snapshot, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.view.goblins = [];
    await page.setViewportSize({ width, height: 1100 });
    await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
    await holdStream(page, { ...BOARD, tasks: [{ ...goblin("cg-queued", "Quill", "Waiting", "acme"), generation: "", phase: "queued" }] });
    await play(page, supervisor);
    await page.goto("/");

    // Act
    const main = await openFromSettings(page);
    await expect(names(section(main, "This PC"))).toHaveText(["GitHub CLI", "Vercel CLI", "Google Cloud CLI"]);
    await openProject(main, width === 1440, "acme");

    // Assert
    await expect(section(main, "Goblins").getByText("No goblin is running in this project.", { exact: true })).toBeVisible();
    await expect(names(section(main, "Connectors"))).toHaveText(["GitHub", "Supabase", "Supabase"]);
  });
}
