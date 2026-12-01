import { test } from "node:test";
import assert from "node:assert/strict";
import { addTargets, addWords, discoverEntries, discoverLine, filterEntries } from "./connector-discover.ts";
import { allRows } from "./connector-rows.ts";
import { parseConnectorSnapshot, type CatalogEntry } from "./connector-snapshot.ts";

const AT = "2026-11-25T10:00:00Z";
const item = (group: string, name: string, extra: object = {}) => ({ id: group + ":" + name, level: "project", group, kind: group, name, status: "set", checked_at: AT, ...extra });
const CATALOG: CatalogEntry[] = [
  { id: "service:stripe", name: "Stripe", kind: "service", credentials: ["STRIPE_SECRET_KEY"], url: "https://dashboard.stripe.com/apikeys" },
  { id: "mcp:sentry", name: "Sentry", kind: "mcp", credentials: [], url: "https://mcp.sentry.dev/mcp" },
  { id: "service:openrouter", name: "OpenRouter", kind: "service", credentials: ["OPENROUTER_API_KEY"], url: "https://openrouter.ai/settings/keys" },
];
const view = parseConnectorSnapshot({
  machine: { checked_at: AT, items: [] },
  projects: [
    { name: "acme", path: "C:/work/acme", checked_at: AT, items: [
      item("service", "openrouter", { credentials: [{ name: "OPENROUTER_API_KEY", is_resolved: true }] }),
      item("service", "resend", { credentials: [{ name: "RESEND_API_KEY", is_resolved: false }] }),
      item("mcp", "docs", { target: "https://docs.acme.test/mcp" }),
    ] },
    { name: "globex", path: "C:/work/globex", checked_at: AT, items: [item("service", "openrouter")] },
  ],
  goblins: [],
  catalog: CATALOG,
});
const projects = ["acme", "globex"];
const entries = () => discoverEntries(view.catalog, allRows(view, (task) => task), projects);

test("Discover offers the catalog and what one project declares that another lacks, each once by name, and leaves out what every project has", () => {
  // Arrange and Act
  const offered = entries().map((entry) => [entry.key, entry.name, entry.from, entry.projects, discoverLine(entry)]);

  // Assert
  assert.deepEqual(offered, [
    ["mcp:docs", "Docs", "acme", ["acme"], "MCP server · In acme"],
    ["service:resend", "Resend", "acme", ["acme"], "Service · In acme"],
    ["mcp:sentry", "Sentry", "", [], "MCP server · mcp.sentry.dev"],
    ["service:stripe", "Stripe", "", [], "Service"],
  ]);
});

test("Add offers only the projects that lack an entry", () => {
  // Arrange
  const resend = entries().find((entry) => entry.key === "service:resend")!;
  const stripe = entries().find((entry) => entry.key === "service:stripe")!;

  // Act and Assert
  assert.deepEqual(addTargets(resend, projects), ["globex"]);
  assert.deepEqual(addTargets(stripe, projects), ["acme", "globex"]);
});

for (const [kind, search, expected] of [
  ["all", "", ["Docs", "Resend", "Sentry", "Stripe"]],
  ["service", "", ["Resend", "Stripe"]],
  ["mcp", "", ["Docs", "Sentry"]],
  ["all", "STRIPE_secret", ["Stripe"]],
  ["all", "mcp server", ["Docs", "Sentry"]],
  ["service", "zapier", []],
] as const) {
  test(`Discover's ${kind} switch with the search "${search}" lists ${expected.join(", ") || "nothing"}`, () => {
    // Arrange and Act
    const names = filterEntries(entries(), kind, search).map((entry) => entry.name);

    // Assert
    assert.deepEqual(names, expected);
  });
}

test("Add's question says what it changes: a service's auth.json and its credential names, or a server asked of the CEO through a pull request", () => {
  // Arrange
  const [docs, resend, sentry, stripe] = entries();

  // Act and Assert
  assert.equal(addWords(stripe, "globex"), "Add declares Stripe in globex's auth.json, from the catalog. Then store STRIPE_SECRET_KEY from its row.");
  assert.equal(addWords(resend, "globex"), "Add declares Resend in globex's auth.json, copied from acme's auth.json. Then store RESEND_API_KEY from its row.");
  assert.equal(addWords(sentry, "acme"), "Goblins get MCP servers from acme's .mcp.json, a file of its repository, so Add asks the CEO to add Sentry there through a pull request.");
  assert.equal(addWords(docs, "globex"), "Goblins get MCP servers from globex's .mcp.json, a file of its repository, so Add asks the CEO to add Docs there through a pull request, its entry copied from acme's .mcp.json.");
});

test("a catalog entry of a kind Discover does not offer is refused rather than drawn", () => {
  // Arrange
  const broken = { machine: { items: [] }, projects: [], goblins: [], catalog: [{ id: "skill:x", name: "X", kind: "skill" }] };

  // Act and Assert
  assert.throws(() => parseConnectorSnapshot(broken), /Invalid catalog entry/);
});
