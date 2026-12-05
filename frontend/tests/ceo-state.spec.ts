import { expect, test, type Page } from "./site";

// The CEO shows his state as one picture of a sheet rendered from his 3D
// model, three pictures across and two down, at 96 px and at 192 px for
// sharp screens (#3054). He stands still: a change of state only swaps the
// picture, until his 3D loops come (#3354).
// Each position is as the browser reads it back, a zero in pixels.
const STATES = [
  { state: "idle", position: "0px 0px" },
  { state: "thinking", position: "50% 0px" },
  { state: "working", position: "100% 0px" },
  { state: "waiting", position: "0px 100%" },
  { state: "done", position: "50% 100%" },
  { state: "failed", position: "100% 100%" },
];

const picture = (page: Page) => page.locator(".ceo-state");

// Opens the picture in a state and returns the sheets the browser fetches
// for it, as they come. The page notes each move by name as it starts, so a
// move a loaded runner ends before the test looks would still be seen.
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

for (const { state, position } of STATES) {
  test(`a change to ${state} only swaps the picture, and he stands still`, async ({ page }) => {
    // Arrange
    await open(page, state === "idle" ? "working" : "idle");

    // Act
    await page.getByRole("button", { name: state, exact: true }).click();

    // Assert
    await expect(picture(page)).toHaveCSS("background-position", position);
    await expect(picture(page)).toHaveCSS("animation-name", "none");
    expect(await startedMoves(page)).toEqual([]);
  });
}
