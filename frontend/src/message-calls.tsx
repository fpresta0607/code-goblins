import { CallPictures } from "./call-pictures";
import { callTally } from "./call-words";
import { callPictures } from "./conversation-pictures";
import { Disclosure } from "./Disclosure";
import { Icon } from "./Icon";
import { MessageCall } from "./message-call";
import { MessageThinking } from "./message-thinking";
import { callRuns, type ReplyStep } from "./session-messages";
import type { Task, TreeNode } from "./types";

// A stack of a reply's steps, its calls made one after another and the
// thinking before each, as Claude's own app shows them (#2191, #3036): calls
// that finished as asked, two or more in a row, fold with that thinking into
// one row, a list's icon and what they did counted, such as Ran 5 commands,
// with the thumbnails of the pictures they hold at its end (CallPictures),
// that opens to each step's own row; a call still running stays one live row
// with its running verb beside them, and an error, a question, a plan and a
// baby goblin are never folded (callRuns), the thinking before one a line of
// its own. What is open is kept by step, a call by its id or else its place
// in the reply and thinking by its place, never by fold: a fold is open while
// any step in it was open, its own row or the fold it stood in, so a row he
// opened stays open in the fold it joins, and a fold he opened stays open as
// a call on either side finishes and joins it. isTurnRunning is whether the
// session's turn runs, as its stream says.
export function MessageCalls({ steps, task, picture, onChild, fold, isTurnRunning }: {
  steps: ReplyStep[]; task?: Task; picture: (id: string) => string; onChild: (child: TreeNode, source: HTMLElement) => void;
  fold: (key: string) => { open: boolean; onOpenChange: (isOpen: boolean) => void }; isTurnRunning: boolean;
}) {
  const key = ({ at, block }: ReplyStep) => block.kind === "call" ? "call:" + (block.call_id || at) : "thinking:" + at;
  const row = (step: ReplyStep, state: ReturnType<typeof fold>) => step.block.kind === "call"
    ? <MessageCall key={key(step)} call={step.block} task={task} picture={picture} onChild={onChild} isTurnRunning={isTurnRunning} {...state} />
    : <MessageThinking key={key(step)} text={step.block.text} {...state} />;
  return <div className="message-steps">{callRuns(steps).map((run) => {
    if (run.kind === "step") return row(run.step, fold(key(run.step)));
    const keys = run.steps.map(key);
    const rows = keys.map((each) => fold(each));
    const folds = keys.map((each) => fold("fold:" + each));
    const calls = run.steps.flatMap((step) => step.block.kind === "call" ? [step.block] : []);
    const pictures = callPictures(calls, picture);
    const onOpenChange = (isOpen: boolean) => {
      folds.forEach((each) => each.onOpenChange(isOpen));
      if (!isOpen) rows.forEach((each) => each.onOpenChange(false));
    };
    return <Disclosure key={"calls:" + keys[0]} kind="disclosure-line message-call message-call-group" open={[...rows, ...folds].some((each) => each.open)} onOpenChange={onOpenChange}
      title={<><span className="call-icon"><Icon name="list" /></span><span className="call-what"><span className="call-verb">{callTally(calls.map((call) => call.tool))}</span></span>
        {pictures.length > 0 && <span className="call-end"><CallPictures pictures={pictures} /></span>}</>}>
      {run.steps.map((step, offset) => row(step, { open: rows[offset].open, onOpenChange: (isOpen) => {
        folds[offset].onOpenChange(true);
        rows[offset].onOpenChange(isOpen);
      } }))}
    </Disclosure>;
  })}</div>;
}
