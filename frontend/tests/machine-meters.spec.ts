import { expect, openTaskList, type Page, test } from "./site";

const GB = 2 ** 30;
const since = "2026-10-05T12:00:00Z";
const tasks = [
  { id: "polish-settings", title: "Polish settings", project: "example", phase: "queued", brief: true, verified: false, generation: "", since },
  { id: "working-one", title: "working-one", project: "example", phase: "working", verified: false, generation: "working-one-1", since },
];
const memory = { total: 32 * GB, commit_limit: 48 * GB, floor: 4 * GB, next: 5 * GB, available: 9.4 * GB, commit_available: 20 * GB, paged_pool: 0.6 * GB, nonpaged_pool: 0.4 * GB };
const disk = { drive: "C:", total: 953 * GB, floor: 15 * GB, wake: 10 * GB, free: 331.3 * GB, drives: [{ drive: "C:", total: 953 * GB, free: 331.3 * GB, dev_drive: false, error: "" }] };
// The Overlord's processor on 2026-10-09: six performance cores, four
// efficiency cores kept full by two programs outside the fleet.
const cores = { performance_cores: 6, efficiency_cores: 4, efficiency_free: 0, next: 0.25, busiest: [{ name: "WmiPrvSE", cores: 1.3 }, { name: "MsMpEng", cores: 0.85 }] };
// The performance cores with room for the next start, and under the mark at
// which the supervisor starts nothing by itself.
const states = {
  roomy: { ...cores, free: 0.55 },
  busy: { ...cores, free: 0.08, busiest: [{ name: "goblins", cores: 3 }, { name: "WmiPrvSE", cores: 1.3 }] },
};
// His graphics adapters on 2026-12-03: the Intel one borrows the machine's
// memory beside its own 128 MB, and the NVIDIA one has 7.7 GB of its own.
const gpu = {
  adapters: [
    { name: "Intel(R) Graphics", memory: 128 * 2 ** 20, memory_used: 0 },
    { name: "NVIDIA GeForce RTX 5060 Laptop GPU", memory: 8_282_701_824, memory_used: 2 * GB, busiest: "siqshift-desktop", busiest_memory: 1.5 * GB },
  ],
};
const tips = {
  roomy: "6 performance cores, 2.7 busy. 4 efficiency cores, 4 busy. Most used by WmiPrvSE (1.3 cores) and MsMpEng (0.9 cores). White mark: 1.5 cores free, where the next task starts by itself.",
  busy: "6 performance cores, 5.6 busy. 4 efficiency cores, 4 busy. Most used by goblins (3 cores) and WmiPrvSE (1.3 cores). White mark: 1.5 cores free, where the next task starts by itself.",
  gpu: "Intel(R) Graphics: 0.1 of 0.1 GB free. NVIDIA GeForce RTX 5060 Laptop GPU: 5.7 of 7.7 GB free, most held by siqshift-desktop (1.5 GB).",
};

async function board(page: Page, machine: object) {
  const snapshot = { instance: "machine-meters-fixture", revision: 1, healthy: true, ceo_runs: true, attention: [], memory, disk, ...machine, tasks };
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
  const column = page.getByRole("region", { name: "Tasks", exact: true });
  await expect(column.getByRole("group", { name: "Disk" })).toBeVisible();
  return column;
}

// The four meters' layout: each a row of its own in the memory meter's box,
// in the order memory, disk, CPU, GPU, every visible label at body size and
// the same look as disk's, nothing written under any bar, and nothing
// scrolling sideways or leaving the box. Disk's row holds a line and bar for
// each drive, so its bar is the one drive's here.
async function layout(column: ReturnType<Page["getByRole"]>) {
  return column.evaluate((tasks) => {
    const memoryBox = tasks.querySelector<HTMLElement>('[aria-label="Memory"]')!;
    const box = memoryBox.getBoundingClientRect();
    const rows = ["Disk", "CPU", "GPU"].map((name) => tasks.querySelector<HTMLElement>(`[aria-label="${name}"]`)!);
    const memoryBar = memoryBox.querySelector<HTMLElement>(":scope > .memory-bar")!;
    const bars = [memoryBar, ...rows.map((row) => row.querySelector<HTMLElement>(":scope > .memory-bar, :scope > .disk-drive > .memory-bar")!)];
    const look = (row: HTMLElement) => { const style = getComputedStyle(row); const line = getComputedStyle(row.querySelector(".memory-line")!); return [style.display, style.rowGap, style.paddingTop, style.borderTopWidth, line.fontSize, line.justifyContent].join(" "); };
    const tops = [memoryBar.getBoundingClientRect().bottom, ...rows.map((row) => row.getBoundingClientRect().top)];
    return {
      smallest: Math.min(...rows.flatMap((row) => [...row.querySelectorAll<HTMLElement>(".memory-line > *")]).map((element) => parseFloat(getComputedStyle(element).fontSize))),
      underABar: bars.map((bar) => bar.nextElementSibling && !bar.nextElementSibling.matches(".sr-only, .disk-meter") ? bar.nextElementSibling.className : "").filter(Boolean),
      barHeights: [...new Set(bars.map((bar) => bar.getBoundingClientRect().height))],
      barWidths: [...new Set(bars.map((bar) => Math.round(bar.getBoundingClientRect().width)))].length,
      sameLookAsDisk: rows.every((row) => look(row) === look(rows[0])),
      inOrderInTheMemoryBox: rows.every((row, index) => row.parentElement === memoryBox && row.getBoundingClientRect().top >= tops[index] && row.getBoundingClientRect().left >= box.left && row.getBoundingClientRect().right <= box.right && row.getBoundingClientRect().bottom <= box.bottom),
      overflows: memoryBox.scrollWidth > memoryBox.clientWidth || rows.some((row) => row.scrollWidth > row.clientWidth),
    };
  });
}

const clean = { smallest: 16, underABar: [], barHeights: [8], barWidths: 1, sameLookAsDisk: true, inOrderInTheMemoryBox: true, overflows: false };

// The Overlord's window: 2560 by 1600 at 150 percent, so 1707 CSS pixels
// wide. He asked on 2026-10-09 for "a meter bar for CPU and GPU as well ...
// clean no extra text below matching styling and layout of memory free and
// disk space in same container", and picked four stacked rows.
test.describe("in the Overlord's window, 1707 px wide", () => {
  test.use({ viewport: { width: 1707, height: 1067 }, deviceScaleFactor: 1.5 });

  for (const [state, processors] of Object.entries(states)) {
    for (const beside of ["as the board opens", "the CEO's Task view open beside the board"]) {
      test(`CPU and GPU are rows under disk in the same box, ${state === "roomy" ? "with room" : "under the mark"}, ${beside}`, async ({ page }, testInfo) => {
        // Arrange
        const column = await board(page, { processors, gpu });
        if (beside !== "as the board opens") {
          await page.keyboard.press("Control+Alt+1");
          await openTaskList(page);
          await expect(page.locator(".context-pane")).toBeVisible();
        }

        // Act
        const measured = await layout(column);
        await page.screenshot({ path: testInfo.outputPath(`meters-${state}-${beside === "as the board opens" ? "board" : "panel"}-1707.png`) });

        // Assert
        expect(measured).toEqual(clean);
        const cpu = column.getByRole("group", { name: "CPU" }), graphics = column.getByRole("group", { name: "GPU" });
        await expect(cpu.locator(".memory-line")).toHaveText(`CPU free${state === "roomy" ? "3.3" : "0.4"} of 6 P-cores`);
        await expect(cpu.locator(".memory-fill")).toHaveClass(new RegExp(state === "roomy" ? "ready" : "waiting"));
        await expect(cpu.locator(".memory-mark")).toHaveCount(1);
        await expect(cpu.locator(".memory-bar")).toHaveAttribute("data-tip", tips[state as keyof typeof states]);
        await expect(graphics.locator(".memory-line")).toHaveText("GPU memory free5.7 of 7.7 GB");
        await expect(graphics.locator(".memory-fill")).toHaveClass(/ready/);
        await expect(graphics.locator(".memory-mark")).toHaveCount(0);
        await expect(graphics.locator(".memory-bar")).toHaveAttribute("data-tip", tips.gpu);
      });
    }
  }

  test("a board that reads neither shows memory and disk as before", async ({ page }) => {
    // Act
    const column = await board(page, {});

    // Assert
    await expect(column.getByRole("group", { name: "Disk" })).toBeVisible();
    await expect(column.getByRole("group", { name: "CPU" })).toHaveCount(0);
    await expect(column.getByRole("group", { name: "GPU" })).toHaveCount(0);
  });

  // A snapshot carries no gpu on a machine with no graphics adapter, and an
  // adapter with no memory of its own, such as a virtual machine's, has no
  // gigabytes to show.
  for (const [machine, graphics] of [["no graphics adapter", undefined], ["an adapter with no memory of its own", { adapters: [{ name: "Virtual display adapter", memory: 0, memory_used: 0 }] }]] as const) {
    test(`a machine with ${machine} shows the CPU meter and no GPU meter`, async ({ page }) => {
      // Act
      const column = await board(page, { processors: states.roomy, gpu: graphics });

      // Assert
      await expect(column.getByRole("group", { name: "CPU" })).toBeVisible();
      await expect(column.getByRole("group", { name: "GPU" })).toHaveCount(0);
    });
  }
});

// The supervisor's watch of the machine on 2026-12-02: file access on C:
// past its 1-second line, free memory within its 6 GB line.
const stalled = { key: "file-access:C:", name: "File access on C:", unit: "ms", value: 130_400, line: 1000, is_over: true, since: "2026-12-02T21:37:00Z", worst: 130_400,
  holds: "every git and file step of the goblins and the gate on C:" };
const roomyMemory = { key: "memory", name: "Free memory and commit", unit: "GB", value: 9.1, line: 6, is_floor: true };

test.describe("the watch of the machine, in British time at UTC", () => {
  test.use({ viewport: { width: 1707, height: 1067 }, locale: "en-GB", timezoneId: "UTC" });

  test("a measure past its line is a red row of its own in the memory box, and one within its line shows none", async ({ page }) => {
    // Act
    const column = await board(page, { processors: states.roomy, gpu, resources: { at: "2026-12-02T21:40:00Z", measures: [roomyMemory, stalled] } });

    // Assert
    const crossed = column.getByRole("group", { name: "Memory", exact: true }).getByRole("group", { name: "File access on C:" });
    await expect(crossed.locator(".memory-line")).toHaveText("File access on C:2m10s");
    await expect(crossed.locator(".memory-fill")).toHaveClass(/under/);
    await expect(crossed.locator(".memory-mark")).toHaveCount(1);
    await expect(crossed.locator(".memory-bar")).toHaveAttribute("data-tip",
      "Past its 1.0 s line since 21:37, at worst 2m10s. It holds up every git and file step of the goblins and the gate on C:. White mark: the 1.0 s line.");
    await expect(crossed.locator(".memory-bar + :not(.sr-only)")).toHaveCount(0);
    await expect(column.getByRole("group", { name: "Free memory and commit" })).toHaveCount(0);
  });

  test("no row shows while every measure is within its line", async ({ page }) => {
    // Act
    const column = await board(page, { resources: { at: "2026-12-02T21:40:00Z", measures: [roomyMemory, { ...stalled, value: 0.1, is_over: false, since: "", worst: 0, holds: "" }] } });

    // Assert
    await expect(column.getByRole("group", { name: "Disk" })).toBeVisible();
    await expect(column.getByRole("group", { name: "File access on C:" })).toHaveCount(0);
    await expect(column.getByRole("group", { name: "Free memory and commit" })).toHaveCount(0);
  });

  test("a measure past its line still shows beside the disk meter while the board has no memory reading", async ({ page }) => {
    // Act
    const column = await board(page, { memory: null, resources: { at: "2026-12-02T21:40:00Z", measures: [roomyMemory, stalled] } });

    // Assert
    await expect(column.getByRole("group", { name: "Memory", exact: true })).toHaveCount(0);
    await expect(column.getByRole("group", { name: "File access on C:" }).locator(".memory-line")).toHaveText("File access on C:2m10s");
  });
});

test.describe("on a phone, 390 px wide", () => {
  test.use({ viewport: { width: 390, height: 900 } });

  test("the CPU and GPU meters stay inside the box", async ({ page }, testInfo) => {
    // Arrange
    const column = await board(page, { processors: states.busy, gpu });

    // Act
    const measured = await layout(column);
    await column.screenshot({ path: testInfo.outputPath("meters-busy-390.png") });

    // Assert
    expect(measured).toEqual(clean);
  });
});
