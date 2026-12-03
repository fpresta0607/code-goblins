import { useCallback, useEffect, useRef, useState } from "react";
import "@xterm/xterm/css/xterm.css";
import { message, reportToCeo } from "./api";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { Icon } from "./Icon";
import { Notice } from "./notice";
import { putImage } from "./terminal-image";
import { TerminalKeyRow } from "./terminal-key-row";
import { TerminalTextSheet } from "./terminal-text-sheet";
import { TerminalTouchTools } from "./terminal-touch-tools";
import { GATE_CUSTODY, isDetachedHold, keysHeldReason } from "./terminalInput";
import { closedReason, ended, reconnects, type ScreenState, storedFontSize, storeFontSize } from "./terminalStream";
import { clearTyped, offerLink, recordTyped } from "./terminal-link";
import { TerminalView } from "./terminalView";
import { useDictation } from "./useDictation";
import { VoiceBubble } from "./VoiceBubble";
import { LoadingLine } from "./loading-line";
import { TOUCH_SCREEN } from "./small-screen";

// A view that keeps dropping stops retrying and says why.
const MAX_RETRIES = 5;

// A native goblin's terminal: its host's own byte stream parsed by
// TerminalView, which owns the visual surface's lazy presentation. A
// reconnect keeps the last screen in place until the replacement is ready,
// so the panel is never blank, cleared and repainted, or half drawn.
// query names the terminal to the relay: a task's generation, or the native
// terminal the CEO runs in. A terminal that ended says how in place of
// Reconnect. hasMicrophone is false for a command's terminal on its card,
// which shows the voice bubble only while the dictation keys are held.
// reportAs names the terminal in what it reports to the CEO. link, when set,
// is the terminal deck's key it offers its link by (terminal-link.ts), so the
// Messages view's box types through this terminal's own view. hasComposer says
// the session's message box is the active input surface: its queue note, its
// microphone and its copy control replace this terminal's own, so no second
// layer says the same thing. onEnded, when set, is told once its terminal
// ended, which it then offers to open again: it is a terminal its owner ends
// at will, so its end is not reported to the CEO.
export function HostTerminal({ query, harness, label, reportAs, instance, visible, shown, focus, hasMicrophone = true, hasComposer = false, link, onHistory, onEnded }: { query: string; harness: string; label: string; reportAs: string; instance: string; visible: boolean; shown: boolean; focus: number; hasMicrophone?: boolean; hasComposer?: boolean; link?: string; onHistory?: () => void; onEnded?: () => void }) {
  const surface = useRef<HTMLDivElement>(null);
  const current = useRef<TerminalView | null>(null);
  // staged holds a connection until its replay is ready. TerminalView owns
  // its visual readiness separately, including a first request after Chat
  // has already accepted the connection.
  const staged = useRef<TerminalView | null>(null);
  const shownValue = useRef(shown);
  const harnessValue = useRef(harness);
  const onHistoryValue = useRef(onHistory);
  const retries = useRef(0);
  const [phase, setPhase] = useState<"connecting" | "live" | "closed">("connecting");
  // Why the view closed, while it is closed, and whether its terminal ended,
  // which no Reconnect brings back.
  const [closedWhy, setClosedWhy] = useState("");
  const [isEnded, setEnded] = useState(false);
  const [reconnecting, setReconnecting] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [copied, setCopied] = useState(false);
  const [hasScreen, setHasScreen] = useState(false);
  // While he reads the history, where it ends, which Jump to bottom sits
  // above; null at the live end.
  const [historyEnd, setHistoryEnd] = useState<number | null>(null);
  // Whether key presses sit unread in the terminal's input: a busy program
  // takes a key only once it is free, and until then nothing on its screen
  // shows the key was pressed (the Overlord, 2026-10-09, "enter to approve
  // in claude doesnt work").
  const [isUnread, setUnread] = useState(false);
  // Why typing is held while the screen stays live, as while a review gate
  // owns the goblin's work, which says so instead of closing the view
  // (#1304); empty while typing is free.
  const [heldWhy, setHeldWhy] = useState("");
  // Whether the relay said the view shows a session on stream-json pipes.
  const [isStream, setStream] = useState(false);
  // Whether a key he typed was not sent, since the view had no connection
  // then, until a new connection is whole.
  const [isUnsent, setUnsent] = useState(false);
  // What the view was last told of the harness's screen.
  const [screen, setScreen] = useState<ScreenState | null>(null);
  // What a touch tool or a pasted picture met, for a moment, and the
  // terminal's text while it is laid out to select.
  const [feedback, showFeedback] = useClickFeedback();
  const dictation = useDictation((text, isSent) => {
    // A live terminal takes what its own microphone heard, and only input it
    // refused as held leaves the words to Speech history for pasting back.
    if (current.current?.held) { showFeedback("Dictation saved to Speech history."); return; }
    current.current?.paste(text);
    if (isSent) current.current?.enter();
  }, instance);
  const dictate = dictation.key;
  const [textSheet, setTextSheet] = useState<string | null>(null);
  // A picture reaches the harness as a desktop paste's does: on this PC's
  // clipboard, then the harness's image key.
  const addImage = useCallback((picture: Blob) => {
    showFeedback("Adding the picture");
    putImage(picture, instance).then(() => { showFeedback(""); current.current?.pressImageKey(); }, (error: unknown) => showFeedback(message(error)));
  }, [instance, showFeedback]);
  const addImageValue = useRef(addImage);
  useEffect(() => { addImageValue.current = addImage; }, [addImage]);
  useEffect(() => {
    shownValue.current = shown;
    for (const view of [current.current, staged.current]) {
      if (!view) continue;
      if (shown) view.setFont(storedFontSize());
      view.show(shown);
    }
  }, [shown]);
  useEffect(() => { harnessValue.current = harness; }, [harness]);
  useEffect(() => { onHistoryValue.current = onHistory; }, [onHistory]);
  const reportAsValue = useRef(reportAs);
  useEffect(() => { reportAsValue.current = reportAs; }, [reportAs]);
  const onEndedValue = useRef(onEnded);
  useEffect(() => { onEndedValue.current = onEnded; }, [onEnded]);
  // A switch to this terminal hands it the keyboard, at once or once it is whole.
  useEffect(() => {
    if (!focus || !shownValue.current) return;
    if (current.current) current.current.focus(); else surface.current?.focus();
  }, [focus]);
  useEffect(() => {
    const container = surface.current;
    if (!container || !visible) return;
    let isActive = true;
    let copiedTimer: ReturnType<typeof setTimeout> | undefined, retry: ReturnType<typeof setTimeout> | undefined;
    const url = new URL("/api/terminal/native", location.href);
    url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
    const params = new URLSearchParams(query);
    params.set("token", instance);
    url.search = params.toString();
    // showScreen makes state the terminal's screen, which ends the claim of a
    // message typed as keys on the prompt line once it shows that line
    // without words. A screen's binding cannot tell: the host keeps it
    // through his own input after the message, and binds a view a reconnect
    // opens to his input, never to the message (#2848's review).
    const showScreen = (state: ScreenState | null) => {
      setScreen(state);
      if (link && state && !state.hasDraft) clearTyped(link);
    };
    const view: TerminalView = new TerminalView(container, url, storedFontSize(), {
      ready: () => {
        if (!isActive) return;
        const prior = current.current;
        const reading = prior?.readingPosition() ?? null;
        // Disposing the view it replaces takes the keyboard from the page, so
        // where the keyboard was is read first.
        const hadKeyboard = document.activeElement === container || !!prior?.element.contains(document.activeElement);
        current.current = view;
        if (staged.current === view) staged.current = null;
        view.promote();
        view.show(shownValue.current);
        prior?.dispose();
        retries.current = 0;
        setHasScreen(true);
        setHistoryEnd(null);
        setUnread(view.unread);
        setHeldWhy(view.held);
        setStream(view.stream);
        showScreen(view.screen);
        setUnsent(false);
        setReconnecting(false);
        setClosedWhy("");
        setEnded(false);
        setPhase("live");
        view.restoreReading(reading);
        if (shownValue.current && hadKeyboard) view.focus();
      },
      closed: (code, why) => {
        if (!isActive) return;
        if (reconnects(code) && retries.current < MAX_RETRIES) {
          retries.current++;
          setReconnecting(true);
          retry = setTimeout(() => setAttempt((prior) => prior + 1), 400 * retries.current);
          return;
        }
        const isTerminalEnded = ended(code);
        if (why && !isDetachedHold(why) && !(isTerminalEnded && onEndedValue.current)) reportToCeo(reportAsValue.current, closedReason(code, why));
        setReconnecting(false);
        setClosedWhy(closedReason(code, why));
        setEnded(isTerminalEnded);
        setPhase("closed");
        if (isTerminalEnded) onEndedValue.current?.();
      },
      copied: () => {
        setCopied(true);
        clearTimeout(copiedTimer);
        copiedTimer = setTimeout(() => setCopied(false), 1400);
      },
      font: storeFontSize,
      dictate,
      harness: () => harnessValue.current,
      image: (picture) => addImageValue.current(picture),
      problem: (why) => showFeedback(why),
      reading: (end) => { if (current.current === view) setHistoryEnd(end); },
      unread: (unread) => { if (current.current === view) setUnread(unread); },
      // A hold told to the first connection counts before its view is whole:
      // the relay drops typing meanwhile, so the box saves through the board.
      held: (reason) => { if (current.current === view || !current.current) setHeldWhy(reason); },
      stream: () => { if (current.current === view || !current.current) setStream(true); },
      unsent: () => { if (current.current === view) setUnsent(true); },
      screen: (state) => { if (current.current === view) showScreen(state); },
      // Any of this terminal's views tells, since one a reconnect replaced,
      // or one he left for another goblin, goes on with an Enter that waited
      // once disposed.
      typed: (words, state) => { if (link) recordTyped(link, { words, state }); },
      history: () => { if (current.current === view) onHistoryValue.current?.(); },
    });
    staged.current = view;
    view.show(shownValue.current);
    return () => {
      isActive = false;
      clearTimeout(copiedTimer);
      clearTimeout(retry);
      if (staged.current === view) staged.current = null;
      // A view that is on screen stays until its replacement is whole.
      if (current.current !== view) view.dispose();
    };
  }, [query, instance, visible, attempt, dictate, showFeedback, link]);
  useEffect(() => () => { current.current?.dispose(); current.current = null; }, []);
  useEffect(() => {
    if (!link) return;
    offerLink(link, {
      phase, isReconnecting: reconnecting || !visible, isDictating: dictation.listening, isUnread, held: heldWhy, screen, isStream,
      stopDictation: dictation.stop,
      feedback: feedback || dictation.note,
      send: (text, isTyped) => phase === "live" && !reconnecting && visible ? current.current?.submit(text, isTyped) ?? null : null,
      paste: (text) => phase === "live" && !reconnecting && visible && !heldWhy ? current.current?.paste(text) ?? false : false,
      escape: () => !!current.current?.escape(),
      control: (keys) => phase === "live" && !reconnecting && visible ? current.current?.control(keys) ?? false : false,
    });
    return () => offerLink(link, null);
  }, [link, phase, reconnecting, visible, isUnread, heldWhy, screen, isStream, dictation.listening, dictation.stop, dictation.note, feedback]);
  // While the view is live one notice says what keeps his keys from the
  // program, the most pressing first, never two at once (the Overlord,
  // 2026-11-04): a key it could not send while it reconnects, the reconnect,
  // a hold, then a busy program. A box beside the terminal says the hold and
  // the busy program itself.
  const liveState = phase !== "live" ? null
    : isUnsent ? <Notice tone="warning" className="terminal-corner-left">Not sent. The terminal is reconnecting.</Notice>
    : reconnecting || !visible ? <Notice tone="warning" className="terminal-corner">Reconnecting</Notice>
    : heldWhy && !(hasComposer && GATE_CUSTODY.test(heldWhy)) ? <Notice className="terminal-foot">{keysHeldReason(heldWhy)}</Notice>
    : isUnread && !hasComposer ? <Notice tone="warning" className="terminal-corner-left">Program busy. Typed keys are waiting.</Notice>
    : null;
  const closed = <Notice form="box" icon="terminal" className={hasScreen ? "terminal-foot" : undefined}
    actions={!isEnded && <button className="primary" disabled={!visible} onClick={() => { retries.current = 0; setUnsent(false); setPhase(current.current ? "live" : "connecting"); setReconnecting(!!current.current); setAttempt((prior) => prior + 1); }}>Reconnect</button>}>{closedWhy}</Notice>;
  // A view still loading or reconnecting is hidden, and a hidden view can
  // take no keyboard, so a click there gives the terminal itself the keyboard
  // and its dictation keys until the view is shown and takes them: held there,
  // they started nothing (#2904). A view's own keys stop at the view.
  return <section className={"native-terminal host-terminal" + (hasComposer ? " has-composer" : "")} hidden={!shown} aria-label={label}>
    <div className="terminal-surface" ref={surface} tabIndex={-1}
      onFocus={(event) => { if (event.target === event.currentTarget) current.current?.focus(); }}
      onKeyDown={(event) => { if (event.target === event.currentTarget) dictate(event.nativeEvent); }}
      onKeyUp={(event) => { if (event.target === event.currentTarget) dictate(event.nativeEvent); }} />
    {/* Connecting is a plain line under the terminal's box, never a cover over
        it: he types into that box while it connects, and the loader must sit
        outside it (the Overlord, 2026-10-27: "the connecting loader overlays
        and looks improper on box"). */}
    {phase === "connecting" && <LoadingLine text="Connecting to the terminal" className="terminal-connecting" />}
    {liveState}
    {phase === "closed" && (hasScreen ? closed : <div className="terminal-cover">{closed}</div>)}
    {copied && <Notice className="terminal-corner">Copied</Notice>}
    {phase === "closed" && isUnsent && <Notice tone="warning" className="terminal-corner-left">Not sent. The terminal is closed.</Notice>}
    {phase === "live" && historyEnd !== null && <button type="button" className="icon-button raised terminal-jump" aria-label="Jump to bottom" style={{ top: historyEnd - 8 }} onClick={() => current.current?.jumpToBottom()}><Icon name="arrow-down" /></button>}
    {textSheet !== null && <TerminalTextSheet text={textSheet} onClose={() => { setTextSheet(null); current.current?.focus(); }} />}
    {hasComposer && <button type="button" className="icon-button terminal-copy" aria-label="Copy terminal text" onClick={() => setTextSheet(current.current?.text() ?? "")}><Icon name="copy" /></button>}
    {matchMedia(TOUCH_SCREEN).matches && <TerminalKeyRow onKey={(key) => current.current?.pressKey(key)} />}
    {(hasMicrophone || dictation.listening) && <VoiceBubble listening={dictation.listening} level={dictation.level} model={dictation.model} onTap={dictation.toggle} onPaste={(text) => { current.current?.paste(text); current.current?.focus(); }}
      tools={<TerminalTouchTools events={{ text: (text) => current.current?.paste(text), image: addImage, copy: () => setTextSheet(current.current?.text() ?? ""), problem: showFeedback }} />} />}
    {!hasComposer && (feedback || dictation.note) && <div className="terminal-float">{feedback ? <ClickFeedback text={feedback} /> : <Notice tone="warning">{dictation.note}</Notice>}</div>}
  </section>;
}
