import { test } from "node:test";
import assert from "node:assert/strict";
import { removePlan } from "./connector-remove.ts";

const row = (level: "pc" | "account" | "project" | "goblin", group: string, name: string, extra: { logoName?: string; project?: string; origin?: string; source?: string; connection?: string } = {}) =>
  ({ level, group, name, logoName: extra.logoName ?? name, project: extra.project ?? "", origin: extra.origin ?? "", source: extra.source ?? "", connection: extra.connection ?? "" });

// A service or server is shown by a friendlier name than the one declared, so
// the question names the declared one: acme_docs and acme-docs both show as
// Acme Docs.
test("Remove's question names the one declaration it edits for each kind of item, and only what Code Goblins declares can be removed", () => {
  const cases: [ReturnType<typeof row>, boolean, string[]][] = [
    [row("pc", "environment", "ACME_API_KEY"), true, ["Deletes ACME_API_KEY from this PC's user environment", "every program started from now on no longer gets it", "a server in your Claude settings", "kept in the credential vault under ACME_API_KEY", "another value under that name, nothing changes"]],
    [row("project", "service", "Acme Docs", { logoName: "acme_docs", project: "globex" }), true, ["Takes the service acme_docs out of globex's auth.json", "stay in the vault", "globex's auth.removed.json"]],
    [row("project", "mcp", "Acme Docs", { logoName: "acme-docs", project: "globex" }), false, ["acme-docs is declared in globex's .mcp.json", "through a pull request"]],
    [row("goblin", "failed", "Acme Docs", { logoName: "acme-docs", origin: "Zeke in acme", connection: "failed:acme-docs" }), true, ["Takes acme-docs out of the task record of Zeke in acme", "next start", "Its working copy and every other connection stay"]],
    [row("goblin", "loaded", "Acme Search", { logoName: "acme_search", origin: "Zeke in acme", connection: "pending:acme_search" }), true, ["Takes acme_search out of the task record of Zeke in acme", "next start"]],
    // A server its session loaded is one the supervisor refuses to remove.
    [row("goblin", "loaded", "Acme Search", { logoName: "acme_search", origin: "Zeke in acme", source: "its session record", connection: "loaded:acme_search" }), false, ["Code Goblins does not declare Acme Search, read from its session record"]],
    [row("pc", "cli", "gcloud", { source: "gcloud auth list" }), false, ["Code Goblins does not declare gcloud, read from gcloud auth list", "change it where it lives"]],
    [row("account", "harness", "claude"), false, ["Code Goblins does not declare claude, so Remove leaves it"]],
  ];
  for (const [item, canRemove, words] of cases) {
    const plan = removePlan(item);
    assert.equal(plan.canRemove, canRemove, item.name);
    for (const said of words) assert.ok(plan.words.includes(said), item.name + ": " + plan.words);
  }
});
