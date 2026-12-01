import { fleet, NOW, play } from "./connectors-supervisor";
import { holdStream, test } from "./site";

const OUT = "D:/CodeGoblins/scratch/cg-connectors-plugins-look/built/";
const goblin = (id: string, name: string, title: string, project: string) => ({
  id, title: "A made-up task of " + name, goblin_name: name, goblin_title: title, project, phase: "working", verified: false,
  generation: id + "-1", harness: "claude", model: "claude-opus-5-5", effort: "xhigh", backend: "native", since: "2026-11-10T09:00:00Z",
});
const BOARD = {
  instance: "fixture", healthy: true, revision: 1, ceo_runs: true, ceo_terminal: "ceo", ceo_terminal_since: "2026-11-10T09:00:00Z", ceo_harness: "claude",
  sessions: [{ id: "ceo-1", harness: "claude", role: "ceo", model: "claude-opus-5-5" }],
  tasks: [goblin("cg-touch", "Zeke", "Touch Wrangler", "acme"), goblin("cg-other", "Ivy", "Window Painter", "globex")],
};

for (const width of [1440, 390]) {
  test(`look at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 1000 });
    await page.clock.install({ time: Date.parse(NOW) });
    await page.addInitScript(() => localStorage.setItem("ceo-first-open", "shown"));
    await holdStream(page, BOARD);
    await play(page, fleet());
    await page.goto("/");
    await page.getByRole("group", { name: "Workspace view" }).getByRole("button", { name: "Connectors", exact: true }).click();
    const main = page.getByRole("main", { name: "Connectors" });
    await main.getByRole("heading", { name: "Connectors", exact: true }).waitFor();
    await page.waitForTimeout(500);
    await page.screenshot({ path: OUT + `home-${width}.png`, fullPage: true });
    await main.getByRole("button", { name: "Supabase, globex", exact: true }).click();
    await page.waitForTimeout(300);
    await page.screenshot({ path: OUT + `detail-${width}.png`, fullPage: true });
    await main.getByRole("searchbox", { name: "Search connectors" }).fill("supa");
    await page.waitForTimeout(300);
    await page.screenshot({ path: OUT + `search-${width}.png`, fullPage: true });
    await main.getByRole("searchbox", { name: "Search connectors" }).fill("zapier");
    await page.screenshot({ path: OUT + `empty-${width}.png`, fullPage: true });
    await main.getByRole("searchbox", { name: "Search connectors" }).fill("");
    if (width > 900) await main.getByRole("navigation", { name: "Where connectors live" }).getByRole("button", { name: /^acme/ }).click();
    else await main.getByRole("button", { name: "acme", exact: true }).click();
    await page.waitForTimeout(300);
    await page.screenshot({ path: OUT + `project-${width}.png`, fullPage: true });
    await main.getByRole("button", { name: "Supabase", exact: true }).first().click();
    await page.waitForTimeout(300);
    await page.screenshot({ path: OUT + `project-detail-${width}.png`, fullPage: true });
  });
}
