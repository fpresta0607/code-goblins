import { expect, test, type Locator, type Page } from "./site";

// The CEO shows his state as one picture of a sheet rendered from his 3D
// model, three pictures across and two down, at 96 px and at 192 px for
// sharp screens. A change of state plays one short move, then he stays
// still, so at rest the board draws nothing for him (#3054).
// Each position is as the browser reads it back, a zero in pixels.
const STATES = [
  { state: "idle", position: "0px 0px", move: "ceo-state-settle" },
  { state: "thinking", position: "50% 0px", move: "ceo-state-settle" },
  { state: "working", position: "100% 0px", move: "ceo-state-settle" },
  { state: "waiting", position: "0px 100%", move: "ceo-state-settle" },
  { state: "done", position: "50% 100%", move: "ceo-state-bounce" },
  { state: "failed", position: "100% 100%", move: "ceo-state-shake" },
];

const picture = (page: Page) => page.locator(".ceo-state");

// Opens the picture in a state and returns the sheets the browser fetches
// for it, as they come. The page notes each move by name as it starts, so a
// move a loaded runner ends before the test looks is still seen.
async function open(page: Page, state: string) {
  const sheets: string[] = [];
  page.on("request", (request) => {
    const { pathname } = new URL(request.url());
    if (pathname.startsWith("/assets/goblin-ceo-states-")) sheets.push(pathname);
  });
  await page.addInitScript(() => {
    const startedMoves: string[] = [];
    Object.assign(window, { startedMoves });
    addEventListener("animationstart", (event) => startedMoves.push(event.animationName));
  });
  await page.goto("/tests/fixtures/ceo-state.html?state=" + state);
  await expect(picture(page)).toBeVisible();
  return sheets;
}

// The moves playing on the picture, by name.
function moves(element: Locator) {
  return element.evaluate((node) => node.getAnimations().map((animation) => animation instanceof CSSAnimation ? animation.animationName : animation.id));
}

// The moves that have started on the page, by name, in the order they started.
function startedMoves(page: Page) {
  return page.evaluate(() => (window as unknown as { startedMoves: string[] }).startedMoves);
}

for (const { state, position } of STATES) {
  test(`shows the ${state} picture from the sheet, still`, async ({ page }) => {
    const sheets = await open(page, state);

    await expect(picture(page)).toHaveClass(new RegExp(`\\bstate-${state}\\b`));
    await expect(picture(page)).toHaveCSS("background-position", position);
    await expect(picture(page)).toHaveCSS("width", "96px");
    await expect.poll(() => sheets).toEqual(["/assets/goblin-ceo-states-96.webp"]);
    await expect(picture(page)).toHaveCSS("animation-name", "none");
  });
}

test.describe("on a sharp screen", () => {
  test.use({ deviceScaleFactor: 2 });

  test("draws him from the 192 px sheet", async ({ page }) => {
    const sheets = await open(page, "idle");

    await expect.poll(() => sheets).toEqual(["/assets/goblin-ceo-states-192.webp"]);
  });
});

test("each sheet holds three pictures across and two down at its size", async ({ page }) => {
  await open(page, "idle");

  const sizes = await page.evaluate(() => Promise.all([96, 192].map(async (size) => {
    const image = new Image();
    image.src = `/assets/goblin-ceo-states-${size}.webp`;
    await image.decode();
    return [image.naturalWidth / 3, image.naturalHeight / 2];
  })));

  expect(sizes).toEqual([[96, 96], [192, 192]]);
});

for (const { state, position, move } of STATES) {
  test(`a change to ${state} plays one ${move.replace("ceo-state-", "")}, then he stays still`, async ({ page }) => {
    await open(page, state === "idle" ? "working" : "idle");

    await page.getByRole("button", { name: state, exact: true }).click();

    await expect(picture(page)).toHaveCSS("background-position", position);
    await expect.poll(() => startedMoves(page)).toEqual([move]);
    await expect.poll(() => moves(picture(page))).toEqual([]);
  });
}

test("a second change with the same move plays it again", async ({ page }) => {
  await open(page, "idle");

  await page.getByRole("button", { name: "thinking", exact: true }).click();
  await expect.poll(() => startedMoves(page)).toEqual(["ceo-state-settle"]);
  await expect.poll(() => moves(picture(page))).toEqual([]);
  await page.getByRole("button", { name: "working", exact: true }).click();

  await expect.poll(() => startedMoves(page)).toEqual(["ceo-state-settle", "ceo-state-settle"]);
});

test("on a screen set to reduce motion a change only swaps the picture", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await open(page, "idle");

  await page.getByRole("button", { name: "failed", exact: true }).click();

  await expect(picture(page)).toHaveCSS("background-position", "100% 100%");
  await expect(picture(page)).toHaveCSS("animation-name", "none");
});
