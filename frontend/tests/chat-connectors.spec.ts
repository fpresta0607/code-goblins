import { expect, openSettings, test, type Locator, type Page } from "./site";
import { box, field, GOBLIN, NAME, open, openGoblin, pasted, snapshot, typed, type Relay } from "./session-board";

// The chat's connectors pane (#3200): the plug in a session's box, or /mcp
// typed there, lists the session's MCP servers, each one switch. The
// supervisor's connector snapshot is played here for the CEO's Claude Code
// session and Zeke's, with servers loaded, failed, needing a sign-in, turned
// off, or given from his project or not, and so are their terminals, which
// record what the pane typed. Every server is made up.
const CHECKED = "2026-10-22T08:59:00Z";
const REASON = "Connection closed before the server answered its first request";
const tools = (count: number) => Array.from({ length: count }, (_, index) => "tool_" + index);
const item = (level: string, id: string, group: string, name: string, status: string, fields: Record<string, unknown> = {}) =>
  ({ id, level, group, kind: "mcp", name, status, checked_at: CHECKED, ...fields });
// The CEO's nine servers, one past the eight a pane lists with no search.
const LOADED: [string, number][] = [["github", 26], ["claude.ai Gmail", 7], ["claude.ai Google Calendar", 9], ["context7", 2], ["neon", 3]];
const CEO_ITEMS = [
  ...LOADED.map(([name, count]) => item("ceo", "loaded:" + name, "loaded", name, "verified", { tools: tools(count), grant: "disable" })),
  item("ceo", "sign_in:claude.ai Notion", "needs_sign_in", "claude.ai Notion", "unauthorized", { grant: "disable" }),
  item("ceo", "failed:sentry", "failed", "sentry", "failed", { detail: REASON, grant: "disable" }),
  ...["claude.ai Google Drive", "stripe"].map((name) => item("ceo", "disabled:" + name, "disabled", name, "disabled", { grant: "enable" })),
];
// Zeke's servers: GitHub loaded, Sentry failed, Neon given from his project,
// and Stripe not given until a test gives it.
const goblinItems = (given: Set<string>) => [
  item("goblin", "loaded:github", "loaded", "github", "verified", { tools: tools(26) }),
  item("goblin", "failed:sentry", "failed", "sentry", "failed", { detail: REASON }),
  ...["neon", "stripe"].map((server) => given.has(server)
    ? item("goblin", "mcp:" + server, "carried", server, "set", { grant: "revoke" })
    : item("goblin", "mcp:" + server, "not_given", server, "not_given", { grant: "grant" })),
];

// The CEO's servers a plugin brings, as the board reads them (#3344): one by
// the name Claude Code's config gives it, which its switch presses, and one
// of a plugin whose config name cannot be read, known only by its tools'.
const PLUGIN_ITEMS = [
  item("ceo", "loaded:plugin:globex:search", "loaded", "plugin:globex:search", "verified", { tools: tools(4), grant: "disable" }),
  item("ceo", "loaded:plugin_initech_reports", "loaded", "plugin_initech_reports", "verified", { tools: tools(2) }),
];

// serveConnectors plays the supervisor's connector snapshot, with the CEO's
// servers ceoItems, and the grants it takes, as goblins auth grant and revoke
// do, and returns what each grant asked. It routes after open's own routes,
// so it answers first.
async function serveConnectors(page: Page, ceoItems: object[] = CEO_ITEMS): Promise<object[]> {
  const given = new Set(["neon"]);
  const grants: object[] = [];
  await page.route("**/api/connectors", (route) => route.fulfill({ json: {
    instance: "fixture", machine: { items: [], checked_at: CHECKED, checking: false }, projects: [], catalog: [],
    goblins: [{ task: GOBLIN.id, generation: GOBLIN.generation, project: GOBLIN.project, harness: "claude", is_confirmed: true, note: "", items: goblinItems(given), checked_at: CHECKED, checking: false }],
    ceo: { harness: "claude", is_confirmed: true, note: "", items: ceoItems, checked_at: CHECKED, checking: false },
  } }));
  await page.route("**/api/connectors/refresh", (route) => route.fulfill({ json: {} }));
  await page.route("**/api/connections/grant", (route) => {
    const asked = route.request().postDataJSON() as { connection: string; action: string };
    grants.push(asked);
    const server = asked.connection.replace(/^mcp:/, "");
    if (asked.action === "grant") given.add(server);
    else given.delete(server);
    return route.fulfill({ json: {} });
  });
  return grants;
}

// A terminal whose harness is idle at its prompt, so it takes a typed line.
const IDLE = { type: "screen", asking: false, open: false, working: false, submission: "" };
const plug = (page: Page, name: string) => box(page, name).getByRole("button", { name: /^Connectors/ });
const pane = (page: Page, name: string) => page.getByRole("dialog", { name: "Connectors of " + name, exact: true });

// openSession opens the CEO's or Zeke's chat once its terminal has connected,
// so what the relay says reaches it.
async function openSession(page: Page, relay: Relay, who: "CEO" | "goblin") {
  const views = relay.views;
  if (who === "CEO") await page.keyboard.press("Control+Alt+1");
  else await openGoblin(page);
  await expect.poll(() => relay.views).toBeGreaterThan(views);
}

// outside names each part of a pane's row that is not whole: past the pane's
// edge, or its words cut short.
const outside = (row: Locator) => row.evaluate((element) => {
  const edges = element.closest(".connectors-pane")!.getBoundingClientRect();
  return [...element.querySelectorAll<HTMLElement>(".connector-open, .connector-reason, .connector-reconnect, .afk-toggle-track")].filter((part) => {
    const bounds = part.getBoundingClientRect();
    return bounds.left < edges.left - 0.5 || bounds.right > edges.right + 0.5 || part.scrollWidth > part.clientWidth + 0.5;
  }).map((part) => part.className);
});

for (const [who, count] of [["CEO", 5], ["goblin", 0]] as const) {
  test(`the plug shows no count until the board has read which servers the ${who}'s session loaded, then how many are on`, async ({ page }) => {
    // Arrange
    const relay = await open(page);
    const name = who === "CEO" ? "CEO" : NAME;
    await openSession(page, relay, who);
    await expect(plug(page, name)).toHaveAccessibleName("Connectors");
    await expect(plug(page, name).locator(".composer-count")).toHaveCount(0);

    // Act: the board reads which servers each session loaded.
    await page.evaluate((next) => window.dispatchEvent(new CustomEvent("fixture-snapshot", { detail: next })), snapshot({ revision: 2, ceo_servers_on: 5 }, { servers_on: 0 }));

    // Assert
    await expect(plug(page, name)).toHaveAccessibleName("Connectors, " + count + " on");
    await expect(plug(page, name)).toHaveText(String(count));
  });
}

for (const [label, viewport, isTouch] of [["desktop", { width: 1440, height: 900 }, false], ["phone", { width: 390, height: 844 }, true]] as const) {
  test.describe(`on a ${label}`, () => {
    test.use({ viewport, hasTouch: isTouch, isMobile: isTouch });

    test("the CEO's failed server reads Failed with its reason whole, and its Reconnect types Claude Code's /mcp reconnect once", async ({ page }) => {
      // Arrange
      const relay = await open(page);
      await serveConnectors(page);
      await openSession(page, relay, "CEO");
      relay.say(IDLE);
      await plug(page, "CEO").click();
      const list = pane(page, "CEO");
      const sentry = list.getByRole("switch", { name: "Sentry", exact: true });
      const row = list.locator(".connector-row").filter({ has: page.getByRole("switch", { name: "Sentry", exact: true }) });

      // Assert: the failure in one word with its reason whole on the line
      // under it, the row whole inside the pane and the pane inside the
      // window, and a list that scrolls with no scroll bar drawn.
      await expect(sentry).toHaveAttribute("aria-description", "Failed. " + REASON);
      await expect(row.locator(".connector-quiet")).toHaveText("Failed");
      await expect(row.locator(".connector-reason")).toHaveText(REASON);
      expect(await outside(row), "every part of the row whole inside the pane").toEqual([]);
      const bounds = await list.boundingBox();
      expect(bounds && bounds.x >= 0 && bounds.x + bounds.width <= viewport.width, "the pane inside the window").toBe(true);
      expect(await list.evaluate((element: HTMLElement) => {
        const style = getComputedStyle(element);
        return { isScrolled: element.scrollHeight > element.clientHeight, bar: element.offsetWidth - element.clientWidth - parseFloat(style.borderLeftWidth) - parseFloat(style.borderRightWidth) };
      })).toEqual({ isScrolled: true, bar: 0 });

      // Act
      const before = typed(relay);
      await row.getByRole("button", { name: "Reconnect Sentry", exact: true }).click();

      // Assert
      await expect.poll(() => typed(relay).slice(before.length)).toBe(pasted("/mcp reconnect sentry") + "\r");
      const sent = row.getByRole("button", { name: "Reconnect sent for Sentry", exact: true });
      await expect(sent).toHaveText("Sent");
      await expect(sent).toBeDisabled();
    });
  });
}

for (const width of [375, 768, 1440]) {
  test.describe(`at ${width} wide`, () => {
    test.use({ viewport: { width, height: 900 }, hasTouch: width < 768, isMobile: width < 768 });

    test("a plugin's server switches by its config name, and one whose name cannot be read says why on its row (#3344)", async ({ page }, testInfo) => {
      // Arrange
      const relay = await open(page);
      await serveConnectors(page, PLUGIN_ITEMS);
      await openSession(page, relay, "CEO");
      relay.say(IDLE);
      await plug(page, "CEO").click();
      const list = pane(page, "CEO");
      const search = list.getByRole("switch", { name: "Globex Search", exact: true });
      const reports = list.getByRole("switch", { name: "Initech Reports", exact: true });
      const row = list.locator(".connector-row").filter({ has: page.getByRole("switch", { name: "Initech Reports", exact: true }) });
      await expect(reports).toBeVisible();
      const shot = testInfo.outputPath(`chat-connectors-plugins-${width}.png`);
      await page.screenshot({ path: shot });
      await testInfo.attach(`chat-connectors-plugins-${width}`, { path: shot, contentType: "image/png" });

      // Assert: the dimmed one says why on its own row, whole inside the
      // pane, and the pane's foot no longer sends him to /mcp for it.
      await expect(reports).toBeDisabled();
      await expect(row.locator(".connector-reason")).toHaveText("Its name in Claude Code's config could not be read, so only /mcp in the CEO's terminal turns it off.");
      expect(await outside(row), "every part of the row whole inside the pane").toEqual([]);
      await expect(list.locator(".connectors-pane-foot")).toHaveText("A change applies in the CEO's session at once, for its home alone.");
      const before = typed(relay);

      // Act
      await search.click();

      // Assert
      await expect.poll(() => typed(relay).slice(before.length)).toBe(pasted("/mcp disable plugin:globex:search") + "\r");
    });
  });
}

test("the CEO's switch turns a server off by typing Claude Code's own /mcp disable, and waits for its session's record", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  await serveConnectors(page);
  await openSession(page, relay, "CEO");
  relay.say(IDLE);
  await plug(page, "CEO").click();
  const github = pane(page, "CEO").getByRole("switch", { name: "GitHub", exact: true });
  await expect(github).toBeChecked();
  const before = typed(relay);

  // Act
  await github.click();

  // Assert
  await expect.poll(() => typed(relay).slice(before.length)).toBe(pasted("/mcp disable github") + "\r");
  await expect(github).toHaveAttribute("aria-busy", "true");
});

test("the CEO's pane lists past eight servers under a search that takes the keyboard and narrows them by every word", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  await serveConnectors(page);
  await openSession(page, relay, "CEO");
  relay.say(IDLE);
  await plug(page, "CEO").click();
  const list = pane(page, "CEO");
  const search = list.getByRole("searchbox", { name: "Search connectors", exact: true });
  const names = () => list.getByRole("switch").evaluateAll((switches) => switches.map((each) => each.getAttribute("aria-label")));
  await expect(search).toBeFocused();
  await expect(search).toHaveAttribute("placeholder", "Search 9 servers");

  // Act
  await search.fill("google");

  // Assert
  await expect.poll(names).toEqual(["Google Calendar", "Google Drive"]);

  // Act: the arrow goes from the search to the first switch.
  await search.press("ArrowDown");

  // Assert
  await expect(list.getByRole("switch", { name: "Google Calendar", exact: true })).toBeFocused();

  // Act
  await search.fill("linear");

  // Assert
  await expect(list.getByRole("switch")).toHaveCount(0);
  await expect(list.getByText("No server matches “linear”.", { exact: true })).toBeVisible();

  // Act
  await search.fill("");

  // Assert
  await expect(list.getByRole("switch")).toHaveCount(9);
});

// ONE_RING is the board's focus ring drawn once for a control: around it, by
// its row or the search's box, or on it, never with the message box's mint
// ring as well.
const ONE_RING = ["solid 3px around, none on it", "none around, solid 3px on it"];

for (const [who, reaches] of [["CEO", ["Search connectors", "Reconnect Sentry", "Manage connectors"]], ["goblin", ["Reconnect Sentry", "Stripe", "Manage connectors"]]] as const) {
  test(`the ${who}'s pane draws one focus ring, the board's, for each control the keyboard reaches, never the message box's mint ring beside it (#3342)`, async ({ page }) => {
    // Arrange
    const relay = await open(page);
    await serveConnectors(page);
    await openSession(page, relay, who);
    relay.say(IDLE);
    const name = who === "CEO" ? "CEO" : NAME;
    const list = pane(page, name);
    // focused names the control the keyboard is on and the rings drawn for
    // it, "pane" while the pane itself holds the keyboard, or null once the
    // keyboard has left the pane.
    const focused = () => list.evaluate((dialog) => {
      const control = document.activeElement;
      if (control === dialog) return "pane" as const;
      if (!control || !dialog.contains(control)) return null;
      const ring = (element: Element | null) => {
        const style = element && getComputedStyle(element);
        return !style || style.outlineStyle === "none" ? "none" : style.outlineStyle + " " + style.outlineWidth;
      };
      return [(control.getAttribute("aria-label") ?? control.textContent ?? "").trim(), ring(control.closest(".connector-row, .connectors-search")) + " around, " + ring(control) + " on it"] as const;
    });

    // Act: the keyboard opens the pane and, once its servers are read, tabs
    // on from where the pane put it until it leaves.
    await plug(page, name).press("Enter");
    await expect(list.getByRole("button", { name: "Reconnect Sentry", exact: true })).toBeEnabled();
    const reached: (readonly [string, string])[] = [];
    for (let control = await focused(); control; control = await focused()) {
      if (control !== "pane") reached.push(control);
      await page.keyboard.press("Tab");
    }

    // Assert
    expect(reached.map(([control]) => control)).toEqual(expect.arrayContaining([...reaches]));
    expect(reached.filter(([, rings]) => !ONE_RING.includes(rings))).toEqual([]);
  });
}

test("the goblin's pane opens from /mcp, gives a server as goblins auth grant does, and its Reconnect waits for an idle terminal", async ({ page }) => {
  // Arrange
  const relay = await open(page);
  const grants = await serveConnectors(page);
  await openSession(page, relay, "goblin");

  // Act
  await field(page).fill("/mcp");
  await field(page).press("Enter");

  // Assert: the pane opens in place of the harness's own menu and types
  // nothing, with no search over four servers, and while the terminal has
  // not said it is idle, its Reconnect waits and says why.
  const list = pane(page, NAME);
  const stripe = list.getByRole("switch", { name: "Stripe", exact: true });
  const reconnect = list.getByRole("button", { name: "Reconnect Sentry", exact: true });
  await expect(stripe).not.toBeChecked();
  await expect(list.getByRole("searchbox")).toHaveCount(0);
  await expect(reconnect).toBeDisabled();
  await expect(list).toContainText("Reconnect works while Zeke's terminal is idle.");
  expect(typed(relay), "/mcp never reaches the terminal").not.toContain("/mcp");

  // Act
  await stripe.click();

  // Assert
  await expect.poll(() => grants).toEqual([{ task: GOBLIN.id, generation: GOBLIN.generation, connection: "mcp:stripe", action: "grant" }]);
  await expect(stripe).toBeChecked();
  expect(typed(relay), "a grant types nothing").not.toContain("/mcp");

  // Act: his terminal says it is idle.
  relay.say(IDLE);

  // Assert
  await expect(reconnect).toBeEnabled();
  await expect(list).not.toContainText("Reconnect works while");
});

for (const [way, start] of [["Add connectors", "Discover view"], ["Manage connectors", "All connectors view"]] as const) {
  test(`${way} closes the pane for Settings at the Connectors tab's ${start}, and Settings opened again starts at its start`, async ({ page }) => {
    // Arrange
    const relay = await open(page);
    await serveConnectors(page);
    await openSession(page, relay, "CEO");
    await plug(page, "CEO").click();

    // Act
    await pane(page, "CEO").getByRole("button", { name: way, exact: true }).click();

    // Assert
    const settings = page.getByRole("dialog", { name: "Settings" });
    await expect(settings.getByRole("tab", { name: "Connectors", exact: true })).toHaveAttribute("aria-selected", "true");
    await expect(settings.getByRole("region", { name: start, exact: true })).toBeVisible();
    await expect(pane(page, "CEO")).toHaveCount(0);

    // Act: Settings closes, then opens again from its cog.
    await settings.getByRole("button", { name: "Close settings", exact: true }).click();
    const again = await openSettings(page, "Connectors");

    // Assert
    await expect(again.getByRole("region", { name: "All connectors view", exact: true })).toBeVisible();
  });
}
