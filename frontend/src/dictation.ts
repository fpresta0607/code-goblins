// Push-to-talk dictation into a terminal: holding Ctrl+Shift+Space listens
// through a recognizer, and releasing it types what was heard into the
// terminal that has the keyboard, as one line the Overlord sends with Enter.
// The recognizer is the board's own, which hands the sound to the supervisor
// on this machine (localDictation.ts), or the browser's when he turns that on.

import { TOUCH_SCREEN } from "./small-screen.ts";

export interface Recognizer {
  continuous: boolean;
  interimResults: boolean;
  lang: string;
  // onstart is told once the recognizer listens, which a recording that
  // reaches back to the press takes a moment to begin.
  onstart: (() => void) | null;
  onresult: ((event: { resultIndex: number; results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null;
  // message, when a recognizer gives one, is the note to show as it is.
  onerror: ((event: { error: string; message?: string }) => void) | null;
  onend: (() => void) | null;
  // start listens to the track given, from since, the performance.now() time
  // the keys went down, as far back as the track's capture still holds, or
  // opens its own microphone without one.
  start(track?: MediaStreamTrack, since?: number): void;
  stop(): void;
  abort(): void;
}

type RecognizerClass = new () => Recognizer;

export function speechRecognition(): RecognizerClass | null {
  const scope = window as unknown as { SpeechRecognition?: RecognizerClass; webkitSpeechRecognition?: RecognizerClass };
  return scope.SpeechRecognition || scope.webkitSpeechRecognition || null;
}

// dictationKey says what a key event means for dictation: whether it starts
// or stops listening, and whether the terminal must not see it. Releasing
// Ctrl or Shift first also stops, and that release still reaches the terminal.
export function dictationKey(event: { type: string; code: string; key: string; ctrlKey: boolean; shiftKey: boolean; altKey: boolean; metaKey: boolean; repeat: boolean }): { action: "start" | "stop" | null; swallow: boolean } | null {
  if (event.code === "Space" && event.ctrlKey && event.shiftKey && !event.altKey && !event.metaKey) {
    if (event.type === "keydown") return { action: event.repeat ? null : "start", swallow: true };
    if (event.type === "keyup") return { action: "stop", swallow: true };
    return { action: null, swallow: true };
  }
  if (event.type === "keyup" && (event.code === "Space" || event.key === "Control" || event.key === "Shift")) return { action: "stop", swallow: false };
  return null;
}

// spoken joins the phrases heard into one line of words; a line break would
// press Enter in the terminal.
export function spoken(phrases: string[]): string {
  return phrases.join(" ").replace(/\s+/g, " ").trim();
}

// steps is a note that tells him what to do: what happened, then each step
// numbered on a line of its own, never one block of text (the Overlord,
// 2026-12-03: "make sure command cards with [instructions] come in steps not
// block of text always").
export function steps(what: string, ...lines: string[]): string {
  return [what, ...lines.map((line, index) => `${index + 1}. ${line}`)].join("\n");
}

// Where the board is worked: at a desk with keys, in a phone's browser, or
// as the app a phone added to its Home Screen, which has no address bar
// (#3322).
export type Device = "desk" | "phone browser" | "phone app";

// again is the step that dictates once more: a tap of the microphone on a
// phone, which has no keys to hold (#3322), and the keys at a desk.
function again(device: Device): string {
  return device === "desk" ? "Hold Ctrl+Shift+Space again." : "Tap the microphone again.";
}

// device says where the page is worked. Under the unit tests there is no
// window at all.
export function device(): Device {
  if (typeof window === "undefined" || !window.matchMedia(TOUCH_SCREEN).matches) return "desk";
  const isApp = window.matchMedia("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone === true;
  return isApp ? "phone app" : "phone browser";
}

// blocked says where to allow the microphone the browser refused. A phone's
// Home Screen app has no site settings to open, and an iPhone keeps a
// refusal there until the app is opened again, when it asks once more.
function blocked(device: Device): string {
  if (device === "phone app") return steps("The phone did not let the Code Goblins app use the microphone.", "Open the phone's app switcher.", "Swipe Code Goblins away to close it.", "Open Code Goblins again from your Home Screen.", "Tap the microphone, then choose Allow when the phone asks.");
  if (device === "phone browser") return steps("The microphone is blocked for the board.", "Open the browser's settings for this website.", "Set Microphone to Allow.", again(device));
  return steps("The microphone is blocked for the board.", "Click the site icon at the left of the address bar.", "Set Microphone to Allow.", again(device));
}

export function dictationProblem(error: string, where: Device = "desk"): string {
  switch (error) {
    case "aborted": return "";
    case "not-allowed":
    case "service-not-allowed": return blocked(where);
    case "audio-capture": return "No microphone was found.";
    case "network": return "Speech recognition in this browser needs a network connection.";
    case "no-speech": return "Nothing was heard.";
    default: return "Dictation stopped: " + error + ".";
  }
}

// problem is a note for the Overlord, about his microphone or a dictation
// that heard nothing, and failed is a dictation whose words could not be had,
// which goes to the CEO rather than onto the board.
// heard's isSent says the dictation was stopped to send its words, as a
// second tap of a touch screen's microphone does.
export interface DictationEvents { heard: (text: string, isSent: boolean) => void; listening: (on: boolean) => void; problem: (note: string) => void; failed: (reason: string) => void; pending?: (hasPending: boolean) => void }

// A Capture is one hold's use of the microphone: its track, which the
// recognizer listens to, how loud it is right now, which the voice bubble's
// waveform shows, and close, which hands it back once the hold is over.
// Nothing else reads, keeps or sends its audio.
export interface Capture { track: MediaStreamTrack; level: () => number; close: () => void }

// inDesktopApp says whether the page runs in the desktop app, whose WebView2
// puts its own object in the page as chrome.webview, which no browser tab has.
// Under the unit tests there is no window at all.
export function inDesktopApp(): boolean {
  return typeof window !== "undefined" && !!(window as unknown as { chrome?: { webview?: unknown } }).chrome?.webview;
}

// microphoneProblem explains a microphone that could not be opened, by the
// error's name and what the browser says of the page's microphone since. The
// desktop app's WebView2 grants the page every permission itself, so a
// microphone refused there was refused by Windows, which is where it is
// allowed again. A browser tab's is blocked only where the browser denies it:
// one it would still ask for had its question closed unanswered, and one it
// grants was kept from the browser by Windows.
export function microphoneProblem(name: string, app: boolean, permission: PermissionState, where: Device = "desk"): string {
  if (name === "NotAllowedError" || name === "SecurityError") {
    if (app) return steps("The microphone is blocked for Code Goblins by Windows.", "Open Windows Settings > Privacy & security > Microphone.", "Turn on Microphone access and Let desktop apps access your microphone.", again("desk"));
    // An iPhone says prompt of every site left on Ask, so on a phone what
    // the browser says of the microphone cannot tell a question closed
    // unanswered from a refusal, and the note says where to allow it.
    if (where !== "desk") return blocked(where);
    if (permission === "prompt") return steps("The browser's question about the microphone closed before it was answered.", again("desk"), "Choose Allow when the browser asks.");
    if (permission === "granted") return steps("Windows keeps the browser from the microphone.", "Open Windows Settings > Privacy & security > Microphone.", "Turn on Microphone access and Let desktop apps access your microphone.", again("desk"));
    return dictationProblem("not-allowed");
  }
  if (name === "NotFoundError" || name === "NotReadableError") return dictationProblem("audio-capture");
  return "Dictation stopped: the microphone could not be opened.";
}

// microphonePermission is what the browser says of the page's microphone. A
// browser that cannot say, having no microphone permission to query, is taken
// to deny it, as one that refused without asking does.
async function microphonePermission(): Promise<PermissionState> {
  try {
    return (await navigator.permissions.query({ name: "microphone" as PermissionName })).state;
  } catch {
    return "denied";
  }
}

async function captureProblem(error: unknown): Promise<string> {
  return microphoneProblem(error instanceof Error ? error.name : "", inDesktopApp(), await microphonePermission(), device());
}

const RECOGNITION_MS = 120_000;

// A recognizer handed the microphone listens within moments. One that does
// not by then cannot record, and the CEO is told.
const LISTEN_MS = 5000;

// A browser's recognizer ends by itself after a stretch of silence, or once it
// has listened a good while, and one that listened at least this long is
// started again while the keys are held. One that ends sooner cannot listen,
// and starting it again would only spin.
const SEGMENT_LEAST_MS = 1000;

// A Hold is one press of the keys until their release: the recognizer hearing
// it now, the phrases heard in it so far, and its words once it is over.
interface Hold {
  recognizer: Recognizer;
  phrases: string[];
  // null means recognition is unfinished.
  text: string | null;
  isListening: boolean;
  // When its recognizer was started, in ms.
  since: number;
  // When the keys went down, as performance.now() tells time.
  pressed: number;
  // Whether it was stopped to send its words.
  isSent: boolean;
  timer?: ReturnType<typeof setTimeout>;
}

// deafen stops a recognizer's events from reaching anyone.
function deafen(recognizer: Recognizer): void {
  recognizer.onstart = null;
  recognizer.onresult = null;
  recognizer.onerror = null;
  recognizer.onend = null;
}

export class Dictation {
  private readonly events: DictationEvents;
  private readonly recognition: () => RecognizerClass;
  private readonly lang: string;
  private readonly microphone: (() => Promise<Capture>) | null;
  // The hold whose keys are down, and the one pressed last.
  private hold: Hold | null = null;
  private latest: Hold | null = null;
  private capture: Capture | null = null;
  // The holds whose words are not typed yet, in capture order.
  private readonly pending = new Set<Hold>();

  // With a microphone, the recognizer listens to the track that microphone
  // opens, so the waveform and the words come from one capture.
  constructor(events: DictationEvents, recognition: () => RecognizerClass, lang: string, microphone: (() => Promise<Capture>) | null = null) {
    this.events = events;
    this.recognition = recognition;
    this.lang = lang;
    this.microphone = microphone;
  }

  // start listens from at, when the keys went down. The bubble says so on that
  // same press, while the microphone opens: what is said from the press is
  // recorded, as far back as the microphone was open.
  start(at = performance.now()): void {
    if (this.hold) return;
    const hold: Hold = { recognizer: new (this.recognition())(), phrases: [], text: null, isListening: false, since: 0, pressed: at, isSent: false };
    this.attend(hold);
    this.pending.add(hold);
    this.events.pending?.(true);
    this.hold = this.latest = hold;
    this.events.problem("");
    this.events.listening(true);
    if (!this.microphone) { this.begin(hold); return; }
    this.microphone().then((capture) => {
      // Released or closed while the microphone opened: hand it back.
      if (this.hold !== hold) { capture.close(); return; }
      this.capture = capture;
      this.begin(hold);
    }, (error: unknown) => {
      if (this.hold !== hold) return;
      this.finish(hold, "");
      // A later press says its own.
      void captureProblem(error).then((note) => { if (this.latest === hold) this.events.problem(note); });
    });
  }

  // attend sets hold's recognizer up and hears its events. A hold whose
  // recognizer never comes to listen recorded nothing, so nothing is said of
  // it.
  private attend(hold: Hold): void {
    const recognizer = hold.recognizer;
    recognizer.continuous = true;
    recognizer.interimResults = false;
    recognizer.lang = this.lang;
    recognizer.onstart = () => {
      // A hold already listening goes on under a recognizer started again.
      if (hold.isListening) return;
      hold.isListening = true;
      clearTimeout(hold.timer);
    };
    // Without interim results every result the browser sends is final.
    recognizer.onresult = (event) => {
      for (let i = event.resultIndex; i < event.results.length; i++) hold.phrases.push(event.results[i][0].transcript);
    };
    recognizer.onerror = (event) => {
      // Silence is no failure. The recognizer's end follows it, and says what
      // the hold came to.
      if (event.error === "no-speech") return;
      if (event.error === "supervisor" || event.error === "unheard") this.events.failed(event.message || event.error);
      else {
        const note = event.message || dictationProblem(event.error, device());
        if (note) this.events.problem(note);
      }
      this.finish(hold, "");
    };
    recognizer.onend = () => {
      // Ended while the keys are held: the hold goes on, on a recognizer of
      // its own.
      if (this.hold === hold && hold.isListening && Date.now() - hold.since >= SEGMENT_LEAST_MS) {
        deafen(recognizer);
        hold.recognizer = new (this.recognition())();
        this.attend(hold);
        this.begin(hold);
        return;
      }
      const text = spoken(hold.phrases);
      // A hold that listened and heard no words says so once, unless he is
      // dictating again already, when the note would read as being about
      // the hold he is in.
      if (!text && hold.isListening && this.latest === hold) this.events.problem(dictationProblem("no-speech"));
      this.finish(hold, text);
    };
  }

  private finish(hold: Hold, text: string): void {
    if (!this.pending.has(hold) || hold.text !== null) return;
    hold.text = text;
    clearTimeout(hold.timer);
    deafen(hold.recognizer);
    if (this.hold === hold) {
      this.hold = null;
      this.release();
      this.events.listening(false);
    }
    for (const prior of this.pending) {
      if (prior.text === null) break;
      this.pending.delete(prior);
      if (prior.text) this.events.heard(prior.text, prior.isSent);
    }
    this.events.pending?.(this.pending.size > 0);
  }

  // begin starts hold's recognizer, on the microphone's track when one is
  // open.
  private begin(hold: Hold): void {
    hold.since = Date.now();
    if (!hold.isListening) {
      hold.timer = setTimeout(() => {
        this.events.failed("Dictation did not begin recording within 5 seconds of the microphone opening, so nothing was typed.");
        this.finish(hold, "");
        hold.recognizer.abort();
      }, LISTEN_MS);
    }
    const recognizer = hold.recognizer, track = this.capture?.track;
    if (!track) recognizer.start();
    else {
      try {
        recognizer.start(track, hold.pressed);
      } catch (error) {
        // A recognizer that cannot take a track opens its own microphone, so
        // this hold hands this one back and shows no level.
        if (!(error instanceof TypeError)) throw error;
        this.release();
        recognizer.start();
      }
    }
  }

  private release(): void {
    this.capture?.close();
    this.capture = null;
  }

  // level is how loud the microphone is while listening, from 0 to 1.
  level(): number {
    return this.capture?.level() ?? 0;
  }

  // isListening says whether a dictation listens now, from its start to its
  // stop.
  get isListening(): boolean {
    return this.hold !== null;
  }

  // stop ends the listening at once: the bubble goes idle and the hold hands
  // the microphone back. The recognizer has what was said by then and its
  // words are typed in capture order, so the next dictation can start
  // meanwhile; with isSent they are sent once typed.
  stop(isSent = false): void {
    const hold = this.hold;
    if (!hold) return;
    hold.isSent = isSent;
    this.hold = null;
    this.events.listening(false);
    // Released before anything recorded, as before the microphone opened:
    // nothing reached it, so nothing is asked or told of it.
    if (!hold.isListening) {
      this.release();
      this.finish(hold, "");
      hold.recognizer.abort();
      return;
    }
    hold.recognizer.stop();
    this.release();
    if (hold.text === null) {
      hold.timer = setTimeout(() => {
        if (hold.text !== null) return;
        this.events.failed("Dictation did not finish within 120 seconds of the keys being let go, so its words were not typed.");
        this.finish(hold, "");
        hold.recognizer.abort();
      }, RECOGNITION_MS);
    }
  }

  // cancel ends a hold that was a click rather than a dictation, as a quick
  // press of a message box's microphone is: the microphone is handed back and
  // nothing the hold heard is asked for, typed or told of.
  cancel(): void {
    const hold = this.hold;
    if (!hold) return;
    this.hold = null;
    this.events.listening(false);
    this.release();
    this.finish(hold, "");
    hold.recognizer.abort();
  }

  // dispose stops listening without typing anything, for a terminal going
  // away or a box clearing its message, and drops the words still on their
  // way.
  dispose(): void {
    this.hold = this.latest = null;
    this.release();
    for (const hold of this.pending) {
      clearTimeout(hold.timer);
      deafen(hold.recognizer);
      if (hold.text === null) hold.recognizer.abort();
    }
    this.pending.clear();
    this.events.pending?.(false);
  }
}
