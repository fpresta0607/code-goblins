import { Fragment, memo, useEffect, useRef, useState } from "react";
import { AnswerTile } from "./answer-tile";
import { answeredItems } from "./answer-tiles";
import { promptPictures } from "./conversation-pictures";
import { Disclosure } from "./Disclosure";
import { HarnessMark } from "./harness-mark";
import { Icon } from "./Icon";
import { keptPictures, pastedTexts } from "./kept-files";
import { LongText } from "./long-text";
import { MessageCalls } from "./message-calls";
import { MessageCopy } from "./message-copy";
import { MessagePictures } from "./message-pictures";
import { MessageText } from "./message-text";
import { MessageThinking } from "./message-thinking";
import { isLongText, linkedText, literalLinks } from "./messageText";
import { PastedTexts } from "./pasted-texts";
import { blockOf, copyText, replyParts, type ConversationRow } from "./session-messages";
import type { Task, TreeNode } from "./types";

// When a message was sent, short: its date and time of day.
function sentAt(at: string): string {
  const time = at && !at.startsWith("0001") ? new Date(at) : null;
  if (!time || Number.isNaN(time.getTime())) return "";
  return time.toLocaleString(undefined, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });
}

// One row of a session's conversation as the Messages view draws it, a
// message or the replies joined into one (conversationRows): a prompt in a
// quiet bubble on the right, a slash or ! command as typed with what it
// printed; a reply as plain prose with its thinking folded to one line that
// opens, and each run of its calls as one quiet stack of rows with the
// thinking before them, those that finished folded into one row
// (MessageCalls); a compaction
// folded to its summary; an interrupt as a plain Interrupted row. What says who spoke is the side and the bubble, never a
// speaker line (the Overlord, 2026-10-26).
// A long message of his, and a long print of a command, shows its first
// lines with Show more (LongText), so a paste never fills a phone's screen.
// Under each of his own messages nothing shows until he taps the message or
// points at it: then when he sent it and Copy show in that spot, which closes
// when he taps away (the Overlord, 2026-10-28: "Only when you hover in that
// position where it says 'Sent just now', that's where the timestamp and copy
// icon come"). Its words stay selectable. The pictures he sent show above
// his bubble, on his side, at a size he can read, as Claude's app draws them
// (the Overlord, 2026-10-28: "see how claude includes pictures when pasted"):
// those the transcript holds, read back by id (picture), and those the
// message box kept and named by path, which show in place of the path
// (keptFile), never the path itself. A reply shows when it arrived only
// where it ends its turn (isTurnEnd), once the turn has ended, its time, then
// its last text's Copy, then the mark of the session's harness (the Overlord,
// 2026-10-28: "Copy should come after the timestamp. The icon should come
// after the timestamp"). Each other text of a reply has its own Copy under
// it, shown without a pointer over it, while the turn still runs, since the
// transcript holds each text whole once it shows (#2048: a text section of a
// reply had no copy button on a phone).
// A long paste the box kept as text shows above his words as the chip that
// opens to it (PastedTexts), read back as a kept picture is (keptFile).
// An answer he gave on the Command Center or a Scrawl page shows as a small
// tile for each answer its words hold, with what was asked and the option he
// chose (AnswerTile, #3036), over the line that says where he answered; words
// of another shape keep their bubble.
// openFolds are the folds of this row he opened, kept by the view so they
// stay open when the row leaves the window and comes back, and onFold is told
// of each one he opens or closes.
// onRun runs a PowerShell block of a text among the row's first written
// blocks, those whose words are written whole, by the message the text came
// in, the text's place there and the block's place in it.
// isTurnRunning is whether the row's own turn runs, as its stream says, which
// alone lets a call still running count its time (MessageCall).
export const MessageRow = memo(function MessageRow({ message, task, harness, picture, keptFile, onChild, openFolds, onFold, isTurnEnd, isTurnRunning, onRun, written }: {
  message: ConversationRow; task?: Task; harness: string; picture: (id: string) => string; keptFile: (path: string) => string; onChild: (child: TreeNode, source: HTMLElement) => void;
  openFolds: ReadonlySet<string>; onFold: (message: string, fold: string, isOpen: boolean) => void; isTurnEnd: boolean; isTurnRunning: boolean;
  onRun: (message: string, block: number, fence: number) => Promise<void>; written: number;
}) {
  const fold = (key: string) => ({ open: openFolds.has(key), onOpenChange: (isOpen: boolean) => onFold(message.id, key, isOpen) });
  const [isActionsOpen, setActionsOpen] = useState(false);
  const row = useRef<HTMLElement>(null);
  useEffect(() => {
    if (!isActionsOpen) return;
    const close = (event: PointerEvent) => {
      if (!row.current?.contains(event.target as Node)) setActionsOpen(false);
    };
    document.addEventListener("pointerdown", close);
    return () => document.removeEventListener("pointerdown", close);
  }, [isActionsOpen]);
  const words = copyText(message);
  const when = sentAt(message.at);
  const copy = words && <MessageCopy text={words} />;
  if (message.kind === "interrupt") return <p className="message-interrupt" data-message={message.id}><Icon name="pause" />Interrupted</p>;
  if (message.kind === "compaction") return <div className="message-compaction" data-message={message.id}>
    {copy}
    <Disclosure kind="disclosure-line" title={message.trigger === "auto" ? "Compacted automatically" : "Compacted"} {...fold("compaction")}><MessageText text={message.text} /></Disclosure>
  </div>;
  if (message.kind === "reply") {
    const parts = replyParts(message.blocks);
    const last = parts.at(-1);
    const lastText = last?.kind === "text" ? last.text : "";
    const run = (at: number) => {
      if (at >= written) return undefined;
      const source = blockOf(message, at);
      return (fence: number) => onRun(source.message, source.block, fence);
    };
    return <article className="message message-reply" data-message={message.id}>
      {parts.map((part) => part.kind === "steps"
        ? <MessageCalls key={part.at} steps={part.steps} task={task} picture={picture} onChild={onChild} fold={fold} isTurnRunning={isTurnRunning} />
        : part.kind === "text" ? <Fragment key={part.at}>
          <MessageText text={part.text} onRun={run(part.at)} />
          {(part !== last || !isTurnEnd) && <div className="message-reply-actions"><MessageCopy text={part.text} /></div>}
        </Fragment>
          : <MessageThinking key={part.at} text={part.text} {...fold("thinking:" + part.at)} />)}
      {isTurnEnd && (lastText || when) && <div className="message-reply-actions">
        {when && <time dateTime={message.at}>{when}</time>}
        {lastText && <MessageCopy text={lastText} />}
        {harness && <HarnessMark harness={harness} />}
      </div>}
    </article>;
  }
  // Claude Code's note of a Stop hook's feedback: the feedback itself the
  // transcript keeps in a system reminder the board never shows, so the note
  // has no words worth a Copy.
  if (message.source === "notice") return <p className="message-notice" data-message={message.id}>{message.text !== "Stop hook feedback" && copy}{linkedText(message.text)}</p>;
  const command = message.source === "slash" || message.source === "shell";
  const answered = message.source === "answer" || message.source === "page" ? answeredItems(message.text) : [];
  const printed = [message.output, message.errors].filter(Boolean).join("\n");
  const pasted = command ? { text: message.text, pastes: [] } : pastedTexts(message.text);
  const kept = command ? { text: message.text, paths: [] } : keptPictures(pasted.text);
  const pictures = promptPictures(message, picture, keptFile);
  return <article ref={row} className={"message message-prompt " + message.source + (isActionsOpen ? " actions-open" : "")} data-message={message.id}
    onClick={() => { if (!window.getSelection()?.toString()) setActionsOpen((prior) => !prior); }}>
    <MessagePictures sources={pictures} />
    <PastedTexts pastes={pasted.pastes} source={keptFile} />
    {answered.length ? answered.map((each, at) => <AnswerTile key={at} answered={each} {...fold("more:" + at)} />)
      : kept.text && <div className="message-bubble"><LongText isLong={isLongText(kept.text)} {...fold("more")}>
        {command ? <code>{literalLinks((message.source === "shell" ? "!" : "") + kept.text)}</code> : <MessageText text={kept.text} />}
      </LongText></div>}
    {message.source === "answer" && <p className="message-origin">Answered on the board</p>}
    {message.source === "page" && <p className="message-origin">Answered on the page</p>}
    {printed && <LongText isLong={isLongText(printed)} {...fold("output")}><pre className="message-output">{literalLinks(printed)}</pre></LongText>}
    {(copy || when) && <div className="message-actions" onClick={(event) => event.stopPropagation()}>
      {when && <time dateTime={message.at}>{when}</time>}
      {copy}
    </div>}
  </article>;
});
