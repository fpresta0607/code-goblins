import { expect, test, type Page } from "./site";

const GB = 2 ** 30;
const MB = 2 ** 20;
const tasks = [{ id: "polish-settings", title: "Polish settings", project: "example", phase: "queued", brief: true, verified: false }];
const machine = { total: 32 * GB, commit_limit: 48 * GB, floor: 4 * GB, next: 5 * GB, pool_line: 7.5 * GB, pool_growth: [] };

// One reading of every meter in the box: free memory and free commit, what
// the kernel's pools hold, free disk, the share of the performance cores
// free, the GPU's own memory in use and how long a file access on C: took,
// past its 1 s line.
interface Reading { available: number; commit: number; pools: number; disk: number; cpu: number; gpuUsed: number; fileAccess: number }
const READING: Reading = { available: 9.4 * GB, commit: 20 * GB, pools: GB, disk: 331.3 * GB, cpu: 0.55, gpuUsed: 2 * GB, fileAccess: 1200 };
// The next reading, every meter in it moved far enough to pass through
// readings between.
const MOVED: Reading = { available: 5.2 * GB, commit: 18 * GB, pools: 3 * GB, disk: 200 * GB, cpu: 0.1, gpuUsed: 6 * GB, fileAccess: 1800 };

const snapshot = (revision: number, reading: Reading) => ({
  instance: "steady-meters-fixture", revision, healthy: true, ceo_runs: true, attention: [], tasks,
  memory: { ...machine, available: reading.available, commit_available: reading.commit, paged_pool: reading.pools / 2, nonpaged_pool: reading.pools / 2 },
  disk: { drive: "C:", total: 953 * GB, floor: 15 * GB, wake: 10 * GB, free: reading.disk, drives: [{ drive: "C:", total: 953 * GB, free: reading.disk }] },
  processors: { performance_cores: 6, efficiency_cores: 4, efficiency_free: 0, next: 0.25, busiest: [], free: reading.cpu },
  gpu: { adapters: [{ name: "NVIDIA GeForce RTX 5060 Laptop GPU", memory: 8 * GB, memory_used: reading.gpuUsed }] },
  resources: { at: "2026-12-03T22:00:00Z", measures: [{ key: "file-access:C:", name: "File access on C:", unit: "ms", value: reading.fileAccess, line: 1000, is_floor: false, is_over: true,
    since: "2026-12-03T21:55:00Z", worst: 1800, holds: "every git and file step of the goblins and the gate on C:", unread: "" }] },
});

// board opens the board on the first reading and returns how to publish the
// next, as the supervisor's stream does.
async function board(page: Page): Promise<(revision: number, reading: Reading) => Promise<void>> {
  await page.addInitScript((first) => {
    class SnapshotSource extends EventTarget {
      onerror: (() => void) | null = null;
      private publish = (event: Event) => {
        if (event instanceof CustomEvent) this.dispatchEvent(new MessageEvent("snapshot", { data: JSON.stringify(event.detail) }));
      };
      constructor() {
        super();
        window.addEventListener("fixture-snapshot", this.publish);
        queueMicrotask(() => this.publish(new CustomEvent("fixture-snapshot", { detail: first })));
      }
      close() { window.removeEventListener("fixture-snapshot", this.publish); }
    }
    Object.defineProperty(window, "EventSource", { value: SnapshotSource });
  }, snapshot(1, READING));
  await page.route("**/api/**", (route) => route.fulfill({ status: 404, json: { error: "No fixture for this resource" } }));
  await page.goto("/");
  await page.evaluate(() => document.fonts.ready);
  await expect(meters(page).getByRole("group", { name: "GPU" })).toBeVisible();
  return (revision, reading) => page.evaluate((detail) => { window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail })); }, snapshot(revision, reading));
}

const meters = (page: Page) => page.getByRole("region", { name: "Tasks", exact: true }).getByRole("group", { name: "Memory" });

// The meters in the box, in the order memory, pools, disk, CPU, GPU and the
// watch's measure past its line, as selectors inside the memory meter's box.
const ROWS = [":scope", '[aria-label="Held by Windows"]', ".disk-drive", '[aria-label="CPU"]', '[aria-label="GPU"]', '[aria-label="File access on C:"]'];

// readFrames publishes the next snapshot and reads each row's line and fill at
// every frame for a second: the different ones each showed, in order.
async function readFrames(page: Page, rows: string[], next: object): Promise<{ texts: string[]; fills: string[] }[]> {
  return meters(page).evaluate(async (box, { rows, next }) => {
    const frames: { text: string; fill: string }[][] = [];
    const read = () => frames.push(rows.map((row) => {
      const meter = row === ":scope" ? box : box.querySelector(row)!;
      return { text: meter.querySelector(":scope > .memory-line")!.textContent ?? "", fill: meter.querySelector(":scope > .memory-bar .memory-fill")!.getBoundingClientRect().width.toFixed(1) };
    }));
    read();
    window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next }));
    const began = performance.now();
    while (performance.now() - began < 1000) {
      await new Promise(requestAnimationFrame);
      read();
    }
    return rows.map((_, index) => ({ texts: [...new Set(frames.map((frame) => frame[index].text))], fills: [...new Set(frames.map((frame) => frame[index].fill))] }));
  }, { rows, next });
}

// The Overlord, 2026-12-03: "Memory diagnostic not smooth? Are they read in
// ram natively to show stream clean stats? Also memory "commit free" print
// shows cause jitter" (#3393).
for (const width of [1707, 390]) {
  test.describe(`at ${width}px`, () => {
    test.use({ viewport: { width, height: 1100 } });

    test("the memory line keeps one size and place as memory and commit take turns being the tighter", async ({ page }) => {
      // Arrange
      const publish = await board(page);
      const line = meters(page).locator(":scope > .memory-line");
      await expect(line).toHaveText("Memory free9.4 GB");
      const measure = () => line.evaluate((element) => {
        const box = (part: Element) => { const rect = part.getBoundingClientRect(); return [rect.left, rect.top, rect.width, rect.height].map(Math.round); };
        const label = element.querySelector(":scope > span")!, value = element.querySelector(":scope > strong")!.getBoundingClientRect();
        const words = document.createRange();
        words.selectNodeContents(label);
        return { line: box(element), label: box(label), wordsTop: Math.round(words.getBoundingClientRect().top), valueTop: Math.round(value.top), valueRight: Math.round(value.right) };
      });
      const before = await measure();

      // Act: commit becomes the tighter, and then memory again.
      await publish(2, { ...READING, commit: 2.5 * GB });
      await expect(line).toHaveText("Commit free2.5 GB");
      const commit = await measure();
      await expect(meters(page).locator(":scope > .memory-bar")).toHaveAttribute("data-tip", / Commit is memory plus page file, the tighter of the two now\./);
      await publish(3, READING);
      await expect(line).toHaveText("Memory free9.4 GB");
      const after = await measure();

      // Assert: the label's words sit on its number's row, and the line keeps
      // its size and place.
      for (const measured of [before, commit, after]) expect(Math.abs(measured.wordsTop - measured.valueTop), `the words at ${measured.wordsTop}, the number at ${measured.valueTop}`).toBeLessThanOrEqual(1);
      expect(commit).toEqual(before);
      expect(after).toEqual(before);
    });
  });
}

test.describe("in the Overlord's window, 1707 px wide", () => {
  test.use({ viewport: { width: 1707, height: 1067 } });

  for (const motion of ["no-preference", "reduce"] as const) {
    test(motion === "reduce" ? "with reduced motion a new reading shows at once" : "a new reading moves every meter's number and bar through the readings between", async ({ page }) => {
      // Arrange
      await page.emulateMedia({ reducedMotion: motion });
      await board(page);
      await expect(meters(page).locator('[aria-label="GPU"] .memory-line')).toHaveText("GPU memory free6.0 of 8.0 GB");

      // Act: the next reading arrives, and each meter's line and fill are
      // read at every frame for a second.
      const seen = await readFrames(page, ROWS, snapshot(2, MOVED));

      // Assert: with motion each passes through at least one reading
      // between; with reduced motion each goes straight from one to the next.
      for (const [index, meter] of seen.entries()) {
        if (motion === "reduce") {
          expect(meter.texts, `${ROWS[index]}'s number`).toHaveLength(2);
          expect(meter.fills, `${ROWS[index]}'s fill`).toHaveLength(2);
        } else {
          expect(meter.texts.length, `${ROWS[index]}'s number went ${meter.texts.join(", ")}`).toBeGreaterThanOrEqual(3);
          expect(meter.fills.length, `${ROWS[index]}'s fill went ${meter.fills.join(", ")}`).toBeGreaterThanOrEqual(3);
        }
      }
    });
  }

  test("a reading that changes what a meter counts, commit for memory or another adapter, shows the new count at once", async ({ page }) => {
    // Arrange
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await board(page);
    await expect(meters(page).locator('[aria-label="GPU"] .memory-line')).toHaveText("GPU memory free6.0 of 8.0 GB");
    const adapters = [{ name: "NVIDIA GeForce RTX 5060 Laptop GPU", memory: 8 * GB, memory_used: 2 * GB }, { name: "AMD Radeon PRO W7900", memory: 48 * GB, memory_used: 40 * GB }];

    // Act: the next reading has commit the tighter, and an adapter with more
    // memory of its own than the one shown.
    const seen = await readFrames(page, [":scope", '[aria-label="GPU"]'], { ...snapshot(2, { ...READING, commit: 2.5 * GB }), gpu: { adapters } });

    // Assert: no reading between two counts of different things shows.
    expect(seen.map((meter) => meter.texts)).toEqual([["Memory free9.4 GB", "Commit free2.5 GB"], ["GPU memory free6.0 of 8.0 GB", "GPU memory free8.0 of 48.0 GB"]]);
    expect(seen.map((meter) => meter.fills.length), `fills went ${seen.map((meter) => meter.fills.join(", ")).join(" and ")}`).toEqual([2, 2]);
  });

  test("the same reading again, or a change too small to show, redraws nothing in the box", async ({ page }) => {
    // Arrange: frames come seldom and late, as on a busy machine, where a
    // reading's work runs after a frame began and joins it: each comes 50 ms
    // after it was asked for, timed when it began, 16 ms before it was asked
    // for and so before the reading it moves to arrived.
    await page.addInitScript(() => {
      window.requestAnimationFrame = (callback) => {
        const asked = performance.now();
        return window.setTimeout(() => callback(asked - 16), 50);
      };
      window.cancelAnimationFrame = (frame) => window.clearTimeout(frame);
    });
    const publish = await board(page);
    await expect(meters(page).locator(":scope > .memory-line")).toHaveText("Memory free9.4 GB");
    await meters(page).evaluate((box) => {
      const changes: string[] = [];
      new MutationObserver((records) => changes.push(...records.map((record) => `${record.type} ${record.attributeName ?? ""} in ${record.target.parentElement?.closest("[aria-label], .disk-drive")?.getAttribute("aria-label") ?? "the disk"}`)))
        .observe(box, { subtree: true, childList: true, attributes: true, characterData: true });
      Object.assign(window, { meterChanges: changes });
    });

    // Act: the same reading, then each meter a few megabytes or a fraction
    // of a percent off, none enough to change its number or a whole percent
    // of its bar.
    await publish(2, READING);
    await publish(3, { available: READING.available + 20 * MB, commit: READING.commit + 20 * MB, pools: READING.pools + 10 * MB, disk: READING.disk + 20 * MB, cpu: 0.552, gpuUsed: READING.gpuUsed - 10 * MB, fileAccess: READING.fileAccess + 1 });
    await page.waitForTimeout(1000);

    // Assert
    expect(await page.evaluate(() => (window as unknown as { meterChanges: string[] }).meterChanges)).toEqual([]);
  });
});
