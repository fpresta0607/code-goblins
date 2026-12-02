import { ago } from "./browser-logins.ts";
import { removePlan } from "./connector-remove.ts";
import type { ConnectorRow } from "./connector-rows.ts";
import { hasChecked, isStale } from "./connector-status.ts";

// What a connector's detail view says (#3021), as Claude's does for a
// plugin: its status, where it was read from, who gets it, what it points at
// and when it was checked. Its credential names and tools are listed apart.
export interface DetailField { label: string; value: string; isCopyable: boolean }

const WHO_GETS_IT = {
  global: () => "Every goblin on this PC, with no grant",
  local: (row: ConnectorRow) => "Goblins of " + row.project + ", when granted",
  goblin: (row: ConnectorRow) => "Only " + row.origin,
  yours: () => "Your own sessions. Goblins start without it.",
};

// A sentence starts with a capital, but a name it starts with keeps its own
// case, as acme's auth.json and ~/.claude.json do.
const OWN_WORDS = /^(this|its|every|built)\b/;
const sentence = (text: string): string => OWN_WORDS.test(text) ? text.charAt(0).toUpperCase() + text.slice(1) : text;

export function statusText(row: ConnectorRow): string {
  if (row.isChecking) return "Rechecking in the background";
  return row.detail && row.detail !== row.word ? row.word + ": " + row.detail : row.word;
}

export function detailFields(row: ConnectorRow, now: number): DetailField[] {
  const checked = hasChecked(row.checkedAt) ? ago(row.checkedAt, now) : "Not checked yet";
  const fields: DetailField[] = [
    { label: "Read from", value: sentence(row.source), isCopyable: false },
    { label: "Who gets it", value: WHO_GETS_IT[row.scope](row), isCopyable: false },
    { label: /^https?:\/\//.test(row.target) ? "Connector URL" : "Points at", value: row.target, isCopyable: /^https?:\/\//.test(row.target) },
    { label: "Last checked", value: checked.charAt(0).toUpperCase() + checked.slice(1) + (isStale(row.level, row.checkedAt, now) ? " · Stale" : ""), isCopyable: false },
  ];
  return fields.filter((field) => field.value !== "");
}

// The tools a detail view shows before Show all, as Claude's does.
export const SHOWN_TOOLS = 6;

// Whether a row offers Remove: what Code Goblins declares, and every item of
// Needs a look, whose Remove says where an item it cannot take away lives.
export const isRemovable = (row: ConnectorRow): boolean => !row.isPlace && (row.tone === "trouble" || removePlan(row).canRemove);
