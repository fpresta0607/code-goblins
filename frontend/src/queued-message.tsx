import { memo, useState } from "react";
import { message, reportToCeo, request } from "./api";
import { Icon, type IconName } from "./Icon";
import { keptFileAddress, keptPictures, pastedTexts } from "./kept-files";
import { MessagePictures } from "./message-pictures";
import { isHarnessHeld, isNotSent, messageState } from "./messages";
import { PastedTexts } from "./pasted-texts";
import { answerQueued, isShown, pressQueued, refuseQueued, useQueuedPresses, type QueuedPress } from "./queued-presses";
import type { Action } from "./types";
import { linkedText } from "./messageText";

// TAKE_BACK_MESSAGE names the event Edit sends with a queued message's ID, for
// the box of its session to take it back (composer.tsx).
export const TAKE_BACK_MESSAGE = "ceo-take-back-message";

// QUEUED_NOTICE names the event a queued message sends with its task's ID and
// what a press on it could not do, for the box of its session to say over
// itself (composer.tsx).
export const QUEUED_NOTICE = "ceo-queued-notice";

// HARNESS_HOLDS is why a prompt its harness holds waits: Claude Code, whose
// record alone lists such prompts, takes one at its next tool call or as its
// turn ends (#3188).
export const HARNESS_HOLDS = "Its session takes it at its next tool call, or as its turn ends.";

// STATE_MARKS marks a message's state on its way beside its word, as chat
// apps mark one, a clock while it waits to go and a tick once sent (#3339).
// A state with no mark, one that went wrong or left the board, is its word
// alone.
const STATE_MARKS: Partial<Record<string, IconName>> = { Queued: "clock", Starting: "clock", Sending: "clock", Sent: "check" };

// One message the board holds for delivery, shown where it waits: its words,
// what it waits on in the supervisor's own plain reason, and the three things
// he can do with it (the Overlord, 2026-10-26: "Does this seem to be a way to
// like send now or edit the cue messages either or delete them?").
// Send now clears its wait so the next safe moment types it; Edit takes it
// back off the queue into the box, as Up does, to change and send again (the
// Overlord, 2026-10-28: no little edit window inside the chat); Cancel takes
// it back unsent, by its own row, so it never reaches the harness. pane draws
// it as his own bubble at the conversation's end, in its one scroll, the
// pictures the box kept for it above its bubble in place of their paths as his
// sent message shows them; queue in the message box's own list. It shows each
// state it is really in (the CEO, 2026-11-02): held by the board, dimmed with
// its three controls, Queued, or Starting while its session starts for it;
// typed into the session, solid with no controls, Sent, since it is then its
// harness's to take; and taken, when the session's record shows it and his
// own row takes its place (the Overlord, 2026-10-29: "the user can't really
// tell what's been sent and what's getting sent"), in one word (2026-10-30:
// "id ratehr it just say qeued"). In the conversation that word stands at its
// bubble's corner, after its controls, with a mark before it, as a chat app
// shows a message on its way (STATE_MARKS; the Overlord, 2026-12-03: "look at
// how queud chat message funciton and look in mobbin for better ui this is
// gugly with words", #3339). What it waits on is its description for a
// screen reader alone, with no line under it, so a message held reads as held
// rather than stalled (#3188), and nothing about it is drawn as a warning.
// Every message the board still holds offers Send now
// (the Overlord, 2026-10-28: "send now should be an option with all queued
// messages"): one that cannot go now says why over the box when pressed, as
// whatever else a press could not do does, and a press that comes after the
// board let it go says where it went.
// row names the conversation's row it is drawn as, one whose delivery ended
// with no take seen being drawn where he sent it, so the list measures it and
// keeps his place by it as by the session's own rows, and onPutAway hears its
// ID once he sent it again or took it off the board, so that row goes (#2541).
// Send now and Cancel show what they do in the frame he presses them, before
// the supervisor answers, and hold it while it works (queued-presses.ts,
// #3030).
export const QueuedMessage = memo(function QueuedMessage({ action, harnessState, liveAction, instance, name, variant, row, onPutAway }: QueuedProps) {
  const [isSending, setSending] = useState(false);
  const [isSentAgain, setSentAgain] = useState(false);
  // What he already asked of this message, so a second press asks nothing
  // more (the Overlord, 2026-10-28: "lack of indmepotent click on teh
  // queue"): Send now stays pressed until the message leaves the queue or
  // its harness's key did not have it taken, and a Cancel takes the message
  // away. A Cancel's request ID is the message's own, so one sent again from
  // another screen withdraws nothing twice.
  const press = useQueuedPresses().get(action.id);
  const isPressing = !!press && !press.isAnswered;
  const post = (body: object) => request("/api/actions", undefined, {
    method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance }, body: JSON.stringify(body),
  });
  const refuse = (text: string) => window.dispatchEvent(new CustomEvent(QUEUED_NOTICE, { detail: { task: action.task_id, text } }));
  const act = async (pressed: Action, kind: QueuedPress["kind"]) => {
    if (!pressQueued(pressed, kind)) return;
    const body = kind === "now" ? { id: crypto.randomUUID(), kind: "message_now" } : { id: "withdraw-" + action.id, kind: "message_withdraw", text: pressed.text };
    try {
      await post({ task_id: action.task_id, target: action.id, ...body });
      answerQueued(action.id);
      if (kind === "withdraw") onPutAway?.(action.id);
    }
    catch (error: unknown) {
      refuseQueued(action.id);
      refuse(message(error));
      // A press the supervisor answered is refused for a reason he reads over
      // the box; only one that never had its answer is the board's own
      // failure, which the CEO hears of.
      if (!(error instanceof Error && error.cause !== undefined)) reportToCeo("a queued message to " + name, message(error));
    }
  };
  // A message typed and never seen taken may have arrived, so it says so and
  // offers Send again, which sends its words as a new message, once sent
  // again its row giving way to the new one's (#2242), and Dismiss, which
  // takes it off the board (the Overlord, 2026-11-13: "There's no way to
  // clear em out.", #2541). One that was not sent reached nobody and is still
  // the board's: it says so, why as its description, with Send now, which
  // sends that same message, and Cancel, which takes it off the board (#2306).
  const sendAgain = async () => {
    if (isSending) return;
    setSending(true);
    try { await post({ id: crypto.randomUUID(), kind: "message", task_id: action.task_id, generation: "", text: action.text }); setSentAgain(true); onPutAway?.(action.id); }
    catch (error: unknown) {
      refuse(message(error));
      if (!(error instanceof Error && error.cause !== undefined)) reportToCeo("a message sent again to " + name, message(error));
    }
    finally { setSending(false); }
  };
  // While he reads up the row shows the message as it was, and its controls
  // act on the board's live copy of it, which the board may hold no longer.
  const current = liveAction === undefined ? action : liveAction;
  const shownPress = isShown(press, current) ? press : undefined;
  if (isSentAgain || shownPress?.kind === "withdraw") return null;
  // A message waits where he can still act on it: on the board, or in its
  // harness's own queue, typed into a turn that has not taken it, where Send
  // now, Edit and Cancel act on that queue (#2332). One its harness is
  // handing to a turn, or has, is out of his hands.
  const waits = (message: Action) => message.status === "queued" || message.status === "running" && !message.awaiting || isHarnessHeld(message);
  const isHeld = harnessState !== "Sending" && (harnessState === "Queued" || waits(action));
  const isTyped = action.status === "running" && !!action.awaiting && !isHeld;
  const isUnsent = !harnessState && isNotSent(action);
  // One he sent now reads Sending, solid, from his press, as one the board
  // has been asked to type at once does on every board.
  const isSentNow = shownPress?.kind === "now" || !harnessState && !!current?.sent_now && (current.status === "queued" || current.status === "running" && !current.awaiting);
  const state = isSentNow && (isHeld || isUnsent) ? "Sending" : harnessState ?? messageState(action);
  const canActNow = isHeld && !!current && (harnessState === "Queued" || waits(current));
  // A message in its harness's queue is sent now by that harness's own key,
  // which he may press again while the message still waits there.
  const isInHarness = !!current && (harnessState === "Queued" || isHarnessHeld(current));
  const canSendNow = !isSentNow && canActNow;
  // A press the message no longer allows, as one shown while he reads up
  // that has moved on since, says why over the box: the board has it on its
  // way, it has left the queue, or, for a send the board has not taken yet,
  // what that send says of itself.
  const movedWhy = current ? "It is already on its way to its session." : action.created_at ? "It has already left the queue." : action.send_now_why || "It is still reaching the board.";
  const reason = harnessState === "Queued" && !isSentNow ? HARNESS_HOLDS : harnessState ?? (isHeld || isTyped || isUnsent ? action.message : "");
  const mark = STATE_MARKS[state];
  const pasted = pastedTexts(action.text);
  const kept = keptPictures(pasted.text);
  const keptFile = (path: string) => keptFileAddress(instance, action.task_id || undefined, path);
  const why = "queued-why-" + action.id;
  return <div className={"queued-message " + variant} data-queued={action.id} data-message={row}>
    {variant === "pane" && <MessagePictures sources={kept.paths.map(keptFile)} />}
    {variant === "pane" && <PastedTexts pastes={pasted.pastes} source={keptFile} />}
    {variant === "pane" && kept.text && <div className={"message-bubble queued-bubble" + (isHeld && !isSentNow ? " waiting" : "")} aria-describedby={why}>{linkedText(kept.text)}</div>}
    {variant === "pane" && <p className="queued-state">{mark && <Icon name={mark} />}{state}</p>}
    {variant === "queue" && <span className="composer-sent-text" aria-describedby={why}>{linkedText(action.text)}</span>}
    {variant === "queue" && <p className="queued-line"><strong>{state}</strong></p>}
    <p className="sr-only" id={why}>{reason || state}</p>
    {isHeld && <div className="queued-actions">
      <button type="button" className="icon-button" aria-label="Send now" disabled={isPressing || isSentNow} aria-disabled={!canSendNow}
        onClick={() => {
          if (!canSendNow || !current) refuse(current?.send_now_why || movedWhy);
          else if (isInHarness || current.can_send_now) void act(current, "now");
          else refuse(current.send_now_why || "It cannot be typed into its session now.");
        }}><Icon name="arrow-up" /></button>
      <button type="button" className="icon-button" aria-label="Edit" disabled={isPressing} aria-disabled={!canActNow}
        onClick={() => { if (canActNow) window.dispatchEvent(new CustomEvent<string>(TAKE_BACK_MESSAGE, { detail: action.id })); else refuse(movedWhy); }}><Icon name="edit" /></button>
      <button type="button" className="icon-button" aria-label="Cancel" disabled={isPressing} aria-disabled={!canActNow}
        onClick={() => { if (canActNow && current) void act(current, "withdraw"); else refuse(movedWhy); }}><Icon name="close" /></button>
    </div>}
    {isUnsent && <div className="queued-actions">
      <button type="button" className="icon-button" aria-label="Send now" disabled={isPressing || isSentNow} onClick={() => void act(action, "now")}><Icon name="arrow-up" /></button>
      <button type="button" className="icon-button" aria-label="Cancel" disabled={isPressing} onClick={() => void act(action, "withdraw")}><Icon name="close" /></button>
    </div>}
    {!harnessState && action.status === "uncertain" && <div className="queued-actions">
      <button type="button" className="icon-button" aria-label="Send again" disabled={isSending || isPressing} onClick={() => void sendAgain()}><Icon name="arrow-up" /></button>
      <button type="button" className="icon-button" aria-label="Dismiss" disabled={isSending || isPressing} onClick={() => void act(action, "withdraw")}><Icon name="close" /></button>
    </div>}
  </div>;
}, isSameQueued);

type QueuedProps = { action: Action; harnessState?: "Queued" | "Sending"; liveAction?: Action | null; instance: string; name: string; variant: "pane" | "queue"; row?: string; onPutAway?: (id: string) => void };

// Each snapshot parses every action anew, so a comparison by identity drew
// every queued message again on every snapshot, 315 times in 120 s of a live
// board. It is drawn again only when what it shows or sends changes.
function isSameAction(was: Action | null | undefined, is: Action | null | undefined): boolean {
  if (!was || !is) return was === is;
  return was.id === is.id && was.task_id === is.task_id && was.text === is.text && was.status === is.status && was.message === is.message
    && !!was.awaiting === !!is.awaiting && was.is_held === is.is_held && was.updated_at === is.updated_at && was.can_send_now === is.can_send_now && was.send_now_why === is.send_now_why && was.sent_now === is.sent_now;
}

function isSameQueued(prior: QueuedProps, next: QueuedProps): boolean {
  return isSameAction(prior.action, next.action) && isSameAction(prior.liveAction, next.liveAction)
    && prior.harnessState === next.harnessState && prior.instance === next.instance && prior.name === next.name && prior.variant === next.variant && prior.row === next.row && prior.onPutAway === next.onPutAway;
}
