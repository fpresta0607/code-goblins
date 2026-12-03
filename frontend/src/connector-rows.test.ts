import { test } from "node:test";
import assert from "node:assert/strict";
import { accountChoices, allRows, goblinRows, groupByGroup, groupByScope, inAccount, needsLook, oldestCheck, projectRows, searchRows } from "./connector-rows.ts";
import { isAnyChecking, parseConnectorSnapshot } from "./connector-snapshot.ts";

const AT = "2026-11-25T10:00:00Z";
const item = (level: string, group: string, kind: string, name: string, status: string, extra: object = {}) => ({ id: kind + ":" + name, level, group, kind, name, status, checked_at: AT, ...extra });
const snapshot = () => parseConnectorSnapshot({
  machine: {
    checked_at: AT, items: [
      item("pc", "cli", "cli", "gh", "verified", { detail: "Signed in", source: "gh auth status" }),
      item("pc", "cli", "cli", "gcloud", "not_checked", { detail: "Its status command did not answer in 20 s." }),
      item("pc", "environment", "credential", "ACME_API_KEY", "everywhere"),
      item("account", "account_connector", "connector", "claude.ai Supabase", "not_given"),
    ],
  },
  projects: [
    { name: "acme", path: "C:/work/acme", checked_at: AT, items: [
      item("project", "service", "service", "supabase", "set", { target: "Supabase project …k3tv", credentials: [{ name: "SUPABASE_URL", is_resolved: true }, { name: "SUPABASE_KEY", is_resolved: false }] }),
      item("project", "mcp", "mcp", "supabase", "not_given", { target: "Supabase project …k3tv" }),
    ] },
    { name: "globex", path: "C:/work/globex", checked_at: AT, items: [
      item("project", "service", "service", "supabase", "missing", { target: "Supabase project …q7wk", actions: ["store:SUPABASE_KEY"] }),
    ] },
    { name: "initech", path: "C:/work/initech", checked_at: "0001-01-01T00:00:00Z", checking: true, items: [] },
  ],
  goblins: [
    { task: "t-1", generation: "g-1", project: "acme", harness: "claude", is_confirmed: true, checked_at: AT, items: [
      item("goblin", "failed", "mcp", "acme-docs", "failed", { detail: "Connection closed" }),
      item("goblin", "carried", "service", "github", "set", { grant: "revoke" }),
      item("goblin", "loaded", "mcp", "acme-search", "verified", { tools: ["search_pages"] }),
    ] },
    { task: "t-2", generation: "g-2", project: "globex", harness: "codex", is_confirmed: false, note: "Codex does not record which servers loaded.", checked_at: AT, items: [] },
  ],
});
const nameOf = (task: string) => ({ "t-1": "Zeke - Touch Wrangler", "t-2": "Ivy - Window Painter" })[task] ?? task;

test("every row carries the level its item is of, its name in proper case, and where it is from", () => {
  // Arrange
  const rows = allRows(snapshot(), nameOf);

  // Act
  const found = rows.map((row) => [row.level, row.name, row.project, row.task, row.origin]);

  // Assert
  assert.deepEqual(found, [
    ["pc", "GitHub CLI", "", "", "This PC"], ["pc", "Google Cloud CLI", "", "", "This PC"], ["pc", "ACME_API_KEY", "", "", "This PC"], ["account", "Supabase", "", "", "Your Claude and Codex"],
    ["project", "Supabase", "acme", "", "acme"], ["project", "Supabase", "acme", "", "acme"], ["project", "Supabase", "globex", "", "globex"],
    ["goblin", "Acme Docs", "acme", "t-1", "Zeke - Touch Wrangler in acme"], ["goblin", "GitHub", "acme", "t-1", "Zeke - Touch Wrangler in acme"], ["goblin", "Acme Search", "acme", "t-1", "Zeke - Touch Wrangler in acme"],
  ]);
});

test("same-named services of two projects are two rows, each with its project and its own target", () => {
  // Arrange
  const rows = allRows(snapshot(), nameOf).filter((row) => row.level === "project" && row.group === "service");

  // Act
  const found = rows.map((row) => [row.name, row.project, row.target, row.key]);

  // Assert
  assert.deepEqual(found.map(([name, project, target]) => [name, project, target]), [["Supabase", "acme", "Supabase project …k3tv"], ["Supabase", "globex", "Supabase project …q7wk"]]);
  assert.equal(new Set(found.map(([, , , key]) => key)).size, 2);
});

test("two goblins of one project that carry the same item are two rows with their own keys", () => {
  // Arrange
  const view = snapshot();
  const twin = { ...view.goblins[0], task: "t-3" };

  // Act
  const rows = allRows({ ...view, goblins: [view.goblins[0], twin] }, nameOf).filter((row) => row.level === "goblin" && row.connection === "mcp:acme-docs");

  // Assert
  assert.deepEqual(rows.map((row) => [row.project, row.task]), [["acme", "t-1"], ["acme", "t-3"]]);
  assert.equal(new Set(rows.map((row) => row.key)).size, 2);
});

test("a search finds items at every level, the words in any order, and groups them by where they live", () => {
  // Arrange
  const rows = allRows(snapshot(), nameOf);

  // Act
  const byName = groupByScope(searchRows(rows, "supabase"));
  const byProjectAndTarget = searchRows(rows, "K3TV supabase");
  const byGoblin = searchRows(rows, "zeke");
  const byCredential = searchRows(rows, "supabase_key");
  const byTool = searchRows(rows, "search_pages");

  // Assert
  assert.deepEqual(byName.map(({ title, rows: found }) => [title, found.map((row) => row.project)]), [["Your Claude and Codex", [""]], ["Projects", ["acme", "acme", "globex"]]]);
  assert.deepEqual(byProjectAndTarget.map((row) => [row.group, row.project]), [["service", "acme"], ["mcp", "acme"]]);
  assert.deepEqual(byGoblin.map((row) => row.name), ["Acme Docs", "GitHub", "Acme Search"]);
  assert.deepEqual(byCredential.map((row) => row.project), ["acme"]);
  assert.deepEqual(byTool.map((row) => row.level), ["goblin"]);
  assert.deepEqual(searchRows(rows, "   "), []);
  assert.deepEqual(searchRows(rows, "nothing like this"), []);
});

test("Needs a look holds the items in trouble from every level, a check that did not finish among them, and none that are only quiet", () => {
  // Arrange
  const rows = allRows(snapshot(), nameOf);

  // Act
  const trouble = needsLook(rows).map((row) => [row.level, row.name, row.word]);

  // Assert
  assert.deepEqual(trouble, [["pc", "Google Cloud CLI", "Not checked"], ["pc", "ACME_API_KEY", "Every goblin has it"], ["project", "Supabase", "Missing"], ["goblin", "Acme Docs", "Failed to load"]]);
});

test("rows are grouped in the order given, any group it does not name last", () => {
  // Arrange
  const rows = allRows(snapshot(), nameOf).filter((row) => row.level === "goblin");

  // Act
  const groups = groupByGroup(rows, ["loaded", "failed"]).map((group) => [group.title, group.rows.length]);

  // Assert
  assert.deepEqual(groups, [["Loaded by its session", 1], ["Failed to load", 1], ["Carries", 1]]);
});

test("every row says the scope it lives in: this PC's and the harness's Global, your own Claude's Yours only, a project's Local and a goblin's Goblin", () => {
  // Arrange
  const view = snapshot();
  view.machine.items.push({ ...view.machine.items[0], id: "harness:claude", level: "account", group: "harness", kind: "harness", name: "claude" });

  // Act
  const scopes = allRows(view, nameOf).map((row) => [row.name, row.scope]);

  // Assert
  assert.deepEqual(scopes, [
    ["GitHub CLI", "global"], ["Google Cloud CLI", "global"], ["ACME_API_KEY", "global"], ["Supabase", "yours"], ["Claude Code", "global"],
    ["Supabase", "local"], ["Supabase", "local"], ["Supabase", "local"],
    ["Acme Docs", "goblin"], ["GitHub", "goblin"], ["Acme Search", "goblin"],
  ]);
});

test("the projects and goblins lists say how much each holds, what needs a look and whether it was checked", () => {
  // Arrange
  const view = snapshot();

  // Act
  const projects = projectRows(view).map((row) => [row.name, row.about, row.word, row.tone, row.isChecking]);
  const goblins = goblinRows(view, nameOf, (task) => task === "t-1" ? "builder" : "tester").map((row) => [row.name, row.about, row.word, row.tone, row.persona]);

  // Assert
  assert.deepEqual(projects, [
    ["acme", "2 connectors · 1 goblin", "", "quiet", false],
    ["globex", "1 connector · 1 goblin", "1 to look at", "trouble", false],
    ["initech", "0 connectors", "Not checked yet", "quiet", true],
  ]);
  assert.deepEqual(goblins, [
    ["Zeke - Touch Wrangler", "Carries 1 · Claude", "1 server failed to load", "trouble", "builder"],
    ["Ivy - Window Painter", "Carries none · Codex · Not confirmed by its session", "", "quiet", "tester"],
  ]);
});

test("the snapshot says whether any level is being checked and when its oldest check ended", () => {
  // Arrange
  const view = snapshot();

  // Act and Assert
  assert.equal(isAnyChecking(view), true);
  assert.equal(oldestCheck(view), AT);
  assert.equal(isAnyChecking({ ...view, projects: view.projects.map((project) => ({ ...project, isChecking: false })) }), false);
  assert.equal(oldestCheck({ machine: { items: [], checkedAt: "0001-01-01T00:00:00Z", isChecking: false, error: "" }, projects: [], goblins: [], ceo: null, catalog: [] }), "");
});

test("a snapshot with a level that is not one of the five is refused rather than drawn, and the CEO's own level is drawn", () => {
  // Arrange
  const broken = { machine: { items: [item("planet", "cli", "cli", "gh", "set")] }, projects: [], goblins: [] };
  const withCeo = { machine: { items: [] }, projects: [], goblins: [], ceo: { harness: "claude", is_confirmed: true, items: [item("ceo", "loaded", "mcp", "github", "verified")] } };

  // Act
  const drawn = parseConnectorSnapshot(withCeo);

  // Assert
  assert.throws(() => parseConnectorSnapshot(broken), /Invalid connector level/);
  assert.deepEqual(drawn.ceo?.items.map((row) => row.level + " " + row.name), ["ceo github"]);
});

test("each row belongs to the harness or account it comes from, and to OpenRouter where it names an OpenRouter key", () => {
  // Arrange
  const view = parseConnectorSnapshot({
    machine: { checked_at: AT, items: [
      item("account", "harness", "harness", "claude", "verified"), item("account", "harness", "harness", "codex", "set"), item("account", "harness", "harness", "pi", "set"),
      item("pc", "built_in", "mcp", "claude-in-chrome", "set", { source: "Claude" }),
      item("account", "account_connector", "connector", "claude.ai Gmail", "not_given", { source: "~/.claude.json" }),
      item("account", "user_config", "mcp", "notes", "set", { source: "~/.codex/config.toml" }),
      item("pc", "environment", "credential", "OPENROUTER_API_KEY", "everywhere", { source: "this PC's user environment" }),
      item("pc", "cli", "cli", "gh", "verified", { source: "PATH" }),
    ] },
    projects: [{ name: "acme", path: "C:/work/acme", checked_at: AT, items: [
      item("project", "service", "service", "openrouter", "set", { credentials: [{ name: "OPENROUTER_API_KEY", is_resolved: true }] }),
    ] }],
    goblins: [{ task: "t-2", generation: "g-2", project: "acme", harness: "codex", is_confirmed: false, checked_at: AT, items: [item("goblin", "carried", "service", "openrouter", "set")] }],
  });
  const rows = allRows(view, nameOf);

  // Act
  const accounts = rows.map((row) => [row.name, row.accounts]);

  // Assert
  assert.deepEqual(accounts, [
    ["Claude Code", ["claude"]], ["Codex", ["codex"]], ["Pi", ["pi"]], ["Claude in Chrome", ["claude"]], ["Gmail", ["claude"]], ["Notes", ["codex"]],
    ["OPENROUTER_API_KEY", ["openrouter"]], ["GitHub CLI", []], ["OpenRouter", ["openrouter"]], ["OpenRouter", ["codex", "openrouter"]],
  ]);
  assert.deepEqual(accountChoices(rows), ["claude", "codex", "pi", "openrouter"]);
  assert.deepEqual(inAccount(rows, "openrouter").map((row) => row.origin), ["This PC", "acme", "Ivy - Window Painter in acme"]);
  assert.equal(inAccount(rows, "").length, rows.length);
});

test("the switch offers only Claude, Codex, Pi and OpenRouter, never another harness a goblin runs on", () => {
  // Arrange: a goblin on a harness outside the four.
  const view = parseConnectorSnapshot({
    machine: { checked_at: AT, items: [item("account", "harness", "harness", "claude", "verified")] },
    projects: [],
    goblins: [{ task: "t-3", generation: "g-3", project: "acme", harness: "kimi", is_confirmed: true, checked_at: AT, items: [item("goblin", "carried", "service", "github", "set")] }],
  });

  // Act
  const choices = accountChoices(allRows(view, nameOf));

  // Assert
  assert.deepEqual(choices, ["claude"]);
});
