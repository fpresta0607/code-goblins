import { useSyncExternalStore } from "react";

// The turns his Stop or Escape stops, by the terminal deck's key of each
// session's terminal, shown from the frame he presses it (#3030: "Goblins
// chat terminal interrupts ... supper choppy and slow"). The Escape reaches
// the harness in milliseconds, yet the session's record says the turn ended
// only once the harness has stopped it and the record is read again, so the
// box's Stop reads Stopping, held, and the conversation's working row reads
// Stopping, until it does. A second click of the held Stop then presses
// nothing, as a second Escape could reach a harness that already stopped,
// where Claude Code takes two as its rewind; Esc in the box still presses
// Escape each time, as the terminal's own Esc does. A turn its harness does
// not stop within STOP_WAIT_MS of the last press gives Stop back, to press
// again.
export const STOP_WAIT_MS = 4000;

// Each turn being stopped, by its terminal's key, to the count of the press
// that stops it, so the wait of an earlier press ends no later one.
let stopping: ReadonlyMap<string, number> = new Map();
let presses = 0;
const listeners = new Set<() => void>();

function publish(next: Map<string, number>): void {
  stopping = next;
  for (const listener of listeners) listener();
}

// stopTurn presses Escape, by escape, in the terminal of key, and says
// whether it was pressed; a pressed turn reads stopping.
export function stopTurn(key: string, escape: () => boolean): boolean {
  if (!escape()) return false;
  const press = ++presses;
  publish(new Map(stopping).set(key, press));
  setTimeout(() => { if (stopping.get(key) === press) stoppedTurn(key); }, STOP_WAIT_MS);
  return true;
}

// stoppedTurn notes that the turn in the terminal of key ended.
export function stoppedTurn(key: string): void {
  if (!stopping.has(key)) return;
  const next = new Map(stopping);
  next.delete(key);
  publish(next);
}

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
};

// isStoppingTurn says whether a press of his stops the turn in the terminal
// of key.
export const isStoppingTurn = (key: string): boolean => stopping.has(key);

export function useStoppingTurn(key: string): boolean {
  return useSyncExternalStore(subscribe, () => isStoppingTurn(key));
}
