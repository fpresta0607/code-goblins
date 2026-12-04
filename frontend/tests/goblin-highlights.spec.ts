import { readFileSync } from "node:fs";
import { expect, test, type Page } from "./site";
import { at, GOBLIN, OTHER, open, snapshot, typed } from "./session-board";

// What the goblins make and look at reaches the CEO's chat on Home, grouped by
// goblin, above the CEO's own conversation (#3409). The supervisor's list of
// each goblin's screened pictures (/api/highlights) and the route each picture
// is read back from are played here, with the board's own goblin pictures.
test.use({ opensOnBoard: false });

const CEO = { id: "ceo-1", native_id: "n-ceo", harness: "claude", role: "ceo", task_id: "", generation: "ceo-g1", phase: "working" };
const board = snapshot({ ceo_session: CEO.id, sessions: [CEO], tasks: [GOBLIN, { ...OTHER, phase: "review" }] });
const ZEKE = GOBLIN.goblin_name + " - " + GOBLIN.goblin_title;
const IVY = OTHER.goblin_name + " - " + OTHER.goblin_title;
const FILES: Record<string, string> = { z4: "goblin-workshop.webp", z3: "goblin-personas.webp", z2: "goblin-specialists.webp", z1: "goblin-babies.png", i1: "goblin-app.png" };
const picture = (id: string, name: string) => ({ id, tool: "Read", name, at });
// Zeke made four pictures and Ivy one, each group newest first, Zeke's group
// first since its newest picture is the newer.
const LISTED = { goblins: [
  { task: GOBLIN.id, generation: GOBLIN.generation, conversation: "zeke-conversation", pictures: [picture("z4", "after-phone.png"), picture("z3", "after-tablet.png"), picture("z2", "before-phone.png"), picture("z1", "concept.png")] },
  { task: OTHER.id, generation: OTHER.generation, conversation: "ivy-conversation", pictures: [picture("i1", "settings-layout.png")] },
] };

// serve plays the supervisor: the list, only to the board's token, and each
// picture from its goblin's conversation by the route its own chat reads it
// from. It returns how many times the list was read, and the list it serves,
// which a test can change. Its routes stand over the
// board's fixture's own, which answer every other /api/ request, so the board
// opens and then loads again with them.
async function serve(page: Page, listed: object = LISTED) {
  const reads = { count: 0, listed };
  await page.route((url) => url.pathname === "/api/highlights", (route) => {
    reads.count++;
    const isOurs = new URL(route.request().url()).searchParams.get("token") === "fixture";
    return route.fulfill(isOurs ? { json: reads.listed } : { status: 403, json: { error: "refused" } });
  });
  await page.route((url) => url.pathname === "/api/messages" && url.searchParams.has("picture"), (route) => {
    const query = new URL(route.request().url()).searchParams;
    const file = FILES[query.get("picture") ?? ""];
    const owner = query.get("task") === GOBLIN.id ? "zeke-conversation" : query.get("task") === OTHER.id ? "ivy-conversation" : "";
    if (query.get("token") !== "fixture" || !file || query.get("conversation") !== owner) return route.fulfill({ status: 404, json: { error: "No such picture is kept" } });
    return route.fulfill({ body: readFileSync("public/assets/" + file), contentType: file.endsWith(".png") ? "image/png" : "image/webp" });
  });
  return reads;
}

async function openServed(page: Page, listed: object = LISTED) {
  const relay = await open(page, board);
  const reads = await serve(page, listed);
  await page.reload();
  await expect(conversation(page)).toContainText("Read the brief");
  return { relay, reads };
}

const home = (page: Page) => page.getByRole("complementary", { name: "Home" });
const conversation = (page: Page) => home(page).getByRole("log", { name: "Messages of CEO" });
const shelf = (page: Page) => home(page).getByRole("region", { name: "From the goblins" });
const group = (page: Page, name: string) => shelf(page).getByRole("listitem", { name, exact: true });
const isDrawn = (image: HTMLImageElement) => image.complete && image.naturalWidth > 0;

// At 375 px the CEO's chat fills the phone and at 1440 px the desk, so the
// shelf's room comes from the conversation, which stays the taller; at 768 px
// the pane grows from its least, so the shelf brings its own room and the
// conversation keeps what it had.
for (const { width, height, isPaneGrown } of [
  { width: 375, height: 812, isPaneGrown: false },
  { width: 768, height: 1024, isPaneGrown: true },
  { width: 1440, height: 900, isPaneGrown: false },
]) {
  test(`at ${width} px a goblin's pictures reach the CEO's chat under its group, with its name, task, status and a line on the newest, and the conversation keeps its room`, async ({ page }, testInfo) => {
    // Arrange: the chat with no goblin picture yet.
    await page.setViewportSize({ width, height });
    const { reads } = await openServed(page, { goblins: [] });
    await expect.poll(() => reads.count).toBeGreaterThan(0);
    const bare = (await conversation(page).boundingBox())!;

    // Act: the goblins' pictures arrive at the next read.
    reads.listed = LISTED;
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));

    // Assert: one group per goblin, Zeke's first.
    await expect(shelf(page).getByRole("listitem")).toHaveCount(2);
    await expect(shelf(page).getByRole("listitem").first()).toHaveAccessibleName(ZEKE);
    const zeke = group(page, ZEKE);
    await expect(zeke).toContainText(ZEKE);
    await expect(zeke).toContainText("Swipes scroll the phone terminal");
    await expect(zeke).toContainText("Working");
    await expect(zeke.locator(".highlight-line")).toHaveText("Read after-phone.png");
    await expect(group(page, IVY)).toContainText("In review");

    // Assert: drawn as a chat row draws its pictures, three and the rest
    // counted, each read back.
    const thumbnails = zeke.locator(".call-pictures .call-picture:not(.more) img");
    await expect(thumbnails).toHaveCount(3);
    for (const image of await thumbnails.all()) await expect.poll(() => image.evaluate(isDrawn), { timeout: 15_000 }).toBe(true);
    await expect(zeke.getByRole("button", { name: "Open 1 more picture" })).toBeVisible();

    // Assert: the shelf fits, scrolls no page sideways and leaves the
    // conversation its room.
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    const [held, talk] = await Promise.all([shelf(page).boundingBox(), conversation(page).boundingBox()]);
    expect(held!.height).toBeLessThan(200);
    expect(held!.y + held!.height).toBeLessThanOrEqual(talk!.y + 1);
    expect(talk!.height).toBeGreaterThanOrEqual(isPaneGrown ? bare.height - 1 : held!.height);
    await page.screenshot({ path: testInfo.outputPath(`ceo-pane-${width}.png`) });
  });
}

test("a click opens the chat's own viewer on the picture, stepping through every picture on the shelf", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  await openServed(page);

  // Act
  await group(page, ZEKE).getByRole("button", { name: "Open picture 1 of 4, Read" }).click();

  // Assert
  const viewer = page.getByRole("dialog", { name: "Pictures" });
  await expect(viewer.getByRole("status")).toHaveText("1 of 5");
  await viewer.getByRole("button", { name: "Next picture" }).click();
  await expect(viewer.getByRole("status")).toHaveText("2 of 5");
  await page.keyboard.press("Escape");
  await expect(viewer).toHaveCount(0);
});

test("a picture open in the viewer stays open when a later read no longer lists it, as when its goblin made a newer one", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  const { reads } = await openServed(page);
  await group(page, IVY).getByRole("button", { name: "Open picture 1 of 1, Read" }).click();
  const viewer = page.getByRole("dialog", { name: "Pictures" });
  await expect(viewer.getByRole("status")).toHaveText("5 of 5");

  // Act: Ivy's group goes, and coming back to the tab reads the list again.
  reads.listed = { goblins: [LISTED.goblins[0]] };
  const before = reads.count;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await expect.poll(() => reads.count).toBeGreaterThan(before);

  // Assert
  await expect(viewer.getByRole("status")).toHaveText("5 of 5");
  await page.keyboard.press("Escape");
  await expect(group(page, IVY)).toHaveCount(0);
});

test("a picture raises no card, asks nothing and types nothing into the CEO's session", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });
  // What the board sent other than reads. A report of a read the fixture
  // does not answer, such as the CEO's commands, is the board's own and is
  // left out; one about the shelf's reads is kept.
  const sent: string[] = [];
  page.on("request", (request) => {
    if (request.method() === "GET") return;
    const path = new URL(request.url()).pathname;
    const where = path === "/api/ceo/report" ? String((request.postDataJSON() as { where?: unknown }).where) : "";
    if (path === "/api/announce" || (where && !/highlights|picture/.test(where))) return;
    sent.push(request.method() + " " + path + (where && " " + where));
  });

  // Act
  const { relay, reads } = await openServed(page);
  await expect(group(page, ZEKE)).toBeVisible();
  await group(page, ZEKE).getByRole("button", { name: "Open picture 1 of 4, Read" }).click();
  await page.keyboard.press("Escape");

  // Assert
  expect(reads.count).toBeGreaterThan(0);
  expect(typed(relay)).toBe("");
  expect(sent, "the board sent nothing for the pictures").toEqual([]);
  await expect(page.getByRole("button", { name: /waiting on you/ })).toHaveCount(0);
  await expect(conversation(page).locator("[data-message]")).toHaveCount(2);
});

test("the shelf folds to one line and stays folded once the board opens again", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 375, height: 812 });
  await openServed(page);
  const head = shelf(page).getByRole("button", { name: /From the goblins/ });

  // Act
  await head.click();

  // Assert
  await expect(head).toHaveAttribute("aria-expanded", "false");
  await expect(shelf(page).getByRole("listitem")).toHaveCount(0);
  expect((await shelf(page).boundingBox())!.height).toBeLessThan(56);
  await page.reload();
  await expect(shelf(page).getByRole("button", { name: /From the goblins/ })).toHaveAttribute("aria-expanded", "false");
});

test("with no goblin picture to show the CEO's chat has no shelf", async ({ page }) => {
  // Arrange
  await page.setViewportSize({ width: 1440, height: 900 });

  // Act
  const { reads } = await openServed(page, { goblins: [] });
  await expect.poll(() => reads.count).toBeGreaterThan(0);

  // Assert
  await expect(shelf(page)).toHaveCount(0);
});
