import { fleet, item, NOW, play, type Supervisor } from "./connectors-supervisor";
import { expect, test, type Locator, type Page } from "./site";

// Remove on a row of Needs a look, from its menu and from its detail view
// (#3002, #3021): it asks first, naming what will change; Cancel changes
// nothing; a removal posts the one item and the item leaves the list; a
// refusal says why in the same box and the item stays; and an item Code
// Goblins does not declare says where it lives with only Close. The page
// stands alone in the board's canvas, and the supervisor is played.
async function open(page: Page, supervisor: Supervisor, width: number): Promise<Locator> {
  await page.setViewportSize({ width, height: 1400 });
  await page.clock.install({ time: Date.parse(NOW) });
  await play(page, supervisor);
  await page.goto("/tests/fixtures/connectors-page.html");
  const main = page.getByRole("main", { name: "Connectors" });
  await expect(attention(main).locator(".connector-row").first()).toBeVisible();
  return main;
}

const attention = (main: Locator) => main.getByRole("region", { name: "Needs a look", exact: true });
const names = (main: Locator) => attention(main).locator(".connector-open");
const ALL = ["Google Cloud CLI", "ACME_API_KEY", "Supabase", "Acme Docs"];
const ZEKE_ACME_DOCS = "Acme Docs, Zeke - Touch Wrangler in acme";

// The row's menu, opened, and its Remove chosen.
async function chooseRemove(page: Page, main: Locator, row: string) {
  await attention(main).getByRole("button", { name: "More for " + row }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
}

for (const width of [1440, 390]) {
  test(`Cancel closes the question with nothing posted and the row where it was, its menu focused again, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    const more = attention(main).getByRole("button", { name: "More for ACME_API_KEY, This PC" });

    // Act
    await chooseRemove(page, main, "ACME_API_KEY, This PC");
    const confirm = page.getByRole("dialog", { name: "Remove ACME_API_KEY?" });

    // Assert: it names where the item lives, what every program loses and where the value is kept.
    await expect(confirm.locator(".remove-connector-origin")).toHaveText("This PC");
    await expect(confirm).toContainText("Deletes ACME_API_KEY from this PC's user environment, so every program started from now on no longer gets it");
    await expect(confirm).toContainText("such as a server in your Claude settings");
    await expect(confirm).toContainText("Its value is first kept in the credential vault under ACME_API_KEY");
    await expect(confirm.getByRole("button", { name: "Cancel" })).toBeFocused();

    // Act
    await confirm.getByRole("button", { name: "Cancel" }).click();

    // Assert
    await expect(confirm).toBeHidden();
    await expect(names(main)).toHaveText(ALL);
    await expect(more).toBeFocused();
    expect(supervisor.posts).toEqual([]);
  });

  test(`Remove of a goblin's server posts its goblin and generation, and the item leaves the list, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);

    // Act
    await chooseRemove(page, main, ZEKE_ACME_DOCS);
    const confirm = page.getByRole("dialog", { name: "Remove Acme Docs?" });
    await expect(confirm.locator(".remove-connector-origin")).toHaveText("Zeke - Touch Wrangler in acme");
    await expect(confirm).toContainText("Takes acme-docs out of the task record of Zeke - Touch Wrangler in acme");
    await confirm.getByRole("button", { name: "Remove", exact: true }).click();

    // Assert: focus lands on the page's view, since the row it came from is gone.
    await expect(confirm).toBeHidden();
    await expect(names(main)).toHaveText(["Google Cloud CLI", "ACME_API_KEY", "Supabase"]);
    await expect(main.getByRole("region", { name: "All connectors view" })).toBeFocused();
    expect(supervisor.posts.map((post) => [post.path, post.token, post.body])).toEqual([
      ["/api/connectors/remove", "connectors-proof", { level: "goblin", project: "acme", task: "cg-touch", generation: "cg-touch-1", connection: "failed:acme-docs" }],
    ]);
  });

  test(`Remove of a goblin's server still starting names its task record and posts the pending item, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.view.goblins[0].items.push(item("goblin", "loaded", "mcp", "acme-wiki", "not_checked", { id: "pending:acme-wiki", source: "its session record" }));
    const main = await open(page, supervisor, width);

    // Act: the fifth in trouble is found by searching.
    await main.getByRole("searchbox", { name: "Search connectors" }).fill("acme wiki");
    await main.getByRole("button", { name: "More for Acme Wiki, Zeke - Touch Wrangler in acme" }).click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    const confirm = page.getByRole("dialog", { name: "Remove Acme Wiki?" });
    await expect(confirm).toContainText("Takes acme-wiki out of the task record of Zeke - Touch Wrangler in acme");
    await confirm.getByRole("button", { name: "Remove", exact: true }).click();

    // Assert
    await expect(confirm).toBeHidden();
    await expect(main.locator(".connector-nothing")).toContainText("Nothing matched “acme wiki”");
    expect(supervisor.posts.map((post) => [post.path, post.body])).toEqual([
      ["/api/connectors/remove", { level: "goblin", project: "acme", task: "cg-touch", generation: "cg-touch-1", connection: "pending:acme-wiki" }],
    ]);
  });

  test(`Remove from a connector's detail view asks the same question, goes back to the list once it is done, and posts the one item, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);
    await attention(main).getByRole("button", { name: ZEKE_ACME_DOCS, exact: true }).click();
    const detail = main.getByRole("article", { name: "Acme Docs" });

    // Act
    await detail.getByRole("button", { name: "Remove " + ZEKE_ACME_DOCS }).click();
    const confirm = page.getByRole("dialog", { name: "Remove Acme Docs?" });
    await expect(confirm).toContainText("Takes acme-docs out of the task record of Zeke - Touch Wrangler in acme");
    await confirm.getByRole("button", { name: "Cancel" }).click();

    // Assert: Cancel leaves the detail view open, its Remove focused again.
    await expect(detail).toBeVisible();
    await expect(detail.getByRole("button", { name: "Remove " + ZEKE_ACME_DOCS })).toBeFocused();
    expect(supervisor.posts).toEqual([]);

    // Act
    await detail.getByRole("button", { name: "Remove " + ZEKE_ACME_DOCS }).click();
    await page.getByRole("dialog", { name: "Remove Acme Docs?" }).getByRole("button", { name: "Remove", exact: true }).click();

    // Assert: there is nothing left to show of it, so the page goes back to the list, which no longer holds it.
    await expect(detail).toBeHidden();
    await expect(names(main)).toHaveText(["Google Cloud CLI", "ACME_API_KEY", "Supabase"]);
    await expect(main.getByRole("region", { name: "All connectors view" })).toBeFocused();
    expect(supervisor.posts.map((post) => [post.path, post.body])).toEqual([
      ["/api/connectors/remove", { level: "goblin", project: "acme", task: "cg-touch", generation: "cg-touch-1", connection: "failed:acme-docs" }],
    ]);
  });

  test(`a removal that empties Needs a look says so in its place and moves the focus there, at ${width}px`, async ({ page }) => {
    // Arrange: Acme Docs is the only item in trouble.
    const supervisor = fleet();
    supervisor.view.machine.items = supervisor.view.machine.items.filter((each) => each.status !== "not_checked" && each.status !== "everywhere");
    supervisor.view.projects = supervisor.view.projects.filter((project) => project.name !== "globex");
    const main = await open(page, supervisor, width);
    if (width === 1440) await main.getByRole("navigation", { name: "Where connectors live" }).getByRole("button", { name: /^Needs a look/ }).click();
    else await attention(main).getByRole("button", { name: /^Show all/ }).click();

    // Act
    await chooseRemove(page, main, ZEKE_ACME_DOCS);
    await page.getByRole("dialog", { name: "Remove Acme Docs?" }).getByRole("button", { name: "Remove", exact: true }).click();

    // Assert
    await expect(main.getByText("Nothing needs a look.", { exact: true })).toBeVisible();
    await expect(main.getByRole("region", { name: "Needs a look view" })).toBeFocused();
    if (width === 1440) await expect(main.getByRole("navigation", { name: "Where connectors live" }).getByRole("button", { name: /^Needs a look/ })).toHaveCount(0);
  });

  test(`a Remove the supervisor refuses says why in the question, with nothing changed, and the row stays, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    supervisor.refuses = "The vault already holds another value under ACME_API_KEY, so removing it here would lose this one. Nothing was removed.";
    const main = await open(page, supervisor, width);

    // Act
    await chooseRemove(page, main, "ACME_API_KEY, This PC");
    const confirm = page.getByRole("dialog", { name: "Remove ACME_API_KEY?" });
    await confirm.getByRole("button", { name: "Remove", exact: true }).click();

    // Assert
    await expect(confirm.getByRole("alert")).toHaveText("Nothing changed: " + supervisor.refuses);
    await expect(confirm.getByRole("button")).toHaveText(["Close"]);
    await confirm.getByRole("button", { name: "Close" }).click();
    await expect(confirm).toBeHidden();
    await expect(names(main)).toHaveText(ALL);
    expect(supervisor.posts.map((post) => post.path)).toEqual(["/api/connectors/remove"]);
  });

  test(`an item Code Goblins does not declare says where it lives with only Close, and posts nothing, at ${width}px`, async ({ page }) => {
    // Arrange
    const supervisor = fleet();
    const main = await open(page, supervisor, width);

    // Act
    await chooseRemove(page, main, "Google Cloud CLI, This PC");
    const confirm = page.getByRole("dialog", { name: "Remove Google Cloud CLI?" });

    // Assert
    await expect(confirm).toContainText("Code Goblins does not declare Google Cloud CLI, read from gcloud auth list, so Remove leaves it: change it where it lives.");
    await expect(confirm.getByRole("button")).toHaveText(["Close"]);
    await confirm.getByRole("button", { name: "Close" }).click();
    await expect(names(main)).toHaveText(ALL);
    expect(supervisor.posts).toEqual([]);
  });

  test(`a row offers Remove only where it has something to do: a service it takes out of auth.json, not a server of the repository, at ${width}px`, async ({ page }) => {
    // Arrange
    const main = await open(page, fleet(), width);
    if (width === 1440) await main.getByRole("navigation", { name: "Where connectors live" }).getByRole("button", { name: "acme, 3", exact: true }).click();
    else await main.getByRole("region", { name: "Projects", exact: true }).getByRole("button", { name: "acme", exact: true }).click();
    const connectors = main.getByRole("region", { name: "Connectors", exact: true });

    // Act: the service.
    await connectors.getByRole("button", { name: "More for GitHub" }).click();

    // Assert
    await expect(page.getByRole("menuitem")).toHaveText(["Refresh", "Remove"]);
    await page.keyboard.press("Escape");

    // Act: the server its repository declares, a quiet row with nothing to remove.
    await connectors.getByRole("button", { name: "More for Supabase" }).nth(1).click();

    // Assert
    await expect(page.getByRole("menuitem")).toHaveText(["Refresh"]);
  });
}
