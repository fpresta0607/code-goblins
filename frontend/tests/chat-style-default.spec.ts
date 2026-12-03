import { expect, test, type Page } from "./site";
import { box, card, field, GOBLIN, NAME, open, OTHER, PAGE, pickStyle, snapshot, typed, type Relay } from "./session-board";

// The board draws every conversation in Modern Chat where the browser saved
// no style, and keeps a saved Classic, the harness's own terminal, one click
// away (#3036). These browsers saved no style of their own.
test.use({ chatStyle: null });

const terminalInput = (page: Page) => page.getByRole("textbox", { name: "Terminal input", exact: true });
const header = (page: Page) => page.locator(".context-pane .panel-header");
const styleButton = (page: Page) => header(page).getByRole("button", { name: "Chat style", exact: true });
const saved = (page: Page) => page.evaluate(() => localStorage.getItem("ceo-chat-style"));

const IVY = OTHER.goblin_name + " - " + OTHER.goblin_title;
const GATE_LINE = "The review gate holds this branch, so the terminal takes no keys. What you send waits for it and goes once it lets go.";

// holdBy has the relay tell the goblin's view a hold for reason once a view
// has connected, since the relay speaks only to a connected view.
async function holdBy(relay: Relay, reason: string): Promise<void> {
  await expect.poll(() => relay.views).toBeGreaterThan(0);
  relay.say({ type: "held", reason });
}

// classicShown says the panel draws the terminal as it was before Modern
// Chat: no box, no terminal copy button beside it,
// and the choice of style on the session's picture in the panel's header
// (#1987).
async function classicShown(page: Page, name: string): Promise<void> {
  await expect(terminalInput(page)).toBeVisible();
  await expect(box(page, name)).toBeHidden();
  await expect(page.getByRole("button", { name: "Copy terminal text", exact: true })).toHaveCount(0);
  await expect(styleButton(page)).toBeVisible();
}

// modernShown says the panel draws the conversation and its box, with the
// choice of style on the session's picture in the panel's header, and none
// in the box, since the header owns it (#1987).
async function modernShown(page: Page, name: string): Promise<void> {
  await expect(page.getByRole("region", { name: "Messages", exact: true })).toBeVisible();
  await expect(field(page, name)).toBeVisible();
  await expect(styleButton(page)).toBeVisible();
  await expect(box(page, name).getByRole("button", { name: /^Style: / })).toHaveCount(0);
  await expect(page.getByRole("group", { name: "Chat style", exact: true })).toHaveCount(0);
}

for (const who of ["CEO", "goblin"] as const) {
  test(`the ${who}'s panel opens in Modern with no saved choice, and the picture in its header switches it both ways at once`, async ({ page }) => {
    // Arrange
    const relay = await open(page);
    const name = who === "CEO" ? "CEO" : NAME;

    // Act
    if (who === "CEO") await page.keyboard.press("Control+Alt+1");
    else await card(page, NAME).click();

    // Assert: the conversation and its box, and opening it saved nothing.
    await modernShown(page, name);
    expect(await saved(page)).toBeNull();

    // Act and Assert: twice each way, since a style chosen once must not keep
    // the next choice from showing.
    for (let round = 0; round < 2; round++) {
      await pickStyle(page, "Terminal");
      await classicShown(page, name);
      expect(await saved(page)).toBe("classic");
      // The keyboard goes to the terminal Classic draws.
      await expect(terminalInput(page)).toBeFocused();

      await pickStyle(page, "Modern chat");
      await modernShown(page, name);
      await expect(field(page, name)).toBeFocused();
      expect(await saved(page)).toBe("modern");
    }
    await pickStyle(page, "Terminal");
    await expect(terminalInput(page)).toBeFocused();
    await page.keyboard.type("x");
    await expect.poll(() => typed(relay)).toBe("x");
  });

  // The picture's menu opens from the keyboard on the style shown, checked,
  // Escape puts it away without a choice or closing the panel, the style
  // already shown changes nothing, and it is the same menu in Terminal as in
  // Modern chat (the Overlord, 2026-11-03: "make sure in terminal the avatar
  // modal to switch matches modern chat"; #1987).
  test(`the ${who}'s picture opens its chat style menu from the keyboard on the style shown`, async ({ page }) => {
    // Arrange
    const relay = await open(page);
    const name = who === "CEO" ? "CEO" : NAME;
    if (who === "CEO") await page.keyboard.press("Control+Alt+1");
    else await card(page, NAME).click();
    await modernShown(page, name);
    const menu = header(page).getByRole("menu", { name: "Chat style", exact: true });
    const item = (label: string) => menu.getByRole("menuitemradio", { name: label, exact: true });
    // How the open menu looks: its place, its surface and each item's words,
    // icon and look.
    const look = () => menu.evaluate((element) => {
      const style = getComputedStyle(element), box = element.getBoundingClientRect();
      return {
        place: [Math.round(box.left), Math.round(box.top), Math.round(box.width)], surface: [style.backgroundColor, style.borderTopColor, style.borderRadius, style.boxShadow],
        items: [...element.querySelectorAll("[role=menuitemradio]")].map((each) => [each.textContent, each.querySelector("path")?.getAttribute("d"), each.className, Math.round(each.getBoundingClientRect().height)]),
      };
    });

    // Act
    await styleButton(page).focus();
    await page.keyboard.press("Enter");

    // Assert
    await expect(styleButton(page)).toHaveAttribute("aria-expanded", "true");
    await expect(item("Modern chat")).toHaveAttribute("aria-checked", "true");
    await expect(item("Terminal")).toHaveAttribute("aria-checked", "false");
    await expect(item("Modern chat")).toBeFocused();
    const modernLook = await look();

    // Act and Assert: Escape puts it away and leaves the panel open.
    await page.keyboard.press("Escape");
    await expect(menu).toHaveCount(0);
    await expect(styleButton(page)).toBeFocused();
    await expect(page.locator(".context-pane")).toBeVisible();

    // Act: Terminal, chosen with the arrow keys.
    await page.keyboard.press("Enter");
    await page.keyboard.press("ArrowDown");
    await expect(item("Terminal")).toBeFocused();
    await page.keyboard.press("Enter");

    // Assert
    await classicShown(page, name);
    await expect(terminalInput(page)).toBeFocused();
    expect(await saved(page)).toBe("classic");

    // Act and Assert: the style shown, chosen again, changes nothing.
    await styleButton(page).click();
    await expect(item("Terminal")).toHaveAttribute("aria-checked", "true");
    expect(await look(), "the same menu in Modern chat and Terminal").toEqual(modernLook);
    await item("Terminal").click();
    await expect(menu).toHaveCount(0);
    await classicShown(page, name);
    expect(await saved(page)).toBe("classic");
    expect(typed(relay)).toBe("");
  });
}

for (const style of ["modern", "classic"] as const) {
  test(`a saved choice of ${style} is kept through a reload`, async ({ page }) => {
    // Arrange
    await page.addInitScript((chosen) => { if (!localStorage.getItem("ceo-chat-style")) localStorage.setItem("ceo-chat-style", chosen); }, style);
    await open(page);

    // Act
    await card(page, NAME).click();

    // Assert
    if (style === "modern") await modernShown(page, NAME);
    else await classicShown(page, NAME);
    await page.reload();
    await card(page, NAME).click();
    if (style === "modern") await modernShown(page, NAME);
    else await classicShown(page, NAME);
    expect(await saved(page)).toBe(style);
  });
}

// The Overlord could not type to a goblin while its review gate held the
// branch: Classic drew its terminal alone over a bare "Typing is paused."
// (#3202). A gate hold delays delivery only (the Overlord, 2026-10-24), so in
// both views his words go to the board's queue until the gate lets go, Classic
// says so in one line over its box, and nothing is typed into the terminal.
for (const style of ["classic", "modern"] as const) {
  test(`in ${style} a goblin its review gate holds takes his words into the board's queue`, async ({ page }) => {
    // Arrange
    await page.addInitScript((chosen) => localStorage.setItem("ceo-chat-style", chosen), style);
    const relay = await open(page);
    const posted: unknown[] = [];
    await page.route("**/api/actions", (route) => { posted.push(route.request().postDataJSON()); return route.fulfill({ status: 202, json: { status: "queued" } }); });
    await card(page, NAME).click();
    if (style === "classic") await classicShown(page, NAME);
    else await modernShown(page, NAME);
    await holdBy(relay, "pipeline owns this task; use goblins pipeline respond or inspect its delivery evidence");

    // Act
    await field(page, NAME).fill("rebase onto main once the gate lets go");
    await field(page, NAME).press("Enter");

    // Assert
    await expect.poll(() => posted).toEqual([expect.objectContaining({ kind: "message", task_id: GOBLIN.id, text: "rebase onto main once the gate lets go" })]);
    await expect(field(page, NAME)).toHaveValue("");
    const gateLine = box(page, NAME).getByText(GATE_LINE, { exact: true });
    if (style === "classic") {
      await expect(terminalInput(page)).toBeVisible();
      await expect(gateLine).toBeVisible();
    } else await expect(gateLine).toHaveCount(0);
    await expect(page.locator(".context-pane").getByText("Typing is paused.")).toHaveCount(0);
    expect(typed(relay)).toBe("");
  });
}

test("Classic's box under a held terminal leaves once the gate lets go", async ({ page }) => {
  // Arrange
  await page.addInitScript(() => localStorage.setItem("ceo-chat-style", "classic"));
  const relay = await open(page);
  await card(page, NAME).click();
  await classicShown(page, NAME);
  await holdBy(relay, "pipeline custody has not been returned; use goblins pipeline recover");
  await expect(box(page, NAME).getByText(GATE_LINE, { exact: true })).toBeVisible();

  // Act
  relay.say({ type: "held", reason: "" });

  // Assert
  await classicShown(page, NAME);
  await expect(page.locator(".classic-queue")).toBeHidden();
});

test("picking Terminal for a goblin its review gate holds hands the keyboard to the box under its terminal", async ({ page }) => {
  // Arrange
  await page.addInitScript(() => localStorage.setItem("ceo-chat-style", "modern"));
  const relay = await open(page);
  await card(page, NAME).click();
  await modernShown(page, NAME);
  await holdBy(relay, "pipeline owns this task; use goblins pipeline respond or inspect its delivery evidence");

  // Act
  await pickStyle(page, "Terminal");

  // Assert
  await expect(terminalInput(page)).toBeVisible();
  await expect(field(page, NAME)).toBeFocused();
  await expect(box(page, NAME).getByText(GATE_LINE, { exact: true })).toBeVisible();
});

test("a hold that starts while Classic's terminal has the keyboard hands it to the box, so his keys are queued and none reach the terminal", async ({ page }) => {
  // Arrange
  await page.addInitScript(() => localStorage.setItem("ceo-chat-style", "classic"));
  const relay = await open(page);
  await card(page, NAME).click();
  await classicShown(page, NAME);
  await terminalInput(page).focus();
  await expect(terminalInput(page)).toBeFocused();

  // Act
  await holdBy(relay, "pipeline owns this task; use goblins pipeline respond or inspect its delivery evidence");
  await expect(field(page, NAME)).toBeFocused();
  await page.keyboard.type("hold on");

  // Assert
  await expect(field(page, NAME)).toHaveValue("hold on");
  await expect(box(page, NAME).getByText(GATE_LINE, { exact: true })).toBeVisible();
  expect(typed(relay)).toBe("");
});

// A hold that is not the review gate's keeps the terminal's own line under
// its screen beside the box, naming what holds it, and draws no gate line.
const OTHER_HOLDS = [
  { of: "a detached working copy", reason: "HEAD is detached at eb020be993b5, so typing is held: pipeline: HEAD has moved since the worktree was made",
    says: "The working copy is on no branch at eb020be993b5, so typing is held: pipeline: HEAD has moved since the worktree was made.",
    note: "Working copy on no branch. Send to queue while typing is held: pipeline: HEAD has moved since the worktree was made." },
  { of: "a hold the board cannot place", reason: "cannot verify pipeline custody", says: "Typing is held: cannot verify pipeline custody.", note: "" },
];

for (const hold of OTHER_HOLDS) {
  test(`${hold.of} under Classic says what holds the terminal beside the box, with no gate line`, async ({ page }) => {
    // Arrange
    await page.addInitScript(() => localStorage.setItem("ceo-chat-style", "classic"));
    const relay = await open(page);
    await card(page, NAME).click();
    await classicShown(page, NAME);

    // Act
    await holdBy(relay, hold.reason);

    // Assert
    await expect(field(page, NAME)).toBeVisible();
    await expect(page.locator(".terminal-foot")).toHaveText(hold.says);
    if (hold.note) await expect(box(page, NAME).locator(".composer-banner")).toHaveText(hold.note);
    await expect(box(page, NAME).getByText(GATE_LINE, { exact: true })).toHaveCount(0);
    await expect(page.locator(".context-pane").getByText("Typing is paused.")).toHaveCount(0);
  });
}

test("a draft written under a held Classic terminal keeps its box and the keyboard once the gate lets go, and the box leaves once he clears it", async ({ page }) => {
  // Arrange
  await page.addInitScript(() => localStorage.setItem("ceo-chat-style", "classic"));
  const relay = await open(page);
  await card(page, NAME).click();
  await classicShown(page, NAME);
  await holdBy(relay, "pipeline owns this task; use goblins pipeline respond or inspect its delivery evidence");
  await field(page, NAME).fill("rebase onto main and then");
  await expect(page.locator(".terminal-foot")).toHaveCount(0);

  // Act
  relay.say({ type: "held", reason: "" });

  // Assert: his words and keyboard stay in the box until he clears them.
  await expect(box(page, NAME).getByText(GATE_LINE, { exact: true })).toHaveCount(0);
  await expect(field(page, NAME)).toHaveValue("rebase onto main and then");
  await expect(field(page, NAME)).toBeFocused();
  await field(page, NAME).fill("");
  await classicShown(page, NAME);
});

// Every session opens in the chosen style whichever one the panel showed
// before it: the CEO, then two goblins, then back, on a phone and a desktop.
// A change of style keeps the session and its own draft (#1987).
for (const style of ["classic", "modern"] as const) {
  for (const width of [1440, 390]) {
    test(`in ${style} at ${width}px the CEO and two goblins each open in ${style}, and each keeps its own draft`, async ({ page }) => {
      // Arrange
      await page.setViewportSize({ width, height: 900 });
      await page.addInitScript((chosen) => { if (!localStorage.getItem("ceo-chat-style")) localStorage.setItem("ceo-chat-style", chosen); }, style);
      const relay = await open(page);
      const shown = (name: string) => style === "classic" ? classicShown(page, name) : modernShown(page, name);
      const visits = [["1", "CEO"], ["2", NAME], ["3", IVY], ["1", "CEO"], ["2", NAME], ["3", IVY]] as const;

      // Act and Assert: each lands in the chosen style, and in Modern each
      // finds the draft it was left with.
      for (const [index, [key, name]] of visits.entries()) {
        await page.keyboard.press("Control+Alt+" + key);
        await expect(page.locator("#panel-title")).toHaveText(name);
        await shown(name);
        if (style === "classic") continue;
        if (index < 3) await field(page, name).fill(name + " draft");
        else await expect(field(page, name)).toHaveValue(name + " draft");
      }

      // Act: a draft written to Zeke stays his through Classic, Ivy and the CEO.
      await page.keyboard.press("Control+Alt+2");
      if (style === "classic") await pickStyle(page, "Modern chat");
      await field(page, NAME).fill("Zeke's own draft");
      await pickStyle(page, "Terminal");
      await classicShown(page, NAME);
      for (const [key, name] of [["3", IVY], ["1", "CEO"], ["2", NAME]] as const) {
        await page.keyboard.press("Control+Alt+" + key);
        await expect(page.locator("#panel-title")).toHaveText(name);
        await classicShown(page, name);
      }
      await pickStyle(page, "Modern chat");

      // Assert
      await modernShown(page, NAME);
      await expect(field(page, NAME)).toHaveValue("Zeke's own draft");
      expect(typed(relay)).toBe("");
    });
  }
}

// Reading back out of Classic belongs to the session it was taken on while
// the panel shows it: showing another session, or closing the panel, ends
// it, so the goblin opens in Classic again and the saved Classic stays
// (#1987). Only Modern chat in the style menu saves Modern (#1584).
for (const width of [1440, 390]) {
  test(`reading back out of Classic ends once the panel leaves the goblin at ${width}px, so it opens in Classic again`, async ({ page }) => {
    // Arrange: Zeke's full-screen Codex is held, and a wheel up over it
    // reads back his conversation.
    await page.setViewportSize({ width, height: 900 });
    await page.addInitScript(() => localStorage.setItem("ceo-chat-style", "classic"));
    const relay = await open(page, snapshot({}, { harness: "codex" }), "", PAGE, "\x1b[?1049h> ready\r\n");
    await card(page, NAME).click();
    const terminal = page.locator(".terminal-view:not(.staged) > .xterm .xterm-screen");
    const readBack = async () => {
      await classicShown(page, NAME);
      relay.say({ type: "held", reason: "pipeline owns this task" });
      await expect(box(page, NAME).getByText(GATE_LINE, { exact: true })).toBeVisible();
      await terminal.hover();
      await page.mouse.wheel(0, -45);
      await modernShown(page, NAME);
      // The gate lets go, since a hold keeps Classic's box by itself (#3202).
      relay.say({ type: "held", reason: "" });
    };
    await readBack();

    // Act and Assert: the CEO and Ivy, then Zeke again.
    for (const [key, name] of [["1", "CEO"], ["3", IVY], ["2", NAME]] as const) {
      await page.keyboard.press("Control+Alt+" + key);
      await expect(page.locator("#panel-title")).toHaveText(name);
      await classicShown(page, name);
    }

    // Act and Assert: the panel closed and Zeke opened again.
    await readBack();
    if (width === 390) await page.getByRole("button", { name: "Back to Board", exact: true }).click();
    else {
      await page.getByRole("button", { name: "Back to the CEO", exact: true }).click();
      await page.getByRole("button", { name: "Close panel", exact: true }).click();
    }
    await expect(page.locator(".context-pane")).toBeHidden();
    await card(page, NAME).click();
    await classicShown(page, NAME);
    expect(await saved(page)).toBe("classic");
    expect(typed(relay)).toBe("");
  });
}

// #2050, 2026-11-04: a goblin's pane differed from the CEO's in look and
// controls, and one goblin chat opened blank. In each style, on a phone and on
// the desktop, a goblin's pane draws what the CEO's does, its conversation or
// its terminal, never a blank stage, with the same controls in its header and
// its box but for those only one has, each named here with why. Both are idle,
// since a turn's Stop is what any session offers while it works.
const CEO_ONLY: Record<string, string> = {
  "Close panel": "The CEO's pane is the panel's home, so its corner closes the panel.",
};
const GOBLIN_ONLY: Record<string, string> = {
  "Back to the CEO": "A goblin's corner returns the panel to its home, in the place Close panel holds there.",
};
// A phone's pane fills the screen, so both corners go back to the board alike.
const DESKTOP_CORNERS = ["Close panel", "Back to the CEO"];
// paneControls names every control shown in the panel's header and its box,
// by its accessible name, the session's own name taken out.
const paneControls = (page: Page, name: string) => page.locator(".context-pane").evaluate((pane, name) => [...pane.querySelectorAll<HTMLElement>(".panel-header button, .composer button, .panel-header [role=tab]")]
  .filter((control) => control.checkVisibility())
  .map((control) => (control.getAttribute("aria-label") || control.textContent || "").trim().replaceAll(name, "<name>"))
  .sort(), name);
for (const style of ["Modern chat", "Terminal"] as const) {
  for (const width of [390, 1440]) {
    test.describe(`at ${width}px`, () => {
      const isPhone = width === 390;
      test.use({ viewport: { width, height: 900 }, hasTouch: isPhone, isMobile: isPhone });
      test(`in ${style} a goblin's pane draws what the CEO's does, never blank, with the same controls`, async ({ page }, testInfo) => {
        // Arrange
        await page.addInitScript((saved) => localStorage.setItem("ceo-chat-style", saved), style === "Terminal" ? "classic" : "modern");
        await open(page, snapshot({}, { phase: "idle" }));
        const shown = async (who: "CEO" | "goblin") => {
          const name = who === "CEO" ? "CEO" : NAME;
          if (style === "Modern chat") await expect(page.getByRole("log", { name: "Messages of " + name })).toContainText("On it.");
          else await expect(page.locator(".terminal-view:not(.staged) > .xterm")).toBeVisible();
          await page.evaluate(() => document.fonts.ready);
          await expect.poll(() => page.evaluate(() => [...document.images].every((image) => image.complete))).toBe(true);
          await page.screenshot({ path: testInfo.outputPath(`${who}-${style === "Terminal" ? "terminal" : "modern"}-${width}.png`) });
          return paneControls(page, name);
        };

        // Act
        await page.keyboard.press("Control+Alt+1");
        await expect(page.locator("#panel-title")).toHaveText("CEO");
        const ceo = await shown("CEO");
        await (isPhone ? page.getByRole("button", { name: "Back to Board", exact: true }).tap() : Promise.resolve());
        await (isPhone ? card(page, NAME).tap() : card(page, NAME).click());
        await expect(page.locator("#panel-title")).toHaveText(NAME);
        const goblin = await shown("goblin");

        // Assert
        const named = (only: Record<string, string>) => Object.keys(only).filter((control) => !isPhone || !DESKTOP_CORNERS.includes(control)).sort();
        expect(ceo.filter((control) => !goblin.includes(control)), "only the CEO's").toEqual(named(CEO_ONLY));
        expect(goblin.filter((control) => !ceo.includes(control)), "only the goblin's").toEqual(named(GOBLIN_ONLY));
      });
    });
  }
}
