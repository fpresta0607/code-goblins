import { test } from "node:test";
import assert from "node:assert/strict";
import { ceoPicks, goblinPicks, searchPicks, type PickSection } from "./connector-picks.ts";
import { allRows, ceoRows } from "./connector-rows.ts";
import { parseConnectorSnapshot } from "./connector-snapshot.ts";

const AT = "2026-11-25T10:00:00Z";
const item = (level: string, id: string, group: string, name: string, status: string, extra: object = {}) => ({ id, level, group, kind: "mcp", name, status, checked_at: AT, ...extra });
const tools = (count: number) => Array.from({ length: count }, (_, index) => "tool_" + index);
const snapshot = (goblins: object[], ceo: object | null = null) => parseConnectorSnapshot({ machine: { checked_at: AT, items: [] }, projects: [], goblins, ceo });
const goblin = (task: string, items: object[]) => ({ task, generation: task + "-1", project: "acme", harness: "claude", is_confirmed: true, checked_at: AT, items });
const ceo = (items: object[]) => ({ harness: "claude", is_confirmed: true, note: "", checked_at: AT, items });
const drawn = (sections: PickSection[]) => sections.map((section) => [section.title, section.picks.map((pick) => [pick.row.name, pick.said, pick.isOn, pick.press, pick.connection])]);
const ofGoblin = (task: string, items: object[]) => drawn(goblinPicks(allRows(snapshot([goblin(task, items)]), (id) => id), task, "acme"));

test("a goblin's servers read as its session holds them, then those given that load at its next terminal, then those not given", () => {
  // Arrange
  const items = [
    item("goblin", "loaded:github", "loaded", "github", "verified", { tools: tools(26) }),
    item("goblin", "pending:context7", "loaded", "context7", "not_checked"),
    item("goblin", "failed:sentry", "failed", "sentry", "failed", { detail: "Connection closed" }),
    item("goblin", "loaded:supabase", "loaded", "supabase", "verified", { tools: tools(1) }),
    item("goblin", "mcp:supabase", "carried", "supabase", "set", { grant: "revoke" }),
    item("goblin", "mcp:neon", "carried", "neon", "set", { grant: "revoke" }),
    item("goblin", "mcp:stripe", "not_given", "stripe", "not_given", { grant: "grant" }),
  ];

  // Act
  const sections = ofGoblin("t-1", items);

  // Assert
  assert.deepEqual(sections, [
    ["Its session", [
      ["GitHub", "On · 26 tools", true, "", ""],
      ["Context7", "Starting", true, "", ""],
      ["Sentry", "Failed", true, "", ""],
      ["Supabase", "On · 1 tool", true, "revoke", "mcp:supabase"],
    ]],
    ["Given from acme", [["Neon", "Loads at its next terminal", true, "revoke", "mcp:neon"]]],
    ["Not given", [["Stripe", "Off", false, "grant", "mcp:stripe"]]],
  ]);
});

test("a server the goblin still holds after it was taken back is off and leaves at its next terminal", () => {
  // Arrange
  const items = [
    item("goblin", "loaded:neon", "loaded", "neon", "verified", { tools: tools(3) }),
    item("goblin", "mcp:neon", "not_given", "neon", "not_given", { grant: "grant" }),
  ];

  // Act
  const sections = ofGoblin("t-1", items);

  // Assert
  assert.deepEqual(sections, [["Its session", [["Neon", "On · 3 tools · leaves at its next terminal", false, "grant", "mcp:neon"]]]]);
});

test("a goblin's server its session names as its tool names write it is still the server its project gives", () => {
  // Arrange
  const items = [
    item("goblin", "loaded:acme_docs", "loaded", "acme_docs", "verified", { tools: tools(2) }),
    item("goblin", "mcp:acme.docs", "carried", "acme.docs", "set", { grant: "revoke" }),
  ];

  // Act
  const sections = ofGoblin("t-1", items);

  // Assert
  assert.deepEqual(sections.map(([title, picks]) => [title, (picks as unknown[][]).map((pick) => pick.slice(2))]), [["Its session", [[true, "revoke", "mcp:acme.docs"]]]]);
});

test("a goblin's picks hold its own servers alone, never another goblin's or a service it carries", () => {
  // Arrange
  const view = snapshot([
    goblin("t-1", [item("goblin", "mcp:neon", "not_given", "neon", "not_given", { grant: "grant" }), { ...item("goblin", "service:github", "carried", "github", "set", { grant: "revoke" }), kind: "service" }]),
    goblin("t-2", [item("goblin", "loaded:sentry", "loaded", "sentry", "verified", { tools: tools(4) })]),
  ]);

  // Act
  const sections = drawn(goblinPicks(allRows(view, (id) => id), "t-1", "acme"));

  // Assert
  assert.deepEqual(sections, [["Not given", [["Neon", "Off", false, "grant", "mcp:neon"]]]]);
});

test("the CEO's servers its session holds turn off and those its Claude Code turned off turn on, each pressed by the name its config gives it", () => {
  // Arrange
  const view = snapshot([], ceo([
    item("ceo", "loaded:github", "loaded", "github", "verified", { tools: tools(26), grant: "disable" }),
    item("ceo", "failed:sentry", "failed", "sentry", "failed", { detail: "Connection closed", grant: "disable" }),
    item("ceo", "sign_in:claude.ai Notion", "needs_sign_in", "claude.ai Notion", "unauthorized", { grant: "disable" }),
    item("ceo", "disabled:claude.ai Google Drive", "disabled", "claude.ai Google Drive", "disabled", { grant: "enable" }),
    item("ceo", "on:stripe", "loaded", "stripe", "not_checked", { grant: "disable" }),
  ]));

  // Act
  const sections = drawn(ceoPicks(ceoRows(view)));

  // Assert
  assert.deepEqual(sections, [
    ["Its session", [
      ["GitHub", "On · 26 tools", true, "disable", "github"],
      ["Sentry", "Failed", true, "disable", "sentry"],
      ["Notion", "Needs sign-in", true, "disable", "claude.ai Notion"],
      ["Stripe", "Starting", true, "disable", "stripe"],
    ]],
    ["Turned off", [["Google Drive", "Off", false, "enable", "claude.ai Google Drive"]]],
  ]);
});

test("a CEO's server whose config name the board cannot tell is listed with no press, and its row says why (#3344)", () => {
  // Arrange
  const view = snapshot([], ceo([
    item("ceo", "loaded:github", "loaded", "github", "verified", { tools: tools(26), grant: "disable" }),
    item("ceo", "loaded:plugin_globex_db", "loaded", "plugin_globex_db", "verified", { tools: tools(2) }),
  ]));

  // Act
  const picks = ceoPicks(ceoRows(view)).flatMap((section) => section.picks);

  // Assert
  assert.deepEqual(picks.map((pick) => [pick.connection, pick.said, pick.isOn, pick.press, pick.reason]), [
    ["github", "On · 26 tools", true, "disable", undefined],
    ["plugin_globex_db", "On · 2 tools", true, "", "Its name in Claude Code's config could not be read, so only /mcp in the CEO's terminal turns it off."],
  ]);
});

test("a failure reads Failed, with its reason whole on a line of its own, and no other server has one", () => {
  // Arrange
  const reason = "Connection closed before the server answered its first request";
  const items = [
    item("goblin", "loaded:github", "loaded", "github", "verified", { tools: tools(26) }),
    item("goblin", "failed:sentry", "failed", "sentry", "failed", { detail: reason }),
    item("goblin", "sign_in:notion", "needs_sign_in", "notion", "unauthorized"),
  ];

  // Act
  const picks = goblinPicks(allRows(snapshot([goblin("t-1", items)]), (id) => id), "t-1", "acme").flatMap((section) => section.picks);

  // Assert
  assert.deepEqual(picks.map((pick) => [pick.row.name, pick.said, pick.reason]), [["GitHub", "On · 26 tools", undefined], ["Sentry", "Failed", reason], ["Notion", "Needs sign-in", undefined]]);
});

const SEARCHED = ceoPicks(ceoRows(snapshot([], ceo([
  item("ceo", "loaded:github", "loaded", "github", "verified", { tools: tools(26), grant: "disable" }),
  item("ceo", "loaded:claude.ai Gmail", "loaded", "claude.ai Gmail", "verified", { tools: tools(7), grant: "disable" }),
  item("ceo", "disabled:claude.ai Google Drive", "disabled", "claude.ai Google Drive", "disabled", { grant: "enable" }),
]))));
for (const { case: name, search, want } of [
  { case: "an empty search keeps every server", search: "  ", want: [["Its session", ["GitHub", "Gmail"]], ["Turned off", ["Google Drive"]]] },
  { case: "a word finds the servers that hold it in any case", search: "GIT", want: [["Its session", ["GitHub"]]] },
  { case: "words in any order find the server that holds them all", search: "drive google", want: [["Turned off", ["Google Drive"]]] },
  { case: "a search no server holds leaves no section", search: "linear", want: [] },
]) {
  test(`the pane's search: ${name}`, () => {
    // Act
    const sections = searchPicks(SEARCHED, search);

    // Assert
    assert.deepEqual(sections.map((section) => [section.title, section.picks.map((pick) => pick.row.name)]), want);
  });
}

for (const { case: name, view } of [
  { case: "no CEO session read", view: snapshot([]) },
  { case: "a CEO session with no server", view: snapshot([], ceo([])) },
]) {
  test(`the CEO's pane has no section with ${name}`, () => {
    // Arrange
    const rows = ceoRows(view);

    // Act
    const sections = ceoPicks(rows);

    // Assert
    assert.deepEqual(sections, []);
  });
}
