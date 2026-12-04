import { countWords, searchRows, type ConnectorRow } from "./connector-rows.ts";
import type { ConnectorPress } from "./connector-snapshot.ts";

// One server of a session as the pane draws it: its row, its quiet line, why
// it failed when it did, where its switch stands, what a press on it does and
// the connection that press names. It reads On only while the session's own
// record says it loaded.
export interface ConnectorPick { row: ConnectorRow; said: string; reason?: string; isOn: boolean; press: ConnectorPress; connection: string }

export interface PickSection { title: string; picks: ConnectorPick[] }

// A search tops the pane once it lists more servers than this (#3200).
export const SEARCH_PAST = 8;

// The groups of what a session's own record says of its servers.
const SESSION_GROUPS = new Set(["loaded", "failed", "needs_sign_in"]);

// The name a server goes by in its session's tool names, which Claude Code
// writes with each character other than a letter, a digit, _ or - as _.
const toolName = (name: string) => name.replace(/[^A-Za-z0-9_-]/g, "_");

// What a session's record says of a server, in the pane's words: On with the
// tools it gave, Starting, Failed with why whole on a line of its own, or
// Needs sign-in. Only On is green; a server still starting is not trouble.
function sessionWords(row: ConnectorRow): { row: ConnectorRow; said: string; reason?: string } {
  if (row.group === "failed") return { row, said: "Failed", reason: row.detail };
  if (row.group === "needs_sign_in") return { row, said: "Needs sign-in" };
  if (row.tone === "verified") return { row, said: "On · " + countWords(row.tools.length, "tool") };
  return { row: { ...row, tone: "quiet" }, said: "Starting" };
}

// A goblin's servers, each once: those its session holds, then those it is
// given that load at its next terminal, then those it is not given, as the
// Connectors tab's page of a goblin lists them (#3010). A server of its
// project's .mcp.json whose entry holds a value is given or taken back; any
// other server its session holds stays as its project gives it.
export function goblinPicks(rows: ConnectorRow[], task: string, project: string): PickSection[] {
  const own = rows.filter((row) => row.level === "goblin" && row.task === task && row.kind === "mcp");
  const grants = new Map(own.filter((row) => row.grant !== "").map((row) => [toolName(row.logoName), row]));
  const session = own.filter((row) => SESSION_GROUPS.has(row.group));
  const held = new Set(session.map((row) => toolName(row.logoName)));
  const rest = [...grants.values()].filter((row) => !held.has(toolName(row.logoName)));
  const sections: PickSection[] = [
    { title: "Its session", picks: session.map((row) => {
      const grant = grants.get(toolName(row.logoName));
      const isGiven = !grant || grant.grant === "revoke";
      const words = sessionWords(row);
      return { ...words, said: words.said + (isGiven ? "" : " · leaves at its next terminal"), isOn: isGiven, press: !grant ? "" : isGiven ? "revoke" : "grant", connection: grant?.connection ?? "" };
    }) },
    { title: "Given from " + project, picks: rest.filter((row) => row.grant === "revoke").map((row) => ({ row, said: "Loads at its next terminal", isOn: true, press: "revoke", connection: row.connection })) },
    { title: "Not given", picks: rest.filter((row) => row.grant === "grant").map((row) => ({ row, said: "Off", isOn: false, press: "grant", connection: row.connection })) },
  ];
  return sections.filter((section) => section.picks.length > 0);
}

// What the row of a CEO's server whose config name the board cannot tell says
// of its dimmed switch (#3344).
const UNNAMED_REASON = "Its name in Claude Code's config could not be read, so only /mcp in the CEO's terminal turns it off.";

// The CEO's servers: those its session holds, which a press turns off, then
// those its Claude Code turned off for the CEO's home, which a press turns on.
// A press names a server as the CEO's config does, the row's own name, and a
// server whose config name the board cannot tell has none, which its row says.
export function ceoPicks(rows: ConnectorRow[]): PickSection[] {
  const own = rows.filter((row) => row.level === "ceo" && row.kind === "mcp");
  const sections: PickSection[] = [
    { title: "Its session", picks: own.filter((row) => SESSION_GROUPS.has(row.group)).map((row) => {
      const words = sessionWords(row);
      return { ...words, reason: row.grant ? words.reason : UNNAMED_REASON, isOn: true, press: row.grant, connection: row.logoName };
    }) },
    { title: "Turned off", picks: own.filter((row) => row.group === "disabled").map((row) => ({ row, said: "Off", isOn: false, press: row.grant, connection: row.logoName })) },
  ];
  return sections.filter((section) => section.picks.length > 0);
}

// The sections narrowed to the servers that hold every word of a search, as
// the Connectors tab's search finds rows, and whole while it is empty.
export function searchPicks(sections: PickSection[], search: string): PickSection[] {
  if (!search.trim()) return sections;
  const found = new Set(searchRows(sections.flatMap((section) => section.picks.map((pick) => pick.row)), search).map((row) => row.key));
  return sections.map((section) => ({ ...section, picks: section.picks.filter((pick) => found.has(pick.row.key)) })).filter((section) => section.picks.length > 0);
}
