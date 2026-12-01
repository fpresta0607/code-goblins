import type { ConnectorRow } from "./connector-rows.ts";
import type { CatalogEntry } from "./connector-snapshot.ts";

// A connector Discover offers to add (#3021): a service, which Add declares in
// a project's auth.json by its credential names, or an MCP server, which Add
// asks the CEO to put in a project's .mcp.json through a pull request. It
// comes from the supervisor's catalog, or from a project that already
// declares it, which from names and Add copies it from. It lists the projects
// that have it, which Add does not offer.
export interface DiscoverEntry {
  key: string;
  name: string;
  logoName: string;
  kind: "service" | "mcp";
  url: string;
  credentials: string[];
  from: string;
  projects: string[];
}

export type DiscoverKind = "all" | DiscoverEntry["kind"];

const KIND_WORDS: Record<DiscoverEntry["kind"], string> = { service: "Service", mcp: "MCP server" };

const host = (url: string): string => URL.canParse(url) ? new URL(url).host : "";

// An entry's one quiet line: what it is, then the projects that have it, or
// for a server only the catalog knows, where it runs.
export function discoverLine(entry: DiscoverEntry): string {
  const where = entry.projects.length > 2 ? "In " + entry.projects[0] + " and " + (entry.projects.length - 1) + " more"
    : entry.projects.length ? "In " + entry.projects.join(" and ") : entry.kind === "mcp" ? host(entry.url) : "";
  return [KIND_WORDS[entry.kind], where].filter(Boolean).join(" · ");
}

// What Discover offers, by name: the catalog's connectors, then the services
// and servers one project declares that the catalog does not hold, each once
// with the projects that have it, leaving out what every project has.
export function discoverEntries(catalog: CatalogEntry[], rows: ConnectorRow[], projects: string[]): DiscoverEntry[] {
  const found = new Map<string, DiscoverEntry>(catalog.map((entry) => [entry.id, {
    key: entry.id, name: entry.name, logoName: entry.id.slice(entry.id.indexOf(":") + 1), kind: entry.kind, url: entry.url, credentials: entry.credentials, from: "", projects: [],
  }]));
  for (const row of rows) {
    if (row.level !== "project" || (row.group !== "service" && row.group !== "mcp")) continue;
    // Add copies the first project's entry word for word, so its credential names are that project's alone.
    const entry = found.get(row.connection) ?? {
      key: row.connection, name: row.name, logoName: row.logoName, kind: row.group, url: row.target, credentials: row.credentials.map((credential) => credential.name), from: row.project, projects: [],
    };
    if (!entry.projects.includes(row.project)) entry.projects.push(row.project);
    found.set(row.connection, entry);
  }
  return [...found.values()]
    .filter((entry) => projects.some((project) => !entry.projects.includes(project)))
    .sort((first, second) => first.name.localeCompare(second.name));
}

// The projects Add can put an entry in: every listed one that lacks it.
export const addTargets = (entry: DiscoverEntry, projects: string[]): string[] => projects.filter((project) => !entry.projects.includes(project));

// Entries of the kind asked for whose name, kind or credential names hold
// every word of the search.
export function filterEntries(entries: DiscoverEntry[], kind: DiscoverKind, search: string): DiscoverEntry[] {
  const words = search.toLowerCase().split(/\s+/).filter(Boolean);
  return entries.filter((entry) => (kind === "all" || entry.kind === kind)
    && words.every((word) => [entry.name, KIND_WORDS[entry.kind], ...entry.credentials].join("\n").toLowerCase().includes(word)));
}

// What Add will do, in the words its question says before anything changes.
export function addWords(entry: DiscoverEntry, project: string): string {
  if (entry.kind === "mcp") {
    return "Goblins get MCP servers from " + project + "'s .mcp.json, a file of its repository, so Add asks the CEO to add " + entry.name
      + " there through a pull request" + (entry.from ? ", its entry copied from " + entry.from + "'s .mcp.json." : ".");
  }
  const names = entry.credentials.length ? " Then store " + entry.credentials.join(" and ") + " from its row." : "";
  return "Add declares " + entry.name + " in " + project + "'s auth.json, " + (entry.from ? "copied from " + entry.from + "'s auth.json." : "from the catalog.") + names;
}
