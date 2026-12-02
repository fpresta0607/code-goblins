import { scrawlLink } from "./scrawl-link";
import { useEffect, useState, type KeyboardEvent, type ReactNode } from "react";
import type { Action, BoardActivity, Question, Snapshot } from "./types";
import { deliveryMark, type Submission } from "./feedback";
import { Avatar } from "./Avatar";
import { Icon } from "./Icon";
import { age } from "./presentation";
import { answeredBy, answeredLabel, chosenOption, outcomeIcon, questionOutcome } from "./commandQueue";
import { questionAnswer, questionChoices, questionSelection } from "./questionChoices";
import { inlineElements, linkedText } from "./messageText";
import { QuestionText } from "./question-text";
import { personaFor } from "./workflow";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { goblinName } from "./task-words";
import { DictatedAnswer, type AnswerFiles } from "./dictated-answer";
import { CardMail } from "./card-mail";
import { pathLinks } from "./path-link";

// sentAt is when he sent the draft's change of an answer, and unsent says a
// dropped connection kept the supervisor from taking it, so it goes again
// under the same request ID. attached holds the paths of the files his
// written answer carries, and adding counts those the board is still keeping.
export interface Draft { selection: string; written: string; submission: Submission | null; sending: boolean; error: string; receipt?: Action; sentAt?: string; unsent?: boolean; attached?: string[]; adding?: number }
export const EMPTY_DRAFT: Draft = { selection: "", written: "", submission: null, sending: false, error: "" };

// Keys 1 to 4 answer with the first four choices (#3042).
const KEYED = 4;

// One question: who asks and how long they have waited, its text with each
// local path it names a link that opens it, a message he sends himself with
// Copy, the choices with the recommendation first as the lantern button, each
// sent by one press or its number key (#3042), Other for a written answer
// with its own Send, and Skip beside it for one he answered elsewhere or no
// longer needs, which tells a goblin that asked to go on without it. Other's
// box takes pictures and files, which the asker reads where the board kept
// them.
export function QuestionCard({ question, snapshot, connected, now, draft, review, onDraft, onSend, onDismiss, onImage, pager }: {
  question: Question; snapshot: Snapshot; connected: boolean; now: number; draft: Draft; review?: BoardActivity;
  onDraft: (changes: Partial<Draft> | ((draft: Draft) => Partial<Draft>)) => void; onSend: (pressed?: string) => void; onDismiss: () => void; onImage: (index: number) => void; pager?: ReactNode;
}) {
  const [feedback, showFeedback] = useClickFeedback();
  useEffect(() => { if (draft.error) showFeedback(draft.error); }, [draft.error, showFeedback]);
  const outcome = draft.submission ? snapshot.actions.find((action) => action.id === draft.submission?.id) || draft.receipt : undefined;
  const pending = question.status === "pending" && !outcome;
  const settled = questionOutcome(question);
  // A closed question shows what was chosen, not radios to choose again.
  const closed = !outcome && settled === "answered";
  const chosen = chosenOption(question);
  const displayed = questionSelection(question, draft, outcome);
  const task = snapshot.tasks.find((candidate) => candidate.id === question.task);
  const asker = question.task ? task ? goblinName(task) : question.task : "The CEO";
  const payload = questionAnswer(question, displayed.selection, displayed.written, pending ? draft.attached : []);
  const canSend = connected && !!payload && !draft.sending && !draft.adding;
  const files: AnswerFiles | undefined = pending ? {
    paths: draft.attached || [], adding: draft.adding || 0, task: question.task || undefined,
    onChange: (change) => onDraft((current) => ({ attached: change(current.attached || []), error: "", receipt: undefined })),
    onAdding: (step) => onDraft((current) => ({ adding: Math.max(0, (current.adding || 0) + step) })),
  } : undefined;
  const choices = questionChoices(question);
  const images = choices.filter((choice) => choice.image);
  const mark = outcome ? deliveryMark(outcome, question.task || undefined) : undefined;
  // An image can vanish with its goblin's worktree; show that, not a broken image.
  const [missing, setMissing] = useState<Set<string>>(new Set());
  const isWriting = displayed.selection === "other";
  // One press of a choice sends it, as does its number key anywhere in the
  // card but a box he types in.
  const press = (value: string) => {
    if (!pending || !connected || draft.sending || draft.adding) return;
    onDraft({ selection: "option:" + value, error: "", receipt: undefined });
    onSend("option:" + value);
  };
  const pressKey = (event: KeyboardEvent<HTMLFormElement>) => {
    const at = Number(event.key) - 1;
    if (event.ctrlKey || event.altKey || event.metaKey || !Number.isInteger(at) || at < 0 || at >= Math.min(KEYED, choices.length) || closed) return;
    if (event.target instanceof HTMLElement && event.target.closest("input, textarea, [contenteditable]")) return;
    event.preventDefault();
    press(choices[at].value);
  };
  return <form className="question-card" aria-labelledby={"question-" + question.id} onKeyDown={pressKey} onSubmit={(event) => { event.preventDefault(); onSend(); }}>
    <p className="asker"><Avatar persona={question.task ? personaFor(task) : "ceo"} small /><span><strong>{asker}</strong> asks · {question.status !== "pending" ? "asked " + age(question.created_at, now) : "waiting " + age(question.created_at, now).replace(/ ago$/, "")}</span></p>
    {/* The question reads as body text: only what its asker marked is bold. */}
    <QuestionText id={"question-" + question.id} text={question.text} path={pathLinks({ kind: "question", id: question.id, instance: snapshot.instance })} />
    {question.mail && <CardMail mail={question.mail} />}
    {review && <a className="icon-button raised pill-link open-inline" href={scrawlLink(review.url)} target="_blank" rel="noreferrer"><Icon name="external" /><span>Open review</span></a>}
    {images.length > 0 && <div className="question-thumbs" aria-label="Images for this question">
      {images.map((choice, index) => <button type="button" key={choice.value} aria-label={"View the image for " + choice.text + " full size"} onClick={() => onImage(index)}>
        {missing.has(choice.image) ? <span className="image-missing"><Icon name="images" /></span> : <img src={choice.image} alt="" onError={() => setMissing((prior) => new Set([...prior, choice.image]))} />}<span>{choice.text}</span>
      </button>)}
    </div>}
    <fieldset disabled={!pending || draft.sending}><legend className="sr-only">Choose your answer</legend>
      {choices.map((option, at) => closed
        ? <label className={"question-choice" + (chosen === option.value ? " chosen" : " dimmed")} key={option.value}>
          <span className="choice-mark">{chosen === option.value && <Icon name="check" />}</span>
          <span className="question-option"><span>{inlineElements(option.text)}</span>{option.recommended && <span className="recommendation">Recommended</span>}</span>
        </label>
        : <button type="button" key={option.value} disabled={!connected || !!draft.adding} aria-keyshortcuts={at < KEYED ? String(at + 1) : undefined} onClick={() => press(option.value)}
          className={"question-choice" + (option.recommended && !isWriting && !draft.error ? " primary" : "") + (displayed.selection === "option:" + option.value ? " chosen" : "")}>
          <span className="choice-mark choice-key" aria-hidden="true" data-key={at < KEYED ? at + 1 : undefined} />
          <span className="question-option"><span>{inlineElements(option.text)}</span>{option.recommended && <span className="recommendation">Recommended</span>}</span>
        </button>)}
      {closed ? question.answer_kind === "other" && <label className="question-choice chosen"><span className="choice-mark"><Icon name="check" /></span><span className="question-option"><span>Other</span><small>{linkedText(question.answer)}</small></span></label>
        : <button type="button" className={"question-choice" + (isWriting ? " chosen" : "")} aria-expanded={isWriting} onClick={() => onDraft({ selection: "other", error: "", receipt: undefined })}><span className="choice-mark" /><span className="question-option"><span>Other</span><small>Write your own answer.</small></span></button>}
      {displayed.selection === "other" && <DictatedAnswer maxLength={4000} label="Your written answer" placeholder={"Tell " + (question.task ? asker : "the CEO") + " what you prefer..."} value={displayed.written} instance={snapshot.instance} files={files} onText={(written) => onDraft({ written, error: "", receipt: undefined })} onSubmit={() => { if (canSend) onSend(); }} />}
    </fieldset>
    {mark ? <p className={"question-outcome delivery " + outcome?.status} role="status"><Icon name={mark.icon} />{mark.label}</p>
      // An answer the board never saw marks no choice, so its line carries the check.
      : closed && !question.answer ? <p className="question-outcome delivery succeeded" role="status"><Icon name="check-double" />{answeredLabel(question)}{question.answered_at && " · " + age(question.answered_at, now)}</p>
      : closed ? <p className="question-outcome answered-by" role="status">{answeredBy(question)}{question.answered_at && " · " + age(question.answered_at, now)}</p>
        : settled !== "pending" && <p className={"question-outcome delivery " + settled} role="status"><Icon name={outcomeIcon(settled)} />{answeredLabel(question)}</p>}
    <div className="card-actions">
      <ClickFeedback text={feedback} />
      {pager}
      {pending && <button type="button" className="icon-button raised" disabled={!connected || draft.sending} aria-label="Skip this card" onClick={onDismiss}><Icon name="close" /></button>}
      {pending && (isWriting || !!draft.error) && <button className="primary send-decision" type="submit" disabled={!canSend}><Icon name={draft.sending ? "clock" : "send"} />{draft.sending ? "Sending" : draft.error ? "Retry" : "Send decision"}</button>}
    </div>
  </form>;
}
