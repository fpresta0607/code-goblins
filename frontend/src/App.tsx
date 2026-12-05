import { Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { createPortal } from "react-dom";
import { useRuntimeStream } from "./stream";
import { useNow } from "./clock";
import type { Task } from "./types";
import { useItemState } from "./use-item-state";
import { useTaskClicks } from "./use-task-clicks";
import { withClicks } from "./task-clicks";
import { Board, type BoardLayout } from "./Board";
import { CeoMenu } from "./ceo-menu";
import { browserTile, HOME_PANEL_ICONS, HOME_PANELS, HomePanelRow, isHomePanel, machineTile, tileIcon, tileMachine, tileTask, type AddableTile, type HomePanelName, type HomeTile } from "./home-panel-row";
import { HomeMachineTile, parseMachineNames } from "./home-machine-tile";
import { fitBetween, gridMinimum, HomePanels, trackBetween, type HomePanel } from "./home-panels";
import { HomeBrowserTile } from "./home-browser-tile";
import { HAS_SHARE_PICKER, HomeShareTile, useSharedWindows } from "./home-share-tile";
import { TasksPanel } from "./TasksPanel";
import { PanelMore } from "./panel-more";
import { HomeCrew } from "./home-crew";
import { CommandCenterMenu } from "./command-center-menu";
import type { CommandFocus } from "./CommandCenter";
import { ComebackBanner } from "./ComebackBanner";
import { CrossingBanner } from "./crossing-banner";
import { useActivity } from "./useActivity";
import { livePresentations } from "./activity";
import { useReview } from "./review";
import { childSelection, ownsTaskSession, type Selection } from "./lineageTree";
import { Icon } from "./Icon";
import { Notice } from "./notice";
import { Avatar } from "./Avatar";
import { GoblinPanel, type PanelView } from "./GoblinPanel";
import { PaneDivider } from "./PaneDivider";
import { PANEL_IMPORTANCE, PanelRow, type PanelControl } from "./panel-row";
import { CEO_KEY, MAXIMIZED_KEYS, ceoView, firstOpen, maximizedFor, maximizedView, paneTrack, switchOrder } from "./terminalOrder";
import { useSwitchKeys } from "./useSwitchKeys";
import { missingPageAction, unsentComment, updateAction } from "./boardUpdate";
import { boardPage, usePageMissing } from "./board-page";
import type { SettingsTab } from "./settings-panel";
import { HOME, type Place } from "./connector-place";
import { useWindowMove } from "./useWindowMove";
import { useAppBadgeRenewal } from "./use-app-badge-renewal";
import { updateSucceededRecently } from "./update-progress";
import { windowTarget } from "./terminalWindow";
import { message, request, useResource } from "./api";
import { FirstRun } from "./FirstRun";
import { Alerts } from "./Alerts";
import { AfkBoard } from "./afk-board";
import { showsFirstRun, type FirstRunChoice } from "./firstRunStart";
import { panelViews } from "./cards";
import { isTimedPause } from "./task-placement";
import { startOutcome, type AcceptedStart } from "./start";
import { useStart } from "./useStart";
import { watchTips } from "./tips";
import { QuickTourDialog } from "./quick-tour-dialog";
import { releasesDue, releasesShown, versionToRecord, type WhatsNewRelease } from "./whats-new";
import { WhatsNewDialog } from "./whats-new-dialog";
import { RELEASES } from "./whats-new-releases";
import { VOICE_HINT_KEY } from "./voice";
import { ClickFeedback, useClickFeedback } from "./click-feedback";
import { TrainPanel } from "./train-panel";
import { SMALL_SCREEN, TOUCH_SCREEN } from "./small-screen";
import { useVisualViewport } from "./use-visual-viewport";
import { GoblinHighlightsShelf } from "./goblin-highlights-shelf";
import { MessagesView, QUIET_CHAT } from "./messages-view";
import { taskStatus } from "./task-status";
import { Composer } from "./composer";
import { useTerminalLink } from "./terminal-link";
import { ceoEngine, isAtWork, liveCeoSession } from "./workflow";
import { messagesQuery, type MessagePage } from "./session-messages";
import { isPendingMessage, messagesTo, takesMessages } from "./messages";
import { CHAT_STYLE_CHANGED, ceoDoor, useChatStyle, type ChatStyle } from "./chat-style";
import { goblinName } from "./task-words";
import { RowOpener } from "./row-opener";
import { AfkOnDialog } from "./afk-on-dialog";
import { LinkFallback } from "./link-fallback";
import { useAfkToggle } from "./useAfkToggle";
import { useBoardAddress } from "./use-board-address";
import { LoadingLine } from "./loading-line";
import goblinApp from "/assets/goblin-app.png";

// The terminals load xterm, so the deck arrives the first time one is shown.
const TerminalDeck = boardPage(() => import("./TerminalDeck").then((module) => module.TerminalDeck), "terminals");
// Orchestration, and on a small screen the family tree that takes its place,
// arrive the first time it is shown.
const Orchestration = boardPage(() => import("./Orchestration").then((module) => module.Orchestration), "Orchestration");
const Lineage = boardPage(() => import("./Lineage").then((module) => module.Lineage), "Orchestration");
const SettingsPanel = boardPage(() => import("./settings-panel").then((module) => module.SettingsPanel), "Settings");
// Home's Diagnostics panel arrives the first time it opens (#3121).
const DiagnosticsPanel = boardPage(() => import("./diagnostics-panel").then((module) => module.DiagnosticsPanel), "Diagnostics");
// The build this tab last reloaded onto the supervisor's because a page could
// not arrive, kept for the tab's life. A browser that cannot keep it never
// reloads for a missing page, since it could not tell a second reload from
// the first.
const MISSING_PAGE_RELOAD_KEY = "ceo-missing-page-reload";

const PANE_WIDTH_KEY = "ceo-pane-width";
// Home's open panels, in the order they opened, and the width of their grid
// beside the chat, which an edge dragged leaves at least MIN_HOME_CHAT wide
// (#3125).
const HOME_PANELS_KEY = "ceo-home-panels";
const HOME_WIDTH_KEY = "ceo-home-panels-width";
const MIN_HOME_CHAT = 420;
// The most tiles Home's grid holds beside its chat: a fourth opened closes
// the one opened first.
const MAX_HOME_TILES = 3;
// Recorded once this browser has shown the board, so its first open, and
// only that one, arranges the panel for him.
const FIRST_OPEN_KEY = "ceo-first-open";
// "due" from this browser's first open until its quick tour shows, then
// "seen", so the tour shows once whatever becomes of the layout's own record.
const TOUR_KEY = "ceo-tour";
// The last release version the What's New window showed in this browser,
// so it opens once after each update.
const WHATS_NEW_KEY = "ceo-whats-new";

// The board build this page was loaded with, which the supervisor names in
// the page; a tab left open across an install keeps the older one.
const LOADED_BUILD = document.querySelector<HTMLMetaElement>('meta[name="ceo-build"]')?.content || "";
// The Overlord is in the middle of an answer while the Command Center is open,
// any card in it or any comment on a diff keeps an answer not yet sent, a
// terminal is listening to his dictation, or any text field holds text he
// typed.
const answering = (unsent: boolean) => unsent || !!document.querySelector("dialog[open], .terminal-listening")
  || [...document.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("textarea, input:not([type]), input[type=text]")].some((field) => field.value.trim() !== "");

function stored(key: string): string | null {
  try { return localStorage.getItem(key); } catch { return null; }
}
// store says whether this browser kept the value; what it could not keep
// still applies to this view.
function store(key: string, value: string): boolean {
  try { localStorage.setItem(key, value); return true; } catch { return false; }
}
// keepsStorage says whether this browser lets the board keep anything, which
// a browser that blocks storage refuses as soon as it is reached.
function keepsStorage(): boolean {
  try { return !!localStorage; } catch { return false; }
}

// The board's layout, kept in this browser: kanban unless stacked was chosen.
const BOARD_LAYOUT_KEY = "ceo-board-layout";
// The board's area at or under this width is one column whatever the layout:
// the 960 px container rule on .task-board in styles.css, which
// tests/kanban-board.spec.ts holds to this number.
const KANBAN_NEEDS_OVER = 960;
// The views, in the order the top bar's switch and a phone's navigation show
// them, each with its icon in that navigation.
const VIEWS = ["Home", "Board", "Orchestration"] as const;
const VIEW_ICONS = { Home: "home", Board: "kanban", Orchestration: "arrange" } as const;

export function App() {
  const [windowFeedback, showWindowFeedback] = useClickFeedback();
  const { snapshot: received, connection, receivedAt } = useRuntimeStream();
  // What the board draws holds closed every item it knows to be closed, so
  // nothing he acted on waits for the next snapshot to leave, and shows his
  // click on a task, Starting, Pausing, Resuming or Stopping, in the frame he
  // clicks.
  const { snapshot: held, sent } = useItemState(received);
  const clicks = useTaskClicks();
  const snapshot = useMemo(() => held && withClicks(held, clicks), [held, clicks]);
  const afkToggle = useAfkToggle(snapshot?.instance ?? "");
  // Home, his focused chat with the CEO, is the view the board opens on
  // (#3053, the Overlord, 2026-12-01: "Yes, Home opens first").
  const [view, setView] = useState<"Home" | "Board" | "Orchestration">("Home");
  const [boardLayout, setBoardLayout] = useState<BoardLayout>(() => stored(BOARD_LAYOUT_KEY) === "stacked" ? "stacked" : "kanban");
  const nextLayout: BoardLayout = boardLayout === "kanban" ? "stacked" : "kanban";
  const [commandFocus, setCommandFocus] = useState<CommandFocus | null>(null);
  const [selected, setSelected] = useState<Selection | null>(null);
  // The CEO chosen by name, which the Board shows in the panel too.
  const [ceoOpen, setCeoOpen] = useState(false);
  // The view the panel chose: its conversation or its task panel, from the
  // selector at its top, held while he moves between goblins.
  const [panelView, setPanelView] = useState<PanelView>("terminal");
  // The scheduled goblin whose last conversation he opened from its schedule.
  const [chatAsked, setChatAsked] = useState("");
  // The column a maximized panel draws its task list into, beside the stage.
  const [side, setSide] = useState<HTMLElement | null>(null);
  const [selectionEpoch, setSelectionEpoch] = useState(0);
  const [paneOpen, setPaneOpen] = useState(true);
  const [paneSize, setPaneSize] = useState<number | null>(() => Number(stored(PANE_WIDTH_KEY)) || null);
  const [resizing, setResizing] = useState(false);
  const [maximizedChoice, setMaximizedChoice] = useState(() => ({ task: stored(MAXIMIZED_KEYS.task), terminal: stored(MAXIMIZED_KEYS.terminal) }));
  const [terminalOpened, setTerminalOpened] = useState(false);
  const [homePanels, setHomePanels] = useState<HomeTile[]>(() => (stored(HOME_PANELS_KEY) ?? "").split(",").flatMap((word): HomeTile[] => isHomePanel(word) ? [word] : tileTask(word) ? [browserTile(tileTask(word))] : tileMachine(word) ? [machineTile(tileMachine(word))] : []));
  const [homeFull, setHomeFull] = useState("");
  const sharing = useSharedWindows();
  const [homeWidth, setHomeWidth] = useState<number | null>(() => Number(stored(HOME_WIDTH_KEY)) || null);
  const homeGrid = useRef<HTMLElement>(null);
  // The one terminal deck draws into a host that moves between the panel's
  // stage and Home's Terminal panel (#3125), so a move never connects its
  // terminals again.
  const [deckHost] = useState(() => {
    const host = document.createElement("div");
    host.className = "deck-host";
    return host;
  });
  const [stageSlot, setStageSlot] = useState<HTMLDivElement | null>(null);
  const [terminalSlot, setTerminalSlot] = useState<HTMLDivElement | null>(null);
  useLayoutEffect(() => {
    const slot = terminalSlot ?? stageSlot;
    if (slot && deckHost.parentElement !== slot) slot.appendChild(deckHost);
  }, [deckHost, stageSlot, terminalSlot]);
  // The session whose Messages view, or the box it holds, was last shown,
  // which stays mounted. A Classic terminal that shows neither loads none.
  const [messagesOpened, setMessagesOpened] = useState("");
  // What keeps the shown Messages view's conversation from being the
  // session's own now, which the panel's header says (#2438).
  const [chatState, setChatState] = useState(QUIET_CHAT);
  const [messagePages] = useState(() => new Map<string, MessagePage>());
  const [switchFocus, setSwitchFocus] = useState(0);
  // A count each hand of the keyboard to a Messages view's box adds to.
  const [boxFocus, setBoxFocus] = useState(0);
  const [compact, setCompact] = useState(() => matchMedia(SMALL_SCREEN).matches);
  const [firstRunChoice, setFirstRunChoice] = useState<FirstRunChoice>("");
  // startingShown is whether this page already opened the terminal of a CEO
  // that is starting, so closing it is not undone.
  const [startingShown, setStartingShown] = useState(false);
  // opensFirst is whether this is the first time this browser shows the
  // board.
  const [opensFirst, setOpensFirst] = useState(() => firstOpen(stored(FIRST_OPEN_KEY), [stored(PANE_WIDTH_KEY), stored(MAXIMIZED_KEYS.task), stored(MAXIMIZED_KEYS.terminal)]));
  useEffect(() => { if (!opensFirst) store(FIRST_OPEN_KEY, "shown"); }, [opensFirst]);
  // isOpening holds until the board's first snapshot settles where it opens.
  const [isOpening, setIsOpening] = useState(true);
  // tourDue is whether this browser still owes its quick tour: from its
  // first open until the tour starts, through any reload, and never again
  // once it has had one. A browser that keeps nothing, so that every open
  // looks like its first, is owed none, since it could not keep the tour to
  // once. The tour's first step says how to speak to the terminal, so a
  // tour owed spends the terminal's own voice hint.
  const [tourDue, setTourDue] = useState(() => stored(TOUR_KEY) === "due" || stored(TOUR_KEY) === null && opensFirst && store(TOUR_KEY, "due"));
  useEffect(() => {
    store(TOUR_KEY, tourDue ? "due" : "seen");
    if (tourDue) store(VOICE_HINT_KEY, "dismissed");
  }, [tourDue]);
  const [touring, setTouring] = useState(false);
  // The releases the What's New window shows while it is open.
  const [whatsNew, setWhatsNew] = useState<WhatsNewRelease[] | null>(null);
  // The version the What's New window last checked this browser against.
  const [whatsNewChecked, setWhatsNewChecked] = useState<string | null>(null);
  // The Settings tab shown, from the cog or a goblin's Connectors link, while
  // Settings is open.
  const [settingsTab, setSettingsTab] = useState<SettingsTab | null>(null);
  // The place the Connectors tab opens at: Discover from a chat's Add
  // connectors (#3200), its start from anywhere else, so closing Settings
  // puts it back.
  const [connectorsStart, setConnectorsStart] = useState<Place>(HOME);
  const openConnectors = (start: Place = HOME) => { setConnectorsStart(start); setSettingsTab("Connectors"); };
  const closeSettings = () => { setSettingsTab(null); setConnectorsStart(HOME); };
  // awaitingStart is the Start the Overlord made, until its task is up or a
  // snapshot of it shows it failed.
  const [awaitingStart, setAwaitingStart] = useState<AcceptedStart | null>(null);
  const cardStart = useStart(snapshot, setAwaitingStart);
  const returnFocus = useRef<HTMLElement | null>(null);
  const pane = useRef<HTMLElement>(null);
  const workspace = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLElement>(null);
  // Whether the board's area is too narrow for its columns side by side; a
  // board hidden behind a maximized panel has no width to judge.
  const [boardNarrow, setBoardNarrow] = useState(false);
  useEffect(watchTips, []);
  useEffect(() => {
    const query = matchMedia(SMALL_SCREEN);
    const changed = () => setCompact(query.matches);
    query.addEventListener("change", changed);
    return () => query.removeEventListener("change", changed);
  }, []);
  const node = snapshot?.sessions.find((node) => node.id === selected?.session);
  const selectedTaskID = selected?.task || node?.task_id;
  const task = snapshot?.tasks.find((task) => task.id === selectedTaskID)
    || snapshot?.tasks.find((task) => task.id === "finished:" + selectedTaskID);
  const selectedSession = task?.archived && (!node || node.role === "goblin") ? undefined
    : task && (!node || node.role === "goblin") ? snapshot?.sessions.find((session) => ownsTaskSession(session, task)) : node;
  // A baby goblin opened from its goblin's family tree.
  const child = selected?.child ? task?.tree?.children.find((each) => each.id === selected.child) : undefined;
  // A merge train opened from its card.
  const train = selected?.train ? snapshot?.merge_trains?.find((each) => each.id === selected.train) : undefined;
  const reviews = useReview(task, snapshot);
  const now = useNow(60_000);
  const freshNow = Math.max(now, receivedAt);
  const served = snapshot?.build || "";
  const connected = connection === "Live";
  const [hasUnsentAnswers, setHasUnsentAnswers] = useState(false);
  const hasUnsent = hasUnsentAnswers || Object.values(reviews.drafts).some((draft) => unsentComment(draft, reviews.outcome(draft)));
  const isPageMissing = usePageMissing();
  const updated = isPageMissing || updateAction({ loaded: LOADED_BUILD, served, hidden: false, answering: true, connected }) !== "none";
  const hasRecentUpdate = updateSucceededRecently(snapshot, freshNow);
  useEffect(() => {
    const check = () => {
      if (updateAction({ loaded: LOADED_BUILD, served, hidden: document.hidden, answering: answering(hasUnsent), connected, unsent: hasUnsent, updated: hasRecentUpdate }) === "reload") location.reload();
    };
    check();
    document.addEventListener("visibilitychange", check);
    return () => document.removeEventListener("visibilitychange", check);
  }, [served, connected, hasRecentUpdate, hasUnsent]);
  useEffect(() => {
    if (!isPageMissing) return;
    let hasReloaded = true;
    try { hasReloaded = sessionStorage.getItem(MISSING_PAGE_RELOAD_KEY) === LOADED_BUILD; } catch { /* no record, so no reload */ }
    if (missingPageAction({ hasReloaded, answering: answering(hasUnsent), connected }) !== "reload") return;
    try { sessionStorage.setItem(MISSING_PAGE_RELOAD_KEY, LOADED_BUILD); } catch { return; }
    location.reload();
  }, [isPageMissing, connected, hasUnsent]);
  // The desktop window moves onto the program an update installed once
  // this page is idle.
  useWindowMove(snapshot?.instance || "", connected, useCallback(() => answering(hasUnsent), [hasUnsent]));
  useAppBadgeRenewal(snapshot?.instance || "");
  const effects = useActivity(snapshot, connected);
  const presentations=snapshot&&connected?livePresentations(snapshot,freshNow):[];
  // A selection opens its panel, its messages or its terminal beside its task
  // list.
  // A card is drawn again only when what it shows changed, so the handler
  // it is given stays the same between renders and calls the latest select.
  const latestSelect = useRef<(next: Selection, source: HTMLElement, panel?: PanelView) => void>(() => undefined);
  const selectTask = useCallback((task: Task, source: HTMLElement) => latestSelect.current({ task: task.id }, source), []);
  // A card's Browser active shows its goblin's panel on its Screen view, as
  // the panel's switch and a chat's browser row do (#2930).
  const openScreen = useCallback((task: Task, source: HTMLElement) => latestSelect.current({ task: task.id }, source, "screen"), []);
  const openTask = useCallback((next: Task) => latestSelect.current({ task: next.id }, pane.current || document.body), []);
  const select = (next: Selection, source: HTMLElement, panel?: PanelView) => {
    returnFocus.current = source;
    if (panel) setPanelView(panel);
    setChatAsked("");
    // An empty selection is the supervisor root drawn for the CEO.
    const session = snapshot?.sessions.find((session) => session.id === next.session);
    const ceo = !next.session && !next.task && !next.train || session?.role === "ceo";
    if (!ceo && view === "Home") setView("Board");
    setSelected(ceo ? null : { ...next, task: next.task || session?.task_id });
    setCeoOpen(ceo);
    setSelectionEpoch((epoch) => epoch + 1);
    setPaneOpen(true);
    requestAnimationFrame(() => pane.current?.focus({ preventScroll: true }));
  };
  useEffect(() => { latestSelect.current = select; });
  useBoardAddress(snapshot, (id) => latestSelect.current({ task: id }, pane.current || document.body), (key) => setCommandFocus({ key, at: Date.now() }));
  // keyboardTo hands the keyboard to the session of key: the box under its
  // messages, or its terminal, where the board does not read it as messages
  // or its terminal stepped in.
  // A home that already chose its CEO stays on the board while it comes back.
  const firstRun = !!snapshot && showsFirstRun({ ceoRuns: snapshot.ceo_runs, ceoClosed: snapshot.ceo_closed, ceoConfigured: snapshot.ceo_configured, choice: firstRunChoice });
  // Home shows the CEO's conversation alone, in the panel's place, or a
  // goblin's picked in its crew or in Diagnostics (pick): a choice of
  // anything else leaves Home for the Board (select, switchTo), and Home
  // itself is chosen with no selection and the panel open (choose).
  const isHome = view === "Home" && !firstRun;
  const ceoShown = !selected && (view === "Orchestration" || ceoOpen || isHome);
  const terminalKey = ceoShown ? CEO_KEY : task?.id || "";
  const live = useTerminalLink(terminalKey);
  const needsQueue = !!live?.held || !!live?.isUnread || !!live?.isReconnecting;
  const [composerTarget] = useState(() => {
    const target = document.createElement("div");
    target.className = "composer-slot";
    return target;
  });
  const [classicDock, setClassicDock] = useState<HTMLDivElement | null>(null);
  const [messageDock, setMessageDock] = useState<HTMLDivElement | null>(null);
  const [askSlot, setAskSlot] = useState<HTMLDivElement | null>(null);
  const composerFocus = useRef<HTMLElement | null>(null);
  const [composerActivity, setComposerActivity] = useState({ terminal: "", isActive: false });
  const reportComposerActivity = useCallback((terminal: string, isActive: boolean) => {
    setComposerActivity((prior) => prior.terminal === terminal && prior.isActive === isActive ? prior : { terminal, isActive });
  }, []);
  useLayoutEffect(() => {
    const remember = (event: FocusEvent) => { if (event.target instanceof HTMLElement) composerFocus.current = event.target; };
    composerTarget.addEventListener("focusin", remember);
    return () => { composerTarget.removeEventListener("focusin", remember); composerTarget.remove(); };
  }, [composerTarget]);
  // composerTerminal is the session whose composer this board has shown: a
  // box beside a terminal that was held, busy or reconnecting, or a
  // conversation's. Once shown, work of the box's own, an upload, a Send
  // still landing, a failed Send to retry or its own recording, keeps it
  // there; a recording that starts in the terminal itself never brings it in.
  const [composerTerminal, setComposerTerminal] = useState("");
  if (needsQueue && composerTerminal !== terminalKey) setComposerTerminal(terminalKey);
  const [chatStyle, chooseStyle] = useChatStyle();
  // The style the panel switched the session it shows to, apart from the
  // saved one: a step out of Classic's terminal to read back. It holds while
  // the panel shows that session, and nothing switches it back by itself.
  const [sessionStyle, setSessionStyle] = useState<{ session: string; style: ChatStyle } | null>(null);
  const styleOf = (key: string, isOnHome = isHome): ChatStyle => isOnHome ? "modern" : sessionStyle?.session === key ? sessionStyle.style : chatStyle;
  const isBoxWorking = composerActivity.terminal === terminalKey && composerActivity.isActive && composerTerminal === terminalKey;
  // A choice of style, from the session's picture in the panel's header or
  // the Workspace setting, redraws the open panel in that style at once. It
  // ends the panel's own switch, which outlasted the choice and kept the view
  // as it was (the Overlord, 2026-10-28: "speech bubble doesnt chagne the
  // screen").
  useEffect(() => {
    const follow = () => setSessionStyle(null);
    window.addEventListener(CHAT_STYLE_CHANGED, follow);
    return () => window.removeEventListener(CHAT_STYLE_CHANGED, follow);
  }, []);
  const shouldKeepComposer = needsQueue || isBoxWorking;
  // Classic keeps its box under the terminal while the box has work of its
  // own, or while a hold is on, so his words queue through the board until it
  // lets go (#3202).
  const shouldClassicKeepBox = isBoxWorking || !!live?.held;
  const keyboardTo = (key: string, isOnHome = isHome) => {
    // The keyboard goes to whatever that session will actually show: the box
    // the panel draws for it, or its terminal. Classic draws the terminal
    // alone in the conversation's place, so a switch there reaches the
    // terminal unless the goblin takes messages and has none, or a hold or
    // work of the box's own keeps the box under it.
    const target = key === CEO_KEY ? undefined : snapshot?.tasks.find((each) => each.id === key);
    const hasMessages = !!snapshot && !!messagesQuery(snapshot, target);
    const takes = !!target && takesMessages(target);
    const isClassicHere = styleOf(key, isOnHome) === "classic" && !takes;
    const showsBox = hasMessages && !isClassicHere || takes && !isClassicHere || (isClassicHere || !hasMessages) && key === terminalKey && (isClassicHere ? shouldClassicKeepBox : shouldKeepComposer);
    if (showsBox) setBoxFocus((prior) => prior + 1);
    else setSwitchFocus((prior) => prior + 1);
  };
  // A switch, by its keys or from the board, shows that session at once and
  // hands it the keyboard, unless the caller keeps the keyboard where it is.
  const switchTo = (key: string, takesKeyboard = true) => {
    if (key === CEO_KEY) { setSelected(null); setCeoOpen(true); } else { setSelected({ task: key }); setCeoOpen(false); if (view === "Home") setView("Board"); }
    setPaneOpen(true);
    if (takesKeyboard) keyboardTo(key, isHome && key === CEO_KEY);
  };
  // The CEO's terminal, opened from its bar on the board or its card on the
  // canvas, hands focus back to that button when it closes. On a phone the
  // CEO's chat is Home's, so a door to the chat opens Home there (the
  // Overlord, 2026-12-03: "board has its own full screen modern chat, whereas
  // it should just go to home"), and a door to its terminal still opens it.
  const openCeo = (source: HTMLElement) => {
    if (compact && snapshot && ceoDoor(chatStyle, !!messagesQuery(snapshot)).icon === "comment") { choose("Home"); return; }
    returnFocus.current = source;
    switchTo(CEO_KEY);
  };
  if (firstRunChoice === "started" && snapshot?.ceo_runs) setFirstRunChoice("");
  // A CEO starting in its terminal has not registered yet and may be asking
  // something there, such as Claude Code's sign-in, so the board opens that
  // terminal by itself, once.
  if (snapshot?.ceo_starting && !startingShown) { setStartingShown(true); setView("Board"); switchTo(CEO_KEY, false); keyboardTo(CEO_KEY, false); }
  // A CEO that was closed starts again in its terminal when it is reopened,
  // and that terminal opens by itself once more.
  if (snapshot?.ceo_closed && startingShown) setStartingShown(false);
  // The tour starts on the Board with the CEO's panel beside it, leaving the
  // keyboard to the tour; its end hands the keyboard to that panel's view,
  // the box under its messages or its terminal, except in a window too
  // narrow for the two side by side.
  const startTour = () => { setView("Board"); switchTo(CEO_KEY, false); setTouring(true); };
  const endTour = () => { setTouring(false); if (!compact) keyboardTo(CEO_KEY); };
  // A task the Overlord started opens in its panel once its session is up;
  // a start that failed shows why on its card instead.
  const outcome = awaitingStart && snapshot ? startOutcome(awaitingStart, snapshot) : "wait";
  if (awaitingStart && outcome !== "wait") { setAwaitingStart(null); if (outcome === "open") { setView("Board"); switchTo(awaitingStart.id); } }
  // The first time this browser shows the board of a home whose CEO runs, it
  // opens on the CEO, on Home, the Board's panel too once he goes there,
  // with the keyboard in its box or terminal. Every later open on Home hands
  // the keyboard to the CEO's box too, so he can type at once. A tour owed
  // takes the keyboard first, and a phone, whose keyboard would cover Home,
  // is handed none.
  if (isOpening && snapshot && !firstRun) {
    setIsOpening(false);
    setOpensFirst(false);
    if (snapshot.ceo_runs && !compact && (opensFirst || isHome)) switchTo(CEO_KEY, !tourDue);
  }
  // The tour begins at the CEO's terminal, so a tour owed waits for a CEO
  // that runs, such as one the first-run page started.
  if (tourDue && snapshot?.ceo_runs && !firstRun) { setTourDue(false); startTour(); }
  // After an update the What's New window opens once in this browser, with
  // every release since the version it showed last, once first run and a
  // tour owed are done. A browser that keeps nothing is owed none, as with
  // the tour, since it could not keep the window to once. The render only
  // reads what the browser recorded, and the version is recorded once the
  // check is drawn, so a render React repeats reads the same.
  const runningVersion = snapshot?.version;
  if (runningVersion !== undefined && runningVersion !== whatsNewChecked && !firstRun && !tourDue && !touring) {
    setWhatsNewChecked(runningVersion);
    const recorded = stored(WHATS_NEW_KEY);
    const due = versionToRecord(runningVersion, recorded) && keepsStorage() ? releasesDue(RELEASES, runningVersion, recorded) : [];
    if (due.length) setWhatsNew(due);
  }
  useEffect(() => {
    if (whatsNewChecked === null) return;
    const record = versionToRecord(whatsNewChecked, stored(WHATS_NEW_KEY));
    if (record) store(WHATS_NEW_KEY, record);
  }, [whatsNewChecked]);
  const openWhatsNew = () => setWhatsNew(releasesShown(RELEASES, snapshot?.version ?? ""));
  useEffect(() => {
    if (!canvas.current) return;
    const observer = new ResizeObserver(([entry]) => setBoardNarrow(entry.contentRect.width > 0 && entry.contentRect.width <= KANBAN_NEEDS_OVER));
    observer.observe(canvas.current);
    return () => observer.disconnect();
  }, [firstRun]);
  const close = () => {
    setPaneOpen(false);
    requestAnimationFrame(() => returnFocus.current?.isConnected && returnFocus.current.focus());
  };
  const showsPanel = !!snapshot && paneOpen && (view === "Orchestration" || !!task || !!train || ceoOpen || isHome);
  // The panel's own switch of style belongs to the session it was taken on
  // while the panel shows it: a panel that shows another session, or none,
  // ends it, so opening, switching to or reopening any session lands in the
  // chosen style (#1987).
  const shownSession = showsPanel && !train && !child ? terminalKey : "";
  if (sessionStyle && sessionStyle.session !== shownSession) setSessionStyle(null);
  // The session whose messages the panel shows: the CEO's, or a task's own
  // session, never a child's (messagesQuery).
  const messagesSource = !snapshot || !showsPanel || train || child ? ""
    : ceoShown ? messagesQuery(snapshot)
      : selected && task && (!selectedSession || ownsTaskSession(selectedSession, task)) ? messagesQuery(snapshot, task) : "";
  // A goblin paused until a time opens to its schedule, with no chat and no
  // terminal, until he opens its last conversation from there (#3427).
  const isSchedulePanel = !!selected && !!task && !child && ownsTaskSession(selectedSession, task) && isTimedPause(task, now) && chatAsked !== task.id;
  const views: PanelView[] = isSchedulePanel ? ["task"] : panelViews(selected ? task : undefined, selected ? selectedSession : undefined);
  // A queued task has no terminal yet, so its panel is its task list alone,
  // and a baby goblin's panel is its terminal alone. A Screen view whose
  // browser closed gives way to the conversation, which stays when a browser
  // starts again, so nothing brings the Screen view back by itself (#2362).
  if (panelView === "screen" && !views.includes("screen")) setPanelView("terminal");
  const shownView: PanelView = child || isHome ? "terminal" : views.includes(panelView) ? panelView : views.includes("terminal") ? "terminal" : "task";
  // The session whose chat row opened its Screen view, which takes the
  // keyboard as it opens, once: another view, another session or a closed
  // panel ends it.
  const [screenAsked, setScreenAsked] = useState("");
  if (screenAsked && (shownView !== "screen" || screenAsked !== shownSession)) setScreenAsked("");
  // The session's own terminal, by the terminal deck's key, whether its
  // harness works, which a box with no conversation reads for its Stop, and
  // that terminal's link, which says what it was last told of the harness's
  // screen. A conversation's box is told by the conversation, from the
  // fleet's stream, since a snapshot can say a finished turn still works.
  const ceoSession = snapshot && liveCeoSession(snapshot);
  // A compaction its session's own hooks report is work, whatever its screen
  // shows.
  const isCompacting = !!(ceoShown ? ceoSession : selectedSession)?.is_compacting;
  const isWorking = isCompacting || !!live?.screen?.isWorking || ["busy", "working", "active"].includes((ceoShown ? ceoSession?.runtime?.state || ceoSession?.phase : task?.phase) || "");
  // What the conversation's stats and its box read: the session's harness,
  // the model and effort its one record names, the goblin's task record or
  // the CEO's engine record (ceoEngine), and the memory its processes hold.
  const panelHarness = ceoShown || !task ? (snapshot && snapshot.ceo_harness) || "" : task.harness;
  const panelEngine = ceoShown || !task ? snapshot ? ceoEngine(snapshot) : { model: "", effort: "" } : { model: task.model || "", effort: task.effort || "" };
  const panelSent = snapshot && (ceoShown || task) ? messagesTo(snapshot, ceoShown ? "" : task?.id || "") : [];
  const panelPending = panelSent.filter(isPendingMessage);
  // A session the board reads as messages shows them and types through its
  // terminal's input link. The messages stay mounted from their first showing
  // while the panel shows the session, so a switch back reads nothing again
  // and finds the place he read.
  // Classic keeps the harness's own terminal in the conversation's place
  // until he reads back out of it for this session, and Modern shows the
  // conversation, a screen of the harness's own drawn in it as a list. The
  // saved choice, made in the style menu of the session's picture, is the
  // only thing that decides it and the only switch between them (the
  // Overlord, 2026-11-04), so a change of style carries the session, its
  // history, an unsent draft and the place he read.
  // Classic draws the terminal alone, as the board drew it before Modern
  // Chat: no box under it, busy or reconnecting, with Modern one press away
  // in the panel's row (the Overlord, 2026-10-28: "I shouldn't have to add
  // these extra controls to the terminal. The terminal was working great
  // before"). A box with work of its own when he chooses Classic, a recording,
  // an upload, a Send landing or a failed Send to retry, stays until that work
  // ends. A hold keeps the box too, since a gate hold delays delivery only,
  // never composing or queueing, in Classic as in Modern (the Overlord,
  // 2026-10-24, #3202): the terminal's own keys stay held. A goblin that takes
  // messages, paused, resuming or starting, has Classic too: its terminal says
  // why there is no screen, with its box under it, which queues what he
  // writes (#3235).
  const takesTyping = !!task && takesMessages(task);
  const classicInPlace = !!terminalKey && styleOf(terminalKey) === "classic";
  // Reading back in a terminal that cannot take input opens its recorded
  // conversation in the terminal's place and leaves the saved style alone. The
  // conversation stays mounted under the terminal, so the session, its
  // history, an unsent draft and the place he read are kept.
  const readHistory = () => { if (classicInPlace) setSessionStyle({ session: terminalKey, style: "modern" }); setBoxFocus((prior) => prior + 1); };
  // A chat's browser row opens the view behind it (#2362): its goblin's
  // Screen view while that goblin's browser runs, which takes the keyboard.
  const hasScreen = views.includes("screen");
  const rowOpener = useMemo<RowOpener>(() => ({
    screen: hasScreen ? () => { if (isHome) setView("Board"); setPanelView("screen"); setScreenAsked(terminalKey); } : undefined,
  }), [hasScreen, isHome, terminalKey, setScreenAsked]);
  // Once offered, the composer stays reachable as input becomes ready so an
  // upload, a Send still landing, a failed Send to retry or its own recording
  // keeps its controls and result.
  const terminalShown = showsPanel && !train && shownView === "terminal" && (!messagesSource || classicInPlace);
  const messagesShown = showsPanel && !train && shownView === "terminal" && !!messagesSource && !classicInPlace;
  // The update the shown conversation's terminal says failed, by its prompt
  // line, which the panel's header offers as Retry update until the install
  // is the newest, as the box drew it before (#2956). The Terminal style
  // leaves it to the terminal.
  const updateNotice = messagesShown && !takesTyping && !snapshot?.update_checks[panelHarness]?.current ? live?.screen?.status?.notices.find((notice) => notice.check === "update") : undefined;
  const failedUpdate = updateNotice && { harness: panelHarness, notice: updateNotice.text };
  // The conversation portals its one mounted composer to the shared footer.
  // The deck owns the box for a paused goblin without a conversation, and for
  // a CEO with no terminal, which a message starts.
  const deckOwnsBox = !messagesSource && (ceoShown ? !!snapshot && ceoView(snapshot).kind === "empty" : !!task && takesMessages(task));
  const queuedBox = terminalShown && !messagesShown && !deckOwnsBox && (takesTyping || (classicInPlace ? shouldClassicKeepBox : shouldKeepComposer));
  const boxOnScreen = messagesShown || queuedBox;
  if (boxOnScreen && composerTerminal !== terminalKey) setComposerTerminal(terminalKey);
  const composerDock = queuedBox || !messagesSource ? classicDock : messageDock;
  useLayoutEffect(() => {
    if (!composerDock || composerTarget.parentElement === composerDock) return;
    // Moving the container preserves React state; preserve the browser's focus
    // too, including when its old ancestor became hidden in this commit.
    const active = document.activeElement;
    const focused = composerTarget.contains(active) && active instanceof HTMLElement ? active : active === document.body ? composerFocus.current : null;
    const selection = focused instanceof HTMLTextAreaElement || focused instanceof HTMLInputElement ? { start: focused.selectionStart, end: focused.selectionEnd, direction: focused.selectionDirection } : null;
    composerDock.appendChild(composerTarget);
    if (focused && composerTarget.contains(focused) && focused.getClientRects().length) {
      focused.focus({ preventScroll: true });
      if (selection && selection.start !== null && selection.end !== null && (focused instanceof HTMLTextAreaElement || focused instanceof HTMLInputElement)) focused.setSelectionRange(selection.start, selection.end, selection.direction ?? undefined);
    }
  }, [composerDock, composerTarget]);
  if ((terminalShown || messagesShown) && !terminalOpened) setTerminalOpened(true);
  if (boxOnScreen && messagesSource && messagesSource !== messagesOpened) setMessagesOpened(messagesSource);
  useSwitchKeys(snapshot ? switchOrder(snapshot.tasks) : [], ceoShown ? CEO_KEY : task?.id || "", switchTo);
  // The CEO's panel on Home keeps the choices it has beside the Board.
  const paneBeside = view === "Orchestration" ? "Orchestration" : "Board";
  const maximizeView = maximizedView(paneBeside, shownView);
  const maximized = maximizedFor(maximizedChoice[maximizeView]);
  // Only a panel that shows something is maximized: with nothing chosen it
  // shows the review placeholder, which takes no view's choice, so a
  // terminal maximized before a reload never hides the board behind it.
  const panelWide = showsPanel && maximized && !compact && !isHome && !isSchedulePanel;
  // On a small screen a panel opened on anything, a task, a train or the CEO,
  // is the whole view, and its corner's Back returns to the board or the graph
  // it was opened from (the Overlord, 2026-10-20: "It should become the full
  // screen below the header banner"). There the header banner is put away
  // while a panel fills the screen, since it eats the room a terminal or a
  // conversation keeps (the Overlord, 2026-10-27: "header banner not needed on
  // movible as it eats space"). The tour, which lights the board and the panel
  // in turn, keeps them stacked.
  const fillsPhone = compact && showsPanel && !touring && (!!selected || ceoOpen || isHome);
  useVisualViewport(fillsPhone);
  // The Command Center's inbox sits in that header banner, so an inbox that
  // opens while a panel fills a phone, as when a focus on an item that no
  // longer waits falls back to it, steps the panel back to the board, where
  // he sees it (#1816). It closes as Back does but returns the keyboard
  // without scrolling: on a phone the page scrolls, and focusing a card below
  // the first screen would carry the banner and its inbox out of sight.
  const showInbox = () => {
    if (!fillsPhone || isHome) return;
    setPaneOpen(false);
    requestAnimationFrame(() => returnFocus.current?.isConnected && returnFocus.current.focus({ preventScroll: true }));
  };
  // Back, on the panel of anything but the CEO, returns the panel to the
  // CEO's, still maximized if it was, and hands
  // the keyboard back to where the panel was opened from, or to the panel
  // when that is out of sight behind it.
  const backShown = showsPanel && !!selected;
  const back = () => {
    if (maximized) setMaximizedChoice((prior) => ({ ...prior, [maximizedView(paneBeside, "terminal")]: "true" }));
    setSelected(null);
    setCeoOpen(true);
    requestAnimationFrame(() => {
      returnFocus.current?.focus();
      if (document.activeElement !== returnFocus.current) pane.current?.focus({ preventScroll: true });
    });
  };
  // choose shows the view he picked from the top bar, or from a phone's
  // navigation. Home is the CEO's panel with the keyboard in its box, but a
  // phone's keyboard would cover it, so there Home takes none, and a phone's
  // Board, which has no room for the CEO's panel beside it, shows alone.
  const choose = (name: typeof view) => {
    if (firstRun) setFirstRunChoice("board");
    if (name === "Home") {
      setSelected(null);
      setCeoOpen(!compact);
      setPaneOpen(true);
      if (!compact) keyboardTo(CEO_KEY, true);
    }
    setView(name);
  };
  // Home shows once the board has its snapshot. Until then the canvas says
  // it is connecting under the usual top bar, and on Home it draws nothing
  // else: Home loads no view it does not show.
  const isHomeShown = isHome && !!snapshot && !!cardStart;
  // His other machines a terminal opens on, read again each minute while
  // Home shows (#3208), unknown until the first read arrives.
  const machineList = useResource(isHomeShown ? "/api/machine-terminals" : null, parseMachineNames, String(now)).data;
  const machines = machineList ?? [];
  const phoneHome = isHomeShown && compact;
  // A goblin picked on Home, in its crew or in Diagnostics, opens its
  // conversation in Home's column, with the keyboard in its box on a desktop
  // (#3123); a phone puts its panel away to show it.
  const pick = (next: Task, source: HTMLElement) => {
    returnFocus.current = source;
    setSelected({ task: next.id });
    setCeoOpen(false);
    setSelectionEpoch((epoch) => epoch + 1);
    if (compact) showTiles([]); else keyboardTo(next.id);
  };
  // Home's tiles (#3125, #3208): on a desktop every open one, at most three,
  // in the grid beside the chat, and on a phone the last one opened, over
  // the chat. A press in the row opens a tile after the others or closes it,
  // and on a phone the header's menu opens one in place of the one shown. A
  // goblin's browser shows while its goblin is on the board, a terminal on
  // another machine while his tailnet lists it online, a window shared from
  // this PC while it is shared, and one in full screen covers the chat as a
  // phone's tile does. Any change to the tiles leaves full screen, so a tile
  // opened shows, the tiles kept are those shown, and a shared window whose
  // tile closed stops being shared. Until his machines are first read, a
  // terminal on one is kept but not shown, so a change to the tiles then
  // does not drop it.
  const homeKept = !isHomeShown || !snapshot ? [] : homePanels.filter((tile) => isHomePanel(tile) || (machineList ? machines.includes(tileMachine(tile)) : tileMachine(tile) !== "") || sharing.shares.has(tile) || snapshot.tasks.some((task) => task.id === tileTask(tile)));
  const homeReady = homeKept.filter((tile) => !tileMachine(tile) || machines.includes(tileMachine(tile)));
  const homeShown = compact ? homeReady.slice(-1) : homeReady;
  const fullTile = !compact && homeShown.some((tile) => tile === homeFull) ? homeFull : "";
  const showTiles = (next: HomeTile[]) => {
    setHomePanels(next);
    store(HOME_PANELS_KEY, next.join(","));
    setHomeFull("");
    sharing.keepOnly(next);
  };
  const togglePanel = (name: HomeTile) => {
    const isOpen = homeShown.includes(name);
    showTiles(compact ? isOpen ? [] : [name] : isOpen ? homeKept.filter((each) => each !== name) : [...homeKept, name].slice(-MAX_HOME_TILES));
  };
  const isHomeDivided = !compact && homeShown.length > 0;
  const isHomeCovered = compact && homeShown.length > 0 || !!fullTile;
  // The goblins' browsers, the shared windows and the terminals on his other
  // machines Home shows, and the browsers and terminals + can add, each by
  // its name.
  const browserNamed = (task: Task): AddableTile => ({ tile: browserTile(task.id), name: (task.goblin_name || goblinName(task)) + "'s browser" });
  const machineNamed = (machine: string): AddableTile => ({ tile: machineTile(machine), name: "Terminal on " + machine });
  const homeOthers = !snapshot ? [] : homeShown.flatMap((tile): AddableTile[] => {
    const shared = sharing.shares.get(tile);
    return shared ? [{ tile, name: shared.name }] : tileMachine(tile) ? [machineNamed(tileMachine(tile))] : snapshot.tasks.filter((each) => each.id === tileTask(tile)).map(browserNamed);
  });
  const homeAddable = !snapshot ? [] : [...snapshot.tasks.filter((each) => isAtWork(each) && !homeShown.includes(browserTile(each.id))).map(browserNamed),
    ...machines.filter((machine) => !homeShown.includes(machineTile(machine))).map(machineNamed)];
  const shareWindow = async () => {
    const tile = await sharing.share();
    if (tile) togglePanel(tile);
  };
  // A phone's tile covers the chat, and its back arrow returns to it.
  const backToChat = <button type="button" className="tile-tool" aria-label="Back to the chat" onClick={() => showTiles([])}><Icon name="back" /></button>;
  // A panel's head on Home: its name in a bar, with Close, or a phone's back
  // arrow, as a goblin's browser wears its toolbar (#3208).
  const tileHead = (name: HomePanelName) => <div className="tile-bar">
    {compact && backToChat}
    <Icon name={HOME_PANEL_ICONS[name]} /><strong>{name}</strong>
    {!compact && <button type="button" className="tile-tool" aria-label={"Close " + name} data-tip="Close" onClick={() => togglePanel(name)}><Icon name="close" /></button>}
  </div>;
  const homeTerminal = homeShown.includes("Terminal");
  // Once the board has its snapshot the CEO stands in the middle of the top
  // bar, the same on Home, the Board and Orchestration (#3391). A phone's bar
  // is then one row, its menu with Settings at its start and the Command
  // Center at its end, with the views in a navigation at the foot of the
  // screen; a wider screen keeps the brand, the views and the cog.
  const isCeoInBar = !firstRun && !!snapshot && !!cardStart;
  const isCeoInPhoneBar = compact && isCeoInBar;
  const divided = paneOpen && !panelWide && !compact && !isHome;
  const layout: CSSProperties | undefined = isHomeDivided ? { gridTemplateColumns: `minmax(0, 1fr) 10px ${trackBetween(homeWidth, gridMinimum(homeShown.length), MIN_HOME_CHAT)}` }
    : panelWide || isHome ? { gridTemplateColumns: "minmax(0, 1fr)" } : paneOpen && paneSize && !compact ? { gridTemplateColumns: `minmax(0, 1fr) 10px ${paneTrack(paneSize)}` } : undefined;
  // Open in terminal shows the terminal in a Windows Terminal window of its
  // own, beside the board; a refusal says so beside the control for a moment.
  const shownWindow = snapshot && (terminalShown || messagesShown) && !child ? windowTarget(snapshot, ceoShown, selected ? task : undefined) : null;
  const shownKey = JSON.stringify(shownWindow);
  const openWindow = async () => {
    if (!snapshot || !shownWindow) return;
    showWindowFeedback("");
    try {
      await request("/api/terminal/open", undefined, { method: "POST", headers: { "Content-Type": "application/json", "X-CEO-Token": snapshot.instance }, body: shownKey });
    } catch (error: unknown) { showWindowFeedback(message(error)); }
  };
  // The panel's controls at the end of its header row (see PanelRow): its
  // controls in the order they are drawn, its corner button, an icon alone
  // so the row fits, and what Open in terminal met.
  const toggleMaximized = () => {
    const choice = String(!maximized);
    // A maximized panel shows both its conversation and its task list, so it
    // opens on the conversation with no selector to switch.
    if (!maximized) setPanelView("terminal");
    setMaximizedChoice({ task: choice, terminal: choice });
    store(MAXIMIZED_KEYS.task, choice);
    store(MAXIMIZED_KEYS.terminal, choice);
  };
  // The chat style is chosen from the session's picture in the panel's
  // header (#1987) while the Chat view shows a conversation both styles can
  // draw: Modern hands the keyboard to the box, and Terminal to the terminal,
  // or to the box while a hold or work of its own keeps it under the
  // terminal.
  const shownStyle: ChatStyle = terminalShown ? "classic" : "modern";
  const styleChoice = messagesSource && (terminalShown || messagesShown) ? {
    shown: shownStyle,
    onChoose: (style: ChatStyle) => {
      chooseStyle(style);
      if (style === "modern" || shouldClassicKeepBox || takesTyping) setBoxFocus((prior) => prior + 1);
      else setSwitchFocus((prior) => prior + 1);
    },
  } : undefined;
  // On a touch screen the panel's name lists every terminal, the CEO's first,
  // and a pick shows it without opening the phone's keyboard (#3353).
  const terminals = snapshot && matchMedia(TOUCH_SCREEN).matches ? {
    entries: switchOrder(snapshot.tasks).map((entry) => ({ key: entry.key, name: entry.task ? goblinName(entry.task) : "CEO" })),
    current: terminalKey,
    onPick: (key: string) => switchTo(key, false),
  } : undefined;
  // Open in Windows Terminal is in the panel's row wherever a session shows,
  // except on a phone, which has no Windows Terminal to open it in (#2222).
  const controls: PanelControl[] = [];
  if (shownWindow && !compact) controls.push({ id: "window", name: "Open in terminal", label: "Open in Windows Terminal", icon: "external", importance: PANEL_IMPORTANCE.window, onPress: () => void openWindow() });
  if (!compact) controls.push({ id: "maximize", name: maximized ? "Restore" : "Maximize", label: maximized ? "Restore the panel" : "Maximize the panel", icon: maximized ? "restore" : "maximize", importance: PANEL_IMPORTANCE.maximize, onPress: toggleMaximized });
  const row = {
    controls,
    corner: fillsPhone
      ? <button className="icon-button" aria-label={"Back to " + view} onClick={close}><Icon name="back" /></button>
      : backShown
      ? <button className="icon-button" aria-label="Back to the CEO" onClick={back}><Icon name="back" /></button>
      : <button className="icon-button" aria-label="Close panel" onClick={close}><Icon name="close" /></button>,
    notice: windowFeedback && <span className="window-feedback"><ClickFeedback text={windowFeedback} /></span>,
  };
  // The cog opens Settings, which holds the tour and Connectors (#3041). It
  // shows in first run too, where Settings opens over the first-run screen
  // and leaves it as it was, without the tour, which lights a board first run
  // does not show.
  const openSettings = () => setSettingsTab("General");
  // A phone's menu at the bar's start: the views not showing, then on Home
  // the tiles it opens over the chat (#3208), then Settings (the Overlord,
  // 2026-12-04: "settings cog can be in hamburger menu on left on mobile"), so
  // the bar keeps the same parts on every view.
  const phoneMenu = <PanelMore name="Menu" icon="menu" controls={[
    ...VIEWS.filter((name) => name !== view).map((name) => ({ id: name, name, label: name, icon: VIEW_ICONS[name], importance: 0, onPress: () => choose(name) })),
    ...(phoneHome ? [...HOME_PANELS.map((name) => ({ tile: name, name, icon: HOME_PANEL_ICONS[name] })), ...homeAddable.map((each) => ({ ...each, icon: tileIcon(each.tile) }))] : [])
      .map(({ tile, name, icon }) => ({ id: tile, name, label: name, icon, importance: 0, onPress: () => showTiles([tile]) })),
    { id: "whats-new", name: "What's new", label: "What's new", icon: "sparkle", importance: 0, onPress: openWhatsNew },
    { id: "settings", name: "Settings", label: "Settings", icon: "settings", importance: 0, onPress: openSettings },
  ]} />;
  const settingsButton = snapshot && <button className="icon-button" aria-label="Settings" aria-haspopup="dialog" aria-expanded={!!settingsTab} onClick={openSettings}><Icon name="settings" /></button>;
  return <AfkBoard snapshot={snapshot} now={now} onOpenCommand={(key) => setCommandFocus({ key, at: Date.now() })}><div className={"app-shell" + (fillsPhone ? " fills-phone" : "")} onKeyDown={(event) => {
    if (event.key === "Escape" && paneOpen && !isHome && !event.defaultPrevented) { event.preventDefault(); if (backShown && !fillsPhone) back(); else close(); }
    if (event.key === "Escape" && fullTile && !event.defaultPrevented) { event.preventDefault(); setHomeFull(""); }
  }}>
    <header className={"topbar" + (isCeoInPhoneBar ? " phone-bar" : isCeoInBar ? " ceo-bar" : "")} hidden={fillsPhone && !isHomeShown}>
      {isCeoInPhoneBar ? phoneMenu : <div className="topbar-start">
        {/* The brand opens Home in this page. */}
        <a className="brand" href="/" aria-label="Code Goblins home" onClick={(event) => { if (event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return; event.preventDefault(); choose("Home"); }}>
          <img src={goblinApp} width="48" height="48" alt="" /><h1>Code Goblins</h1>
          {snapshot?.example && <span className="example-label">Example workspace</span>}
        </a>
        {!compact && <div className="view-switch" role="group" aria-label="Workspace view">
          {VIEWS.map((name) => <button key={name} aria-pressed={!firstRun && view === name} onClick={() => choose(name)}>{name}</button>)}
        </div>}
      </div>}
      {isCeoInBar && snapshot && <CeoMenu snapshot={snapshot} afkToggle={afkToggle} isMoving={isHome} onHome={() => choose("Home")} onOpen={selectTask} />}
      <div className="topbar-controls">
        {/* A small screen has no room for the layout's button, since a
            board that narrow is always stacked. */}
        {!isCeoInPhoneBar && settingsButton}
        {/* A kanban board too narrow for columns side by side is stacked, so
            there the button changes nothing and its name says why; a board
            stacked by choice keeps its way back, since the panel yields to a
            kanban. */}
        {!firstRun && view === "Board" && !compact && (boardNarrow && boardLayout === "kanban"
          ? <button className="icon-button" aria-disabled="true" aria-label="Layout: stacked, the board is too narrow for columns side by side. Close or narrow the panel, or widen the window."><Icon name="stacked" /></button>
          : <button className="icon-button" aria-label={nextLayout === "stacked" ? "Stacked layout" : "Kanban layout"}
            onClick={() => { setBoardLayout(nextLayout); store(BOARD_LAYOUT_KEY, nextLayout); }}><Icon name={boardLayout} /></button>)}
        {/* The connection's words sit right before the Command Center's
            button, so the two read as one group, and only while the board is
            not live, in the desktop window and in a browser alike (the
            Overlord, 2026-10-28: "dont need live status pill in top right
            corner of desktop", and his mobile corrections of 2026-11-04). */}
        {/* Before the first snapshot the words are the one pill centered
            on the screen (#3360). */}
        {!connected && snapshot && <Notice tone="warning">{connection}</Notice>}
        {snapshot && <CommandCenterMenu snapshot={snapshot} connected={connected} presentations={presentations} now={freshNow} focus={commandFocus} onUnsent={setHasUnsentAnswers} onSent={sent} onInboxOpen={showInbox} />}
        {/* The CEO opens from its bar on the Board and its card on the
            canvas, its one way to open there, so the top bar opens only
            the details of what is selected (#3207). */}
        {!paneOpen && !compact && !!selected && <button onClick={() => setPaneOpen(true)}>Open details</button>}
      </div>
    </header>
    {updated && <Notice form="box" actions={<button className="primary" onClick={() => location.reload()}>Reload</button>}>The board was updated.</Notice>}
    <LinkFallback />
    {/* With no snapshot yet, no Home view or board stands behind the
        connection, so its pill is all the screen shows, small and centered on
        it (the Overlord, 2026-12-03, on his phone: "make sure its minimal and
        small and centered in screen", #3360). */}
    {!snapshot && <Notice tone="warning" className="connection-wait">{connection}</Notice>}
    {snapshot && <ComebackBanner comeback={snapshot.comeback} />}
    {snapshot && <CrossingBanner crossing={snapshot.crossing} />}
    {snapshot && <Alerts snapshot={snapshot} onOpen={(key) => setCommandFocus({ key, at: Date.now() })} />}
    {isHomeShown && !compact && <HomePanelRow open={homeShown} others={homeOthers} addable={homeAddable} onToggle={togglePanel} onShare={HAS_SHARE_PICKER ? () => void shareWindow() : undefined} notice={<ClickFeedback text={sharing.failure} />} />}
    {firstRun ? <main className="first-run-region" aria-label="First run">
      {snapshot && <FirstRun instance={snapshot.instance} devDrive={snapshot.dev_drive} onStarting={() => setFirstRunChoice("setup")} onStarted={() => { setFirstRunChoice("started"); setView("Board"); switchTo(CEO_KEY); }} onBoard={() => { setFirstRunChoice("board"); setView("Board"); }} />}
    </main> : <div ref={workspace} className={"workspace" + (paneOpen ? " with-pane" : "") + (view === "Board" && boardLayout === "kanban" ? " kanban" : "") + (resizing && (divided || isHomeDivided) ? " resizing" : "") + (isHomeCovered ? " home-covered" : "")} style={layout}>
      <main ref={canvas} className="canvas-region" aria-label={view} hidden={!snapshot || panelWide || fillsPhone || isHomeShown}>
        {!snapshot ? null
          : !cardStart ? <LoadingLine text="Connecting to the supervisor" isCentered />
          : isHome ? null
          : view === "Board" ? <Board afkToggle={afkToggle} presentations={presentations} snapshot={snapshot} layout={boardLayout} selected={task?.id} selectedChild={child?.id} selectedTrain={train?.id} now={now} freshNow={freshNow} onSelect={selectTask} onOpenScreen={openScreen} onChild={(task, baby, source) => select(childSelection(task, baby), source)} onSelectTrain={(train, source) => select({ train: train.id }, source)} onOpenCeo={openCeo} onOpenCommand={() => setCommandFocus({ key: "", at: Date.now() })} onStartCeo={() => setFirstRunChoice("")} />
            : <Suspense fallback={<LoadingLine text="Loading Orchestration" isCentered />}>{compact ? <Lineage onOpenCeo={openCeo} afkToggle={afkToggle} presentations={presentations} effects={effects} snapshot={snapshot} now={now} freshNow={freshNow} project="" selected={!child && selectedSession ? { session: selectedSession.id } : selected} onSelect={select} onOpenScreen={openScreen} />
              : <Orchestration afkToggle={afkToggle} presentations={presentations} effects={effects} snapshot={snapshot} now={now} freshNow={freshNow} connected={connected}
                selected={child ? "child:" + child.id : selectedSession ? "session:" + selectedSession.id : selected?.task ? "task:" + selected.task : ""}
                onSelect={(node, source) => select(node.session ? { session: node.session.id } : node.task ? { task: node.task.id } : {}, source)}
                onOpenScreen={openScreen} onChild={(task, baby, source) => select(childSelection(task, baby), source)} onOpenCeo={openCeo} />}</Suspense>}
      </main>
      {divided && <PaneDivider workspace={workspace} pane={pane} size={paneSize} onSize={setPaneSize} onResizing={setResizing} onDone={(width) => store(PANE_WIDTH_KEY, String(width))} />}
      <aside ref={pane} className={"context-pane" + (isHome ? " home" : "")} hidden={!snapshot || !paneOpen || isHome && !isHomeShown} tabIndex={-1} aria-label={isHome ? "Home" : view === "Orchestration" ? "Goblin panel" : "Task review"}>
        {snapshot && cardStart && isHome ? <>
          {!compact && <HomeCrew snapshot={snapshot} now={now} picked={selected?.task ?? ""} onOpen={pick} />}
          {(chatState.trouble || chatState.note) && <p className={"panel-chat-state" + (chatState.trouble ? "" : " is-note")} role="status">{chatState.trouble || chatState.note}</p>}
        </> : snapshot && cardStart && paneOpen && (!showsPanel
          ? <><PanelRow {...row} />
            <section className="review-placeholder"><Avatar persona="reviewer" /><h2>Review the work</h2><p>Select a task to see what it is doing and what changed.</p></section></>
          : train ? <TrainPanel key={selectionEpoch + ":train:" + train.id} train={train} tasks={snapshot.tasks} row={row} />
          : <GoblinPanel key={selectionEpoch + ":" + (selectedSession?.id || task?.id || "ceo") + ":" + (task?.generation || "") + ":" + (child?.id || "")}
            task={selected ? task : undefined} node={selected ? selectedSession : undefined} child={child} snapshot={snapshot} connected={connected} reviews={reviews}
            view={shownView} views={views} onView={setPanelView} shouldFocusScreen={!!screenAsked} maximized={panelWide} side={side} isBoardShown={view === "Board" && !panelWide && !fillsPhone} now={now} presentations={presentations} cardStart={cardStart} row={row} onAnswer={(key) => setCommandFocus({ key, at: Date.now() })}
            onOpenTask={openTask} onConnectors={() => setSettingsTab("Connectors")} onOpenChat={() => { setChatAsked(task?.id ?? ""); setPanelView("terminal"); }} styleChoice={styleChoice} terminals={terminals} chatState={chatState} failedUpdate={failedUpdate} />)}
        {/* The stage, the Messages view and the terminal deck in one box,
            beside the column the panel's task list is drawn into. */}
        <div className="panel-body" hidden={!terminalShown && !messagesShown}>
        <div className="panel-main">
        <div className="panel-stage" hidden={!terminalShown && !messagesShown}>
          {snapshot && messagesSource && messagesSource === messagesOpened && <RowOpener value={rowOpener}><MessagesView key={snapshot.instance + messagesSource} query={messagesSource} instance={snapshot.instance} pages={messagePages}
            name={ceoShown || !task ? "CEO" : goblinName(task)} task={ceoShown ? undefined : task} run={ceoShown || !task ? undefined : taskStatus(task, snapshot).run} terminal={terminalKey} harness={panelHarness} model={panelEngine.model} effort={panelEngine.effort}
            isCompacting={isCompacting} sent={panelSent} pending={panelPending}
            subscriptions={snapshot.subscriptions} spend={snapshot.key_spend} now={freshNow} shown={messagesShown} visible={connected} home={isHome && ceoShown ? compact ? "phone" : "desktop" : undefined}
            shelf={ceoShown ? <GoblinHighlightsShelf snapshot={snapshot} isShown={messagesShown && connected} /> : undefined}
            onChild={(baby, source) => { if (task) select(childSelection(task, baby), source); }} onComposerDock={setMessageDock} onAskSlot={setAskSlot}
            onOpenCommand={(key) => setCommandFocus({ key, at: Date.now() })} onState={setChatState}
            box={(model, history, effort, usage, onSend, isTurnRunning, handedOver) => createPortal(<Composer isWorking={isTurnRunning} isCompacting={isCompacting} history={history} handedOver={handedOver} usage={usage} onSend={onSend} snapshot={snapshot} task={ceoShown ? undefined : task} name={ceoShown || !task ? "CEO" : goblinName(task)} terminal={terminalKey} hasConversation={!queuedBox} askSlot={askSlot} isShown={boxOnScreen} model={model} effort={effort} onActive={reportComposerActivity} isTerminalShown={terminalShown} onConnectors={openConnectors}
              focus={boxOnScreen ? boxFocus : 0} />, composerTarget)} /></RowOpener>}
          <div ref={setStageSlot} className="deck-slot" />
          {snapshot && showsPanel && terminalOpened && createPortal(<Suspense fallback={terminalShown || homeTerminal ? <div className="terminal-deck"><div className="deck-stage"><div className="terminal-cover"><LoadingLine text="Connecting to the terminal" /></div></div></div> : null}>
            <TerminalDeck snapshot={snapshot} task={selected ? task : undefined} node={selected ? selectedSession : undefined} child={child} ceo={ceoShown} shown={terminalShown || messagesShown || homeTerminal} behind={messagesShown && !homeTerminal} hasComposer={boxOnScreen} connected={connected} focus={switchFocus} onHistory={messagesSource ? readHistory : undefined} onConnectors={openConnectors}
              onOwner={task && snapshot.sessions.some((session) => ownsTaskSession(session, task)) ? () => { setSelected({ task: task.id }); setSelectionEpoch((epoch) => epoch + 1); } : undefined} />
          </Suspense>, deckHost)}
        </div>
        <div ref={setClassicDock} className="classic-queue" hidden={!queuedBox} />
        {snapshot && !messagesSource && !deckOwnsBox && createPortal(<Composer key={terminalKey} isWorking={isWorking} snapshot={snapshot} task={ceoShown ? undefined : task} name={ceoShown || !task ? "CEO" : goblinName(task)} terminal={terminalKey} onActive={reportComposerActivity} isShown={boxOnScreen} isTerminalShown={terminalShown} onConnectors={openConnectors}
          focus={boxOnScreen ? boxFocus : 0} />, composerTarget)}
        </div>
        {panelWide && !child && <div ref={setSide} className="panel-side" />}
        </div>
      </aside>
      {isHomeDivided && !fullTile && <PaneDivider workspace={workspace} pane={homeGrid} size={homeWidth} onSize={setHomeWidth} onResizing={setResizing} onDone={(width) => store(HOME_WIDTH_KEY, String(width))} fit={fitBetween(gridMinimum(homeShown.length), MIN_HOME_CHAT)} label="Resize the panels" />}
      {snapshot && homeShown.length > 0 && <HomePanels grid={homeGrid} full={fullTile} onResizing={setResizing} panels={homeShown.flatMap((tile): HomePanel[] => {
        if (isHomePanel(tile)) return [{ tile, label: tile, kind: tile.toLowerCase(), head: tileHead(tile), body: tile === "Tasks"
          ? <TasksPanel snapshot={snapshot} now={now} presentations={presentations} hasMeters={false} selected={task?.id} onSelect={selectTask} />
          : tile === "Terminal" ? <div ref={setTerminalSlot} className="deck-slot" />
          : <Suspense fallback={<LoadingLine text="Loading Diagnostics" isCentered />}><DiagnosticsPanel snapshot={snapshot} now={now} onOpen={pick} /></Suspense> }];
        const shared = sharing.shares.get(tile);
        if (shared) return [{ tile, label: "", kind: "share", body: <HomeShareTile share={shared} isFull={tile === fullTile}
          onFull={() => setHomeFull(tile === fullTile ? "" : tile)} onClose={() => togglePanel(tile)} back={compact ? backToChat : undefined} /> }];
        const machine = tileMachine(tile);
        if (machine) return [{ tile, label: "", kind: "machine", body: <HomeMachineTile machine={machine} instance={snapshot.instance} isConnected={connected} isFull={tile === fullTile}
          onFull={() => setHomeFull(tile === fullTile ? "" : tile)} onClose={() => togglePanel(tile)} back={compact ? backToChat : undefined} /> }];
        const goblin = snapshot.tasks.find((each) => each.id === tileTask(tile));
        return goblin ? [{ tile, label: "", kind: "browser", body: <HomeBrowserTile task={goblin} instance={snapshot.instance} connected={connected} isFull={tile === fullTile}
          onFull={() => setHomeFull(tile === fullTile ? "" : tile)} onBoard={(source) => openScreen(goblin, source)} onClose={() => togglePanel(tile)} back={compact ? backToChat : undefined} /> }] : [];
      })} />}
    </div>}
    {/* A phone's views, each one tap from the others, at the foot of the
        screen as the Overlord's Dots reference has them (#3391), as icons
        alone, evenly spaced (the Overlord, 2026-12-03: "we don't have to
        include the words, but I would rather have like icons for each one").
        A panel that fills the phone puts it away with the top bar, and its
        keyboard does too (styles.css). */}
    {compact && <div className="phone-nav" role="group" aria-label="Workspace view" hidden={fillsPhone && !isHomeShown}>
      {VIEWS.map((name) => <button key={name} aria-label={name} aria-pressed={!firstRun && view === name} onClick={() => choose(name)}><Icon name={VIEW_ICONS[name]} /></button>)}
    </div>}
    {touring && <QuickTourDialog onEnd={endTour} />}
    {whatsNew && <WhatsNewDialog releases={whatsNew} onClose={() => setWhatsNew(null)} />}
    {/* A repair that starts a run shows its card in the Command Center,
        which Settings would cover, so Settings closes for it. */}
    {settingsTab && snapshot && <Suspense fallback={null}><SettingsPanel snapshot={snapshot} connected={connected} canTour={!compact && !firstRun} tab={settingsTab} connectorsStart={connectorsStart} onTab={setSettingsTab}
      onClose={closeSettings} onTour={() => { closeSettings(); startTour(); }} onWhatsNew={openWhatsNew} onRepair={(key) => { closeSettings(); setCommandFocus({ key, at: Date.now() }); }} /></Suspense>}
    {afkToggle.isAsking && <AfkOnDialog pending={afkToggle.pending} problem={afkToggle.problem} onTurnOn={afkToggle.turnOn} onClose={afkToggle.closeQuestion} />}
  </div></AfkBoard>;
}
