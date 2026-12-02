import { test } from "node:test";
import assert from "node:assert/strict";
import { detailFields, isRemovable, statusText } from "./connector-detail.ts";
import { allRows, quietLine, type ConnectorRow } from "./connector-rows.ts";
import { parseConnectorSnapshot } from "./connector-snapshot.ts";

const AT = "2026-11-25T10:00:00Z";
const NOW = Date.parse(AT) + 4 * 60_000;
const LATER = Date.parse(AT) + 2 * 60 * 60_000;
const item = (level: string, group: string, kind: string, name: string, status: string, extra: object = {}) => ({ id: kind + ":" + name, level, group, kind, name, status, checked_at: AT, ...extra });
const rows = (): ConnectorRow[] => allRows(parseConnectorSnapshot({
  machine: { checked_at: AT, items: [
    item("pc", "cli", "cli", "gh", "verified", { source: "gh auth status" }),
    item("account", "account_connector", "connector", "claude.ai Notion", "not_given", { source: "your Claude account", target: "https://mcp.notion.com/mcp" }),
  ] },
  projects: [{ name: "acme", path: "C:/work/acme", checked_at: AT, items: [
    item("project", "service", "service", "supabase", "missing", { source: "acme's auth.json", target: "Supabase project …k3tv", detail: "SUPABASE_KEY is not stored.", credentials: [{ name: "SUPABASE_KEY", is_resolved: false }] }),
    item("project", "mcp", "mcp", "docs", "set", { source: "this project's .mcp.json", target: "https://docs.example.test/mcp" }),
  ] }],
  goblins: [{ task: "t-1", generation: "g-1", project: "acme", harness: "claude", is_confirmed: true, checked_at: AT, items: [item("goblin", "failed", "mcp", "docs", "failed", { detail: "Connection closed" })] }],
}), (task) => task === "t-1" ? "Zeke" : task);
const named = (name: string, level: string) => rows().find((row) => row.name === name && row.level === level)!;

test("a connector's status says its word and why, and only its word when that is all there is", () => {
  // Arrange and Act
  const texts = [statusText(named("Supabase", "project")), statusText(named("GitHub CLI", "pc")), statusText({ ...named("GitHub CLI", "pc"), isChecking: true })];

  // Assert
  assert.deepEqual(texts, ["Missing: SUPABASE_KEY is not stored.", "Verified", "Rechecking in the background"]);
});

test("a project service's details say where it was read from, who gets it, what it points at and when it was checked, a name it starts with in its own case", () => {
  // Arrange and Act
  const fields = detailFields(named("Supabase", "project"), NOW).map((field) => [field.label, field.value, field.isCopyable]);

  // Assert
  assert.deepEqual(fields, [
    ["Read from", "acme's auth.json", false], ["Who gets it", "Goblins of acme, when granted", false],
    ["Points at", "Supabase project …k3tv", false], ["Last checked", "4 minutes ago", false],
  ]);
});

test("a connector at a URL offers it to copy, a sentence starts with a capital, and a check past its level's life says Stale", () => {
  // Arrange and Act
  const fields = detailFields(named("Docs", "project"), LATER).map((field) => [field.label, field.value, field.isCopyable]);
  const yours = detailFields(named("Notion", "account"), NOW).find((field) => field.label === "Who gets it")?.value;
  const goblin = detailFields(named("Docs", "goblin"), NOW).find((field) => field.label === "Who gets it")?.value;
  const pc = detailFields(named("GitHub CLI", "pc"), NOW).find((field) => field.label === "Who gets it")?.value;

  // Assert
  assert.deepEqual(fields, [
    ["Read from", "This project's .mcp.json", false], ["Who gets it", "Goblins of acme, when granted", false],
    ["Connector URL", "https://docs.example.test/mcp", true], ["Last checked", "2 hours ago · Stale", false],
  ]);
  assert.deepEqual([yours, goblin, pc], ["Your own sessions. Goblins start without it.", "Only Zeke in acme", "Every goblin on this PC, with no grant"]);
});

test("a detail leaves out what it does not know", () => {
  // Arrange
  const bare = { ...named("GitHub CLI", "pc"), source: "", target: "", checkedAt: "0001-01-01T00:00:00Z" };

  // Act
  const fields = detailFields(bare, NOW).map((field) => [field.label, field.value]);

  // Assert
  assert.deepEqual(fields, [["Who gets it", "Every goblin on this PC, with no grant"], ["Last checked", "Not checked yet"]]);
});

test("Remove is offered for what Code Goblins declares and for everything in trouble, never for a place", () => {
  // Arrange
  const all = rows();

  // Act
  const removable = all.filter(isRemovable).map((row) => [row.level, row.name]);

  // Assert
  assert.deepEqual(removable, [["project", "Supabase"], ["goblin", "Docs"]]);
  assert.equal(isRemovable({ ...all[2], isPlace: true }), false);
});

test("a row's quiet line says its status, Stale past its level's life, then what it is or, where places mix, where it lives", () => {
  // Arrange
  const supabase = named("Supabase", "project");

  // Act
  const lines = [quietLine(supabase, NOW, false), quietLine(supabase, NOW, true), quietLine(supabase, LATER, true), quietLine({ ...supabase, isChecking: true }, LATER, false)];

  // Assert
  assert.deepEqual(lines, ["Missing · Service", "Missing · acme", "Missing · Stale · acme", "Rechecking · Service"]);
});
