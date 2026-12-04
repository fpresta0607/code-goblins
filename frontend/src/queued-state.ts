import { isHarnessHeld, isNotSent, messageState } from "./messages.ts";
import { isShown, type QueuedPress } from "./queued-presses.ts";
import type { WaitingPrompt } from "./session-messages.ts";
import type { Action } from "./types.ts";

// HARNESS_HOLDS is why a prompt its harness holds waits: Claude Code, whose
// record alone lists such prompts, takes one at its next tool call or as its
// turn ends (#3188).
export const HARNESS_HOLDS = "Its session takes it at its next tool call, or as its turn ends.";

// HarnessState is where a message stands that its session's record shows in
// its harness's own queue: still Queued there, or Sending as the harness
// hands it to a turn.
export type HarnessState = "Queued" | "Sending";

// QueuedLine is one of his messages on its way as its conversation draws it:
// one the board knows, with the board's live copy of it and how its harness
// holds it, if it does, or a prompt its harness holds that names none, as one
// typed in its terminal does.
export type QueuedLine = { key: string; action: Action; live: Action | null; harnessState?: HarnessState } | { key: string; prompt: WaitingPrompt };

// QueuedState is where one of his messages on its way stands and what a press
// on it may do, as queued-message.tsx draws it (#2332, #3030).
export interface QueuedState {
  // current is the board's live copy of the message, null once it holds it
  // no longer.
  current: Action | null;
  // state is the one word for where it is.
  state: string;
  // isWithdrawn says his Cancel took it off the board.
  isWithdrawn: boolean;
  // isHeld says it waits where he can still act on it.
  isHeld: boolean;
  isUnsent: boolean;
  isSentNow: boolean;
  // isActionable says his Send now, Edit and Cancel may act on it now.
  isActionable: boolean;
  // isInHarness says its harness's own queue holds it, where that harness's
  // key sends it now.
  isInHarness: boolean;
  // isSendable says his Send now may send it now.
  isSendable: boolean;
  // movedWhy is what a press says once the message has moved on from where
  // he pressed it.
  movedWhy: string;
  // reason is what it waits on, for a screen reader.
  reason: string;
}

// queuedState is where action stands, liveAction being the board's live copy
// of it (undefined while action is that copy), harnessState how its harness
// holds it, and press his press on it. A message waits where he can still act
// on it: on the board, or in its harness's own queue, typed into a turn that
// has not taken it, where Send now, Edit and Cancel act on that queue
// (#2332). One its harness is handing to a turn, or has, is out of his hands.
// One he sent now reads Sending, from his press, as one the board has been
// asked to type at once does on every board.
export function queuedState(action: Action, liveAction: Action | null | undefined, harnessState: HarnessState | undefined, press: QueuedPress | undefined): QueuedState {
  const current = liveAction === undefined ? action : liveAction;
  const shownPress = isShown(press, current) ? press : undefined;
  const waits = (message: Action) => message.status === "queued" || message.status === "running" && !message.awaiting || isHarnessHeld(message);
  const isHeld = harnessState !== "Sending" && (harnessState === "Queued" || waits(action));
  const isTyped = action.status === "running" && !!action.awaiting && !isHeld;
  const isUnsent = !harnessState && isNotSent(action);
  const isSentNow = shownPress?.kind === "now" || !harnessState && !!current?.sent_now && (current.status === "queued" || current.status === "running" && !current.awaiting);
  const isActionable = isHeld && !!current && (harnessState === "Queued" || waits(current));
  return {
    current,
    state: isSentNow && (isHeld || isUnsent) ? "Sending" : harnessState ?? messageState(action),
    isWithdrawn: shownPress?.kind === "withdraw",
    isHeld, isUnsent, isSentNow, isActionable,
    isInHarness: !!current && (harnessState === "Queued" || isHarnessHeld(current)),
    isSendable: !isSentNow && isActionable,
    // A press the message no longer allows, as one shown while he reads up
    // that has moved on since, says why over the box: the board has it on
    // its way, it has left the queue, or, for a send the board has not taken
    // yet, what that send says of itself.
    movedWhy: current ? "It is already on its way to its session." : action.created_at ? "It has already left the queue." : action.send_now_why || "It is still reaching the board.",
    reason: harnessState === "Queued" && !isSentNow ? HARNESS_HOLDS : harnessState ?? (isHeld || isTyped || isUnsent ? action.message : ""),
  };
}

// sendNowOf is what his Send now on a message does: the board's live copy of
// it to send now, or why it cannot go now. Every message the board still
// holds offers Send now (the Overlord, 2026-10-28: "send now should be an
// option with all queued messages"), and one in its harness's queue goes by
// that harness's own key, which he may press again while it still waits
// there.
export function sendNowOf(line: QueuedState): Action | string {
  const { current } = line;
  if (!line.isSendable || !current) return current?.send_now_why || line.movedWhy;
  if (line.isInHarness || current.can_send_now) return current;
  return current.send_now_why || "It cannot be typed into its session now.";
}

// STACKED are the states in which his messages to one session stack as one
// card: waiting to go, or on their way from his Send now, before their
// session's harness has them for a turn (#3339).
const STACKED = new Set(["Queued", "Starting", "Sending"]);

// WORDS matches words, which open with neither / nor !, as a command for the
// harness does.
const WORDS = /^\s*[^\s/!]/;

// isStacked says whether line stacks with his other messages to its session,
// pressed being his presses on the board's messages: his own words in a state
// that stacks, never a command, which its harness runs on its own, and never
// a line the CEO or the fleet typed. A prompt its harness holds waits there
// or is on its way, either of which stacks.
export function isStacked(line: QueuedLine, pressed: ReadonlyMap<string, QueuedPress>): boolean {
  if ("prompt" in line) return line.prompt.source === "overlord" && WORDS.test(line.prompt.text);
  return WORDS.test(line.action.text) && STACKED.has(queuedState(line.action, line.live, line.harnessState, pressed.get(line.action.id)).state);
}

// stackWord is the one word his stacked messages show at their card's corner:
// Sending once every one of them is on its way, Starting while their session
// starts for any, and Queued otherwise.
export function stackWord(states: string[]): string {
  if (states.every((state) => state === "Sending")) return "Sending";
  return states.includes("Starting") ? "Starting" : "Queued";
}

// stackSendNowOf is what the one Send now of his stacked messages does, lines
// being those of them the board knows, at least one (#3339). Of those he has
// not sent now yet, the first the board still holds goes now with the others
// it holds beside it, joined to it as one message, and its harness's key then
// takes whatever of them its queue holds. While the board cannot send its
// first now, or holds none, the first its harness's queue holds goes now by
// that key, which takes the rest of that queue with it. going is the board's
// copies of the others that go with target, which read Sending from his
// press as target does; one still reaching the board goes with none. Or why
// none can go now.
export function stackSendNowOf(lines: QueuedState[]): { target: Action; with: string[]; going: Action[] } | string {
  const unsent = lines.filter((line) => !line.isSentNow);
  const from = unsent.length ? unsent : lines;
  const currents = (each: QueuedState[]) => each.flatMap((line) => line.current ? [line.current] : []);
  const [first, ...beside] = from.filter((line) => line.current?.status === "queued");
  const inHarness = currents(from.filter((line) => line.isInHarness && line.isSendable && line.current?.status !== "queued"));
  const fromBoard = first ? sendNowOf(first) : "";
  if (typeof fromBoard !== "string") {
    const joined = currents(beside);
    return { target: fromBoard, with: joined.map((action) => action.id), going: [...joined, ...inHarness] };
  }
  if (inHarness.length) return { target: inHarness[0], with: [], going: inHarness.slice(1) };
  const only = first ? fromBoard : sendNowOf(from[0]);
  return typeof only === "string" ? only : { target: only, with: [], going: [] };
}
