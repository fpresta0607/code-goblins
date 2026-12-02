import { Fragment, useRef, useState, type ReactNode } from "react";
import { message, request as call } from "./api";
import { object, strings, type CredentialRequest, type Snapshot } from "./types";
import { Avatar } from "./Avatar";
import { Icon } from "./Icon";
import { Notice } from "./notice";
import { age } from "./presentation";
import { personaFor } from "./workflow";
import { canPressDone, credentialHeading, fetchOffer, inputLabel, linkLabel, listNames, onThisMachine, readersOf, stepText, stillAsked, stillNeeded, storeCommand, storedHow, terminalNames, valueWarnings, whereItGoes } from "./credentials";
import { CredentialField } from "./credential-field";
import { CredentialReplaceDialog } from "./credential-replace-dialog";
import { RunTerminal } from "./run-terminal";
import "./credential-card.css";
import "./browser-signin-card.css";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { goblinName } from "./task-words";
import { SkipWithNote } from "./skip-with-note";
import { CardMail } from "./card-mail";
import { inlineElements, linkedText } from "./messageText";
import { copyValues } from "./CopyValue";
import { pathLinks } from "./path-link";
import { ScreenView } from "./screen-view";

// The names the scope holds that the board wants him to confirm replacing,
// from its refusal of a save or a Run. It names names only.
function heldNames(error: unknown): string[] {
  const cause = error instanceof Error && typeof error.cause === "object" && error.cause !== null ? object(error.cause) : {};
  return strings(cause.existing);
}

// Whether the board refused a plain value for its shape, a key's, which he can
// answer by saying it is no secret.
function looksLikeKey(error: unknown): boolean {
  const cause = error instanceof Error && typeof error.cause === "object" && error.cause !== null ? object(error.cause) : {};
  return cause.looks_like_key === true;
}

// Text as a cell shows it: a long one wraps after each separator, never
// inside a word.
const wrappable = (text: string, separator: string) => text.split(separator).map((part, place, parts) => <Fragment key={place}>{part}{place < parts.length - 1 && <>{separator}<wbr /></>}</Fragment>);

interface Confirm { names: string[]; action: "save" | "run"; confirmed: string[] }

// The card for a step only he can take: its header says how, as the page to
// open, or the goblin's own browser, whose screen he takes control of here
// and hands back once the step is taken, and the asker's
// steps, numbered in order, each local path they name a link that opens it,
// and a message he sends himself, with Copy. Its table has a row for
// each input, by its label: a field to paste each secret into, with a check
// once the value is in the
// project's vault, and a field for each plain value, which goes back to the
// goblin. A card that asks for nothing has Done instead, and every open card
// has Dismiss, which tells its goblin to go on without it. A pasted secret is
// stored at once, unless its format hint warns about it; a typed one when he
// presses Enter or the row's lock. Where a value goes and how it was stored
// are in the tips. Below the table the goblins auth store lines have Copy and Run
// to type them in a terminal on this PC instead. Values are typed only on the
// board on this PC; a board opened from another machine shows the commands. A
// plain value the board refuses as shaped like a key shows its refusal with a
// button to send it anyway once he says it is no secret; a secret key's refusal
// has no such button. A
// secret is kept by the card, never in its field or the page's markup, until
// its row's save sends it once; the board answers with names, and the row's
// field empties after every answer. A stored value is replaced only once he
// confirms it, from the card or for its terminal alike. Once every value is in
// the Command Center says so and moves on by itself.
export function CredentialCard({ request, snapshot, connected, now, pager }: { request: CredentialRequest; snapshot: Snapshot; connected: boolean; now: number; pager?: ReactNode }) {
  const [feedback, showFeedback] = useClickFeedback();
  const [values, setValues] = useState<Record<string, string>>({});
  // A row's round mounts its field again empty, so no value outlives its save.
  const [rounds, setRounds] = useState<Record<string, number>>({});
  const [storing, setStoring] = useState<string[]>([]);
  // The names the board answered as stored, before its snapshot says so.
  const [answered, setAnswered] = useState<string[]>([]);
  // Why the board refused a row's value, shown under its field until he
  // pastes again.
  const [refusals, setRefusals] = useState<Record<string, string>>({});
  // The plain fields whose value the board refused as a key, which he can send
  // anyway by saying it is no secret.
  const [keyShaped, setKeyShaped] = useState<string[]>([]);
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  // His click on Fetch it for me, until the board's answer comes back.
  const [isFetching, setIsFetching] = useState(false);
  // The plain values he types, by name, until each is sent.
  const [plainValues, setPlainValues] = useState<Record<string, string>>({});
  // His click on Done, Skip, his note or Take control, until the board
  // answers.
  const [pressing, setPressing] = useState("");
  const commandBox = useRef<HTMLPreElement>(null);
  const local = onThisMachine(window.location.hostname);
  const open = request.state === "open";
  const saved = (name: string) => !stillNeeded(request).includes(name) || answered.includes(name);
  const needed = stillNeeded(request).filter((name) => !answered.includes(name));
  const held = (name: string) => request.existing.includes(name) && !saved(name);
  const terminalOpen = (snapshot.runs || []).some((run) => run.credential_request === request.id && (run.state === "ready" || run.state === "running"));
  // The terminal runs on this card, on the board on his PC alone.
  const terminal = local ? (snapshot.runs || []).find((run) => run.credential_request === request.id && run.state === "running" && run.terminal) : undefined;
  const task = snapshot.tasks.find((candidate) => candidate.id === request.task);
  const asker = request.task ? task ? goblinName(task) : request.task : "The CEO";
  const typeable = terminalNames(request, []).filter((name) => !answered.includes(name));
  const commands = (typeable.length ? typeable : needed).map((name) => storeCommand(request.project, name));
  const headers = { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance };
  const empty = (name: string) => {
    setValues((prior) => { const rest = { ...prior }; delete rest[name]; return rest; });
    setRounds((prior) => ({ ...prior, [name]: (prior[name] || 0) + 1 }));
  };
  const ask = (names: string[], action: Confirm["action"], confirmed: string[]) => setConfirm({ names, action, confirmed });
  const warnings = (name: string, value: string) => valueWarnings(request.hints.find((hint) => hint.name === name), value);
  const paths = pathLinks({ kind: "credential", id: request.id, instance: snapshot.instance });

  // store sends one row's value, the one pasted or the one its field holds.
  const store = async (name: string, replace: string[], pasted?: string) => {
    const value = pasted ?? values[name];
    if (!value || storing.includes(name)) return;
    if (held(name) && !replace.includes(name)) return ask([name], "save", replace);
    setStoring((prior) => [...prior, name]); showFeedback(""); setRefusals((prior) => ({ ...prior, [name]: "" }));
    try {
      const answer = object(await call("/api/credentials/save", undefined, { method: "POST", headers, body: JSON.stringify({ id: request.id, generation: request.generation, values: { [name]: value }, replace }) }));
      setAnswered((prior) => [...prior, ...strings(answer.saved)]);
      empty(name);
    } catch (failure: unknown) {
      if (heldNames(failure).includes(name) && !replace.includes(name)) ask([name], "save", replace);
      else { empty(name); setRefusals((prior) => ({ ...prior, [name]: message(failure) })); }
    } finally { setStoring((prior) => prior.filter((candidate) => candidate !== name)); }
  };
  // Run opens a window on this PC for the names the scope does not hold, and
  // for a held one only once he confirms replacing it.
  const run = async (replace: string[]) => {
    if (!terminalNames(request, replace).length) return ask(needed.filter(held), "run", replace);
    setBusy(true); showFeedback("");
    try {
      await call("/api/credentials/terminal", undefined, { method: "POST", headers, body: JSON.stringify({ id: request.id, generation: request.generation, replace }) });
      for (const name of request.names) empty(name);
    } catch (failure: unknown) {
      const existing = heldNames(failure);
      const unasked = existing.filter((name) => !replace.includes(name));
      if (unasked.length) ask(unasked, "run", replace);
      else showFeedback(message(failure));
    } finally { setBusy(false); }
  };
  // Fetch asks the board to read the keys a reviewed page shows into the
  // vault; the card shows the fetch running and how it ended.
  const fetchKeys = async () => {
    setIsFetching(true); showFeedback("");
    try { await call("/api/credentials/fetch", undefined, { method: "POST", headers, body: JSON.stringify({ id: request.id, generation: request.generation }) }); }
    catch (failure: unknown) { showFeedback(message(failure)); }
    finally { setIsFetching(false); }
  };
  // A plain value goes to the goblin when he presses Enter or Send.
  const sendPlain = async (name: string, isNotSecret = false) => {
    const value = (plainValues[name] || "").trim();
    if (!value || storing.includes(name)) return;
    setStoring((prior) => [...prior, name]); showFeedback(""); setRefusals((prior) => ({ ...prior, [name]: "" })); setKeyShaped((prior) => prior.filter((candidate) => candidate !== name));
    try {
      const answer = object(await call("/api/credentials/save", undefined, { method: "POST", headers, body: JSON.stringify({ id: request.id, generation: request.generation, values: { [name]: value }, replace: [], ...(isNotSecret ? { not_secret: [name] } : {}) }) }));
      setAnswered((prior) => [...prior, ...strings(answer.received)]);
      setPlainValues((prior) => { const rest = { ...prior }; delete rest[name]; return rest; });
    } catch (failure: unknown) {
      setRefusals((prior) => ({ ...prior, [name]: message(failure) }));
      if (looksLikeKey(failure)) setKeyShaped((prior) => [...prior, name]);
    } finally { setStoring((prior) => prior.filter((candidate) => candidate !== name)); }
  };
  // Done, Dismiss and Take control each post once and wait for the board,
  // whose snapshot then closes the card or shows the goblin's screen.
  const press = async (path: string, body: Record<string, string>, what: string) => {
    setPressing(what); showFeedback("");
    try { await call(path, undefined, { method: "POST", headers, body: JSON.stringify({ id: request.id, generation: request.generation, ...body }) }); }
    catch (failure: unknown) { showFeedback(message(failure)); }
    finally { setPressing(""); }
  };
  const grant = async () => {
    setPressing("grant"); showFeedback("");
    try {
      await call("/api/connections/grant", undefined, { method: "POST", headers, body: JSON.stringify({ task: request.task, generation: request.task_generation, connection: "service:" + request.grant_service, action: "grant", request: request.id, request_generation: request.generation }) });
    } catch (failure: unknown) { showFeedback(message(failure)); }
    finally { setPressing(""); }
  };
  // His words from Something else? close the card as sent; a refusal goes back
  // to his window, which keeps them.
  const answer = async (text: string) => {
    setPressing("answer"); showFeedback("");
    try {
      await call("/api/credentials/close", undefined, { method: "POST", headers, body: JSON.stringify({ id: request.id, generation: request.generation, action: "answer", text }) });
      return "";
    } catch (failure: unknown) { return message(failure); }
    finally { setPressing(""); }
  };
  const offer = open && local && request.fetch && request.fetch.names.some((name) => needed.includes(name) && !request.existing.includes(name)) ? request.fetch : null;
  const inputs = [...request.names, ...request.plain];
  const sent = (name: string) => request.received.includes(name) || answered.includes(name);
  // Once some inputs are in, the card names those it still waits for, a
  // stored-before key among them until its new value is saved.
  const missing = stillAsked(request).filter((name) => !answered.includes(name));
  const windowNote = request.window_state === "open" ? "Take the step on " + asker + "'s screen below, then press Hand back" + (canPressDone(request) ? " or Done." : ".")
    : request.window_state === "requested" ? "Opening " + asker + "'s browser at the page." : "";
  // A page without the clipboard, such as a board opened over plain http,
  // selects the commands for Ctrl+C instead, and says so beside his click.
  const copy = () => {
    const box = commandBox.current;
    if (!window.isSecureContext && box) {
      window.getSelection()?.selectAllChildren(box);
      showFeedback("The commands are selected. Press Ctrl+C.");
      return;
    }
    navigator.clipboard.writeText(commands.join("\n")).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1400); }, () => showFeedback("Not copied. Select the commands and press Ctrl+C."));
  };

  const several = commands.length > 1;
  return <article className="question-card credential-card" data-credential-request={request.id} aria-labelledby={"credential-" + request.id}>
    <p className="asker"><Avatar persona={request.task ? personaFor(task) : "ceo"} small />
      <span><strong>{asker}</strong> {open ? "asks · waiting " + age(request.created_at, now).replace(/ ago$/, "") : "asked · closed " + age(request.closed_at || request.created_at, now)}</span></p>
    <header className="credential-heading">
      <h3 id={"credential-" + request.id} tabIndex={-1}>{inlineElements(credentialHeading(request), copyValues, paths)}</h3>
      {request.why && (inputs.length > 0 || request.grant_service) && <p className="credential-why">{inlineElements(request.why, copyValues, paths)}</p>}
      {request.grant_service && <p className="credential-why">Service access for {request.task} in {request.project}.</p>}
      {(request.link || request.steps.length > 0) && <ol className="credential-steps" aria-label={inputs.length ? "How to get them" : "What to do"}>
        {request.link && (request.window
          ? <li>Press Take control below</li>
          : <li>Open <a href={request.link} target="_blank" rel="noreferrer"><span>{wrappable(linkLabel(request.link), "/")}</span><Icon name="external" /></a></li>)}
        {request.steps.map((step, index) => <li key={index}>{inlineElements(stepText(step), copyValues, paths)}</li>)}
      </ol>}
    </header>
    {request.mail && <CardMail mail={request.mail} />}
    {open && request.window && <div className="step-window">
      {/* Take control is his on his private board too (CEO decision
          1028736), and the board refuses any other with why, as it does
          Grant. */}
      {request.window_state !== "open" && <button type="button" className="primary" disabled={!connected || !!pressing || request.window_state !== ""} onClick={() => void press("/api/credentials/window", {}, "window")}><Icon name="screen" />Take control</button>}
      {windowNote && <p className="signin-waiting" role="status">{request.window_state === "requested" && <span className="credential-ring storing" aria-hidden="true" />}{windowNote}</p>}
      {request.window_state === "open" && <ScreenView key={request.task_generation} task={request.task} generation={request.task_generation} name={asker} instance={snapshot.instance} connected={connected} />}
      {request.window_state === "" && request.reason && <Notice tone="warning" icon="warning">{linkedText(request.reason)}</Notice>}
    </div>}
    {open && !local && !request.grant_service && <p className="credential-remote"><Icon name="lock" />Values can only be typed on the board on your PC. Here, copy the terminal command instead.</p>}
    {!open && <p className="credential-outcome"><Icon name={request.state === "done" ? "check" : "clock"} /><strong>{request.state === "done" ? "Done" : request.state === "dismissed" ? "Dismissed" : "Closed"}</strong>{request.reason && <span className="muted">{linkedText(request.reason)}</span>}</p>}
    {open && terminalOpen && <p className="credential-terminal-open" role="status"><Icon name="terminal" />{!local ? "A terminal is open on the board on your PC: type each value there, where nothing you type is shown." : terminal ? "Type each value in the terminal below, where nothing you type is shown." : "A terminal is open on this PC: type each value there, where nothing you type is shown."}</p>}
    {open && terminal && <RunTerminal run={terminal} instance={snapshot.instance} connected={connected} />}
    {offer && <div className="credential-fetch">
      <p>{fetchOffer(offer)}</p>
      {offer.state === "fetching"
        ? <p className="credential-fetching" role="status"><Icon name="refresh" />Fetching from {offer.provider}'s page</p>
        : <button type="button" className="primary" disabled={!connected || isFetching || terminalOpen} onClick={() => void fetchKeys()}><Icon name="download" />Fetch it for me</button>}
      {offer.reason && offer.state !== "fetching" && <span className="credential-fetch-stopped"><Icon name="warning" />Fetch stopped<span className="muted">{linkedText(offer.reason)}</span></span>}
    </div>}
    {request.names.length > 0 && <p className="muted credential-where">{whereItGoes(request)}</p>}
    {inputs.length > 0 && <table className="credential-table">
      <colgroup><col className="credential-name-column" /><col /></colgroup>
      <thead><tr><th scope="col">Name</th><th scope="col">Value</th></tr></thead>
      <tbody>{request.plain.map((name) => <tr key={name} data-credential-name={name} data-state={sent(name) ? "saved" : "needed"} data-plain="">
        <th scope="row">{request.labels[name] ? <><span className="input-label">{request.labels[name]}</span><code>{wrappable(name, "_")}</code></> : <code>{wrappable(name, "_")}</code>}</th>
        <td className="credential-value">{sent(name)
          ? <span className="credential-stored"><span className="credential-check" aria-hidden="true"><Icon name="check" /></span>Sent</span>
          : <div className="credential-value-line">
            {!open ? <span className="muted">Not sent</span>
              : !local ? <span className="credential-pill"><Icon name="lock" />Type it on your PC</span>
              : <input className="credential-input plain-input" type="text" value={plainValues[name] || ""} placeholder="Type it here" disabled={!connected || storing.includes(name)} autoComplete="off" spellCheck={false} aria-label={inputLabel(request, name)}
                onChange={(event) => { const next = event.currentTarget.value; setPlainValues((prior) => ({ ...prior, [name]: next })); setRefusals((prior) => ({ ...prior, [name]: "" })); setKeyShaped((prior) => prior.filter((candidate) => candidate !== name)); }}
                onKeyDown={(event) => { if (event.key === "Enter" && !event.nativeEvent.isComposing) { event.preventDefault(); void sendPlain(name); } }} />}
            {open && local && <button type="button" className="icon-button raised credential-store" aria-label={"Send " + inputLabel(request, name)} disabled={!connected || !(plainValues[name] || "").trim() || storing.includes(name)} onClick={() => void sendPlain(name)}><Icon name="send" /></button>}
          </div>}
          {refusals[name] && <Notice tone="error" icon="warning" role="alert" className="credential-refusal">{refusals[name]}</Notice>}
          {refusals[name] && keyShaped.includes(name) && <button type="button" className="credential-not-secret" disabled={!connected || storing.includes(name)} onClick={() => void sendPlain(name, true)}>It is not a secret: send it anyway</button>}
        </td>
      </tr>)}{request.names.map((name) => {
        const value = values[name] || "";
        const isStoring = storing.includes(name);
        const state = saved(name) ? "saved" : held(name) ? "held" : "needed";
        return <tr key={name} data-credential-name={name} data-state={state}>
          <th scope="row">{request.labels[name] && <span className="input-label">{request.labels[name]}</span>}<code>{wrappable(name, "_")}</code>{readersOf(request, name) && <span className="muted credential-readers">{readersOf(request, name)}</span>}</th>
          <td className="credential-value">{state === "saved"
            ? <span className="credential-stored"><span className="credential-check" aria-hidden="true"><Icon name="check" /></span>{request.replaced.includes(name) ? "Replaced" : "Stored"}<span className="muted">{storedHow(request, name)}</span></span>
            : <><div className="credential-value-line">
              {!open ? <span className="muted">Not stored</span>
                : !local ? <span className="credential-pill"><Icon name={held(name) ? "refresh" : "lock"} />{held(name) ? "Stored before: saving replaces it" : "Type it on your PC"}</span>
                : <CredentialField key={rounds[name] || 0} label={"Value for " + name} placeholder={held(name) ? "Paste a new one to replace it" : "Paste here"} disabled={!connected || terminalOpen || isStoring}
                  onValue={(next, pasted) => { setValues((prior) => ({ ...prior, [name]: next })); setRefusals((prior) => ({ ...prior, [name]: "" })); if (pasted && !warnings(name, next).length) void store(name, [], next); }}
                  onCommit={() => void store(name, [])} />}
              {open && local && value && !isStoring && !terminalOpen
                ? <button type="button" className="icon-button raised credential-store" aria-label={"Store " + name} disabled={!connected} onClick={() => void store(name, [])}><Icon name="lock" /></button>
                : state === "held"
                ? <span className="credential-check held" role="img" aria-label="Stored before"><Icon name="check" /></span>
                : <span className={"credential-ring" + (isStoring ? " storing" : "")} role="img" aria-label={isStoring ? "Storing" : "Not stored yet"} />}
            </div>
            {open && local && warnings(name, value).map((warning) => <p key={warning} className="credential-warning"><Icon name="warning" />{warning}</p>)}</>}
            {refusals[name] && <Notice tone="error" icon="warning" role="alert" className="credential-refusal">{refusals[name]}</Notice>}
          </td>
        </tr>;
      })}</tbody>
    </table>}
    {open && missing.length > 0 && missing.length < inputs.length && <p className="credential-still-needed" aria-live="polite"><Icon name="clock" />Still needed: {listNames(missing.map((name) => inputLabel(request, name)))}</p>}
    {open && needed.length > 0 && <div className="credential-terminal">
      <Icon name="terminal" />
      <div className="credential-terminal-text">
        <p>{local ? "Or type " + (several ? "them" : "it") + " in a terminal on this PC, where " + (several ? "they stay" : "it stays") + " hidden:" : "Type " + (several ? "them" : "it") + " in a terminal on your PC, where " + (several ? "they stay" : "it stays") + " hidden:"}</p>
        <pre ref={commandBox}>{commands.map((line) => <code key={line}>{line}</code>)}</pre>
      </div>
      <div className="credential-terminal-actions">
        <button type="button" className="icon-button raised" aria-label="Copy the commands" onClick={copy}><Icon name={copied ? "check" : "copy"} /></button>
        {local && <button type="button" className="icon-button raised" aria-label="Run in a terminal on this PC" disabled={!connected || busy || terminalOpen} onClick={() => void run([])}><Icon name="play" /></button>}
      </div>
    </div>}
    {(pager || feedback || open) && <div className="card-actions">
      <ClickFeedback text={feedback} />
      {pager}
      {open && !request.grant_service && <SkipWithNote asker={request.task ? asker : "the CEO"} task={request.task} instance={snapshot.instance} disabled={!connected || !!pressing} isCredentialCard
        onSkip={() => void press("/api/credentials/close", { action: "dismiss" }, "dismiss")} onAnswer={answer} />}
      {open && request.grant_service && <>
        <button type="button" disabled={!connected || !!pressing} onClick={() => void press("/api/credentials/close", { action: "dismiss" }, "dismiss")}>Deny</button>
        <button type="button" className="primary step-done" disabled={!connected || !!pressing} onClick={() => void grant()}><Icon name={pressing === "grant" ? "clock" : "check"} />{pressing === "grant" ? "Granting" : "Grant"}</button>
      </>}
      {canPressDone(request) && <button type="button" className="primary step-done" disabled={!connected || !!pressing} onClick={() => void press("/api/credentials/close", { action: "done" }, "done")}><Icon name={pressing === "done" ? "clock" : "check"} />Done</button>}
    </div>}
    {confirm && <CredentialReplaceDialog names={confirm.names} project={request.project} action={confirm.action} onCancel={() => setConfirm(null)}
      onReplace={() => { const next = [...confirm.confirmed, ...confirm.names]; setConfirm(null); void (confirm.action === "save" ? store(confirm.names[0], next) : run(next)); }} />}
  </article>;
}
