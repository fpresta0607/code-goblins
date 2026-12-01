import type { ConnectorRow } from "./connector-rows.ts";

// A connector Discover offers to add (#3021): a service, declared in a
// project's auth.json with its credential names, or an MCP server. It names
// the projects that already have it, which Add does not offer.
export interface DiscoverEntry {
  key: string;
  name: string;
  logoName: string;
  kind: "service" | "mcp";
  about: string;
  credentials: string[];
  projects: string[];
}

export type DiscoverKind = "all" | DiscoverEntry["kind"];

const KIND_WORDS: Record<DiscoverEntry["kind"], string> = { service: "Service", mcp: "MCP server" };

const inWords = (projects: string[]): string => "In " + (projects.length > 2 ? projects[0] + " and " + (projects.length - 1) + " more" : projects.join(" and "));

// The services and servers one project declares that another project does
// not, each once, with the projects that have it.
export function fromProjects(rows: ConnectorRow[], projects: string[]): DiscoverEntry[] {
  const found = new Map<string, DiscoverEntry>();
  for (const row of rows) {
    if (row.level !== "project" || (row.group !== "service" && row.group !== "mcp")) continue;
    const entry = found.get(row.connection) ?? { key: row.connection, name: row.name, logoName: row.logoName, kind: row.group, about: "", credentials: [], projects: [] };
    if (!entry.projects.includes(row.project)) entry.projects.push(row.project);
    entry.credentials = [...new Set([...entry.credentials, ...row.credentials.map((credential) => credential.name)])];
    found.set(row.connection, entry);
  }
  return [...found.values()]
    .filter((entry) => projects.some((project) => !entry.projects.includes(project)))
    .map((entry) => ({ ...entry, about: KIND_WORDS[entry.kind] + " · " + inWords(entry.projects) }));
}

// Entries of the kind asked for whose name, kind or credential names hold
// every word of the search.
export function filterEntries(entries: DiscoverEntry[], kind: DiscoverKind, search: string): DiscoverEntry[] {
  const words = search.toLowerCase().split(/\s+/).filter(Boolean);
  return entries.filter((entry) => (kind === "all" || entry.kind === kind)
    && words.every((word) => [entry.name, KIND_WORDS[entry.kind], ...entry.credentials].join("\n").toLowerCase().includes(word)));
}
