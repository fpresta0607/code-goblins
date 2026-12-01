import { useSyncExternalStore } from "react";
import { isPendingMessage } from "./messages.ts";
import type { Action } from "./types.ts";

// His Send now or Cancel on a queued message, shown from the frame he presses
// it, before the supervisor answers (#3030: "interrupts, send now and
// delete/close of queed message is supper choppy and slow"). The supervisor
// can take seconds to answer, as it waits out a delivery's try under way and
// takes a queue back key by key, and the board's snapshot more to say what
// changed, so a Cancel takes the message away at once and a Send now reads
// Sending at once, wherever the message is drawn. A press the supervisor
// refuses goes, and the message is as it was. A Cancel it took stays, as the
// message is gone for good, so no snapshot or session record read before it
// brings the message back. A Send now it took holds until the board's
// snapshot no longer shows the message waiting, or gives way sooner once
// SEND_NOW_SETTLE_MS have passed and the board's copy of the message has
// changed since the press (isShown): a message its harness still holds then
// reads Queued, with Send now, as its harness's key did not have it taken.
export interface QueuedPress {
  kind: "now" | "withdraw";
  // updatedAt is when the board's copy of the message last changed as he
  // pressed.
  updatedAt: string;
  isAnswered: boolean;
  isSettling: boolean;
  // prior is the press the supervisor took that this one, not yet answered,
  // stands in for, which shows again if this one is refused.
  prior?: QueuedPress;
}

// How long a Send now the supervisor took reads Sending while its message
// still waits: the harness's turn stops on its key and takes its queue, and
// the session's record, read every half second, shows that within it.
export const SEND_NOW_SETTLE_MS = 2000;

let presses: ReadonlyMap<string, QueuedPress> = new Map();
const listeners = new Set<() => void>();

function publish(next: Map<string, QueuedPress>): void {
  presses = next;
  for (const listener of listeners) listener();
}

function change(id: string, press: QueuedPress | null): void {
  const next = new Map(presses);
  if (press) next.set(id, press);
  else next.delete(id);
  publish(next);
}

// isShown says press still shows on the message whose board copy is action,
// null once the board holds it no longer.
export function isShown(press: QueuedPress | undefined, action: Action | null): press is QueuedPress {
  return !!press && !(press.isSettling && action?.updated_at !== press.updatedAt);
}

// pressQueued notes his press on the message action and says whether it
// goes: none does while another press on it waits for the supervisor, or
// once he took it off the board.
export function pressQueued(action: Action, kind: QueuedPress["kind"]): boolean {
  const prior = presses.get(action.id);
  if (prior && (!prior.isAnswered || prior.kind === "withdraw")) return false;
  change(action.id, { kind, updatedAt: action.updated_at, isAnswered: false, isSettling: false, prior });
  return true;
}

// answerQueued notes that the supervisor took his press on message id.
export function answerQueued(id: string): void {
  const pressed = presses.get(id);
  if (!pressed) return;
  const answered: QueuedPress = { kind: pressed.kind, updatedAt: pressed.updatedAt, isAnswered: true, isSettling: false };
  change(id, answered);
  if (answered.kind === "now") setTimeout(() => {
    const press = presses.get(id);
    const settling = { ...answered, isSettling: true };
    if (press === answered) change(id, settling);
    else if (press?.prior === answered) change(id, { ...press, prior: settling });
  }, SEND_NOW_SETTLE_MS);
}

// refuseQueued drops his press on message id, which the supervisor refused
// or never had, and shows again the press it stood in for.
export function refuseQueued(id: string): void {
  const press = presses.get(id);
  if (press) change(id, press.prior ?? null);
}

// settleQueuedPresses drops each Send now the supervisor took on a message
// the board's snapshot, actions, no longer shows waiting.
export function settleQueuedPresses(actions: Action[]): void {
  const waiting = new Set(actions.filter(isPendingMessage).map((action) => action.id));
  const isKept = ([id, press]: [string, QueuedPress]) => press.kind === "withdraw" || !press.isAnswered || waiting.has(id);
  if ([...presses].every(isKept)) return;
  publish(new Map([...presses].filter(isKept)));
}

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
};

// queuedPresses is each of his presses on a queued message the board keeps,
// by the message's ID.
export const queuedPresses = (): ReadonlyMap<string, QueuedPress> => presses;

export function useQueuedPresses(): ReadonlyMap<string, QueuedPress> {
  return useSyncExternalStore(subscribe, queuedPresses);
}
