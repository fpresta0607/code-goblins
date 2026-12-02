import { CEO_DOOR, expect, test, type Page } from "./site";
import { box, open, openGoblin, snapshot } from "./session-board";
import { openSettings, openTaskList } from "./site";

// Every place Modern Chat names a session's harness shows that harness's own
// mark, the one the board draws on its card, from one shared component (the
// Overlord, 2026-10-27: "make sure that whatever harness is being used inside
// the modern chat, that it is using the right icon"), and the row under the
// message shows the session's own model. The panel's header draws no mark:
// its row keeps the session's name, and a goblin's Task view names the
// harness, the model and the effort in words (#1987), and Settings' CEO tab
// the CEO's harness alone (#2438, #2846, #3041). The supervisor is played by
// tests/session-board.ts.

const SESSIONS = [
  { harness: "claude", name: "Claude Code", model: "claude-opus-5-5", shown: "Opus 5.5" },
  { harness: "codex", name: "Codex", model: "gpt-6-astra", shown: "GPT-6 Astra" },
  { harness: "pi", name: "Pi", model: "z-ai/glm-5.3-flash", shown: "GLM 5.3 Flash" },
] as const;

// The drawing of the first mark under selector: its glyph's path.
const drawing = (page: Page, selector: string) => page.locator(selector).first().evaluate((mark) => mark.querySelector("path")?.getAttribute("d") ?? "");

for (const session of SESSIONS) {
  test(`a ${session.name} session shows its own harness's mark and its own model`, async ({ page }) => {
    // Arrange: a session at rest, so its last reply ends its turn.
    await open(page, snapshot({}, { harness: session.harness, model: session.model, phase: "settled" }));

    // Act
    await openGoblin(page);

    // Assert: the row under the turn's last reply and the model's button
    // draw the mark the board's card draws for this harness, the row's named
    // for it, and the button names the session's own model; the panel's
    // header draws none.
    const card = await drawing(page, ".card-harness .mark");
    expect(card, "the card has a mark").not.toBe("");
    await expect(page.locator(".goblin-panel > .panel-header .mark"), "the panel's header").toHaveCount(0);
    const replyMark = page.locator(".messages-view:not([hidden]) .message-reply-actions .mark");
    expect(await drawing(page, ".messages-view:not([hidden]) .message-reply-actions .mark"), "the row under the last reply").toBe(card);
    await expect(replyMark).toHaveAttribute("aria-label", session.name);
    const model = box(page).getByRole("button", { name: "Change model", exact: true });
    await expect(model.locator(".engine-control-model")).toHaveText(session.shown);
    expect(await model.evaluate((button) => button.querySelector(".mark path")?.getAttribute("d") ?? ""), "the model's button").toBe(card);
  });
}

// The CEO's panel has no task, and its Task view has no Harness section: its
// harness is named in Settings' CEO tab alone, beside Restart (#3041), so its
// details name no harness, model or effort (#2438), and nothing in that tab
// names a model or an effort (#2846): the box's model button shows them from
// the CEO's engine record
// (model-effort.spec.ts), pending, refused or before it exists. What the
// CEO's session reported of itself as it started is no second record, and is
// never shown.
const CEO_ENGINES = [
  { why: "no saved engine", engine: undefined },
  { why: "an applied engine", engine: { pending: false, problem: "" } },
  { why: "a pending engine", engine: { pending: true, problem: "" } },
  { why: "an engine that could not be applied", engine: { pending: false, problem: "The selection could not be applied: the CEO is busy" } },
] as const;
const CATALOG = { harnesses: [{ id: "claude", name: "Claude Code", models: [
  { id: "claude-opus-5-5", name: "Opus 5.5", efforts: ["high", "xhigh"], default_effort: "xhigh" },
  { id: "claude-fable-5-2", name: "Fable 5.2", efforts: ["high", "xhigh"], default_effort: "high" },
] }] };
for (const ceo of CEO_ENGINES) {
  test(`the CEO's Task view with ${ceo.why} names no harness, and Settings' CEO tab names its harness alone`, async ({ page }) => {
    // Arrange: a CEO whose session reported Opus 5.5 as it started.
    const [claude] = SESSIONS;
    await open(page, snapshot({ sessions: [{ id: "ceo-1", harness: claude.harness, role: "ceo", model: claude.model }], ...(ceo.engine && { ceo_engine: { harness: claude.harness, model: "claude-fable-5-2", effort: "high", waiting: "", ...ceo.engine } }) }));
    await page.route("**/api/engines", (route) => route.fulfill({ json: CATALOG }));

    // Act
    await page.locator(".ceo-pin").getByRole("button", { name: CEO_DOOR }).last().click();
    await expect(page.locator("#panel-title")).toHaveText("CEO");
    const details = await openTaskList(page);

    // Assert
    await expect(page.locator(".goblin-panel > .panel-header .mark")).toHaveCount(0);
    await expect(page.locator(".goblin-panel > .panel-task details.harness")).toHaveCount(0);
    await expect(details).not.toContainText("Claude Code");
    await expect(details).not.toContainText("Opus 5.5");

    // Act
    const harness = (await openSettings(page, "CEO")).getByRole("tabpanel", { name: "CEO" });

    // Assert
    await expect(harness.getByRole("button", { name: "Harness: " + claude.name })).toBeVisible();
    await expect(harness.getByRole("combobox")).toHaveCount(0);
    for (const shown of ["Fable 5.2", "claude-fable-5-2", "Pending", "could not be applied"]) await expect(harness, "no model and no record state").not.toContainText(shown);
  });
}
