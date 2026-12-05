import { useSyncExternalStore } from "react";
import type { Readings } from "./types";

// The machine's meters as the supervisor's beat last sent them, every second
// while the board is open (#3395), held apart from the snapshot, so a reading
// redraws the meter box alone and never the board: null before the first
// beat of the stream's connection.
export type LiveMeters = Pick<Readings, "memory" | "disk" | "processors" | "gpu">;

let held: LiveMeters | null = null;
const listeners = new Set<() => void>();

export function setLiveMeters(meters: LiveMeters | null): void {
  held = meters;
  for (const listener of listeners) listener();
}

export function useLiveMeters(): LiveMeters | null {
  return useSyncExternalStore(subscribe, () => held);
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
