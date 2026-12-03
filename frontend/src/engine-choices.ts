import { shortModel } from "./model-name.ts";
import type { HarnessPanel } from "./terminalStream.ts";

export type EngineSetting = "model" | "effort";

// The effort levels the harnesses name, from the least to the most: pi's off
// and minimal, Codex's minimal, and Claude Code's max above every other.
const EFFORT_RANKS = ["off", "minimal", "low", "medium", "high", "xhigh", "max", "auto"];

// effortTone is how a level is coloured in Code Goblins' palette, as Claude
// Code colours its own (the Overlord, 2026-10-27: "max being rainbow, and as
// it goes lower it just becomes a more dull color"): the lowest dull, then
// light, rising through green to purple, and max a rainbow. A level
// no harness named here, and auto, which picks for itself, stay plain.
export function effortTone(level: string): string {
  return { off: "dull", minimal: "dull", low: "light", medium: "green", high: "teal", xhigh: "purple", max: "max" }[level] ?? "plain";
}

// MODES are the permission modes Claude Code 2.1.302 cycles with Shift+Tab, by
// the words its footer names each with, the name the board gives it and its
// tone. Each mode has a colour of its own, so he tells them apart at a glance,
// and no icon (the Overlord, 2026-10-28: "I don't like that it has the same
// color for every mode, and the icons are all the same").
export const MODES = [
  { mode: "manual mode", name: "Manual", tone: "manual" },
  { mode: "accept edits", name: "Accept edits", tone: "edits" },
  { mode: "plan mode", name: "Plan", tone: "plan" },
  { mode: "auto mode", name: "Auto", tone: "auto" },
  { mode: "don't ask", name: "Don't ask", tone: "unasked" },
  { mode: "bypass permissions", name: "Bypass", tone: "bypass" },
] as const;

// effortsInOrder sorts a harness's levels from the least to the most.
export function effortsInOrder(levels: string[]): string[] {
  return [...levels].sort((first, second) => EFFORT_RANKS.indexOf(first) - EFFORT_RANKS.indexOf(second));
}

// The provider a pi model's id names before its last slash, and the window in
// brackets an id such as claude-opus-5-5[1m] adds.
const provider = (id: string) => /^.*\//.exec(id.trim())?.[0] ?? "";
const modelWindow = (id: string) => /\[([^\]]*)\]$/.exec(id.trim())?.[1] ?? "";

// A model's identity: its provider, its short name and its window, so a dated
// and an undated id of one model are one, and the same model from two
// providers, or with another window, two.
const modelKey = (id: string) => provider(id) + shortModel(id) + "[" + modelWindow(id) + "]";

// modelLabel is a model's name as the pane lists it: its short name, and the
// window its name adds, such as 1M, so the two read apart (#3179).
export function modelLabel(name: string): string {
  const window = modelWindow(name);
  return (shortModel(name) || name) + (window ? " " + window.toUpperCase() : "");
}

// modelsInOrder is a harness's models in the order the model pane lists them
// (#3179): the one the session runs first, then the newest of each family,
// then each family's older versions, newest first, the families in the
// catalog's order. A family's name alone, as Fable beside Fable 5.2, sets one
// of its versions, so it is left out while a version of it from the same
// provider is listed, as is a second entry for a model already listed, unless
// the session runs it.
export function modelsInOrder<Model extends { id: string; name: string }>(models: Model[], running?: Model): Model[] {
  const listedKeys = new Set(running ? [modelKey(running.id)] : []);
  const parts = models.flatMap((model) => {
    if (model !== running && listedKeys.has(modelKey(model.id))) return [];
    listedKeys.add(modelKey(model.id));
    const label = shortModel(model.name) || model.name;
    const version = /\d+(?:\.\d+)*/.exec(label)?.[0];
    const family = provider(model.id) + label.replace(version ?? "", " ").split(/[\s-]+/).filter(Boolean).join(" ").toLowerCase();
    return [{ model, family, version: version ? version.split(".").map(Number) : null }];
  });
  const versioned = new Set(parts.filter((part) => part.version).map((part) => part.family));
  const listed = parts.filter((part) => part.version || part.model === running || !versioned.has(part.family));
  const newest = (first: { version: number[] | null }, second: { version: number[] | null }) => {
    const [one, two] = [first.version ?? [], second.version ?? []];
    const at = Array.from({ length: Math.max(one.length, two.length) }, (_, index) => index).find((index) => (one[index] ?? 0) !== (two[index] ?? 0));
    return at === undefined ? 0 : (two[at] ?? 0) - (one[at] ?? 0);
  };
  const families = [...new Set(listed.map((part) => part.family))].map((family) => listed.filter((part) => part.family === family).sort(newest).map((part) => part.model));
  const ordered = [...families.map((family) => family[0]), ...families.flatMap((family) => family.slice(1))];
  return running ? [running, ...ordered.filter((model) => model !== running)] : ordered;
}

// engineCommand is the line that sets a session's model or effort in its
// harness at once, with the value after the command: Claude Code's /model and
// /effort, and pi's /model and /thinking (pi 1.4.0's interactive mode takes
// the value after either). Codex's /model takes no value and only opens its
// picker, so it has none: the box answers that picker instead (codexChoice).
export function engineCommand(harness: string, setting: EngineSetting, value: string): string | null {
  if (harness === "claude") return (setting === "model" ? "/model " : "/effort ") + value;
  if (harness === "pi") return (setting === "model" ? "/model " : "/thinking ") + value;
  return null;
}

// settingCommand is the setting a line he typed asks to change, when its
// command is one the box has a control for: /model, Claude Code's /effort
// and pi's /thinking, with the value typed after it, if any. Modern Chat
// opens its own pane for these instead of the harness's terminal menu.
export function settingCommand(harness: string, text: string): { setting: EngineSetting; value: string } | null {
  const match = /^\/(\S+)(?:\s+(.*))?$/.exec(text.trim());
  if (!match) return null;
  const value = (match[2] ?? "").trim();
  if (match[1] === "model" && ["claude", "codex", "pi"].includes(harness)) return { setting: "model", value };
  if (match[1] === "effort" && harness === "claude" || match[1] === "thinking" && harness === "pi") return { setting: "effort", value };
  return null;
}

// heads says whether a choice's text begins with name as a whole: followed
// by nothing, a space or what Codex adds in brackets, such as "(current)", so
// gpt-6-sol never picks gpt-6-sol-mini.
const heads = (text: string, name: string) => {
  const said = text.trim().toLowerCase(), head = name.trim().toLowerCase();
  return !!head && said.startsWith(head) && (said.length === head.length || /^[\s(]/.test(said.slice(head.length)));
};

// Codex names xhigh "Extra high" in its picker.
const CODEX_EFFORT_WORDS: Record<string, string> = { xhigh: "extra high" };

// codexChoice is the index of the choice in Codex's open /model picker that
// is the model or the effort the box set out to pick, or -1 while the picker
// shows neither: its model list names each model by its slug or its display
// name, and its reasoning list each level by its word.
export function codexChoice(panel: HarnessPanel, setting: EngineSetting, value: string, name = ""): number {
  return panel.choices.findIndex((choice) => setting === "model"
    ? heads(choice.text, value) || heads(choice.text, name)
    : heads(choice.text, CODEX_EFFORT_WORDS[value] ?? value) || heads(choice.text, value));
}
