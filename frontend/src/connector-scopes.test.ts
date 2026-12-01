import { test } from "node:test";
import assert from "node:assert/strict";
import { allRows, inAccount } from "./connector-rows.ts";
import { foldWords, goblinScope, grantRows, listWords, projectConnectors, scopeCount, treeProjects } from "./connector-scopes.ts";
import { parseConnectorSnapshot } from "./connector-snapshot.ts";
import type { Persona } from "./workflow.ts";

const AT = "2026-11-25T10:00:00Z";
const item = (level: string, group: string, kind: string, name: string, status: string, extra: object = {}) => ({ id: kind + ":" + name, level, group, kind, name, status, checked_at: AT, ...extra });
const services = (count: number, troubled: number[] = []) => Array.from({ length: count }, (_, at) => item("project", "service", "service", "service-" + (at + 1), troubled.includes(at + 1) ? "missing" : "set"));
const project = (name: string, items: object[]) => ({ name, path: "C:/work/" + name, checked_at: AT, items });
const goblin = (task: string, name: string, items: object[]) => ({ task, generation: task + "-1", project: name, harness: "claude", is_confirmed: true, checked_at: AT, items });
const snapshot = () => parseConnectorSnapshot({
  machine: {
    checked_at: AT, items: [
      item("pc", "cli", "cli", "gh", "verified"), item("pc", "cli", "cli", "vercel", "set"),
      item("pc", "environment", "credential", "ACME_API_KEY", "everywhere"),
      item("pc", "built_in", "connector", "claude-in-chrome", "set"),
      item("account", "harness", "harness", "claude", "verified"), item("account", "harness", "harness", "codex", "set"),
      item("account", "account_connector", "connector", "claude.ai Supabase", "not_given"),
      item("account", "user_config", "mcp", "notes", "not_given"),
    ],
  },
  projects: [
    project("quiet-1", services(2)),
    project("acme", [...services(8, [7, 8]), item("project", "service", "service", "supabase", "set"), item("project", "mcp", "mcp", "supabase", "not_given"), item("project", "mcp", "mcp", "docs", "failed")]),
    project("quiet-2", []),
    project("globex", services(1)),
    project("quiet-3", services(3, [2])),
    project("quiet-4", services(1)),
    { name: "fresh", path: "C:/work/fresh", checked_at: "0001-01-01T00:00:00Z", items: [] },
  ],
  goblins: [
    goblin("t-1", "acme", [item("goblin", "carried", "service", "service-1", "set", { grant: "revoke" }), item("goblin", "carried", "service", "supabase", "set", { grant: "revoke" }), item("goblin", "not_given", "service", "service-2", "not_given", { grant: "grant" }), item("goblin", "loaded", "mcp", "search", "verified"), item("goblin", "failed", "mcp", "docs", "failed")]),
    goblin("t-2", "acme", [
      item("goblin", "carried", "service", "service-1", "set", { grant: "revoke" }), item("goblin", "carried", "mcp", "supabase", "set", { grant: "revoke" }),
      item("goblin", "not_given", "mcp", "docs", "not_given", { grant: "grant" }),
    ]),
    goblin("t-3", "globex", []),
  ],
});
const nameOf = (task: string) => ({ "t-1": "Zeke", "t-2": "Ivy", "t-3": "Fern" })[task] ?? task;
const personaOf = (task: string): Persona => task === "t-1" ? "builder" : "tester";

test("This PC counts what every goblin gets, the harness sign-ins with it, and leaves your own Claude and Codex out", () => {
  // Arrange
  const view = snapshot();

  // Act
  const counts = [scopeCount(allRows(view, nameOf), "global"), scopeCount(allRows(view, nameOf), "yours")];

  // Assert
  assert.deepEqual(counts, [6, 2]);
});

test("the tree lists projects with a goblin first, each with how many connectors it holds and whether one needs a look, its goblins under it", () => {
  // Arrange
  const view = snapshot();

  // Act
  const { shown, more } = treeProjects(view, allRows(view, nameOf), nameOf, personaOf);

  // Assert
  assert.deepEqual(shown.map((each) => [each.name, each.count, each.isTroubled]), [["acme", 11, true], ["globex", 1, false], ["quiet-1", 2, false], ["quiet-2", 0, false]]);
  assert.deepEqual(shown[0].goblins.map((each) => [each.name, each.persona, each.isTroubled]), [["Zeke", "builder", true], ["Ivy", "tester", false]]);
  assert.equal(more, 3);
});

test("the harness switch narrows the tree's counts and marks to the rows of that harness", () => {
  // Arrange
  const view = snapshot();
  const codex = inAccount(allRows(view, nameOf), "codex");

  // Act
  const { shown } = treeProjects(view, codex, nameOf, personaOf);

  // Assert
  assert.deepEqual([scopeCount(codex, "global"), scopeCount(codex, "yours")], [1, 0]);
  assert.deepEqual(shown.map((each) => [each.name, each.count, each.isTroubled]), [["acme", 0, false], ["globex", 0, false], ["quiet-1", 0, false], ["quiet-2", 0, false]]);
  assert.deepEqual(shown[0].goblins.map((each) => each.isTroubled), [false, false]);
});

test("the tree lists every project with a goblin, past the four it shows at least", () => {
  // Arrange
  const view = snapshot();
  view.goblins.push(...["quiet-1", "quiet-2", "quiet-3", "fresh"].map((name, at) => ({ ...view.goblins[2], task: "t-" + (at + 4), project: name })));

  // Act
  const { shown, more } = treeProjects(view, allRows(view, nameOf), nameOf, personaOf);

  // Assert
  assert.deepEqual(shown.map((each) => each.name), ["quiet-1", "acme", "quiet-2", "globex", "quiet-3", "fresh"]);
  assert.equal(more, 1);
});

test("a project's connectors are its repository's servers and its services, trouble first", () => {
  // Arrange
  const rows = allRows(snapshot(), nameOf);

  // Act
  const listed = projectConnectors(rows, "acme").map((row) => [row.name, row.word]);

  // Assert
  assert.deepEqual(listed.slice(0, 3), [["Service 7", "Missing"], ["Service 8", "Missing"], ["Docs", "Failed"]]);
  assert.equal(listed.length, 11);
});

test("a goblin's page parts what it is given, what it is not and what its session holds, its failures first", () => {
  // Arrange
  const rows = allRows(snapshot(), nameOf);

  // Act
  const zeke = goblinScope(rows, "t-1");
  const ivy = goblinScope(rows, "t-2");

  // Assert
  assert.deepEqual(zeke.given.map((row) => [row.name, row.grant]), [["Service 1", "revoke"], ["Supabase", "revoke"]]);
  assert.deepEqual(zeke.notGiven.map((row) => [row.name, row.grant]), [["Service 2", "grant"]]);
  assert.deepEqual(zeke.session.map((row) => [row.name, row.word]), [["Docs", "Failed to load"], ["Search", "Loaded"]]);
  assert.deepEqual(ivy.given.map((row) => [row.name, row.kind]), [["Service 1", "service"], ["Supabase", "mcp"]]);
  assert.deepEqual(ivy.notGiven.map((row) => [row.name, row.kind]), [["Docs", "mcp"]]);
});

test("a project's item can be given to or taken back from each goblin of the project by that goblin's row of the same item, a server apart from a service of its name", () => {
  // Arrange
  const rows = allRows(snapshot(), nameOf);
  const of = (group: string, name: string) => rows.find((row) => row.level === "project" && row.project === "acme" && row.group === group && row.name === name)!;

  // Act
  const service = grantRows(rows, of("service", "Supabase")).map((row) => [row.task, row.grant]);
  const server = grantRows(rows, of("mcp", "Supabase")).map((row) => [row.task, row.grant]);
  const quiet = grantRows(rows, of("service", "Service 3"));
  const ofGoblin = grantRows(rows, rows.find((row) => row.level === "goblin")!);

  // Assert
  assert.deepEqual([service, server, quiet, ofGoblin], [[["t-1", "revoke"]], [["t-2", "revoke"]], [], []]);
});

for (const [names, words] of [
  [[], ""], [["GitHub"], "GitHub"], [["GitHub", "Vercel", "Neon"], "GitHub, Vercel and Neon"],
  [["GitHub", "Vercel", "Neon", "Notion", "Qdrant"], "GitHub, Vercel, Neon and 2 more"], [["GitHub", "GitHub", "GitHub", "Neon"], "GitHub, Neon and 2 more"],
  [["GitHub", "GitHub"], "GitHub and 1 more"],
] as const) {
  test(`a fold of ${names.length} rows reads "${words}"`, () => {
    assert.equal(foldWords([...names]), words);
  });
}

for (const [parts, words] of [[[], ""], [["one"], "one"], [["one", "two"], "one and two"], [["one", "two", "three"], "one, two and three"]] as const) {
  test(`a list of ${parts.length} reads "${words}"`, () => {
    assert.equal(listWords([...parts]), words);
  });
}
