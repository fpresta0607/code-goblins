import type { Answered } from "./answer-tiles";
import { Icon } from "./Icon";
import { LongText } from "./long-text";
import { MessageText } from "./message-text";
import { isLongText } from "./messageText";
import "./answer-tile.css";

// An answer he gave on the Command Center or on a Scrawl page as a small tile
// on his side of the chat (#3036): what was asked, the option he chose under
// a check, and the answer a change replaced. Words of his own that run long
// fold as a long message of his does.
export function AnswerTile({ answered, open, onOpenChange }: { answered: Answered; open: boolean; onOpenChange: (isOpen: boolean) => void }) {
  return <div className="answer-tile">
    {answered.title && <p className="answer-tile-title">{answered.title}</p>}
    <div className="answer-tile-choice">
      <Icon name="check" />
      <LongText isLong={isLongText(answered.choice)} open={open} onOpenChange={onOpenChange}><MessageText text={answered.choice} /></LongText>
    </div>
    {answered.was && <p className="answer-tile-was">Was {answered.was}</p>}
  </div>;
}
