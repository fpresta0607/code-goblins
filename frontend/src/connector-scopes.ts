import { goblinsOf, projectsInOrder, type ConnectorRow } from "./connector-rows.ts";
import type { ConnectorSnapshot } from "./connector-snapshot.ts";
import type { ConnectorScope } from "./connector-status.ts";
import type { Persona } from "./workflow.ts";

// What the Connectors page's tree and its scopes' pages hold (#3010, #3021),
// from the widest scope down: This PC, which every goblin gets; each project,
// one git repository, with its running goblins under it; and the Overlord's
// own Claude and Codex, which goblins start without.

// The tree lists every project with a goblin running, and at least this many.
const TREE_PROJECTS = 4;

export function listWords(parts: string[]): string {
  return parts.length < 2 ? parts.join("") : parts.slice(0, -1).join(", ") + " and " + parts[parts.length - 1];
}

// The line a list folds its rows past the first few into, as Claude's does:
// a few names, each once, then how many rows more.
export function foldWords(names: string[], shown = 3): string {
  const unique = [...new Set(names)];
  if (names.length <= shown && unique.length === names.length) return listWords(names);
  const named = unique.slice(0, shown);
  return named.join(", ") + " and " + (names.length - named.length) + " more";
}

// How many of the rows, which the harness switch may have narrowed, live in a scope.
export const scopeCount = (rows: ConnectorRow[], scope: ConnectorScope): number => rows.filter((row) => row.scope === scope).length;

export interface TreeGoblin { task: string; name: string; persona: Persona; isTroubled: boolean }
export interface TreeProject { name: string; count: number; isTroubled: boolean; goblins: TreeGoblin[] }

// The projects the tree lists, those with a goblin first, and how many more
// the Projects page lists, each counting and marking only the rows given.
export function treeProjects(snapshot: ConnectorSnapshot, rows: ConnectorRow[], nameOf: (task: string) => string, personaOf: (task: string) => Persona): { shown: TreeProject[]; more: number } {
  const isTroubled = (row: ConnectorRow) => row.tone === "trouble";
  const ordered = projectsInOrder(snapshot).map((project): TreeProject => {
    const own = rows.filter((row) => row.level === "project" && row.project === project.name);
    return {
      name: project.name, count: own.length, isTroubled: own.some(isTroubled),
      goblins: goblinsOf(snapshot, project.name).map((goblin) => ({
        task: goblin.task, name: nameOf(goblin.task), persona: personaOf(goblin.task), isTroubled: rows.some((row) => row.level === "goblin" && row.task === goblin.task && isTroubled(row)),
      })),
    };
  });
  const shown = Math.max(TREE_PROJECTS, ordered.filter((project) => project.goblins.length > 0).length);
  return { shown: ordered.slice(0, shown), more: Math.max(0, ordered.length - shown) };
}

const isTrouble = (row: ConnectorRow) => row.tone === "trouble";
export const troubleFirst = (rows: ConnectorRow[]): ConnectorRow[] => [...rows.filter(isTrouble), ...rows.filter((row) => !isTrouble(row))];

// A project's connectors, trouble first: the MCP servers its repository's
// .mcp.json declares and the services Code Goblins keeps for it in its
// auth.json.
export function projectConnectors(rows: ConnectorRow[], name: string): ConnectorRow[] {
  return troubleFirst(rows.filter((row) => row.level === "project" && row.project === name));
}

// A goblin's rows: the services and servers of its project it is given and
// those it is not, and what its own session loaded, failed to load or is
// starting, trouble first.
export function goblinScope(rows: ConnectorRow[], task: string): { given: ConnectorRow[]; notGiven: ConnectorRow[]; session: ConnectorRow[] } {
  const own = rows.filter((row) => row.level === "goblin" && row.task === task);
  return {
    given: own.filter((row) => row.group === "carried"), notGiven: own.filter((row) => row.group === "not_given"),
    session: troubleFirst(own.filter((row) => row.group !== "carried" && row.group !== "not_given")),
  };
}

// The goblins of a project's item that can be given it or have it taken back,
// each by its own row of that item: a service of its auth.json or a server of
// its .mcp.json.
export function grantRows(rows: ConnectorRow[], item: ConnectorRow): ConnectorRow[] {
  if (item.level !== "project") return [];
  return rows.filter((row) => row.level === "goblin" && row.project === item.project && row.connection === item.connection && row.grant !== "");
}
