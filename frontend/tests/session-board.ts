import { expect, type Page, type WebSocketRoute } from "./site";

// A board with two Claude Code goblins, Zeke and Ivy, each in a native
// terminal, and a CEO, for the specs of a session's messages and its box. The
// supervisor is played here: the board's snapshot and each session's messages
// on held streams, the speech model, and the terminal's relay, which records
// what reached the terminal, counts the sizes the board asks for and tells
// the view what a relay tells it. Every conversation is made up.
export const at = "2026-10-22T09:00:00Z";
export const GOBLIN = {
  id: "cg-touch", title: "Swipes scroll the phone terminal; Claude Code", goblin_name: "Zeke", goblin_title: "Touch Wrangler", project: "code-goblins", phase: "working", verified: false,
  generation: "cg-touch-1", harness: "claude", model: "claude-opus-5-5", effort: "xhigh", backend: "native", since: at,
};
export const OTHER = { ...GOBLIN, id: "cg-other", title: "Another goblin; Claude Code", goblin_name: "Ivy", goblin_title: "Window Painter", generation: "cg-other-1" };
export const snapshot = (fields: Record<string, unknown> = {}, goblin: Record<string, unknown> = {}) => ({
  healthy: true, instance: "fixture", revision: 1, attention: [], ceo_runs: true, ceo_terminal: "ceo-term", ceo_harness: "claude", afk: { state: "off" }, tasks: [{ ...GOBLIN, ...goblin }, OTHER], ...fields,
});
export const PAGE = { messages: [{ id: "m0", seq: 0, at, kind: "prompt", source: "overlord", text: "Read the brief" }, { id: "m1", seq: 1, at, kind: "reply", blocks: [{ kind: "text", text: "On it." }] }], conversation: "fixture-conversation", more: false };
export const NAME = "Zeke - Touch Wrangler";
// A paste in a program that turned bracketed paste on.
export const pasted = (text: string) => "\x1b[200~" + text + "\x1b[201~";

export interface Relay {
  // Every view's typing in order, its resizes, and how many views connected.
  typed: string[];
  resizes: { cols: number; rows: number }[];
  views: number;
  submissions: string[];
  // The Enters views asked for the messages they typed as keys, and whether
  // the relay presses one while typing is free, as it does once its screen
  // shows the prompt line holding the message's words alone. Each waits until
  // answer ends the wait of the oldest, whose answer goes to the view that
  // asked, whichever view is the terminal's by then. One it presses reaches
  // the terminal as "\r" among what was typed. Its answer says too whether it
  // typed keys since it took the message's submission, and it presses no
  // Enter where it did not.
  enters: { submission: string; text: string }[];
  shouldPressEnter: boolean;
  answer: () => Promise<void>;
  // Whether the relay drops each submission and every key unsaid, as it drops
  // what was typed while it waited for custody's first answer when that
  // answer is a hold, which it tells the view of only after.
  shouldDropTyping: boolean;
  // Each view's acknowledgements of the output it drew, by its address.
  acknowledged: { address: string; bytes: number }[];
  addresses: string[];
  inputs: { address: string; text: string }[];
  // The address of each view that closed its connection itself, in order.
  closed: string[];
  write: (text: string) => void;
  end: () => void;
  // say tells the goblin's newest view a relay message, or another's while
  // its terminal has not connected; drop closes that view as a relay that
  // went away does, which it reconnects from.
  say: (message: object) => void;
  drop: () => void;
  // refuse closes each new view of the goblin's terminal at once, as a relay
  // that has not come back does, so the board stays in its reconnect until
  // accept lets the next view connect whole.
  refuse: () => void;
  accept: () => void;
}

// What a test says the fleet's stream reports of each session
// (reportSession): its turn's state, and why the conversation the board reads
// is stale or its stream cannot be kept.
export interface SessionReported { state?: "running" | "ended" | "unknown" | "none"; stale?: string; problem?: string }

export async function open(page: Page, first: object = snapshot(), heard = "rebase onto main", messages: object = PAGE, output = "> ready\r\n", shouldRepaint = true): Promise<Relay> {
  const holds = new Map<string, object>();
  // The Enters views asked for that wait for answer, oldest first, each with
  // the connection it was asked on and whether keys were typed there since
  // the relay took its submission.
  const waiting: { socket: WebSocketRoute; submission: string; isTyped: boolean }[] = [];
  const answer = async () => {
    await expect.poll(() => waiting.length, { message: "an Enter waits for the relay" }).toBeGreaterThan(0);
    const [{ socket, submission, isTyped }] = waiting.splice(0, 1);
    const hold = holds.get(socket.url());
    const isPressed = relay.shouldPressEnter && isTyped && !(hold && "reason" in hold && hold.reason);
    if (isPressed) { relay.typed.push("\r"); relay.inputs.push({ address: socket.url(), text: "\r" }); }
    socket.send(JSON.stringify({ type: "entered", submission, pressed: isPressed, typed: isTyped }));
  };
  const relay: Relay = { typed: [], resizes: [], views: 0, submissions: [], enters: [], shouldPressEnter: true, answer, shouldDropTyping: false, acknowledged: [], addresses: [], inputs: [], closed: [], write: () => {}, end: () => {}, say: () => {}, drop: () => {}, refuse: () => {}, accept: () => {} };
  let isRefused = false;
  let goblinSpoke = false;
  await page.addInitScript(() => {
    if (!localStorage.getItem("ceo-first-open")) localStorage.setItem("ceo-first-open", "shown");
    localStorage.setItem("ceo-voice-hint-v1", "dismissed");
  });
  await page.addInitScript(({ data, messages }) => {
    // The board's snapshot stream, which a test sends a later snapshot down,
    // and each session's message stream.
    //
    // A message stream also says what the fleet's stream says of the session,
    // as the supervisor does: its newest turn runs while this fixture's
    // session works, and ends when it stops. The session works while the
    // terminal's screen says its harness does, or failing that while the
    // board's snapshot says the task or session does, unless a test reported
    // the session itself (reportSession).
    const isBusy = (phase: unknown) => phase === "working" || phase === "busy" || phase === "active";
    const works = (snapshot: unknown, owner: string): boolean => {
      const board = snapshot as { tasks?: { id?: string; phase?: string }[]; sessions?: { id?: string; role?: string; task_id?: string; phase?: string }[]; ceo_session?: string };
      if (!owner) return isBusy(board.sessions?.find((each) => each.id === board.ceo_session || each.role === "ceo")?.phase);
      if (isBusy(board.tasks?.find((each) => each.id === owner)?.phase)) return true;
      return isBusy(board.sessions?.find((each) => each.task_id === owner)?.phase);
    };
    const newestOf = (page: unknown): number => {
      const held = page as { messages?: { seq?: number }[] };
      return (held.messages ?? []).reduce((newest, message) => Math.max(newest, message.seq ?? 0), 0);
    };
    class Stream extends EventTarget {
      static CONNECTING = 0; static OPEN = 1; static CLOSED = 2;
      onerror: (() => void) | null = null;
      readyState = 1;
      private publish = (event: Event) => { if (event instanceof CustomEvent) this.dispatchEvent(new MessageEvent("snapshot", { data: JSON.stringify(event.detail) })); };
      // A fixture-board-error event fails the board's own stream, as a
      // dropped connection does, which the board opens again.
      private fail = () => this.onerror?.();
      alive: ReturnType<typeof setInterval> | undefined;
      // The conversation this stream last served and the newest message in
      // it, the session event's head, and the owner the session event is for.
      private held = messages as { conversation?: string };
      private newest = 0;
      private owner = "";
      private snapshot: unknown = data;
      // What the terminal's screen last said of its harness, which decides
      // the turn over what the snapshot says once it has said anything.
      private isScreenWorking: boolean | undefined;
      private update = (event: Event) => {
        if (!(event instanceof CustomEvent)) return;
        const { type, data: sent } = event.detail as { type: string; data: unknown };
        this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(sent) }));
        if (type !== "page" && type !== "messages") return;
        if (type === "page") this.held = sent as { conversation?: string };
        this.newest = Math.max(this.newest, newestOf(sent));
        this.saySession();
      };
      private heard = (event: Event) => {
        if (!(event instanceof CustomEvent)) return;
        if ("isWorking" in event.detail) this.isScreenWorking = Boolean(event.detail.isWorking);
        else this.snapshot = event.detail;
        this.saySession();
      };
      // saySession sends what the fleet's stream says of the session: the
      // conversation it serves, whether its newest turn runs or ended, and the
      // newest message the stream holds, which a view that has drawn less than
      // is behind.
      private saySession = () => {
        // Either the screen or the snapshot may say the session works, as the
        // board's own reading of a session does, and either alone is enough,
        // while no test has said what the stream reports.
        const reported = (window as { fixtureReport?: SessionReported }).fixtureReport ?? {};
        const state = reported.state ?? (this.isScreenWorking || works(this.snapshot, this.owner) ? "running" : "ended");
        this.dispatchEvent(new MessageEvent("session", { data: JSON.stringify({ conversation: this.held.conversation, turn: "", state, why: "", newest: this.newest, head: this.newest, stale: reported.stale, problem: reported.problem }) }));
      };
      constructor(address: string | URL) {
        super();
        const url = new URL(address, location.href);
        if (url.pathname === "/api/messages") {
          this.owner = url.searchParams.get("task") ?? "";
          window.addEventListener("fixture-messages", this.update);
          window.addEventListener("fixture-session", this.heard);
          window.addEventListener("fixture-snapshot", this.heard);
          window.addEventListener("fixture-report", this.saySession);
          // A message stream says alive every five seconds, as the
          // supervisor's does while it has nothing to send.
          this.alive = setInterval(() => this.dispatchEvent(new MessageEvent("alive", { data: "{}" })), 5000);
          // A test that holds the session's messages back (holdMessages)
          // lets them through with a fixture-release-messages event.
          const first = () => {
            this.held = messages as { conversation?: string };
            this.newest = newestOf(messages);
            this.dispatchEvent(new MessageEvent("page", { data: JSON.stringify(messages) }));
            this.saySession();
          };
          if ((window as { fixtureHoldsMessages?: boolean }).fixtureHoldsMessages) window.addEventListener("fixture-release-messages", first, { once: true });
          else setTimeout(first);
          return;
        }
        window.addEventListener("fixture-snapshot", this.publish);
        window.addEventListener("fixture-board-error", this.fail);
        setTimeout(() => this.dispatchEvent(new MessageEvent("snapshot", { data: JSON.stringify(data) })));
      }
      close() {
        this.readyState = 2;
        window.removeEventListener("fixture-snapshot", this.publish);
        window.removeEventListener("fixture-board-error", this.fail);
        window.removeEventListener("fixture-snapshot", this.heard);
        window.removeEventListener("fixture-session", this.heard);
        window.removeEventListener("fixture-report", this.saySession);
        window.removeEventListener("fixture-messages", this.update);
        clearInterval(this.alive);
      }
    }
    Object.defineProperty(window, "EventSource", { value: Stream });
  }, { data: first, messages });
  await page.route("**/api/**", (route) => route.fulfill({ status: 404, json: { error: "No fixture for this resource" } }));
  await page.route("**/api/dictation/warm", (route) => route.fulfill({ status: 202 }));
  await page.route("**/api/dictation", (route) => route.request().method() === "GET" ? route.fulfill({ json: { engine: "test-model", state: "ready" } }) : route.fulfill({ json: { text: heard, engine: "test-model" } }));
  // What each terminal printed, by its address, which a view that connects to
  // it again replays as its history before the repaint, as the supervisor's
  // relay does.
  const histories = new Map<string, Buffer>();
  await page.routeWebSocket("**/api/terminal/native?*", (socket) => {
    relay.views++;
    relay.addresses.push(socket.url());
    if (!histories.has(socket.url())) histories.set(socket.url(), Buffer.from("\x1b[?2004h" + output));
    const isGoblin = new URL(socket.url()).searchParams.get("task") === GOBLIN.id;
    let submission = ""
    // Whether keys were typed since the relay took that submission.
    let isTyped = false
    const print = (text: string) => {
      const bytes = Buffer.from(text);
      histories.set(socket.url(), Buffer.concat([histories.get(socket.url()) ?? Buffer.alloc(0), bytes]));
      socket.send(bytes);
    };
    const spoke = {
      say: (message: object) => {
        if ("type" in message && message.type === "held") holds.set(socket.url(), message);
        // The screen says whether the harness works, which the fake session
        // stream reports as the turn's state, as the supervisor does.
        if ("type" in message && message.type === "screen" && "working" in message) {
          void page.evaluate((isWorking) => window.dispatchEvent(new CustomEvent("fixture-session", { detail: { isWorking } })), (message as { working: boolean }).working);
        }
        socket.send(JSON.stringify("type" in message && message.type === "screen" ? { submission, ...message } : message));
      },
      drop: () => socket.close({ code: 1001 }),
      end: () => socket.close({ code: 1000, reason: "No terminal is running for this task." }),
      write: print,
    };
    // The relay speaks for the goblin's terminal, whichever view of it
    // connected last, and for another's only while its own has not connected.
    if (isGoblin || !goblinSpoke) Object.assign(relay, spoke);
    if (isGoblin) goblinSpoke = true;
    const whole = () => {
      const history = histories.get(socket.url()) ?? Buffer.alloc(0);
      socket.send(JSON.stringify({ type: "history", bytes: history.length }));
      if (history.length) socket.send(history);
      if (holds.has(socket.url())) socket.send(JSON.stringify(holds.get(socket.url())));
    };
    relay.refuse = () => { isRefused = true; };
    relay.accept = () => { isRefused = false; };
    if (isGoblin && isRefused) { socket.close({ code: 1001 }); return; }
    whole();
    socket.onClose(() => relay.closed.push(socket.url()));
    socket.onMessage((data) => {
      if (typeof data !== "string") {
        if (relay.shouldDropTyping) return;
        const text = data.toString("utf8");
        relay.typed.push(text);
        relay.inputs.push({ address: socket.url(), text });
        isTyped = true;
        return;
      }
      const sent: unknown = JSON.parse(data);
      if (typeof sent === "object" && sent !== null && "type" in sent && sent.type === "ack" && "bytes" in sent && typeof sent.bytes === "number") {
        relay.acknowledged.push({ address: socket.url(), bytes: sent.bytes });
        return;
      }
      if (typeof sent === "object" && sent !== null && "type" in sent && sent.type === "submit" && "submission" in sent && typeof sent.submission === "string") {
        if (relay.shouldDropTyping) return
        submission = sent.submission
        isTyped = false
        relay.submissions.push(submission)
        return
      }
      if (typeof sent === "object" && sent !== null && "type" in sent && sent.type === "enter" && "submission" in sent && typeof sent.submission === "string" && "text" in sent && typeof sent.text === "string") {
        relay.enters.push({ submission: sent.submission, text: sent.text });
        waiting.push({ socket, submission: sent.submission, isTyped: sent.submission === submission && isTyped });
        return;
      }
      if (typeof sent !== "object" || sent === null || !("type" in sent) || sent.type !== "resize" || !("cols" in sent) || !("rows" in sent)) return;
      const size = { cols: Number(sent.cols), rows: Number(sent.rows) };
      relay.resizes.push(size);
      socket.send(JSON.stringify({ type: "size", ...size }));
      // A program that turned bracketed paste on, as Claude Code does.
      if (shouldRepaint) print("\x1b[?2004h" + output);
    });
  });
  await page.goto("/");
  // The board has drawn its first snapshot: its columns, or Home's row of the
  // CEO, the view it opens on, for a test that keeps it there (opensOnBoard),
  // or a phone's top bar with the CEO in it.
  await expect(page.locator(".board-column, .home-crew, .topbar.phone-bar").first()).toBeVisible();
  return relay;
}

export const card = (page: Page, name: string) => page.locator(".task-board .task-card-shell").filter({ hasText: name }).locator(".task-card");
export const box = (page: Page, name = NAME) => page.getByRole("region", { name: "Messages to " + name });
export const field = (page: Page, name = NAME) => box(page, name).getByRole("textbox", { name: "Message " + name });
export const send = (page: Page, name = NAME) => box(page, name).getByRole("button", { name: "Send", exact: true });
export const typed = (relay: Relay) => relay.typed.join("");
// asks is what the harness's own screen asks, drawn in the conversation (#2223).
export const asks = (page: Page, name = NAME) => page.getByRole("group", { name: name + " asks", exact: true });
// pressRow presses a control of the panel's header row: its icon button,
// named label, while the row has room for it, or its item, named name, in the
// row's More once it has not.
export async function pressRow(page: Page, label: string, name: string) {
  const row = page.locator(".context-pane .panel-top");
  const button = row.getByRole("button", { name: label, exact: true });
  if (await button.count()) return button.click();
  await row.getByRole("button", { name: "More", exact: true }).click();
  await row.getByRole("menuitem", { name, exact: true }).click();
}
// pickStyle chooses a chat style, Modern chat or Terminal, in the menu the
// session's picture in the panel's header opens.
export async function pickStyle(page: Page, name: "Modern chat" | "Terminal") {
  const header = page.locator(".context-pane .panel-header");
  await header.getByRole("button", { name: "Chat style", exact: true }).click();
  await header.getByRole("menuitemradio", { name, exact: true }).click();
}

// openGoblin opens Zeke's panel from his card on his messages, with his
// terminal whole behind them.
export async function openGoblin(page: Page) {
  await card(page, NAME).click();
  await expect(page.locator("#panel-title")).toHaveText(NAME);
  await expect(page.getByRole("region", { name: "Messages", exact: true })).toBeVisible();
  await expect(page.locator(".terminal-view:not(.staged)")).toHaveCount(1);
}

// holdMessages keeps every session's first page of messages back, so its view
// stays connecting until releaseMessages lets it through.
export async function holdMessages(page: Page) {
  await page.addInitScript(() => { (window as { fixtureHoldsMessages?: boolean }).fixtureHoldsMessages = true; });
}

export async function releaseMessages(page: Page) {
  await page.evaluate(() => window.dispatchEvent(new CustomEvent("fixture-release-messages")));
}

// reportSession says what the fleet's stream reports of each session from now
// on, whatever its terminal's screen or the board's snapshot say, as the
// supervisor's session event does, and each open message stream says it.
export async function reportSession(page: Page, reported: SessionReported) {
  await page.evaluate((detail) => {
    Object.assign(window, { fixtureReport: detail });
    window.dispatchEvent(new CustomEvent("fixture-report"));
  }, reported);
}
