import type { PanelView } from "./GoblinPanel";
import type { Session, Snapshot, Task } from "./types.ts";
import { sessionEnd } from "./session-end.ts";

// The terminal deck's order: the switch keys go through the CEO first, then
// each goblin that has a terminal.

export const CEO_KEY = "ceo";
// The panel and the board each keep a usable width beside the divider.
const MIN_PANE = 360;
const MIN_BOARD = 280;
const DIVIDER = 10;

export interface DeckEntry { key: string; task?: Task }

export function switchOrder(tasks: Task[]): DeckEntry[] {
  return [{ key: CEO_KEY }, ...tasks.filter((task) => !!task.generation && !task.archived && !sessionEnd(task)).map((task) => ({ key: task.id, task }))];
}

export type SwitchKey = { step: 1 | -1 } | { index: number };

// Ctrl+Alt with Up or Down cycles through the terminals and with 1 to 9 jumps
// to that entry; the keys are matched by position, so a layout's characters
// never change them. Windows reports AltGr as Ctrl+Alt, so a key typed with
// AltGr, such as a brace on a German layout, stays the terminal's.
export function switchKey(event: { code: string; ctrlKey: boolean; altKey: boolean; shiftKey: boolean; metaKey: boolean; getModifierState: (key: string) => boolean }): SwitchKey | null {
  if (!event.ctrlKey || !event.altKey || event.shiftKey || event.metaKey || event.getModifierState("AltGraph")) return null;
  if (event.code === "ArrowDown") return { step: 1 };
  if (event.code === "ArrowUp") return { step: -1 };
  const digit = /^(?:Digit|Numpad)([1-9])$/.exec(event.code);
  return digit ? { index: Number(digit[1]) - 1 } : null;
}

export function switchTarget(order: DeckEntry[], current: string, key: SwitchKey): DeckEntry | undefined {
  if ("index" in key) return order[key.index];
  const at = order.findIndex((entry) => entry.key === current);
  if (at < 0) return order[0];
  return order[(at + key.step + order.length) % order.length];
}

// A deck slot shows a native terminal from its host, Herdr's view of a
// terminal still in Herdr, or an empty state that belongs to no backend.
export type DeckView = { kind: "host"; query: string } | { kind: "herdr" } | { kind: "empty"; text: string };

// A registered CEO with no native terminal is the live CEO still in Herdr.
// A view of a native CEO names when its terminal's host started, so a host
// that replaced it, as a restart does, is viewed afresh.
export function ceoView(snapshot: Pick<Snapshot, "ceo_terminal" | "ceo_terminal_since" | "ceo_runs" | "ceo_closed" | "ceo_opening">): DeckView {
  if (snapshot.ceo_terminal) return { kind: "host", query: new URLSearchParams({ ceo: snapshot.ceo_terminal, ...(snapshot.ceo_terminal_since ? { since: snapshot.ceo_terminal_since } : {}) }).toString() };
  if (snapshot.ceo_runs) return { kind: "herdr" };
  return { kind: "empty", text: snapshot.ceo_opening ? "The CEO is starting." : snapshot.ceo_closed ? "The CEO is closed." : "No CEO is running." };
}

// A goblin the comeback after a restart could not bring back has no
// terminal's host, so its slot says so and names the Task view's Restart and
// Stop, and no view of a terminal that is not there is opened.
export function goblinView(task: Task): DeckView {
  if (task.phase === "resuming" || task.phase === "stopping") return { kind: "empty", text: task.phase === "resuming" ? "Resuming session..." : "Stopping session..." };
  if (task.lifecycle?.action === "resume" && task.lifecycle.phase === "failed") return { kind: "empty", text: "Resume failed." };
  if (task.comeback?.state === "stopped") return { kind: "empty", text: "No terminal: this goblin did not come back after the restart. On its Task view, Restart under Harness brings it back and Stop retires it." };
  return task.backend === "native" ? { kind: "host", query: new URLSearchParams({ task: task.id, generation: task.generation }).toString() } : { kind: "herdr" };
}

// A queued task or a child session has no terminal of its own. A task with
// none yet shows status, its own, where its terminal will be.
export function idleView(task?: Task, node?: Session, status = ""): Extract<DeckView, { kind: "empty" }> {
  if (task && !task.generation) return { kind: "empty", text: status };
  return { kind: "empty", text: node ? "This child has no separate terminal." : "Select a goblin to see its terminal." };
}

// The panel opens beside the board and is maximized per view: the Board's
// terminal view and its task view each keep the Overlord's last choice. The
// Messages view shares the terminal's box, so it follows the terminal's
// choice and a switch between the two never resizes the terminal.
// Orchestration follows the task view's choice, so its graph, where goblins
// are picked, stays beside the panel.
export const MAXIMIZED_KEYS = { task: "ceo-pane-maximized", terminal: "ceo-terminal-maximized" } as const;

export function maximizedView(workspace: "Board" | "Orchestration", panel: PanelView): "task" | "terminal" {
  return workspace === "Board" && panel !== "task" ? "terminal" : "task";
}

export function maximizedFor(stored: string | null): boolean {
  return stored === "true";
}

// firstOpen says this browser has never shown the board: nothing records a
// first open, and it keeps no panel layout from before that record existed.
export function firstOpen(recorded: string | null, kept: (string | null)[]): boolean {
  return recorded === null && kept.every((value) => value === null);
}

export function paneWidth(requested: number, workspace: number): number {
  const wanted = Number.isFinite(requested) ? requested : workspace / 2;
  return Math.round(Math.min(Math.max(wanted, MIN_PANE), Math.max(MIN_PANE, workspace - MIN_BOARD - DIVIDER)));
}

// paneTrack is the panel's grid column for a saved width, held to the same
// bounds in whatever window the board opens, since the width may have been
// saved on a wider one.
export function paneTrack(width: number): string {
  return `clamp(${MIN_PANE}px, ${width}px, calc(100% - ${MIN_BOARD + DIVIDER}px))`;
}
