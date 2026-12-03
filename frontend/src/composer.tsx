import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ChangeEvent, type ClipboardEvent, type DragEvent, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { object, type Action, type Snapshot, type Task } from "./types";
import { message, reportToCeo, request, useResource } from "./api";
import { ComposerAttachments } from "./composer-attachments";
import { ComposerBanner } from "./composer-banner";
import type { Place } from "./connector-place";
import { DictationButton } from "./dictation-button";
import { parseEngineCatalog, useEngineCatalog, type EngineModel } from "./engine-catalog";
import { CODEX_NOT_SENT, driveCodexPicker } from "./codex-picker";
import { effortTone, engineCommand, MODES, settingCommand, type EngineSetting } from "./engine-choices";
import { EnginePane } from "./engine-pane";
import { ConnectorsPane } from "./connectors-pane";
import { HarnessMark } from "./harness-mark";
import { HarnessPanel } from "./harness-panel";
import { START_MESSAGE } from "./home-starts";
import { Icon } from "./Icon";
import { clipboardPicture, filesOf, inlinePictures, keptFiles, pastedPictures, pastedTextLine } from "./kept-files";
import { isHarnessHeld, isPendingMessage, messagesTo, takesMessages } from "./messages";
import { mentionAt, mentionedFiles, mentionFile, parseFiles } from "./mentions";
import { shortModel } from "./model-name";
import { isSentAsKeys, parseCommands, sendable, slashOptions } from "./commands";
import { addPendingSend, removePendingSend, usePendingSends } from "./pending-sends";
import { settleQueuedPresses, useQueuedPresses } from "./queued-presses";
import { panelKey } from "./panel-keys";
import { PopupList } from "./popup-list";
import { QUEUED_NOTICE, QueuedMessage, TAKE_BACK_MESSAGE } from "./queued-message";
import { RecentDictations } from "./recent-dictations";
import { TOUCH_SCREEN } from "./small-screen";
import { stoppedTurn, stopTurn, useStoppingTurn } from "./stopping-turns";
import { tellTyped, useTerminalLink, useTypedMessage, watchLink } from "./terminal-link";
import { readClipboard } from "./terminal-keys";
import { keepFile } from "./terminal-image";
import { TerminalStatus } from "./terminal-status";
import { detachedHoldReason, GATE_CUSTODY, inputBytes, keysHeldReason } from "./terminalInput";
import { appendDictation, useDictation } from "./useDictation";
import { linkedText } from "./messageText";
import "./composer.css";

// How many of his latest messages to a goblin with no live terminal show
// above the box.
const SHOWN = 5;
// How long the @ list waits after a keystroke before it reads the files, so
// a burst of typing asks once.
const MENTION_WAIT_MS = 120;
// A paste longer than LONGEST_PASTE, in UTF-8 bytes, goes as a text file the
// session reads whole, as a harness's own terminal collapses a long paste,
// and so does a shorter one that would take his message past LONGEST_MESSAGE,
// what one message holds (internal/supervisor/store.go), so a paste of any
// size goes through, up to the 10 MiB a kept file holds (the Overlord,
// 2026-11-17, #2404).
const LONGEST_PASTE = 4000;
const LONGEST_MESSAGE = 16000;
// How long the box waits for Codex's /model picker to show the choice it
// set out to pick before it closes the picker and says so, and for the harness
// to take a model before the box sets that model's effort.
const CODEX_PICKER_WAIT_MS = 8000;
// The box's notes, each from its own source, in the order its status line
// reads the first that says anything: the files being added, the terminal's
// own feedback, dictation's, and why a goblin's messages wait.
const NOTE_SOURCES = ["adding", "feedback", "dictation", "queue"] as const;
type NoteSource = typeof NOTE_SOURCES[number];
const NO_NOTES: Record<NoteSource, string> = { adding: "", feedback: "", dictation: "", queue: "" };
// What he wrote and has not sent, kept per session for this tab's life, so a
// switch to another view or session, a reconnect and a reload of the board
// all find it where he left it.
const DRAFT_KEY = "ceo-draft:";
// The files he added to that draft, kept the same way: each by its path, and
// each long paste by its line (pastedTextLine).
const ATTACHED_KEY = "ceo-draft-files:";

function storedDraft(key: string): string {
  try { return sessionStorage.getItem(DRAFT_KEY + key) ?? ""; } catch { return ""; }
}

function storeDraft(key: string, text: string): void {
  try {
    if (text) sessionStorage.setItem(DRAFT_KEY + key, text);
    else sessionStorage.removeItem(DRAFT_KEY + key);
  } catch { /* the draft stays while the box does */ }
}

function storedAttached(key: string): string[] {
  try {
    const paths: unknown = JSON.parse(sessionStorage.getItem(ATTACHED_KEY + key) ?? "[]");
    return Array.isArray(paths) ? paths.filter((path): path is string => typeof path === "string") : [];
  } catch { return []; }
}

function storeAttached(key: string, paths: string[]): void {
  try {
    if (paths.length) sessionStorage.setItem(ATTACHED_KEY + key, JSON.stringify(paths));
    else sessionStorage.removeItem(ATTACHED_KEY + key);
  } catch { /* the files stay while the box does */ }
}

// boxText is a paste as the box holds it, each line break one "\n" where
// Windows' clipboard holds "\r\n", so a paste is measured and kept as the box
// would hold it.
function boxText(text: string): string {
  return text.replace(/\r\n?/g, "\n");
}

// The message box under a session's messages, in place of its terminal's
// input. With a live terminal Send, or Enter, types what he wrote as one
// paste and presses Enter, or as keys where a message to Claude Code names a
// /word after other words (#2848), through the terminal's own view
// (terminal-link.ts), and Shift+Enter starts a new line. What keeps a
// message from the terminal says so once beside the box: a busy program,
// typing a gate holds and a view that is not live, connecting, reconnecting
// or closed, save it through the durable queue, so a draft is never stranded
// in the box (2026-11-04). A
// screen of the harness's own open in its terminal that lists choices, a
// question, a permission prompt or a picker, or one the relay could not read,
// is drawn above the box as a list he picks from (harness-panel.tsx), and
// while it is open the box answers it with the terminal's own keys: an empty
// box hands it the arrows, Enter, Escape, Tab,
// Space and a choice's number, and Send pastes what he wrote into a list of
// choices on one line without pressing Enter, which the list's Enter does;
// while typing is held the message queues instead. At any other open screen,
// and in Modern Chat while the harness is in a turn, Send holds the message
// through the board (holdsForTurn). A goblin with
// no terminal that takes typing now, one paused, resuming or starting, gets
// what he sends as a message action, delivered once whatever it is doing, and
// the box lists his latest with where each is, and those a paused goblin's
// resume will carry, each of which can be deleted. Its microphone, held or
// tapped on a touch screen, and Ctrl+Shift+Space in the box dictate into it,
// and a click on the microphone, or Speech history beside the +, opens the
// board's recent dictations.
//
// A picture pasted into this box, a file dropped on it or added to it, is kept
// where the session he writes to reads it and shows in the box as a thumbnail
// he can remove, and Send names its path on a line of its own after his words,
// as a card's Something else? window keeps one for its asker
// (answer-window.tsx). Each harness reads a picture by its path as an image:
// Claude Code with its Read tool, or as an attachment when the message is
// pictures alone, Codex with view_image and pi with its read tool, which is
// how pi's own paste of a picture names it too. It takes that road rather
// than the terminal views' own paste of a picture onto this PC's clipboard and
// the harness's image key, because this box also writes to a goblin that has
// no terminal up yet, and every harness reads a path; the clipboard road
// would need a live terminal and would leave a queued message without its
// picture. Alt+V and Ctrl+V both
// paste what the clipboard holds (the Overlord, 2026-10-26), Ctrl+C stays the
// harness's interrupt, and a paste the board cannot keep says so here. On a
// touch screen the + opens Paste a picture, since an iPhone's own Paste in a
// text box takes text alone, and Photos or files, the phone's own picker.
export function Composer({ snapshot, task, name, terminal, focus = 0, onSend, model, effort, hasConversation = false, isTerminalShown = false, isShown = true, isWorking = false, isCompacting = false, history = [], handedOver = [], usage, onActive, askSlot, onConnectors }: {
  snapshot: Snapshot; task?: Task; name: string; hasConversation?: boolean;
  model?: string;
  // model and effort are what the session's own record last says it runs.
  effort?: string;
  // terminal is the terminal deck's key of the session's terminal.
  terminal: string; focus?: number;
  // onSend is told of a message he sends, as it leaves the box.
  onSend?: () => void;
  isTerminalShown?: boolean; isShown?: boolean; isCompacting?: boolean; onActive?: (terminal: string, isActive: boolean) => void;
  // isWorking says the session's harness is running a turn, which Stop in
  // the send button's place interrupts while the box is empty, and history
  // is what he sent the session before, oldest first, which Up recalls.
  isWorking?: boolean; history?: string[];
  // handedOver is each message of his the board still holds that the
  // conversation shows out of his hands, as the session's record shows its
  // harness handing it to its turn or having taken it, so Up leaves it.
  handedOver?: string[];
  // usage is the session's usage pies, drawn at the end of the controls row
  // where the send arrow was before Send moved onto the line he writes on.
  usage?: ReactNode;
  // askSlot is the conversation's last row, where a box with a conversation
  // draws what the harness's own screen asks (#2223).
  askSlot?: HTMLElement | null;
  // onConnectors opens Settings at its Connectors tab, at the place named.
  onConnectors: (start?: Place) => void;
}) {
  // A task whose terminal reads and takes messages directly is queued through
  // the board. So is a running task whose terminal refuses typing: its send
  // goes the same durable way rather than into a screen that will not take it.
  const queues = !!task && takesMessages(task);
  const link = useTerminalLink(terminal);
  const live = queues ? undefined : link;
  // The message he last sent the terminal as keys, kept beside its link, so
  // a box drawn again after he visited another goblin holds for it too.
  const typedMessage = useTypedMessage(terminal);
  // Stop reads Stopping, held, from his press until the turn ends
  // (stopping-turns.ts).
  const isStopping = useStoppingTurn(terminal);
  const workingTerminal = useRef("");
  useEffect(() => {
    if (!isWorking && workingTerminal.current === terminal) stoppedTurn(terminal);
    workingTerminal.current = isWorking ? terminal : "";
  }, [isWorking, terminal]);
  const draftKey = task?.id || terminal;
  const [draft, setDraft] = useState(() => storedDraft(draftKey));
  useEffect(() => storeDraft(draftKey, draft), [draftKey, draft]);
  const [attached, setAttached] = useState(() => storedAttached(draftKey));
  useEffect(() => storeAttached(draftKey, attached), [draftKey, attached]);
  // What Send sends: his words, then each file he added by its path, and each
  // long paste by its line (pastedTextLine).
  const withAttached = (words: string) => [words.trim(), ...attached].filter(Boolean).join("\n");
  const outgoing = withAttached(draft);
  // A message that starts with ! is shell mode (#2051): the box wears the
  // danger edge while it does, and Send hands it to the board, which runs the
  // rest in Windows PowerShell 5.1 through the harness's own !.
  const isShell = draft.trimStart().startsWith("!");
  const [isSending, setSending] = useState(false);
  const [isReplacing, setReplacing] = useState(false);
  const composerSection = useRef<HTMLElement>(null);
  // Why the last Send did not go, until the draft changes. It is work of
  // the box's own while it stands, since his words wait in the box to be
  // sent again.
  const [unsent, setUnsentText] = useState("");
  // What the banner over the box says, and whose it is: a refusal of the
  // box's own, which goes once the draft changes, a refusal of a press on one
  // of its queued messages, or one of its notes, which goes when that note
  // ends. The latest shows, and each is counted, so the same words show again
  // for a second press.
  const [notice, setNotice] = useState<{ text: string; from: "box" | "queued" | NoteSource; count: number; isUnseen?: boolean }>({ text: "", from: "box", count: 0 });
  const setUnsent = (text: string) => {
    setUnsentText(text);
    setNotice((prior) => text ? { text, from: "box", count: prior.count + 1 } : prior.from === "box" && prior.text ? { ...prior, text: "" } : prior);
  };
  // refuse says over the box why it could not do what was no Send: a key, a
  // pick, a file or a take-back. Nothing waits in the box for it, so, like
  // what a press on a queued message could not do, it never keeps the box.
  // Counted as a failed Send it kept an empty box under Classic's terminal
  // long after its banner had faded (#2327).
  const refuse = (text: string) => setNotice((prior) => ({ text, from: "box", count: prior.count + 1 }));
  const [isRecentOpen, setRecentOpen] = useState(false);
  // A touch screen's + opens a menu of its two ways to add a picture.
  const [isAddOpen, setAddOpen] = useState(false);
  // Which of the board's own setting panes is open over the row, if one is.
  const [pane, setPane] = useState<EngineSetting | null>(null);
  const [isConnectorsOpen, setConnectorsOpen] = useState(false);
  // What he last picked in a pane, kept on its control until the session's
  // record says something other than what it said when he picked (over).
  const [chosenEngine, setChosenEngine] = useState<{ model?: { value: string; over: string }; effort?: { value: string; over: string } }>({});
  // Whether the box is answering Codex's own /model picker, which takes no
  // value (codex-picker.ts), and what stops that; the harness's list is not
  // drawn meanwhile.
  const [isDriving, setDriving] = useState(false);
  const stopDriving = useRef<(() => void) | null>(null);
  useEffect(() => () => stopDriving.current?.(), []);
  // Which of his earlier messages Up has brought back into the box, if any.
  const [recalled, setRecalled] = useState<number | null>(null);
  // The session's slash commands, read from its harness, the files its @
  // names, and the option the open list has picked while he types its word,
  // with the draft he moved that pick on with the arrows, if he did.
  // Escape closes the list until the draft changes. A box that is not on
  // screen reads nothing: its own commands are read when he can see and use
  // it, so a hidden box never reports a refusal.
  const sessionQuery = new URLSearchParams(task ? { task: task.id, generation: task.generation } : { ceo: snapshot.ceo_terminal || "1", since: snapshot.ceo_terminal_since || "" });
  sessionQuery.set("token", snapshot.instance);
  const commands = useResource(isShown ? "/api/commands?" + sessionQuery.toString() : null, parseCommands);
  const [pick, setPick] = useState(0);
  const [pickMovedOn, setPickMovedOn] = useState<string | null>(null);
  const [isListClosed, setListClosed] = useState(false);
  const [caret, setCaret] = useState(0);
  const [found, setFound] = useState<{ start: number | null; query: string; files: string[] }>({ start: null, query: "", files: [] });
  const [adding, setAdding] = useState(0);
  const [, setEngine] = useState(0);
  // The kept message whose delete is on its way.
  const [deleting, setDeleting] = useState("");
  // One ID for what he is about to send to a goblin with no live terminal,
  // so a send retried after its answer was lost is the same message.
  const sendID = useRef("");
  const field = useRef<HTMLTextAreaElement>(null);
  // A press outside a pane closes it and leaves the keyboard where he pressed;
  // Escape and a pick hand it back to the box.
  const closePane = useCallback(() => setPane(null), []);
  const modelControl = useRef<HTMLButtonElement>(null);
  const closeConnectors = useCallback(() => setConnectorsOpen(false), []);
  const connectorsControl = useRef<HTMLButtonElement>(null);
  const speechHistory = useRef<HTMLButtonElement>(null);
  const composerBox = useRef<HTMLDivElement>(null);
  const files = useRef<HTMLInputElement>(null);
  const addControl = useRef<HTMLButtonElement>(null);
  const addPopover = useRef<HTMLDivElement>(null);
  const closeRecent = () => { setRecentOpen(false); speechHistory.current?.focus(); };
  // The box is one mounted composer moved to the surface on screen, so a
  // switch asks for its keyboard a frame or two before the move lands and the
  // browser cannot focus a node that is not in the page yet. Ask again, a few
  // frames at most, until it is.
  useEffect(() => {
    if (!focus) return;
    let frames = 0, next = 0;
    const ask = () => {
      const box = field.current;
      if (box?.isConnected && box.getClientRects().length) { box.focus(); if (box.matches(":focus")) return; }
      if (frames++ < 8) next = requestAnimationFrame(ask);
    };
    ask();
    return () => cancelAnimationFrame(next);
  }, [focus]);
  // While he writes at the end of a draft taller than the box's cap, the
  // box keeps its last lines and the caret in view, as a paste lands there
  // too. Dictated words land at the end whether or not the box has the
  // keyboard, as on a phone whose keyboard is down while he speaks, so each
  // dictation, the second and every later one included, keeps the newest
  // passage and the caret after it in view (the Overlord's mobile
  // corrections, 2026-11-04).
  const isDictated = useRef(false);
  useLayoutEffect(() => {
    const box = field.current;
    if (box && (isDictated.current || document.activeElement === box && box.selectionEnd === box.value.length)) box.scrollTop = box.scrollHeight;
    isDictated.current = false;
  }, [draft]);
  const write = (next: (prior: string) => string) => {
    setDraft(next);
    setRecalled(null);
    setUnsent("");
    setListClosed(false);
    setPick(0);
    setPickMovedOn(null);
    sendID.current = "";
  };
  const attach = (next: (prior: string[]) => string[]) => {
    setAttached(next);
    setUnsent("");
    sendID.current = "";
  };
  const dictation = useDictation((text) => { isDictated.current = !!text.trim(); write((prior) => appendDictation(prior, text)); }, snapshot.instance);
  const clear = () => {
    setReplacing(true);
    dictation.discard();
    write(() => "");
    storeDraft(draftKey, "");
    setCaret(0);
    field.current?.focus();
  };
  // A press outside the add menu and its control closes it with nothing
  // added, as a press outside the box's panes closes them (the Overlord,
  // 2026-11-04: every Cancel of a Modern chat popover closes it).
  useEffect(() => {
    if (!isAddOpen) return;
    const away = (event: Event) => { if (event.target instanceof Node && !addPopover.current?.contains(event.target) && !addControl.current?.contains(event.target)) setAddOpen(false); };
    document.addEventListener("pointerdown", away, true);
    return () => document.removeEventListener("pointerdown", away, true);
  }, [isAddOpen]);
  useEffect(() => {
    if (!isReplacing) return;
    const leave = (event: Event) => { if (event.target instanceof Node && !composerSection.current?.contains(event.target)) setReplacing(false); };
    document.addEventListener("pointerdown", leave, true);
    document.addEventListener("focusin", leave, true);
    return () => {
      document.removeEventListener("pointerdown", leave, true);
      document.removeEventListener("focusin", leave, true);
    };
  }, [isReplacing]);
  // A box a hold kept under the terminal stays while it holds the words he
  // wrote there, so a hold that lets go while he writes takes neither his
  // draft nor his keyboard away (#3202). A box its own work kept still goes
  // once that work ends, draft or not (#2327).
  const [wasDraftedUnderHold, setDraftedUnderHold] = useState(false);
  const isDraftedUnderHold = isShown && isTerminalShown && !!draft.trim() && (!!live?.held || wasDraftedUnderHold);
  if (isDraftedUnderHold !== wasDraftedUnderHold) setDraftedUnderHold(isDraftedUnderHold);
  const isActive = !!(adding || isSending || unsent || dictation.listening || isReplacing || isDraftedUnderHold);
  useEffect(() => {
    onActive?.(terminal, isActive);
    return () => onActive?.(terminal, false);
  }, [terminal, isActive, onActive]);
  const post = (body: object) => request("/api/actions", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance }, body: JSON.stringify(body) });
  const isHeld = !!live?.held;
  // What a key the terminal could not take says over the box while a hold is
  // on: what holds it, never a bare Typing is paused (#3202).
  const heldKeysWhy = live?.held && live.phase === "live" && !live.isReconnecting ? "Not sent. " + keysHeldReason(live.held) : "";
  // Under Classic's terminal a review gate's hold keeps the box open, with one
  // line over it naming the gate and saying his words wait for it, as the
  // Overlord ruled on 24 Oct that a gate hold delays delivery only (#3202).
  // Modern Chat says nothing of it, since a held message is assumed there.
  const isGateHeldUnderTerminal = isTerminalShown && !!live?.held && GATE_CUSTODY.test(live.held);
  // A hold that starts while the terminal over this box has the keyboard
  // hands it to the box, which queues his words: the terminal takes no keys
  // until the hold lets go (#3202).
  useEffect(() => {
    if (isTerminalShown && isHeld && document.activeElement?.closest(".terminal-view")) field.current?.focus();
  }, [isTerminalShown, isHeld, terminal]);
  // A question with choices or an explicit Enter hint is drawn and answered
  // here, and takes what he writes as its answer. A dialog whose footer
  // offers only to close it, as Claude Code answers /cost and /status with,
  // is his command's result: it is drawn and takes the terminal's keys, but
  // asks nothing, so his messages wait for it to close (#2759). Any other
  // screen, words with nothing to choose, such as the prompt line with his
  // message on it, an error or the harness's words for a usage limit, or one
  // the relay could not read, is never mirrored above the box, whether a turn
  // finished, failed or the view reconnected (the Overlord, 2026-10-28: "the
  // terminal window that appears above chat input on mobile randomly I
  // thought we got rid of that"); his messages wait for it, and the panel's
  // Terminal style and Open in Windows Terminal show it.
  const isScreenOpen = !!live?.screen?.isOpen;
  const screenPanel = isScreenOpen ? live?.screen?.panel ?? null : null;
  // A menu of the harness's own is drawn and answered here only while the
  // screen is still bound to input he submitted: the terminal's host clears
  // that binding the moment any other writer, a watcher's wake line or a
  // board delivery, types into it, so a picker those drew is never shown as
  // his own menu and never takes his keys (cg-human-triggered-menus).
  const isHumanMenu = !!live?.screen?.submission;
  // A list under the prompt line while it still shows the words of a message
  // he sent as keys, as Claude Code suggests the skills or files the /word or
  // @file it ends in names, asks nothing: the relay presses the message's
  // Enter over it (#2848). So it is never drawn as his menu, and his messages
  // wait for it, as for that line. The message holds the prompt line until,
  // once its Enter is answered, the terminal shows that line without words
  // (clearTyped in terminal-link.ts): a screen's binding to the message cannot
  // tell, since the host keeps it through his own input after the message and
  // binds a view a reconnect opens to his input (#2848's review).
  const isTypedList = !!live && !!typedMessage && typedMessage.state !== "untyped" && !!live.screen?.hasDraft;
  const asksEnter = !!screenPanel?.hints.some((hint) => /\benter\b/i.test(hint));
  const isResult = !!screenPanel && !screenPanel.choices.length && !asksEnter && screenPanel.hints.some((hint) => /\bto close\b/i.test(hint));
  const panel = screenPanel && isHumanMenu && !isTypedList && (screenPanel.choices.length > 0 || asksEnter || isResult) ? screenPanel : null;
  const isAsking = !!panel && !isResult;
  // The permission mode the session's terminal shows, which Shift+Tab cycles,
  // as the board names it, while the terminal names one (#3180).
  const mode = MODES.find((each) => each.mode === live?.screen?.mode);
  const isUnread = !!live?.isUnread;
  const harness = task?.harness || snapshot.ceo_harness;
  // How many servers the session has on, which the plug shows once the
  // board has read which servers it loaded (#3200).
  const serversOn = task ? task.servers_on : snapshot.ceo_servers_on;
  const isEngineSupported = ["claude", "codex", "pi"].includes(harness);
  // The harnesses' catalog is read as a box with a model button shows, so
  // its pane opens at once.
  useEngineCatalog(isShown && isEngineSupported);
  // While a message typed as keys waits for its Enter (#2848), the terminal
  // takes no other input, so the controls wait with it.
  const canChangeEngine = isEngineSupported && !queues && link?.phase === "live" && !link.isReconnecting && !!link.screen && !link.screen.isOpen && !link.isUnread && !link.held && typedMessage?.state !== "waiting";
  const unsentWhy = live?.phase === "closed" ? "Not sent. The terminal is closed." : live?.phase === "live" || live?.isReconnecting ? "Not sent. The terminal is reconnecting." : "Not sent. The terminal is connecting.";
  const recordedModel = model || task?.model || "";
  const recordedEffort = effort || task?.effort || "";
  // A pick shows until the session's record says something new, and is then
  // dropped, so a record that later returns to what it said before never
  // brings the old pick back.
  if (chosenEngine.model && chosenEngine.model.over !== recordedModel || chosenEngine.effort && chosenEngine.effort.over !== recordedEffort) {
    setChosenEngine((prior) => ({ model: prior.model?.over === recordedModel ? prior.model : undefined, effort: prior.effort?.over === recordedEffort ? prior.effort : undefined }));
  }
  const shownModel = chosenEngine.model && chosenEngine.model.over === recordedModel ? chosenEngine.model.value : recordedModel;
  const shownEffort = chosenEngine.effort && chosenEngine.effort.over === recordedEffort ? chosenEngine.effort.value : recordedEffort;
  // The model by its short, proper name (model-name.ts), never its raw id (the
  // Overlord, 2026-10-28: "claude-opus-5-5 is not proper case").
  const modelName = shortModel(shownModel);
  // applyEngine sets the session's model, its effort or both in its harness,
  // as Classic would through the harness's own menu (the Overlord,
  // 2026-10-27: "they should control the same interfaces. Same session"): a
  // line each for Claude Code and pi, the effort's once the harness has taken
  // the model's, and Codex's own picker, answered here, for Codex. A pick
  // from the pane, which lists only what the harness offers, shows on its
  // control at once (shouldShow); a value typed after the command shows once
  // the session's record says it runs it.
  const applyEngine = (picked: { model?: string; effort?: string }, shouldShow: boolean, chosen?: EngineModel) => {
    setPane(null);
    if (!canChangeEngine || !picked.model && !picked.effort) return;
    // A Claude Code or pi model picked by itself goes in at its own default
    // effort, Opus 5.5 at xhigh (the Overlord, 2026-10-28: "defautl for opus 5
    // should be xhigh 5.5"); Codex's picker keeps the running effort where the
    // model offers it.
    const target = picked.model && !picked.effort && harness !== "codex" && chosen?.default_effort ? { ...picked, effort: chosen.default_effort } : picked;
    const show = (isPicked: boolean) => setChosenEngine((prior) => ({
      model: target.model ? isPicked ? { value: target.model, over: recordedModel } : undefined : prior.model,
      effort: target.effort ? isPicked ? { value: target.effort, over: recordedEffort } : undefined : prior.effort,
    }));
    const modelCommand = target.model ? engineCommand(harness, "model", target.model) : "";
    const effortCommand = target.effort ? engineCommand(harness, "effort", target.effort) : "";
    const sent = modelCommand === null || effortCommand === null ? link.send("/model") : link.send(modelCommand || effortCommand);
    if (!sent) { refuse(unsentWhy); return; }
    if (shouldShow) show(true);
    const drive = (stop: () => void) => {
      stopDriving.current?.();
      setDriving(true);
      stopDriving.current = stop;
    };
    const finish = (failed: string) => {
      stopDriving.current = null;
      setDriving(false);
      if (!failed) return;
      refuse(failed);
      if (shouldShow) show(false);
    };
    if (modelCommand === null || effortCommand === null) {
      const effortAfter = target.effort ?? (chosen?.efforts.includes(shownEffort) ? shownEffort : chosen?.default_effort ?? "");
      drive(driveCodexPicker(terminal, { model: target.model ?? shownModel, name: target.model ? chosen?.name ?? "" : "", effort: effortAfter }, CODEX_PICKER_WAIT_MS,
        (failed) => finish(failed === CODEX_NOT_SENT ? unsentWhy : failed)));
    } else if (modelCommand && effortCommand) {
      const timer = setTimeout(() => { stop(); finish("The session did not take the model in time, so its effort was not set."); }, CODEX_PICKER_WAIT_MS);
      const stopWatching = watchLink(terminal, (next) => {
        if (next?.screen?.submission !== sent || next.screen.isOpen) return;
        stop();
        finish(next.send(effortCommand) ? "" : unsentWhy);
      });
      const stop = () => { clearTimeout(timer); stopWatching(); };
      drive(stop);
    }
    requestAnimationFrame(() => field.current?.focus());
  };
  // stepMode presses Shift+Tab in the session's terminal, which steps it to
  // its next permission mode, or says why the terminal did not take it.
  const stepMode = () => { if (!live?.control("\x1b[Z")) refuse(heldKeysWhy || unsentWhy); };
  // What this box saves as a board action types nothing into the terminal, so
  // a harness picker or a busy program does not stop it: those guard direct
  // typing, which is the path they were written for.
  const savesThroughBoard = queues || isHeld || isUnread || live?.phase !== "live" || live.isReconnecting;
  // While the harness is in a turn, or a screen of its own is open that
  // is no question to answer, such as its words for a usage limit, Modern
  // Chat's box types nothing into its terminal: the board holds the message
  // as his queued bubble at the bottom of the conversation, where he can
  // edit, send now or cancel it, and hands each over alone, in order, once
  // the harness's input is empty and takes it (the Overlord, 2026-10-27:
  // "queued should exist at the bottom of the conversation until sent").
  // Typed into such a screen it stayed on the prompt line unsent, and the
  // next one joined it there, so his messages reached the harness run
  // together as one (2026-10-28: "it's sending and appending messages
  // together that were sent previously").
  // It holds on what the harness's own screen says, in a turn or showing a
  // screen of its own, not on the task being under way, which a goblin's is
  // while its harness waits at an empty prompt. A prompt line that holds words
  // never sent, typed in the terminal itself or put back when the harness was
  // stopped, holds it too, since typed now it would join them, and so does a
  // message he sent as keys whose Enter still waits (#2848), whose words the
  // screen may not show yet. A box with no conversation, Classic's or the
  // deck's, holds at such a screen or line too, through the board's queue it
  // lists, and in a turn types into the harness's own queue. A compaction its
  // hooks report holds it as a turn does.
  const holdsForTurn = !isAsking && (isScreenOpen || !!live?.screen?.hasDraft || !!live && typedMessage?.state === "waiting" || hasConversation && (isCompacting || !!live?.screen?.isWorking));
  // A message he sent as keys whose Enter the terminal did not press, or
  // could not deliver, says so over the box, the one drawn when the relay
  // answered or, where he had left for another goblin, the one drawn once he
  // is back. Its words stay out of the box where the relay typed them: they
  // wait on the terminal's prompt line, and put back they would be typed
  // twice. Words the relay never typed, as when custody's first answer is a
  // hold, which drops what was typed while the relay waited for it and is
  // told only after, go back into the box, as a send the board refused does
  // (#2848's review).
  useEffect(() => tellTyped(terminal, (message) => {
    const text = message.state === "unsent" ? "Not sent. Its words wait unsent on the terminal's prompt line." : "Not sent.";
    if (message.state === "untyped") {
      setDraft((prior) => prior || message.words);
      setUnsentText(text);
    }
    setNotice((prior) => ({ text, from: "box", count: prior.count + 1 }));
  }), [terminal]);
  // A send the board has shown as its own action is no longer drawn from here.
  const sending = usePendingSends();
  const presses = useQueuedPresses();
  useEffect(() => {
    for (const send of sending) if (snapshot.actions.some((action) => action.id === send.id)) removePendingSend(send.id);
  }, [sending, snapshot.actions]);
  useEffect(() => settleQueuedPresses(snapshot.actions), [snapshot.actions]);
  const afterSend = () => {
    setReplacing(false);
    setDraft("");
    setAttached([]);
    setUnsent("");
  };
  // A send through the board disables the box while the board answers, and a
  // disabled box gives up the keyboard. A box that had the keyboard when he
  // sent takes it back in the commit that enables it again, as a take-back
  // does, when the keyboard is still nowhere: left without it, the next key he
  // pressed reached nothing (#2085).
  const [sendsEnded, setSendsEnded] = useState(0);
  useLayoutEffect(() => {
    if (sendsEnded && document.activeElement === document.body) field.current?.focus();
  }, [sendsEnded]);
  // send sends what the box holds, or words in its place: the command he
  // picked from the list with Enter, whole, where the box holds only what he
  // typed of its name.
  const send = async (words = draft) => {
    const text = sendable(harness, withAttached(words));
    if (!text || isSending || adding) return;
    // A setting the box has a control for opens the board's own pane, or is
    // set at once with the value typed after it, never the terminal's menu;
    // while those controls cannot change the session it stays in the box and
    // is never queued. A Codex model typed by its id keeps the effort a pick
    // of it in the pane would, when the harness's catalog lists it.
    // /mcp by itself opens the board's own connectors pane in place of the
    // harness's text menu (#3200), and is never sent.
    if (text.trim() === "/mcp") { setDraft(""); setConnectorsOpen(true); return; }
    const asked = settingCommand(harness, text);
    if (asked && !canChangeEngine) { setUnsent("The model and effort controls need a connected, unheld session."); return; }
    if (asked) {
      setDraft("");
      if (!asked.value) { setPane(asked.setting); return; }
      setReplacing(false);
      const chosen = harness === "codex" && asked.setting === "model" ? await request("/api/engines").then(parseEngineCatalog).then(
        (catalog) => catalog.find((item) => item.id === harness)?.models.find((listed) => listed.id === asked.value),
        (error: unknown) => { reportToCeo("the models of " + name, message(error)); return undefined; }) : undefined;
      applyEngine(asked.setting === "model" ? { model: asked.value } : { effort: asked.value }, false, chosen);
      return;
    }
    if (!savesThroughBoard && !sendID.current && !holdsForTurn && !isShell) {
      // A question of the harness's own takes what he wrote as one paste, on
      // one line and with no Enter, so no key a list binds acts on it before
      // he chose: the list's Enter confirms. It answers that question even
      // while the session works, and is never held as a message.
      if (isAsking) {
        if (live?.paste(text.replace(/\s*\n\s*/g, " "))) afterSend(); else setUnsent(unsentWhy);
        return;
      }
      // A file he added is named by its path, which Claude Code attaches only
      // from a paste, so a message carrying one stays a paste.
      const isTyped = !attached.length && isSentAsKeys(harness, text);
      const submission = live?.send(text, isTyped);
      if (submission) {
        afterSend();
        onSend?.();
      } else setUnsent(unsentWhy);
      return;
    }
    const id = sendID.current ||= crypto.randomUUID();
    // The conversation shows it at once as his queued bubble, and the box
    // empties, before the board has answered; a refusal takes the bubble
    // back and returns his words and pictures to the box as he left them.
    const written = words, kept = attached;
    if (hasConversation) {
      addPendingSend({ id, task: task?.id || "", text });
      setDraft("");
      setAttached([]);
      onSend?.();
    }
    const hadKeyboard = !!composerSection.current?.contains(document.activeElement);
    setSending(true);
    try {
      await post({ id, kind: "message", task_id: task?.id || "", generation: "", text });
      sendID.current = "";
      storeDraft(draftKey, "");
      storeAttached(draftKey, []);
      afterSend();
    } catch (error: unknown) {
      removePendingSend(id);
      setDraft((prior) => prior || written);
      setAttached((prior) => prior.length ? prior : kept);
      setUnsent("Not sent. " + message(error));
      // A Send the supervisor answered is refused for a reason he reads over
      // the box, his words kept there; only one that never had its answer is
      // the board's own failure, which the CEO hears of as a send, never in
      // words that read as his message (#2397).
      if (!(error instanceof Error && error.cause !== undefined)) reportToCeo("sending a message to " + name, message(error));
    } finally {
      setSending(false);
      if (hadKeyboard) setSendsEnded((count) => count + 1);
    }
  };
  // A delete names the message by its goblin and its words, which the
  // supervisor takes out of the resume note.
  // A queued message is withdrawn by its own identity, so two messages with the
  // same words are told apart. A message kept for a resume has no action of its
  // own left, so it is named by its words in the note that carries it.
  const withdraw = async (text: string, key: string, target?: string) => {
    if (!task) return;
    setDeleting(key);
    try {
      await post({ id: crypto.randomUUID(), kind: "message_withdraw", task_id: task.id, generation: "", text, ...(target ? { target } : {}) });
    } catch (error: unknown) {
      reportToCeo("deleting a message to " + name, message(error));
    } finally {
      setDeleting("");
    }
  };
  // add keeps each file he pasted, dropped or added where the session reads
  // it, and shows it in the box. A file the board cannot keep says why in the
  // box rather than disappearing.
  const add = async (chosen: File[]) => {
    if (!chosen.length) return;
    setAdding((count) => count + chosen.length);
    for (const file of chosen) {
      try {
        const path = await keepFile(file, file.name || "pasted.png", snapshot.instance, task?.id);
        attach((prior) => [...prior, path]);
      } catch (error: unknown) {
        refuse("That " + (file.type.startsWith("image/") ? "picture" : "file") + " was not added: " + message(error));
      } finally {
        setAdding((count) => Math.max(0, count - 1));
      }
    }
  };
  // isLongPaste says a paste goes as a text file: it is longer than
  // LONGEST_PASTE, or the message would be longer than LONGEST_MESSAGE with
  // it, where words is the box's text with the paste in it. A paste into a !
  // command stays the command's words, which the shell runs.
  const isLongPaste = (text: string, words: string) => !!text && !words.trimStart().startsWith("!") && (inputBytes(text) > LONGEST_PASTE || inputBytes(withAttached(words)) > LONGEST_MESSAGE);
  // keepPaste keeps a long paste where the session reads it, as a file he
  // added is kept, and shows it in the box as a chip that names its lines.
  // Once kept it takes the place of the words he selected for it, as any
  // paste does, unless he has changed the box meanwhile; a paste the board
  // cannot keep leaves them.
  const keepPaste = async (text: string) => {
    const box = field.current;
    const whole = box?.value ?? draft;
    const start = box?.selectionStart ?? whole.length, end = box?.selectionEnd ?? start;
    const lines = text.replace(/\n$/, "").split("\n").length;
    setAdding((count) => count + 1);
    try {
      const path = await keepFile(new Blob([text], { type: "text/plain" }), "pasted.txt", snapshot.instance, task?.id);
      attach((prior) => [...prior, pastedTextLine(path, lines)]);
      if (start < end && field.current?.value === whole) {
        write(() => whole.slice(0, start) + whole.slice(end));
        requestAnimationFrame(() => field.current?.setSelectionRange(start, start));
      }
    } catch (error: unknown) {
      refuse("That paste was not added: " + message(error));
    } finally {
      setAdding((count) => Math.max(0, count - 1));
    }
  };
  // A picture pasted into the box arrives as a file the session can read, and
  // so does a long paste of text. Other text keeps the browser's own paste,
  // which the textarea takes as it always has. A selection copied with its
  // pictures from a conversation holds them inline in its HTML: each arrives
  // as a pasted picture does, in their order, and its words paste as text, or
  // as a pasted text that comes before them when they are long (#2543).
  const paste = (event: ClipboardEvent<HTMLTextAreaElement>) => {
    const { pictures, shouldKeepWords } = pastedPictures(event.clipboardData);
    if (pictures.length && !shouldKeepWords) {
      event.preventDefault();
      void add(pictures);
      return;
    }
    const text = boxText(event.clipboardData.getData("text/plain"));
    const box = event.currentTarget;
    if (!isLongPaste(text, box.value.slice(0, box.selectionStart) + text + box.value.slice(box.selectionEnd))) {
      void add(pictures);
      return;
    }
    event.preventDefault();
    void keepPaste(text).then(() => add(pictures));
  };
  // A file dragged onto the box is added as one chosen with Add files.
  const dragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
  };
  const drop = (event: DragEvent<HTMLDivElement>) => {
    const dropped = filesOf(event.dataTransfer);
    if (!dropped.length) return;
    event.preventDefault();
    void add(dropped);
  };
  // inserted is the draft with words put where the caret or the selection is,
  // keeping the rest of it, and separated from a word they would otherwise run
  // into, and where the caret lands after them.
  const inserted = (text: string) => {
    const box = field.current;
    const prior = box?.value ?? draft;
    const heard = text.trim();
    const start = box?.selectionStart ?? prior.length, end = box?.selectionEnd ?? start;
    const before = prior.slice(0, start), after = prior.slice(end);
    const lead = heard && before && !/\s$/.test(before) ? " " : "";
    const tail = heard && after && !/^\s/.test(after) ? " " : "";
    return { words: before + lead + heard + tail + after, at: start + lead.length + heard.length };
  };
  // insert puts words in the draft where inserted places them.
  const insert = (text: string) => {
    const box = field.current;
    const { words, at } = inserted(text);
    write(() => words);
    requestAnimationFrame(() => { box?.setSelectionRange(at, at); box?.focus(); });
  };
  const pasteKey = async () => {
    const input = await readClipboard();
    if ("error" in input) {
      refuse(input.error);
      return;
    }
    const inline = inlinePictures(input.html);
    const text = "text" in input ? boxText(input.text) : "";
    if (isLongPaste(text, inserted(text).words)) await keepPaste(text);
    else if ("text" in input) insert(text);
    if (inline.length) await add(inline);
    else if ("image" in input) await add([input.image]);
  };
  const pastePicture = async () => {
    const read = await clipboardPicture();
    if ("picture" in read) await add([read.picture]);
    else refuse(read.error);
  };
  const added = (event: ChangeEvent<HTMLInputElement>) => {
    const chosen = Array.from(event.target.files ?? []);
    event.target.value = "";
    void add(chosen);
  };
  // The open list: the slash commands while he types the command word, or
  // the session's files while the caret stands in an @, read a moment after
  // he stops typing, the last list for that same @ kept on screen meanwhile.
  const commandOptions = isListClosed ? [] : slashOptions(commands.data ?? [], draft);
  const mention = isListClosed || commandOptions.length ? null : mentionAt(draft, caret);
  const mentionStart = mention?.start ?? null;
  const mentionQuery = mention?.query ?? null;
  if (found.start !== mentionStart) setFound({ start: mentionStart, query: "", files: [] });
  const filesAddress = "/api/files?" + sessionQuery.toString();
  useEffect(() => {
    if (mentionStart === null || mentionQuery === null) return;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      request(filesAddress + "&q=" + encodeURIComponent(mentionQuery), controller.signal).then(parseFiles)
        .then((files) => setFound({ start: mentionStart, query: mentionQuery, files }), (error: unknown) => {
          if (controller.signal.aborted) return;
          setFound({ start: mentionStart, query: mentionQuery, files: [] });
          reportToCeo("the files of " + name, message(error));
        });
    }, MENTION_WAIT_MS);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [mentionStart, mentionQuery, filesAddress, name]);
  const mentionFiles = mention ? mentionedFiles(found.files, found.query, mention.query) : [];
  const listOptions = commandOptions.length
    ? commandOptions.map((command) => ({ key: command.sigil + command.name, label: command.sigil + command.name, detail: command.description }))
    : mentionFiles.map((file) => ({ key: file, label: file.slice(file.lastIndexOf("/") + 1), detail: file }));
  const picked = Math.min(pick, listOptions.length - 1);
  const choose = (at: number) => {
    const box = field.current;
    if (commandOptions.length) {
      const gap = draft.search(/\s/);
      const args = gap >= 0 ? draft.slice(gap).replace(/\s+$/, "") : "";
      write(() => commandOptions[at].sigil + commandOptions[at].name + (args || " "));
      requestAnimationFrame(() => box?.focus());
      return;
    }
    if (!mention) return;
    const chosen = mentionFile(draft, mention, caret, mentionFiles[at]);
    write(() => chosen.text);
    setCaret(chosen.caret);
    requestAnimationFrame(() => { box?.focus(); box?.setSelectionRange(chosen.caret, chosen.caret); });
  };
  // What the board has kept for this goblin is what the board's own record of
  // it says, so it survives a reload and a remount, and it stays on screen
  // after a gate lets go so the action can be read and withdrawn.
  const sent = messagesTo(snapshot, task?.id || "");
  // A message that still waits is at the conversation's end as its own
  // entry, and the box keeps no second copy of its words.
  const queued = sent.filter((action) => isPendingMessage(action) && presses.get(action.id)?.kind !== "withdraw");
  // Up in an empty box while the board holds a message of his to this session
  // takes the newest back off the queue and into the box, his words and the
  // files it named, to edit and send again; taken back, it never reaches the
  // harness from the queue (the Overlord, 2026-10-28: "if I hit the up arrow
  // when there's a queued message, it'll pull that queued message back into
  // my chat composer automatically to then edit and resend it, taking it off
  // the queue"). Up takes back the same way one typed into a turn under way
  // that its harness still holds in its own queue, as the terminal's own Up
  // takes that queue back (the Overlord, 2026-11-17: "If I up arrow, it
  // actually pulls the message back into my input and unqueues it", #2622),
  // but only from a harness that gives its queue back to a key, as Claude
  // Code and pi do (Screens.EditQueue, #2340), and only in a terminal, since on
  // stream-json pipes it gives its queue back to nothing; and never one out
  // of his hands, which has no Edit. Past those Up brings back what he sent
  // before, so he never meets the same refusal on every Up (the CEO,
  // 2026-11-18: "Up at an empty box brings back what he sent before, past a
  // message a Codex or pi harness holds that no key can take back"). So it
  // passes a queue the board refused to take back for as long as it stays as
  // it is, as one taller than pi's editor, until that queue changes, and asks
  // again after a refusal that passes, as of a prompt line that holds his
  // draft (#2340).
  // Edit on a queued message takes it back the same way, before any words he
  // has in the box since, and a message is taken back once however often he
  // presses (the Overlord, 2026-10-28: "lack of indmepotent click on teh
  // queue"), under the request ID a Cancel of it would use.
  const takenBack = useRef(new Set<string>());
  const heldQueue = queued.filter(isHarnessHeld).map((action) => action.id).join(" ");
  const refusedQueue = useRef("");
  // A take-back disables the box while the board answers, and a disabled box
  // gives up the keyboard. It takes the keyboard back in the commit that
  // enables it again: asked for a frame later, a key he pressed at once
  // reached nothing, and asked for in a frame drawn before that commit, while
  // the box was still disabled, it never came back.
  const [takeBacksEnded, setTakeBacksEnded] = useState(0);
  useLayoutEffect(() => {
    if (takeBacksEnded) field.current?.focus();
  }, [takeBacksEnded]);
  const unqueue = async (action: Action) => {
    if (takenBack.current.has(action.id)) return;
    takenBack.current.add(action.id);
    setSending(true);
    try {
      await post({ id: "withdraw-" + action.id, kind: "message_withdraw", task_id: action.task_id, generation: "", target: action.id, text: action.text });
      const taken = keptFiles(action.text);
      setDraft((prior) => prior ? taken.text + "\n" + prior : taken.text);
      setAttached((prior) => [...taken.paths, ...prior.filter((path) => !taken.paths.includes(path))]);
      setUnsent("");
    } catch (error: unknown) {
      takenBack.current.delete(action.id);
      const cause = error instanceof Error && typeof error.cause === "object" && error.cause !== null ? object(error.cause) : {};
      if (cause.is_lasting === true) refusedQueue.current = heldQueue;
      refuse("Not taken back. " + message(error));
      if (!(error instanceof Error && error.cause !== undefined)) reportToCeo("taking back a message to " + name, message(error));
    } finally {
      setSending(false);
      setTakeBacksEnded((count) => count + 1);
    }
  };
  useEffect(() => {
    const takeBack = (event: Event) => {
      const action = event instanceof CustomEvent && queued.find((each) => each.id === event.detail && (!each.awaiting || isHarnessHeld(each)));
      if (action) void unqueue(action);
    };
    window.addEventListener(TAKE_BACK_MESSAGE, takeBack);
    return () => window.removeEventListener(TAKE_BACK_MESSAGE, takeBack);
  });
  // A quick start on an empty Home chat puts its words in the CEO's empty box,
  // with the caret after them, for him to finish or send (home-starts.tsx).
  useEffect(() => {
    const start = (event: Event) => {
      const text: unknown = event instanceof CustomEvent ? event.detail : undefined;
      if (typeof text !== "string" || task || draft || isSending) return;
      write(() => text);
      setCaret(text.length);
      requestAnimationFrame(() => { field.current?.setSelectionRange(text.length, text.length); field.current?.focus(); });
    };
    window.addEventListener(START_MESSAGE, start);
    return () => window.removeEventListener(START_MESSAGE, start);
  });
  // What a press on one of this session's queued messages could not do says
  // so over the box, as the box's own refusals do, but only there: it is no
  // refusal of the draft, so it never keeps the box.
  useEffect(() => {
    const refused = (event: Event) => {
      if (event instanceof CustomEvent && event.detail.task === (task?.id ?? "")) setNotice((prior) => ({ text: event.detail.text, from: "queued", count: prior.count + 1 }));
    };
    window.addEventListener(QUEUED_NOTICE, refused);
    return () => window.removeEventListener(QUEUED_NOTICE, refused);
  }, [task?.id]);
  // Up in an empty box, or on the first line of a message it recalled,
  // brings back what he sent before, newest first, as the terminal does, and
  // Down walks forward again to the empty box; any edit ends the recall.
  const recall = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    const box = event.currentTarget;
    const hasQueueKey = (harness === "claude" || harness === "pi") && !live?.isStream;
    const newest = queued.filter((action) => !action.awaiting || hasQueueKey && refusedQueue.current !== heldQueue && isHarnessHeld(action) && !handedOver.includes(action.id)).at(-1);
    if (event.key === "ArrowUp" && hasConversation && !draft && !attached.length && newest) {
      if (!isSending) void unqueue(newest);
      return true;
    }
    const shown = recalled !== null && draft === history[recalled] ? recalled : null;
    if (event.key === "ArrowUp" && (!draft || shown !== null && !box.value.slice(0, box.selectionStart).includes("\n")) && history.length) {
      const at = Math.max(0, (shown ?? history.length) - 1);
      write(() => history[at]);
      setRecalled(at);
      setListClosed(true);
      return true;
    }
    if (event.key === "ArrowDown" && shown !== null && !box.value.slice(box.selectionEnd).includes("\n")) {
      const at = shown + 1;
      write(() => at < history.length ? history[at] : "");
      setRecalled(at < history.length ? at : null);
      setListClosed(true);
      return true;
    }
    return false;
  };
  const keys = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (dictation.key(event.nativeEvent) !== null) return;
    if (event.altKey && !event.ctrlKey && !event.metaKey && event.key.toLowerCase() === "v") {
      event.preventDefault();
      void pasteKey();
      return;
    }
    if (listOptions.length) {
      if (event.key === "ArrowDown") { event.preventDefault(); setPick((prior) => (Math.min(prior, listOptions.length - 1) + 1) % listOptions.length); setPickMovedOn(draft); return; }
      if (event.key === "ArrowUp") { event.preventDefault(); setPick((prior) => (Math.min(prior, listOptions.length - 1) - 1 + listOptions.length) % listOptions.length); setPickMovedOn(draft); return; }
      if (event.key === "Escape") { event.preventDefault(); setListClosed(true); return; }
      if ((event.key === "Enter" || event.key === "Tab") && !event.shiftKey && !event.nativeEvent.isComposing) {
        event.preventDefault();
        // Enter runs the command he picked, as a harness's own list does in
        // its terminal, where the box only wrote its name and a second Enter
        // sent it (the Overlord, 2026-11-11: "cant type / commands into
        // modern chat like terminal", #2372). The pick is his when its name
        // starts with what he typed or he moved to it with the arrows; one
        // the list found only by a word it holds is not, and Enter then sends
        // the box as he typed it. Tab writes the pick into the box for its
        // arguments, and Enter on a Codex skill or a file completes the
        // mention, as Codex's own list does.
        const command = commandOptions[picked];
        if (event.key === "Enter" && command?.sigil === "/") {
          const isHis = pickMovedOn === draft || command.name.toLowerCase().startsWith(draft.slice(1).toLowerCase());
          void send(isHis ? command.sigil + command.name : draft);
        } else choose(picked);
        return;
      }
    }
    // Escape with the box's own pane, speech history or add menu open closes
    // it (the box's handler below), and reaches neither the harness nor its
    // screen.
    if (event.key === "Escape" && (pane || isConnectorsOpen || isRecentOpen || isAddOpen)) return;
    // An open screen of the harness's own takes the terminal's keys from an
    // empty box, so it is answered here as in the terminal.
    const keysForPanel = panel && !isHeld && !draft ? panelKey(event, panel) : null;
    if (keysForPanel !== null) {
      event.preventDefault();
      if (!live?.control(keysForPanel)) refuse(unsentWhy);
      return;
    }
    if (!event.shiftKey && !event.ctrlKey && !event.altKey && !event.metaKey && recall(event)) { event.preventDefault(); return; }
    if (event.key === "Escape" && canStop && !event.shiftKey) { event.preventDefault(); stopTurn(terminal, () => !!live?.escape()); return; }
    if (event.key === "Tab" && event.shiftKey && !event.ctrlKey && !event.altKey && !event.metaKey) {
      event.preventDefault();
      stepMode();
      return;
    }
    if (event.key.toLowerCase() === "c" && event.ctrlKey && !event.shiftKey && !event.altKey && !event.metaKey && event.currentTarget.selectionStart === event.currentTarget.selectionEnd) {
      event.preventDefault();
      if (!live?.control("\x03")) refuse(heldKeysWhy || unsentWhy);
      return;
    }
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) { event.preventDefault(); void send(); }
  };
  // A message sent while the session works, or while a review holds it, is
  // queued, and he assumes it, so no note says so (the Overlord, 2026-10-28:
  // "this text not needed on working goblins resumes are assumed"), apart
  // from the gate's line under Classic's terminal (isGateHeldUnderTerminal);
  // a goblin whose detached worktree holds typing says why its messages wait,
  // in the gate's words.
  const detachedWhy = live?.held ? detachedHoldReason(live.held) : "";
  const queueNote = detachedWhy ? `Working copy on no branch. Send to queue while typing is held: ${detachedWhy}.` : "";
  const notes: Record<NoteSource, string> = { adding: adding ? "Adding " + (adding > 1 ? adding + " files" : "the file") + "…" : "",
    feedback: live?.feedback ?? "", dictation: dictation.note, queue: queueNote };
  const note = NOTE_SOURCES.map((source) => notes[source]).find(Boolean) ?? "";
  // Each note shows over the box as it starts or changes to new words, from
  // its own source, so more files joining those being added are the same
  // note, and dictation, which ends its last hold's note as a hold starts,
  // says each Nothing was heard anew (dictation.ts). A note that ends takes
  // its own banner with it and brings back no other, nor ever ends a
  // refusal's, so a refusal shows for its whole moment, one that came as the
  // note of the files it was added with ended included.
  const [heard, setHeard] = useState(NO_NOTES);
  if (NOTE_SOURCES.some((source) => notes[source] !== heard[source])) {
    setHeard(notes);
    const started = NOTE_SOURCES.find((source) => notes[source] && (source === "adding" ? !heard.adding : notes[source] !== heard[source]));
    if (started) setNotice((prior) => ({ text: notes[started], from: started, count: prior.count + 1, isUnseen: !isShown }));
    else setNotice((prior) => prior.from !== "box" && prior.from !== "queued" && prior.text && !notes[prior.from] ? { ...prior, text: "" } : prior);
  }
  if (isShown && notice.isUnseen) setNotice((prior) => prior.isUnseen ? { ...prior, count: prior.count + 1, isUnseen: false } : prior);
  // Without a conversation, even a Modern panel needs the queue here.
  const queueRows = (!hasConversation ? sent : sent.filter((action) => action.status === "failed")).filter((action) => presses.get(action.id)?.kind !== "withdraw").slice(-SHOWN);
  const kept = task?.lifecycle?.kept_messages ?? [];
  const canSend = !isSending && !adding && !!outgoing;
  // While the harness works and the box is empty, the send button is Stop,
  // which presses Escape in its terminal as the terminal's own Esc does.
  const canStop = isWorking && !outgoing && !isSending && live?.phase === "live" && (!isHeld || live.isStream);
  const isTouch = matchMedia(TOUCH_SCREEN).matches;
  // What the harness's own screen asks, which a box given the conversation's
  // ask slot draws as the conversation's last message (#2223), and any other
  // box above itself.
  const asking = panel && !isHeld && !isTerminalShown && !isDriving ? <HarnessPanel panel={panel} name={name} isInChat={!!askSlot}
    onKeys={(keys) => { if (!live?.control(keys)) refuse(unsentWhy); field.current?.focus(); }} /> : null;
  // data-queues says a Send now goes to the board's queue rather than into the
  // terminal, which no note tells him (queueNote).
  return <section ref={composerSection} className="composer" aria-label={"Messages to " + name} data-queues={savesThroughBoard || holdsForTurn ? "" : undefined} data-mode={hasConversation ? mode?.tone : undefined}>
    {/* A screen reader hears the note from this line, which stays as its
        words change, and a refusal from its banner at once. */}
    <p className="sr-only" role="status">{note}</p>
    <ComposerBanner key={notice.count} text={notice.text} isRefusal={notice.from === "box" || notice.from === "queued"} />
    {asking && askSlot ? createPortal(asking, askSlot) : asking}
    {queueRows.length + kept.length > 0 && <ol className="composer-sent">
      {queueRows.map((action) => <li key={action.id}><QueuedMessage action={action} instance={snapshot.instance} name={name} variant="queue" /></li>)}
      {kept.map((text, index) => {
        const key = index + ":" + text;
        return <li key={key}>
          <span className="composer-sent-text">{linkedText(text)}</span>
          <span className="composer-sent-state">{task?.asked || task?.phase === "resuming" ? "Starting" : "Kept for resume"}</span>
          <button type="button" className="icon-button" aria-label={"Delete: " + text}
            disabled={deleting === key} onClick={() => void withdraw(text, key)}><Icon name="trash" /></button>
        </li>;
      })}
    </ol>}
    {isGateHeldUnderTerminal && <p className="composer-held">The review gate holds this branch, so the terminal takes no keys. What you send waits for it and goes once it lets go.</p>}
    <div ref={composerBox} className="composer-box" onKeyDown={(event) => {
      if (event.key !== "Escape") return;
      if (pane) { event.stopPropagation(); setPane(null); field.current?.focus(); }
      else if (isConnectorsOpen) { event.stopPropagation(); setConnectorsOpen(false); field.current?.focus(); }
      else if (isRecentOpen) { event.stopPropagation(); closeRecent(); }
      else if (isAddOpen) { event.stopPropagation(); setAddOpen(false); }
    }}>
      {listOptions.length > 0 && <PopupList label={commandOptions.length ? "Commands" : "Files"} options={listOptions} pick={picked} onChoose={choose} />}
      {isRecentOpen && <RecentDictations where="the message" anchor={composerBox} model={dictation.model} look="pane" onPaste={(text) => { insert(text); setRecentOpen(false); }}
        onClose={closeRecent} onEngine={() => setEngine((count) => count + 1)} />}
      <div className="composer-input" data-shell={isShell ? "" : undefined} onDragOver={dragOver} onDrop={drop}>
        {attached.length > 0 && <ComposerAttachments paths={attached} instance={snapshot.instance} task={task?.id}
          onRemove={(path) => { attach((prior) => prior.filter((each) => each !== path)); field.current?.focus(); }} />}
        <div className="composer-line">
          <textarea ref={field} aria-label={"Message " + name} placeholder={"Message " + name} rows={1} value={draft} disabled={isSending}
            onChange={(event) => { const value = event.target.value; setCaret(event.target.selectionStart); write(() => value); }} onSelect={(event) => setCaret(event.currentTarget.selectionStart)} onKeyDown={keys} onPaste={paste} onKeyUp={(event) => { dictation.key(event.nativeEvent); }} />
          {canStop ? <button type="button" className="composer-send stop" aria-label={isStopping ? "Stopping" : "Stop"} aria-keyshortcuts="Escape" disabled={isStopping}
            onClick={() => stopTurn(terminal, () => !!live?.escape())}><Icon name="stop-circle" /></button>
            : <button type="button" className="composer-send" aria-label={isSending ? "Sending" : "Send"} aria-keyshortcuts="Enter" data-active={canSend || undefined} disabled={!canSend} onClick={() => void send()}>
              <Icon name={isSending ? "clock" : "send"} />
            </button>}
        </div>
        <input ref={files} className="composer-file-input" type="file" multiple hidden aria-hidden="true" tabIndex={-1} onChange={added} />
        <div className="composer-row">
          <div className="composer-row-start">
            <button ref={addControl} type="button" className="composer-control" aria-label="Add files" aria-haspopup={isTouch ? "true" : undefined} aria-expanded={isTouch ? isAddOpen : undefined} disabled={adding > 0}
              onClick={() => { if (!isTouch) { files.current?.click(); return; } setAddOpen((prior) => !prior); }}><Icon name="plus" /></button>
            {isAddOpen && <div ref={addPopover} className="composer-add-popover">
              <button type="button" onClick={() => { setAddOpen(false); void pastePicture(); }}><Icon name="paste" />Paste a picture</button>
              <button type="button" onClick={() => { setAddOpen(false); files.current?.click(); }}><Icon name="images" />Photos or files</button>
            </div>}
            <button ref={connectorsControl} type="button" className="composer-control" aria-label={serversOn === undefined ? "Connectors" : "Connectors, " + serversOn + " on"} aria-haspopup="dialog" aria-expanded={isConnectorsOpen}
              onClick={() => { setAddOpen(false); setConnectorsOpen((open) => !open); }}><Icon name="plug" />{serversOn !== undefined && <span className="composer-count">{serversOn}</span>}</button>
            {isConnectorsOpen && <ConnectorsPane snapshot={snapshot} task={task} name={name} harness={harness} canType={canChangeEngine} control={connectorsControl}
              onLine={(line) => { const isSent = !!link?.send(line); if (!isSent) refuse(unsentWhy); return isSent; }} onConnectors={onConnectors} onClose={closeConnectors} />}
            {/* The chat style is the panel header's choice (#1987); Speech history
                keeps its place here, and a press while it shows leaves it shown.
                Clear message follows it, on a phone only (composer.css). */}
            <button ref={speechHistory} type="button" className="composer-control" aria-label="Speech history"
              onClick={() => { setAddOpen(false); setRecentOpen(true); }}><Icon name="clock" /></button>
            <button type="button" className="composer-control composer-clear" aria-label="Clear message" aria-description="Clears only this message field" disabled={isSending || !draft && !dictation.hasPending}
              onPointerDown={(event) => event.preventDefault()} onClick={clear}><Icon name="trash" /></button>
          </div>
          <div className="composer-row-end">
            <button ref={modelControl} type="button" className="composer-control engine-control" aria-label="Change model" aria-haspopup="menu" aria-expanded={!!pane} disabled={!canChangeEngine}
              onClick={() => setPane((open) => open ? null : "model")}>{harness && <HarnessMark harness={harness} />}<span className="engine-control-model">{modelName || "Model"}</span>
              {shownEffort && <span className={"effort-level " + effortTone(shownEffort)}>{shownEffort}</span>}</button>
            {pane && <EnginePane setting={pane} harness={harness} model={shownModel} effort={shownEffort} control={modelControl}
              onPick={(pick) => applyEngine({ model: pick.model?.id, effort: pick.effort }, true, pick.model)} onClose={closePane} />}
            {live?.isDictating ? <button type="button" className="voice-bubble recording" aria-label="Stop terminal dictation" onClick={live.stopDictation}><Icon name="mic" /></button> : <DictationButton dictation={dictation} onClick={() => setRecentOpen((prior) => !prior)} />}
            {/* A phone's row gives the usage pies' room to the recording while
                he dictates, and gets them back when he stops (the Overlord's
                mobile corrections, 2026-11-04). */}
            {!(isTouch && (dictation.listening || live?.isDictating)) && usage}
          </div>
        </div>
      </div>
    </div>
    {/* The terminal's gauge and notices go under the box, as the terminal
        draws them under its prompt (#2294), all but a failed update, which
        the panel's header offers as Retry update (#2956), and the session's
        permission mode before them, in its colour, as the terminal's footer
        names it: a press on it steps to the next mode, as Shift+Tab in the
        box does, so a touch screen can step it too, and keeps the keyboard
        where it was (#3180). */}
    {hasConversation && <div className="composer-foot">
      {mode && <button type="button" className="composer-mode" aria-label={"Mode: " + mode.name} aria-description="Steps to the next mode" aria-keyshortcuts="Shift+Tab"
        onPointerDown={(event) => event.preventDefault()} onClick={stepMode}>{mode.name}</button>}
      {live?.screen?.status && <TerminalStatus status={live.screen.status} />}
    </div>}
  </section>;
}
