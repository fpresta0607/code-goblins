import { Disclosure } from "./Disclosure";
import { MessageText } from "./message-text";
import { inlineElements } from "./messageText";

// Thinking a reply recorded the words of, folded to one quiet line, Thinking
// and its first words, that opens to the whole of it (the Overlord's review
// of 27 October 2026): a line of its own between a reply's words, or a step
// among the calls it came before (MessageCalls, #3036).
export function MessageThinking({ text, open, onOpenChange }: { text: string; open: boolean; onOpenChange: (isOpen: boolean) => void }) {
  return <Disclosure kind="disclosure-line message-thinking" open={open} onOpenChange={onOpenChange}
    title={<><span className="thinking-label">Thinking</span><span className="thinking-preview">{inlineElements(text.trim().split("\n")[0])}</span></>}>
    <MessageText text={text} isThinking />
  </Disclosure>;
}
