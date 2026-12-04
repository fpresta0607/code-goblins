import { expect, test, type Page } from "./site";

const GB = 2 ** 30;
const tasks = [{ id: "polish-settings", title: "Polish settings", project: "example", phase: "queued", brief: true, verified: false }];
const MEMORY_TOTAL = 32 * GB, HOME_SIZE = 953 * GB, DEV_DRIVE_SIZE = 200 * GB;
const machine = { total: MEMORY_TOTAL, commit_limit: 48 * GB, floor: 4 * GB, next: 5 * GB, pool_line: 7.5 * GB, pool_growth: [] };
const cores = { performance_cores: 6, efficiency_cores: 4, efficiency_free: 0, next: 0.25, busiest: [] };

// One reading of every resource pill: free memory, the kernel's pools, free
// disk on the home's drive and the Dev Drive, how free the CPU is and how much
// of the GPU's own memory is in use, beside the fill each pill should draw as
// a percent of its bar, or null for a pill whose range was not read and so
// draws no fill. CPU arrives as a share of its cores and GPU memory with its
// size, and a GPU with no memory of its own has no pill, so neither range is
// ever unknown.
interface Reading { memory: object; disk: object; processors: object; gpu: object; fills: (number | null)[] }

const reading = (memoryFree: number, pools: number, homeFree: number, devDriveFree: number, cpuFree: number, gpuUsed: number, fills: (number | null)[], sizes = { memory: MEMORY_TOTAL, home: HOME_SIZE, devDrive: DEV_DRIVE_SIZE }): Reading => ({
  memory: { ...machine, total: sizes.memory, commit_limit: sizes.memory ? machine.commit_limit : 0, available: memoryFree, commit_available: sizes.memory ? 48 * GB : 0, paged_pool: pools / 2, nonpaged_pool: pools / 2 },
  disk: { drive: "C:", free: homeFree, total: sizes.home, floor: 15 * GB, wake: 10 * GB, drives: [{ drive: "C:", free: homeFree, total: sizes.home }, { drive: "D:", free: devDriveFree, total: sizes.devDrive, dev_drive: true }] },
  processors: { ...cores, free: cpuFree },
  gpu: { adapters: [{ name: "NVIDIA GeForce RTX 5060 Laptop GPU", memory: 8 * GB, memory_used: gpuUsed * 8 * GB }] },
  fills,
});

// The Overlord, 2026-12-03: "memory free meters not accurate as far as dial
// visual compared to total ... 3.8 is literally a full bar all pill should be
// scaleld visually absed on range of resoruce". Each pill's fill is its
// figure's share of the resource's whole on this machine, and "low" is his
// reading of 3.8 GB free.
const readings: Record<string, Reading> = {
  empty: reading(0, 0, 0, 0, 0, 1, [0, 0, 0, 0, 0, 0]),
  low: reading(3.8 * GB, 3.2 * GB, 95.3 * GB, 12.6 * GB, 0.08, 0.75, [11.875, 10, 10, 6.3, 8, 25]),
  middle: reading(16 * GB, 16 * GB, 476.5 * GB, 100 * GB, 0.5, 0.5, [50, 50, 50, 50, 50, 50]),
  full: reading(MEMORY_TOTAL, MEMORY_TOTAL, HOME_SIZE, DEV_DRIVE_SIZE, 1, 0, [100, 100, 100, 100, 100, 100]),
  unknown: reading(3.8 * GB, 3.2 * GB, 95.3 * GB, 12.6 * GB, 0.5, 0.5, [null, null, null, null, 50, 50], { memory: 0, home: 0, devDrive: 0 }),
};

async function board(page: Page, machineReading: Reading) {
  const { memory, disk, processors, gpu } = machineReading;
  const snapshot = { instance: "resource-meter-scale-fixture", revision: 1, healthy: true, ceo_runs: true, attention: [], memory, disk, processors, gpu, tasks };
  await page.route("**/api/**", async (route) => {
    if (new URL(route.request().url()).pathname === "/api/events") {
      await route.fulfill({ contentType: "text/event-stream", body: `event: snapshot\ndata: ${JSON.stringify(snapshot)}\n\n` });
    } else {
      await route.fulfill({ status: 404, json: { error: "No fixture for this resource" } });
    }
  });
  await page.goto("/");
  await expect(page.locator(".board-column").first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  const meters = page.getByRole("region", { name: "Tasks", exact: true }).getByRole("group", { name: "Memory" });
  await expect(meters.getByRole("group", { name: "GPU" })).toBeVisible();
  return meters;
}

// Each pill's bar in the order memory, pools, each drive, CPU, GPU: how much
// of the bar its fill covers as a percent, or null when it draws none, and
// the tip the bar carries.
async function pills(meters: ReturnType<Page["getByRole"]>) {
  return meters.evaluate((box) => [...box.querySelectorAll<HTMLElement>(".memory-bar")].map((bar) => {
    const fill = bar.querySelector<HTMLElement>(".memory-fill");
    return { fill: fill ? fill.getBoundingClientRect().width / bar.getBoundingClientRect().width * 100 : null, tip: bar.dataset.tip ?? "" };
  }));
}

for (const width of [1440, 390]) {
  test.describe(`at ${width}px`, () => {
    test.use({ viewport: { width, height: 1100 } });

    for (const [name, machineReading] of Object.entries(readings)) {
      test(`every resource pill's fill is its share of the resource's range with ${name} readings`, async ({ page }, testInfo) => {
        // Arrange
        const meters = await board(page, machineReading);

        // Act
        const shown = await pills(meters);
        await meters.screenshot({ path: testInfo.outputPath(`pills-${name}-${width}.png`) });

        // Assert
        // A fill steps by whole percents rounded down, so a change too small
        // to see redraws nothing (#3393).
        expect(shown.map((pill) => pill.fill === null ? null : Math.round(pill.fill))).toEqual(machineReading.fills.map((fill) => fill === null ? null : Math.floor(fill)));
        for (const [index, pill] of shown.entries()) {
          if (machineReading.fills[index] === null) expect(pill.tip).toMatch(/was not read, so the bar shows no fill\./);
        }
      });
    }
  });
}
