import { itemName } from "./connector-names.ts";
import type { Place } from "./connector-place.ts";
import type { ConnectorCredential, ConnectorGoblin, ConnectorItem, ConnectorLevel, ConnectorLevelResult, ConnectorPress, ConnectorProject, ConnectorSnapshot } from "./connector-snapshot.ts";
import { hasChecked, isStale, scopeOf, statusTone, statusWord, type ConnectorScope, type ConnectorTone } from "./connector-status.ts";
import type { Persona } from "./workflow.ts";

// What a refresh asks the supervisor to check again: the machine, one project,
// one goblin or the CEO's session.
export interface RefreshTarget { level: "machine" | "project" | "goblin" | "ceo"; scope: string }

// One row the page draws, whichever level it comes from. It carries its level,
// and for a row of a project or a goblin the project and the goblin it is
// of, so two projects' same-named services stay two rows, each with its own
// project and target. A row of a project or a goblin itself is a place row,
// which opens that place; every other row opens its own detail view.
export interface ConnectorRow {
  key: string;
  level: ConnectorLevel;
  scope: ConnectorScope;
  group: string;
  kind: string;
  name: string;
  // The name a logo is found by, empty for a project or a goblin.
  logoName: string;
  // Where it lives, in words: This PC, Your Claude and Codex, its project, or its goblin in its project.
  origin: string;
  target: string;
  // Where the check read it from, such as a project's auth.json.
  source: string;
  // What a place row holds, in words.
  about: string;
  word: string;
  tone: ConnectorTone;
  detail: string;
  checkedAt: string;
  isChecking: boolean;
  credentials: ConnectorCredential[];
  tools: string[];
  // The repairs a project's item offers, and what a press on a session's row does.
  actions: string[];
  grant: ConnectorPress;
  connection: string;
  project: string;
  task: string;
  refresh?: RefreshTarget;
  // The place it lives in, or for a place row the place it opens.
  place: Place;
  isPlace: boolean;
  // The harnesses and accounts it belongs to, by key, such as claude or openrouter.
  accounts: string[];
  // The board's picture of the goblin a goblin's place row opens.
  persona?: Persona;
  haystack: string;
}

const GROUP_TITLES: Record<string, string> = {
  cli: "Command-line tools", environment: "User environment credentials", built_in: "Built in to every goblin",
  harness: "Harness sign-ins", account_connector: "Your Claude account", user_config: "Your Claude and Codex config",
  service: "Services", mcp: "MCP servers",
  failed: "Failed to load", loaded: "Loaded by its session", carried: "Carries", not_given: "Not given",
  needs_sign_in: "Needs sign-in", disabled: "Turned off",
};

// What an item is, in the words of its row's quiet line.
const KIND_WORDS: Record<string, string> = {
  cli: "Command-line tool", harness: "Harness", environment: "User environment", built_in: "Built in",
  account_connector: "Claude account", user_config: "Your config", service: "Service", mcp: "MCP server", failed: "MCP server", loaded: "MCP server",
};

// The groups of This PC, in the order its page reads them.
export const PC_GROUPS = ["cli", "harness", "environment", "built_in"];

export const groupTitle = (group: string): string => GROUP_TITLES[group] ?? group;

export function kindWords(row: Pick<ConnectorRow, "group" | "kind">): string {
  return KIND_WORDS[row.group] ?? (row.kind === "mcp" ? "MCP server" : "Service");
}

export function countWords(count: number, singular: string, plural = singular + "s"): string {
  return count + " " + (count === 1 ? singular : plural);
}

// A row's one quiet line: its status in a word, Stale past its level's life,
// then where it lives where the list mixes places, or what it is where it
// does not. A place row says what needs a look and what it holds.
export function quietLine(row: ConnectorRow, now: number, showsOrigin: boolean): string {
  const state = row.isChecking ? "Rechecking" : row.word;
  const stale = !row.isChecking && isStale(row.level, row.checkedAt, now) ? "Stale" : "";
  const where = row.isPlace ? row.about : showsOrigin ? row.origin : kindWords(row);
  return [state, stale, where].filter(Boolean).join(" · ");
}

interface RowContext { level: ConnectorLevelResult; origin: string; project: string; task: string; harness: string; refresh?: RefreshTarget; place: Place }

// The harnesses and accounts the page can filter by, as their makers write
// them, in the order its switch lists them.
const ACCOUNT_NAMES: Record<string, string> = { claude: "Claude", codex: "Codex", pi: "Pi", openrouter: "OpenRouter" };

// The harness a machine item belongs to by where it was read.
const SOURCE_ACCOUNTS: Record<string, string> = { "~/.claude.json": "claude", Claude: "claude", "~/.codex/config.toml": "codex" };

const OPENROUTER = /openrouter/i;

// What an item belongs to: a harness's own sign-in, the Claude or Codex
// config it was read from, or the harness of the goblin whose session holds
// it; and OpenRouter where it names an OpenRouter key.
function itemAccounts(item: ConnectorItem, harness: string): string[] {
  const own = item.kind === "harness" ? item.name.toLowerCase() : harness || (SOURCE_ACCOUNTS[item.source] ?? "");
  const isOpenRouter = [item.name, item.target, ...item.credentials.map((credential) => credential.name)].some((text) => OPENROUTER.test(text));
  return [...new Set([own, isOpenRouter ? "openrouter" : ""])].filter(Boolean);
}

export const accountName = (account: string): string => ACCOUNT_NAMES[account] ?? account;

// The four harnesses and accounts the switch offers, those the rows belong to, in their order.
export function accountChoices(rows: ConnectorRow[]): string[] {
  const found = new Set(rows.flatMap((row) => row.accounts));
  return Object.keys(ACCOUNT_NAMES).filter((account) => found.has(account));
}

// The rows of one harness or account, or every row for none.
export const inAccount = (rows: ConnectorRow[], account: string): ConnectorRow[] => account ? rows.filter((row) => row.accounts.includes(account)) : rows;

function itemRow(item: ConnectorItem, context: RowContext): ConnectorRow {
  const name = itemName(item);
  const word = statusWord(item);
  return {
    key: [item.level, context.task || context.project, item.id].join("|"), level: item.level, scope: scopeOf(item), group: item.group, kind: item.kind, name, logoName: item.name,
    origin: context.origin, target: item.target, source: item.source, about: "", word, tone: statusTone(item.status), detail: item.detail,
    checkedAt: hasChecked(item.checkedAt) ? item.checkedAt : context.level.checkedAt, isChecking: context.level.isChecking,
    credentials: item.credentials, tools: item.tools, actions: item.actions, grant: item.grant, connection: item.id, project: context.project, task: context.task,
    refresh: context.refresh, place: context.place, isPlace: false, accounts: itemAccounts(item, context.harness),
    haystack: [name, item.name, word, kindWords(item), context.origin, item.target, item.source, item.detail, ...item.credentials.map((credential) => credential.name), ...item.tools].join("\n").toLowerCase(),
  };
}

// Every item of the snapshot, a row each: the machine's, then each project's,
// then each goblin's. nameOf is how a goblin is called by its task.
export function allRows(snapshot: ConnectorSnapshot, nameOf: (task: string) => string): ConnectorRow[] {
  const machine = snapshot.machine.items.map((item) => {
    const isYours = scopeOf(item) === "yours";
    return itemRow(item, { level: snapshot.machine, origin: isYours ? "Your Claude and Codex" : "This PC", project: "", task: "", harness: "", refresh: { level: "machine", scope: "" }, place: isYours ? { kind: "yours" } : { kind: "pc" } });
  });
  const projects = snapshot.projects.flatMap((project) => project.items.map((item) => itemRow(item, {
    level: project, origin: project.name, project: project.name, task: "", harness: "", refresh: { level: "project", scope: project.name }, place: { kind: "project", project: project.name },
  })));
  const goblins = snapshot.goblins.flatMap((goblin) => goblin.items.map((item) => itemRow(item, {
    level: goblin, origin: nameOf(goblin.task) + " in " + goblin.project, project: goblin.project, task: goblin.task, harness: goblin.harness, place: { kind: "goblin", task: goblin.task },
  })));
  return [...machine, ...projects, ...goblins];
}

// The CEO's own session's items, a row each (#3200). The CEO runs the
// Overlord's own Claude Code, so they live in Your Claude and Codex.
export function ceoRows(snapshot: ConnectorSnapshot): ConnectorRow[] {
  const { ceo } = snapshot;
  return ceo ? ceo.items.map((item) => itemRow(item, { level: ceo, origin: "The CEO", project: "", task: "", harness: ceo.harness, place: { kind: "yours" } })) : [];
}

export const needsLook = (rows: ConnectorRow[]): ConnectorRow[] => rows.filter((row) => row.tone === "trouble");

// Every row that holds all the words of a search, in any order and case.
export function searchRows(rows: ConnectorRow[], search: string): ConnectorRow[] {
  const words = search.toLowerCase().split(/\s+/).filter(Boolean);
  return words.length ? rows.filter((row) => words.every((word) => row.haystack.includes(word))) : [];
}

// Rows by where they live, the widest first: this PC, your Claude and Codex,
// projects and goblins.
export function groupByScope(rows: ConnectorRow[]): { title: string; rows: ConnectorRow[] }[] {
  const scopes: [string, ConnectorScope][] = [["This PC", "global"], ["Your Claude and Codex", "yours"], ["Projects", "local"], ["Goblins", "goblin"]];
  return scopes.map(([title, scope]) => ({ title, rows: rows.filter((row) => row.scope === scope) })).filter((each) => each.rows.length > 0);
}

// Rows in their groups, in the order given, any group the order does not name
// last.
export function groupByGroup(rows: ConnectorRow[], known: string[]): { group: string; title: string; rows: ConnectorRow[] }[] {
  const found = [...new Set(rows.map((row) => row.group))];
  const groups = [...known.filter((group) => found.includes(group)), ...found.filter((group) => !known.includes(group))];
  return groups.map((group) => ({ group, title: groupTitle(group), rows: rows.filter((row) => row.group === group) }));
}

function placeRow(level: ConnectorLevel, fields: { key: string; name: string; about: string; place: Place; result: ConnectorLevelResult; refresh?: RefreshTarget; troubled: number }): ConnectorRow {
  const { result, troubled } = fields;
  return {
    key: fields.key, level, scope: scopeOf({ level, group: "" }), group: "", kind: "", name: fields.name, logoName: "", origin: "", target: "", source: "", about: fields.about,
    word: !hasChecked(result.checkedAt) ? "Not checked yet" : troubled ? troubled + " to look at" : "",
    tone: troubled ? "trouble" : "quiet", detail: result.error, checkedAt: result.checkedAt, isChecking: result.isChecking,
    credentials: [], tools: [], actions: [], grant: "", connection: "", project: "", task: "", refresh: fields.refresh, place: fields.place, isPlace: true, accounts: [],
    haystack: [fields.name, fields.about].join("\n").toLowerCase(),
  };
}

export const troubledCount = (result: ConnectorLevelResult): number => result.items.filter((item) => statusTone(item.status) === "trouble").length;

// The goblins of a project, in the order the supervisor listed them.
export const goblinsOf = (snapshot: ConnectorSnapshot, project: string): ConnectorGoblin[] => snapshot.goblins.filter((goblin) => goblin.project === project);

// The projects, those with a goblin running first, each part in the order the
// supervisor listed them.
export function projectsInOrder(snapshot: ConnectorSnapshot): ConnectorProject[] {
  const isBusy = (project: ConnectorProject) => snapshot.goblins.some((goblin) => goblin.project === project.name);
  return [...snapshot.projects.filter(isBusy), ...snapshot.projects.filter((project) => !isBusy(project))];
}

export function projectRows(snapshot: ConnectorSnapshot): ConnectorRow[] {
  return projectsInOrder(snapshot).map((project) => {
    const goblins = goblinsOf(snapshot, project.name).length;
    const about = [countWords(project.items.length, "connector"), goblins ? countWords(goblins, "goblin") : ""].filter(Boolean).join(" · ");
    return placeRow("project", { key: "project|" + project.name, name: project.name, about, place: { kind: "project", project: project.name }, result: project, refresh: { level: "project", scope: project.name }, troubled: troubledCount(project) });
  });
}

export function goblinRows(snapshot: ConnectorSnapshot, nameOf: (task: string) => string, personaOf: (task: string) => Persona): ConnectorRow[] {
  return snapshot.goblins.map((goblin) => {
    const failed = goblin.items.filter((item) => item.group === "failed").length;
    const carries = goblin.items.filter((item) => item.group === "carried").length;
    const about = [carries ? "Carries " + carries : "Carries none", accountName(goblin.harness), goblin.isConfirmed ? "" : "Not confirmed by its session"].filter(Boolean).join(" · ");
    const row = { ...placeRow("goblin", { key: "goblin|" + goblin.task, name: nameOf(goblin.task), about, place: { kind: "goblin", task: goblin.task }, result: goblin, troubled: failed }), persona: personaOf(goblin.task) };
    return failed ? { ...row, word: countWords(failed, "server") + " failed to load" } : row;
  });
}

// When the oldest check among every level ended, or nothing when none has.
export function oldestCheck(snapshot: ConnectorSnapshot): string {
  const times = [snapshot.machine, ...snapshot.projects, ...snapshot.goblins].map((level) => level.checkedAt).filter(hasChecked);
  return times.sort((first, second) => Date.parse(first) - Date.parse(second))[0] ?? "";
}
