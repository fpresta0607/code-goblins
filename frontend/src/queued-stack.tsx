import { message, reportToCeo, request } from "./api";
import { Icon } from "./Icon";
import { linkedText } from "./messageText";
import { QUEUED_NOTICE, QueuedMessage, STATE_MARKS } from "./queued-message";
import { answerQueued, pressQueued, refuseQueued, useQueuedPresses } from "./queued-presses";
import { HARNESS_HOLDS, queuedState, stackSendNowOf, stackWord, type QueuedLine } from "./queued-state";
import type { Action } from "./types";

// His messages queued to one session, two or more, as one card, as Claude
// stacks its queued messages (the Overlord, 2026-12-03: "claud stacks them
// all together as one card... if you look with one send now all grouped",
// #3339): a line each in the order he sent them, dimmed while it waits, with
// its own Edit and Cancel, and under them one Send now and their one state at
// the card's corner. Send now sends them all as one message, his words in
// order a blank line apart (the CEO, 2026-12-03; stackSendNowOf), and every
// line it sends reads Sending from his press, as one Send now does
// (queued-presses.ts). A line typed in its terminal names no message of the
// board's, so it has nothing of its own to press. task is the session's task,
// empty for the CEO's.
export function QueuedStack({ lines, task, instance, name }: { lines: QueuedLine[]; task: string; instance: string; name: string }) {
  const presses = useQueuedPresses();
  const shown = lines.map((line) => "action" in line ? queuedState(line.action, line.live, line.harnessState, presses.get(line.action.id)) : null);
  const known = shown.flatMap((state) => state ? [state] : []);
  const word = stackWord(lines.map((line, at) => shown[at]?.state ?? ("prompt" in line && line.prompt.sending ? "Sending" : "Queued")));
  const mark = STATE_MARKS[word];
  const isPressing = lines.some((line) => "action" in line && presses.get(line.action.id)?.isAnswered === false);
  const sent = known.length ? stackSendNowOf(known) : undefined;
  const refuse = (text: string) => window.dispatchEvent(new CustomEvent(QUEUED_NOTICE, { detail: { task, text } }));
  const sendNow = async ({ target, with: joined, going }: { target: Action; with: string[]; going: Action[] }) => {
    if (!pressQueued(target, "now")) return;
    const pressed = [target.id, ...going.flatMap((action) => pressQueued(action, "now") ? [action.id] : [])];
    try {
      await request("/api/actions", undefined, {
        method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": instance },
        body: JSON.stringify({ id: crypto.randomUUID(), kind: "message_now", task_id: target.task_id, target: target.id, ...joined.length ? { with: joined } : {} }),
      });
      for (const id of pressed) answerQueued(id);
    }
    catch (error: unknown) {
      for (const id of pressed) refuseQueued(id);
      refuse(message(error));
      // A press the supervisor answered is refused for a reason he reads over
      // the box; only one that never had its answer is the board's own
      // failure, which the CEO hears of.
      if (!(error instanceof Error && error.cause !== undefined)) reportToCeo("messages queued to " + name, message(error));
    }
  };
  return <div className="queued-stack">
    <div className="message-bubble queued-lines">
      {lines.map((line) => "action" in line
        ? <QueuedMessage key={line.key} action={line.action} harnessState={line.harnessState} liveAction={line.live} instance={instance} name={name} variant="line" />
        : <div key={line.key} className="queued-message line">
          <div className={"queued-bubble" + (line.prompt.sending ? "" : " waiting")} aria-describedby={line.prompt.sending ? undefined : "waiting-why-" + line.prompt.id}>{linkedText(line.prompt.text)}</div>
          {!line.prompt.sending && <p className="sr-only" id={"waiting-why-" + line.prompt.id}>{HARNESS_HOLDS}</p>}
        </div>)}
    </div>
    {sent !== undefined && known.some((state) => state.isHeld) && <div className="queued-actions">
      <button type="button" className="icon-button" aria-label="Send now" disabled={isPressing || known.every((state) => state.isSentNow)} aria-disabled={typeof sent === "string"}
        onClick={() => { if (typeof sent === "string") refuse(sent); else void sendNow(sent); }}><Icon name="arrow-up" /></button>
    </div>}
    <p className="queued-state">{mark && <Icon name={mark} />}{word}</p>
  </div>;
}
