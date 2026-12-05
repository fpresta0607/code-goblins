import { expect, test, type Page } from "./site";

// The goblins' short loops (#3354): each is one sheet of eight pictures in a
// row, rendered from the 3D model at the goblin's size and at twice it, that
// CSS plays one picture after another at five a second. A crew goblin's still
// is one picture, a loop held at rest or on a screen set to reduce motion
// shows its first picture, and nothing still runs an animation.
const LOOPS = [
  { loop: "ceo-working", size: 96 },
  { loop: "ceo-demon", size: 96 },
  ...["builder", "reviewer", "tester"].flatMap((goblin) => [
    { loop: goblin + "-working", size: 40 },
    { loop: goblin + "-demon", size: 40 },
  ]),
];
const STILLS = ["builder-still", "reviewer-still", "tester-still"];

const picture = (page: Page) => page.locator(".goblin-loop");

// Opens the fixture at the address's query and returns the goblin pictures the
// browser fetches for it, as they come.
async function open(page: Page, query: string) {
  const sheets: string[] = [];
  page.on("request", (request) => {
    const { pathname } = new URL(request.url());
    if (pathname.startsWith("/assets/goblin-") && pathname.endsWith(".webp")) sheets.push(pathname);
  });
  await page.goto("/tests/fixtures/goblin-loop.html" + query);
  return sheets;
}

// The share of the room the sheet slides in that the picture stands at, at
// each moment the loop is paused on, as the browser reads it back.
function positionsAt(page: Page, moments: number[]) {
  return picture(page).evaluate((node, times) => {
    const [animation] = node.getAnimations();
    animation.pause();
    return times.map((time) => {
      animation.currentTime = time;
      return parseFloat(getComputedStyle(node).backgroundPositionX);
    });
  }, moments);
}

for (const { loop, size } of LOOPS) {
  test(`the ${loop} loop steps through its eight pictures at five a second`, async ({ page }) => {
    const sheets = await open(page, "?loop=" + loop);

    await expect(picture(page)).toHaveCSS("width", size + "px");
    await expect(picture(page)).toHaveCSS("animation-name", "goblin-loop-play");
    await expect(picture(page)).toHaveCSS("animation-duration", "1.6s");
    // Each picture shows for a fifth of a second, a little after its start.
    const positions = await positionsAt(page, [0, 1, 2, 3, 4, 5, 6, 7].map((index) => index * 200 + 20));
    expect(positions.map((position) => Math.round(position * 7 / 100))).toEqual([0, 1, 2, 3, 4, 5, 6, 7]);
    await expect.poll(() => sheets).toEqual([`/assets/goblin-${loop}-${size}.webp`]);
  });

  test(`the ${loop} loop held at rest shows its first picture and plays nothing`, async ({ page }) => {
    const sheets = await open(page, `?loop=${loop}&rest`);

    await expect(picture(page)).toHaveCSS("width", size + "px");
    await expect(picture(page)).toHaveCSS("background-position", "0% 0%");
    await expect(picture(page)).toHaveCSS("animation-name", "none");
    await expect.poll(() => sheets).toEqual([`/assets/goblin-${loop}-${size}.webp`]);
    expect(await page.evaluate(() => document.getAnimations().length)).toBe(0);
  });

  test(`on a screen set to reduce motion the ${loop} loop stands on its first picture`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    const sheets = await open(page, "?loop=" + loop);

    await expect(picture(page)).toHaveCSS("width", size + "px");
    await expect(picture(page)).toHaveCSS("background-position", "0% 0%");
    await expect(picture(page)).toHaveCSS("animation-name", "none");
    await expect.poll(() => sheets).toEqual([`/assets/goblin-${loop}-${size}.webp`]);
    expect(await page.evaluate(() => document.getAnimations().length)).toBe(0);
  });
}

for (const still of STILLS) {
  test(`a crew goblin's ${still} is one picture with nothing playing`, async ({ page }) => {
    const sheets = await open(page, "?loop=" + still);

    await expect(picture(page)).toHaveCSS("width", "40px");
    await expect(picture(page)).toHaveCSS("background-size", "100% 100%");
    await expect(picture(page)).toHaveCSS("animation-name", "none");
    await expect.poll(() => sheets).toEqual([`/assets/goblin-${still}-40.webp`]);
    expect(await page.evaluate(() => document.getAnimations().length)).toBe(0);
  });
}

test.describe("on a sharp screen", () => {
  test.use({ deviceScaleFactor: 2 });

  for (const { loop, size } of [LOOPS[0], LOOPS[2]]) {
    test(`draws the ${loop} loop from its sheet at twice the size`, async ({ page }) => {
      const sheets = await open(page, "?loop=" + loop);

      await expect.poll(() => sheets).toEqual([`/assets/goblin-${loop}-${size * 2}.webp`]);
    });
  }
});

test("each loop's sheets hold eight pictures across, and each still one, at their sizes", async ({ page }) => {
  await open(page, "?loop=ceo-working");

  const sheets = [...LOOPS.map(({ loop, size }) => ({ name: loop, size, count: 8 })), ...STILLS.map((name) => ({ name, size: 40, count: 1 }))]
    .flatMap(({ name, size, count }) => [1, 2].map((scale) => ({ path: `/assets/goblin-${name}-${size * scale}.webp`, count, size: size * scale })));
  const shapes = await page.evaluate((all) => Promise.all(all.map(async ({ path, count }) => {
    const image = new Image();
    image.src = path;
    await image.decode();
    return [image.naturalWidth / count, image.naturalHeight];
  })), sheets);

  expect(shapes).toEqual(sheets.map(({ size }) => [size, size]));
});

for (const width of [375, 768, 1440]) {
  test(`at ${width} px every goblin's loops play side by side and only the playing ones run`, async ({ page }, testInfo) => {
    await page.setViewportSize({ width, height: 900 });
    const sheets = await open(page, "");

    await expect(page.locator(".goblin-loop")).toHaveCount(15);
    await expect.poll(() => new Set(sheets).size).toBe(12);
    // The four working loops and the four in demon time play. The stills and
    // the loops held at rest run nothing.
    expect(await page.evaluate(() => document.getAnimations().length)).toBe(8);
    await testInfo.attach(`goblin-loops-${width}`, { body: await page.screenshot({ fullPage: true }), contentType: "image/png" });
  });
}
