import { Fragment, type ReactNode } from "react";
import { decisionAndDetails, inlineElements, messageElements, titleAndRest, type PathRenderer } from "./messageText";
import { copyValues } from "./CopyValue";
import { Disclosure } from "./Disclosure";
import { fencedParts } from "./session-messages";
import { TerminalBlock } from "./terminal-block";

// A fence that names a shell holds a command to run in it.
const SHELL = /^(?:powershell|pwsh|cmd|bash|sh|zsh)$/i;

// words draws a question's words: a block it fences as terminal text
// (#2524), a command under the shell its fence names, and any other block,
// such as what a command printed or the prompt it stopped at, as output; the
// rest as the question contract's text, shown as written. Each local path in
// either is drawn by path.
const words = (text: string, path?: PathRenderer): ReactNode => fencedParts(text).map((part, at) => part.kind === "prose" ? <Fragment key={at}>{messageElements(part.text, copyValues, path)}</Fragment>
  : SHELL.test(part.language) ? <TerminalBlock key={at} shell={part.language} command={part.text} path={path} />
  : <TerminalBlock key={at} output={part.text} path={path} />);

// A question's words on its card: the decision, which names the card, its
// first line as the card's heading and the rest as body text, and the
// evidence after its "Details:" line folded under Technical details, which
// opens by click, tap, Enter or Space and mounts only while open. A question
// without that line shows whole, as its asker wrote it, and a block either
// part fences reads as terminal text does everywhere.
export function QuestionText({ id, text, path }: { id: string; text: string; path?: PathRenderer }) {
  const { decision, details } = decisionAndDetails(text);
  const { title, rest } = titleAndRest(decision);
  return <>
    <div className="question-body question-decision" id={id} tabIndex={-1}>
      {title && <h3 className="question-title">{inlineElements(title, copyValues, path)}</h3>}
      {words(rest, path)}
    </div>
    {details && <Disclosure kind="disclosure-line question-details" title="Technical details">
      <div className="question-body question-evidence">{words(details, path)}</div>
    </Disclosure>}
  </>;
}
