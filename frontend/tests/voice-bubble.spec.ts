import { rmSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { expect, ORIGIN, servePages, test, type Page, type Request, type Route } from "./site";

// Chromium's fake microphone (periodic beeps) stands in for the Overlord's. The
// supervisor's speech model is a route that keeps each sound it is posted and
// answers one phrase; the browser's speech service is a recognizer that records
// the track it is given and hears another phrase when released, so a test can
// tell which of the two typed.
test.use({
  permissions: ["microphone", "clipboard-read", "clipboard-write"],
  launchOptions: { ignoreDefaultArgs: ["--hide-scrollbars"], args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream", "--autoplay-policy=no-user-gesture-required"] },
});

declare global {
  interface Window {
    voiceProbe?: { captures: MediaStreamTrack[]; started: unknown[]; frames: number; replies: number; recognitions: { hear: (words: string) => void; silence: () => void }[]; firstFrame?: string };
    voiceSignal?: { context: AudioContext; gain: GainNode };
    // How long the phrase said from the next press lasts, in seconds.
    voicePhrase?: number;
    voiceContexts?: AudioContext[];
  }
}

// isListening says the voice dock tells a screen reader it listens in one
// plain word and draws no words for which engine listens beside the bubble
// (the Overlord's mobile corrections, 2026-11-04: remove the visible
// "Listening with ... on this PC"); the list's foot still names it.
async function isListening(page: Page): Promise<void> {
  await expect(page.locator(".voice-dock").getByRole("status")).toHaveText("Listening");
  await expect(page.locator(".voice-dock").getByRole("status")).toHaveClass(/(^| )sr-only( |$)/);
  expect(await page.locator(".voice-dock").innerText()).not.toMatch(/Listening with|on this PC|speech recognition/);
}

// The microphone glyph the idle bubble shows, as the page draws it.
const MICROPHONE = "M12 3.5a3 3 0 0 0-3 3v5a3 3 0 0 0 6 0v-5a3 3 0 0 0-3-3ZM5.5 11a6.5 6.5 0 0 0 13 0M12 17.5V21M8.5 21h7";

// What a supervisor that still served the old SIQspeak endpoint would answer.
// The board must never ask it.
const OLD_VOICE_REPLY = { state: "running", entries: [{ text: "Show me what needs my attention.", timestamp: "2026-09-29T12:45:00", time_epoch: 1790000700 }], has_skipped: false };

// A sound the page posted to the supervisor, as its WAV header and samples
// say, when, how many seconds pass in it before anything loud, and how many
// of its seconds are loud, judged by each 10 ms as the board judges speech.
interface Posted { token: string; type: string; tags: string; channels: number; rate: number; bits: number; samples: number; peak: number; lead: number; loud: number; at: number }

function posted(body: Buffer, headers: Record<string, string>): Posted {
  let peak = 0, lead = -1, loud = 0;
  const rate = body.readUInt32LE(24), frame = rate / 100;
  for (let at = 44; at + 1 < body.length; at += 2) {
    peak = Math.max(peak, Math.abs(body.readInt16LE(at)));
    if (lead < 0 && Math.abs(body.readInt16LE(at)) > 3000) lead = (at - 44) / 2 / rate;
  }
  for (let start = 44; start + frame * 2 <= body.length; start += frame * 2) {
    let sum = 0;
    for (let at = start; at < start + frame * 2; at += 2) sum += (body.readInt16LE(at) / 32768) ** 2;
    if (Math.sqrt(sum / frame) >= .01) loud += .01;
  }
  return {
    token: headers["x-ceo-token"] || "", type: headers["content-type"] || "",
    tags: [0, 8, 12, 36].map((at) => body.toString("latin1", at, at + 4)).join(" "),
    channels: body.readUInt16LE(22), rate, bits: body.readUInt16LE(34), samples: (body.length - 44) / 2, peak, lead, loud, at: Date.now(),
  };
}

// With app the page is as the desktop window shows it: WebView2's own page
// object is there, and the window has taken the browser's recognizer away.
// With browser the Overlord has turned the browser's speech recognition on,
// and with refusal the supervisor refuses every dictation in those words.
// With status the supervisor answers what it says of its speech model from
// that, read at each ask, in place of always ready.
// With words the supervisor answers each sound posted with what words says
// for how many came before it.
async function openPane(page: Page, { hint = false, dictations = [] as { text: string; at: number }[], panes = 1, app = false, browser = false, refusal = "", replies = null as Route[] | null, status = null as (() => { state: string; note?: string }) | null, words = null as ((count: number) => string) | null } = {}) {
  const asked: string[] = [], posts: Posted[] = [];
  // The supervisor's one list of recent dictations, newest first.
  const kept = [...dictations];
  await page.route("**/api/dictations", (route) => {
    const request = route.request();
    if (request.method() === "POST") kept.unshift({ text: (request.postDataJSON() as { text: string }).text, at: Date.now() });
    return route.fulfill({ json: { messages: kept.slice(0, 10) } });
  });
  await page.route("**/api/voice", (route) => { asked.push(route.request().url()); return route.fulfill({ json: OLD_VOICE_REPLY }); });
  // The supervisor accepts the warming a dictation begins with and answers at once.
  await page.route("**/api/dictation/warm", (route) => route.fulfill({ status: 202 }));
  await page.route("**/api/dictation", (route) => {
    const request = route.request();
    if (request.method() === "GET") return route.fulfill({ json: { engine: "test-model", ...(status ? status() : { state: "ready" }) } });
    posts.push(posted(request.postDataBuffer()!, request.headers()));
    if (replies) { replies.push(route); return; }
    return refusal ? route.fulfill({ status: 503, json: { error: refusal } }) : route.fulfill({ json: { text: words ? words(posts.length - 1) : "ship the voice bubble", engine: "test-model" } });
  });
  await page.addInitScript(({ hint, app, browser, is_held }) => {
    if (!hint) localStorage.setItem("ceo-voice-hint-v1", "dismissed");
    if (browser) localStorage.setItem("ceo-dictation-browser-v1", "on");
    const probe = { captures: [] as MediaStreamTrack[], started: [] as unknown[], frames: 0, replies: 0, recognitions: [] as { hear: (words: string) => void; silence: () => void }[] };
    window.voiceProbe = probe;
    if (is_held) {
      const fetch = window.fetch.bind(window);
      window.fetch = async (input, init) => {
        const response = await fetch(input, init);
        if (input === "/api/dictation" && init?.method === "POST") {
          const json = response.json.bind(response);
          response.json = async () => { const value: unknown = await json(); probe.replies++; return value; };
        }
        return response;
      };
    }
    const capture = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
    navigator.mediaDevices.getUserMedia = async (constraints) => {
      const stream = await capture(constraints);
      probe.captures.push(stream.getAudioTracks()[0]);
      return stream;
    };
    const frame = window.requestAnimationFrame.bind(window);
    window.requestAnimationFrame = (callback) => { probe.frames++; return frame(callback); };
    class Recognition {
      continuous = false; interimResults = true; lang = "";
      onstart: (() => void) | null = null;
      onresult: ((event: { resultIndex: number; results: { transcript: string }[][] }) => void) | null = null;
      onerror: ((event: { error: string }) => void) | null = null;
      onend: (() => void) | null = null;
      private live = false;
      start(track?: unknown) { probe.started.push(track); probe.recognitions.push(this); this.live = true; this.onstart?.(); }
      stop() { if (!this.live) return; this.live = false; this.hear("heard by the browser"); this.onend?.(); }
      abort() { this.live = false; this.onend?.(); }
      hear(words: string) { this.onresult?.({ resultIndex: 0, results: [[{ transcript: words }]] }); }
      // After a stretch of silence the browser's recognizer gives up by
      // itself: a no-speech error, then its end.
      silence() { this.live = false; this.onerror?.({ error: "no-speech" }); this.onend?.(); }
    }
    if (!app) { Object.defineProperty(window, "SpeechRecognition", { configurable: true, value: Recognition }); return; }
    const host = window as unknown as { chrome?: object };
    host.chrome = { ...host.chrome, webview: { postMessage: () => {} } };
    for (const name of ["SpeechRecognition", "webkitSpeechRecognition"]) Object.defineProperty(window, name, { configurable: true, writable: true, value: undefined });
  }, { hint, app, browser, is_held: replies !== null });
  await page.goto("/tests/fixtures/voice-bubble.html" + (panes === 2 ? "?panes=2" : ""));
  return { bubble: page.locator(".voice-bubble"), pane: page.getByRole("region", { name: "Goblin terminal" }), asked, posts, kept };
}

// Everything a person can read on the page: its text, tooltips and labels.
const readable = (page: Page) => page.evaluate(() => [document.body.innerText,
  ...[...document.querySelectorAll("[data-tip], [aria-label], [title]")].flatMap((element) => ["data-tip", "aria-label", "title"].map((name) => element.getAttribute(name) || ""))].join("\n"));

async function holdShortcut(page: Page, ms: number) {
  await page.getByRole("textbox", { name: "Terminal input" }).focus();
  await page.keyboard.down("Control");
  await page.keyboard.down("Shift");
  await page.keyboard.down("Space");
  await page.waitForTimeout(ms);
}
async function releaseShortcut(page: Page) {
  await page.keyboard.up("Space");
  await page.keyboard.up("Shift");
  await page.keyboard.up("Control");
}

// dictate holds the shortcut until the microphone is open, which takes a busy
// machine longer than a short hold at the first press, speaks for ms and lets
// go.
async function dictate(page: Page, ms = 1200) {
  await holdShortcut(page, 0);
  await expect(page.locator(".voice-bubble")).toHaveClass(/recording/);
  await expect.poll(() => page.evaluate(() => window.voiceProbe!.captures.at(-1)?.readyState)).toBe("live");
  await page.waitForTimeout(ms);
  await releaseShortcut(page);
}

// recording waits until the bubble's bars move with the voice, which they do
// only once the recorder hears the microphone: the bubble itself listens from
// the press, before either is ready.
async function recording(page: Page) {
  await page.waitForFunction(() => [...document.querySelectorAll(".voice-bubble .voice-bars span")].some((bar) => new DOMMatrix(getComputedStyle(bar).transform).d > .2));
}

// The microphone tracks the page opened, oldest first, each live or ended.
const microphones = (page: Page) => page.evaluate(() => window.voiceProbe!.captures.map((track) => track.readyState));

test("overlapping dictations reach the same terminal in capture order", async ({ page }) => {
  const replies: Route[] = [];
  const { bubble, posts } = await openPane(page, { app: true, replies });
  for (const count of [1, 2]) {
    await dictate(page);
    await expect(bubble).not.toHaveClass(/recording/);
    await expect.poll(() => replies.length).toBe(count);
  }
  expect(await microphones(page), "both presses record through the one microphone the first opened").toEqual(["live"]);
  await replies[1].fulfill({ json: { text: "then run the tests" } });
  await expect.poll(() => page.evaluate(() => window.voiceProbe!.replies)).toBe(1);
  await expect.poll(() => page.locator("output").textContent()).toBe("");
  await replies[0].fulfill({ json: { text: "open the\npull request" } });
  await expect.poll(() => page.locator("output").textContent()).toBe("open the pull request\n then run the tests");
  expect(posts).toHaveLength(2);
  await expect(page.getByRole("textbox", { name: "Terminal input" })).toHaveValue("");
  await bubble.click();
  await expect(page.getByRole("dialog", { name: "Recent messages" }).locator(".voice-text")).toHaveText(["then run the tests", "open the pull request"]);
});

test("a dictation typed right after another starts with a space, and one after a typed key does not", async ({ page }) => {
  const replies: Route[] = [];
  const { bubble, kept } = await openPane(page, { app: true, replies });
  const say = async (count: number, words: string) => {
    await dictate(page);
    await expect.poll(() => replies.length).toBe(count);
    await replies[count - 1].fulfill({ json: { text: words } });
  };
  // The output shows each typing on a line of its own, exactly as typed.
  const typed = () => page.locator("output").textContent();
  await say(1, "open the pull request");
  await expect.poll(typed).toBe("open the pull request");
  await say(2, "then run the tests");
  await expect.poll(typed).toBe("open the pull request\n then run the tests");
  await page.keyboard.press("x");
  await say(3, "and merge it");
  await expect.poll(typed).toBe("open the pull request\n then run the tests\nand merge it");
  // The recent dictations keep the words alone, without the separating space.
  await expect.poll(() => kept.map((message) => message.text))
    .toEqual(["and merge it", "then run the tests", "open the pull request"]);
  await bubble.click();
  await expect(page.getByRole("dialog", { name: "Recent messages" }).locator(".voice-text")).toHaveText(["and merge it", "then run the tests", "open the pull request"]);
});

// What the supervisor says while the first dictation sets up its speech model.
const DOWNLOADING = (done: number) => `Dictation is being set up, once: downloading its speech model, ${done} of 125 MB, which stays on this PC. Dictate again when it is ready.`;

test("the first dictation's set-up of the speech model stays shown as it downloads, then says dictation is ready", async ({ page }) => {
  const replies: Route[] = [];
  let setup: { state: string; note?: string } = { state: "fetching", note: DOWNLOADING(0) };
  const { pane } = await openPane(page, { app: true, replies, status: () => setup });
  await dictate(page);
  await expect.poll(() => replies.length).toBe(1);
  await replies[0].fulfill({ status: 503, json: { error: DOWNLOADING(0) } });
  await expect(pane.getByRole("status")).toHaveText(DOWNLOADING(0));
  setup = { state: "fetching", note: DOWNLOADING(45) };
  await expect(pane.getByRole("status")).toHaveText(DOWNLOADING(45));
  // It stays past the time a note is shown, for as long as the set-up lasts,
  // even when the supervisor says the same for a while.
  await page.waitForTimeout(7000);
  await expect(pane.getByRole("status")).toHaveText(DOWNLOADING(45));
  setup = { state: "ready" };
  await expect(pane.getByRole("status")).toHaveText("Dictation is ready: hold Ctrl+Shift+Space and speak.");
  await expect(pane.getByRole("status")).toHaveCount(0, { timeout: 10000 });
});

test("a set-up of the speech model that fails stays shown until the next dictation", async ({ page }) => {
  const replies: Route[] = [];
  const failure = "Parakeet-tdt-110m en-36000-int8 could not be downloaded: no such host. Connect to the internet and dictate again.";
  let setup: { state: string; note?: string } = { state: "fetching", note: DOWNLOADING(0) };
  const { pane } = await openPane(page, { app: true, replies, status: () => setup });
  await dictate(page);
  await expect.poll(() => replies.length).toBe(1);
  await replies[0].fulfill({ status: 503, json: { error: DOWNLOADING(0) } });
  await expect(pane.getByRole("status")).toHaveText(DOWNLOADING(0));
  setup = { state: "missing", note: failure };
  await expect(pane.getByRole("status")).toHaveText(failure);
  await page.waitForTimeout(7000);
  await expect(pane.getByRole("status")).toHaveText(failure);
  setup = { state: "ready" };
  await holdShortcut(page, 0);
  await expect(pane.getByText(failure)).toHaveCount(0);
  await expect(page.locator(".voice-bubble")).toHaveClass(/recording/);
  await page.waitForTimeout(1200);
  await releaseShortcut(page);
  await expect.poll(() => replies.length).toBe(2);
  await replies[1].fulfill({ json: { text: "now it types" } });
  await expect.poll(() => page.locator("output").textContent()).toBe("now it types");
});

// The reports the board gave the CEO.
async function ceoReports(page: Page): Promise<{ where: string; text: string }[]> {
  const reports: { where: string; text: string }[] = [];
  await page.route("**/api/ceo/report", (route) => { reports.push(route.request().postDataJSON() as { where: string; text: string }); return route.fulfill({ status: 202, json: { reported: true } }); });
  return reports;
}

test("a dictation refused for another reason is asked for again, then goes to the CEO, never onto the board, and asks nothing more of the speech model", async ({ page }) => {
  const refusal = "Dictation needs 1 GB of free memory and 1 GB of free commit, and this PC has 0.5 GB and 3.0 GB.";
  let asks = 0;
  const reports = await ceoReports(page);
  const { pane, posts } = await openPane(page, { app: true, refusal, status: () => { asks++; return { state: "ready" }; } });
  await dictate(page);
  await expect.poll(() => reports).toEqual([{ where: "dictation", text: refusal }]);
  expect(posts, "the sound was kept and asked for twice more").toHaveLength(3);
  await expect(pane.getByRole("status")).toHaveCount(0);
  await expect(page.locator("output")).toHaveText("");
  const asked = asks;
  await page.waitForTimeout(2500);
  expect(asks, "the page stops asking about the speech model").toBe(asked);
});

test("a stalled dictation is canceled without blocking later words, and goes to the CEO, never onto the board", async ({ page }) => {
  await page.clock.install({ time: new Date("2026-10-04T20:00:00Z") });
  const replies: Route[] = [], failed: Request[] = [];
  const reports = await ceoReports(page);
  const { bubble, pane, posts } = await openPane(page, { app: true, replies });
  page.on("requestfailed", (request) => failed.push(request));
  await page.clock.pauseAt(new Date("2026-10-04T21:00:00Z"));
  for (const count of [1, 2]) {
    await dictate(page);
    await expect(bubble).not.toHaveClass(/recording/);
    await expect.poll(() => replies.length).toBe(count);
  }
  await replies[1].fulfill({ json: { text: "after the stalled capture" } });
  await expect.poll(() => page.evaluate(() => window.voiceProbe!.replies)).toBe(1);
  await expect.poll(() => page.locator("output").textContent()).toBe("");
  await page.clock.fastForward(119_999);
  await expect(page.locator("output")).toHaveText("");
  expect(failed).toEqual([]);
  await expect(pane.getByRole("status")).toHaveCount(0);
  await page.clock.fastForward(1);
  await expect.poll(() => reports).toEqual([{ where: "dictation", text: "Dictation did not finish within 120 seconds of the keys being let go, so its words were not typed." }]);
  await expect(pane.getByRole("status")).toHaveCount(0);
  await expect(page.locator("output")).toHaveText("after the stalled capture");
  await expect.poll(() => failed.includes(replies[0].request())).toBe(true);
  expect(replies[0].request().failure()?.errorText).toBe("net::ERR_ABORTED");
  await replies[0].fulfill({ json: { text: "late words must not be typed" } });
  await page.clock.fastForward(6000);
  await expect.poll(() => page.locator("output").textContent()).toBe("after the stalled capture");
  expect(posts).toHaveLength(2);
  await expect(page.getByRole("textbox", { name: "Terminal input" })).toHaveValue("");
});

test("the bubble sits in the pane's corner and opens the board's recent dictations, newest first, five at most", async ({ page }) => {
  const dictations = ["Merge it when CI is green.", "Open the board.", "Run the tests.", "Pause the goblin.", "Show the canvas.", "Check the memory."].map((text, index) => ({ text, at: 1790000600000 - index * 60000 }));
  const { bubble, pane } = await openPane(page, { dictations });
  const corner = await bubble.boundingBox(), frame = await pane.boundingBox();
  expect(corner && frame && frame.x + frame.width - (corner.x + corner.width)).toBeLessThan(30);
  expect(corner && frame && frame.y + frame.height - (corner.y + corner.height)).toBeLessThan(30);
  await expect(bubble).toHaveAccessibleName("Recent messages");
  // At rest the bubble is a small microphone to click for the list.
  await expect(bubble.locator("svg path")).toHaveAttribute("d", MICROPHONE);

  await bubble.click();
  const recent = page.getByRole("dialog", { name: "Recent messages" });
  await expect(recent.locator(".voice-text")).toHaveText(dictations.slice(0, 5).map((dictation) => dictation.text));

  await recent.getByRole("button", { name: "Copy: Open the board." }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("Open the board.");
  await recent.getByRole("button", { name: "Paste into this terminal: Merge it when CI is green." }).click();
  await expect(page.locator("output")).toContainText("pasted: Merge it when CI is green.");
  await expect(recent).toHaveCount(0);
});

test("the board never names SIQspeak and never asks for it: holding the shortcut always records with its own dictation", async ({ page }) => {
  const { bubble, asked, posts } = await openPane(page, { hint: true });
  await page.waitForTimeout(500);
  await dictate(page);
  await expect(page.locator("output")).toHaveText("ship the voice bubble");
  await bubble.click();
  await expect(page.getByRole("dialog", { name: "Recent messages" }).locator(".voice-text")).toHaveText(["ship the voice bubble"]);
  expect(await readable(page)).not.toMatch(/siqspeak/i);
  expect(asked).toEqual([]);
  // The browser has a speech recognition here, and the board did not use it.
  expect(posts.length).toBeGreaterThan(0);
  expect(await page.evaluate(() => window.voiceProbe!.started.length)).toBe(0);
});

test.describe("in the desktop app", () => {
  // The Overlord's window: maximized on a 2560 by 1600 screen at 150 percent.
  test.use({ viewport: { width: 1707, height: 1067 }, deviceScaleFactor: 1.5 });

  test("the shortcut dictates through the supervisor's speech model, as in a browser", async ({ page }, testInfo) => {
    const { bubble, pane, posts } = await openPane(page, { app: true });
    await holdShortcut(page, 0);
    await expect(bubble).toHaveClass(/recording/);
    await isListening(page);
    await expect.poll(() => page.evaluate(() => window.voiceProbe!.captures.length)).toBe(1);
    await page.waitForTimeout(1200);
    await testInfo.attach("app-dictation-listening", { body: await pane.screenshot(), contentType: "image/png" });
    await releaseShortcut(page);
    await expect(page.locator("output")).toHaveText("ship the voice bubble");
    await expect(pane.getByRole("status")).toHaveCount(0);
    // The supervisor was handed what the microphone heard, as the board: one
    // channel of 16-bit sound at the model's rate, about as long as the hold,
    // and not silence.
    expect(posts).toHaveLength(1);
    expect(posts[0]).toMatchObject({ token: "test-instance", type: "audio/wav", tags: "RIFF WAVE fmt  data", channels: 1, rate: 16000, bits: 16 });
    expect(posts[0].samples).toBeGreaterThan(16000 * .8);
    expect(posts[0].samples).toBeLessThan(16000 * 6);
    expect(posts[0].peak).toBeGreaterThan(300);
    // The app has no browser recognition to offer.
    await bubble.click();
    const recent = page.getByRole("dialog", { name: "Recent messages" });
    await expect(recent.locator(".voice-footer")).toContainText("Heard by test-model on this PC: what you say never leaves it.");
    await expect(recent.getByRole("checkbox")).toHaveCount(0);
    await testInfo.attach("app-dictation-recent", { body: await pane.screenshot(), contentType: "image/png" });
  });
});

test("dictating asks nothing outside the board's own address, and the supervisor only for the words", async ({ page }) => {
  await openPane(page);
  const requests: string[] = [];
  page.on("request", (request) => requests.push(request.method() + " " + request.url()));
  await dictate(page);
  await expect(page.locator("output")).toHaveText("ship the voice bubble");
  expect(requests.length).toBeGreaterThan(0);
  expect(requests.filter((request) => !request.split(" ")[1].startsWith(ORIGIN + "/"))).toEqual([]);
  // Besides the words, the page asks the supervisor only which model listens,
  // once, when the pane opens, to load its engine as the keys are pressed, and
  // to keep the words in the recent dictations every window lists.
  await expect.poll(() => requests.filter((request) => request.includes("/api/") && request !== "GET " + ORIGIN + "/api/dictation"))
    .toEqual(["POST " + ORIGIN + "/api/dictation/warm", "POST " + ORIGIN + "/api/dictation", "POST " + ORIGIN + "/api/dictations"]);
});

test("what the supervisor refuses with reaches the CEO as it wrote it, and nothing is typed or shown", async ({ page }) => {
  const refusal = "The dictation engine failed: EOF: the engine stopped.";
  const reports = await ceoReports(page);
  const { pane, posts } = await openPane(page, { refusal });
  await dictate(page);
  await expect.poll(() => reports).toEqual([{ where: "dictation", text: refusal }]);
  expect(posts).toHaveLength(3);
  await expect(pane.getByRole("status")).toHaveCount(0);
  await expect(page.locator("output")).toHaveText("");
});

test("the browser's speech recognition is used only once he turns it on, and the list's foot says which is listening", async ({ page }) => {
  const { bubble, posts } = await openPane(page);
  await bubble.click();
  const recent = page.getByRole("dialog", { name: "Recent messages" });
  await expect(recent.locator(".voice-footer")).toContainText("Heard by test-model on this PC: what you say never leaves it.");
  const choice = recent.getByRole("checkbox", { name: "Use this browser's speech recognition instead" });
  await expect(choice).not.toBeChecked();
  await choice.check();
  await expect(recent.locator(".voice-footer")).toContainText("Heard by this browser's speech recognition, which sends your voice to the browser's maker.");
  await page.keyboard.press("Escape");

  await holdShortcut(page, 0);
  await isListening(page);
  await expect.poll(() => page.evaluate(() => window.voiceProbe!.started.length)).toBe(1);
  await releaseShortcut(page);
  await expect(page.locator("output")).toHaveText("heard by the browser");
  expect(posts).toHaveLength(0);

  // The choice is kept, and turning it off brings the board's own back.
  await page.reload();
  await bubble.click();
  await expect(choice).toBeChecked();
  await choice.uncheck();
  await page.keyboard.press("Escape");
  await dictate(page);
  await expect(page.locator("output")).toHaveText("ship the voice bubble");
  expect(posts).toHaveLength(1);
});

test("a note under the open list never covers it", async ({ page }) => {
  const { bubble, pane } = await openPane(page);
  await bubble.click();
  const recent = page.getByRole("dialog", { name: "Recent messages" });
  await expect(recent).toBeVisible();
  await pane.evaluate((section) => {
    const note = document.createElement("div");
    note.className = "terminal-float";
    note.textContent = "The microphone is blocked. ".repeat(40).trim();
    section.append(note);
  });
  const note = (await pane.locator(".terminal-float").boundingBox())!, card = (await recent.boundingBox())!;
  const left = Math.max(note.x, card.x), right = Math.min(note.x + note.width, card.x + card.width);
  const top = Math.max(note.y, card.y), bottom = Math.min(note.y + note.height, card.y + card.height);
  expect(left < right && top < bottom, "the note reaches under the open list").toBe(true);
  const covered = await page.evaluate(({ x, y }) => !document.elementFromPoint(x, y)?.closest(".voice-recent"), { x: (left + right) / 2, y: (top + bottom) / 2 });
  expect(covered).toBe(false);

  await page.keyboard.press("Escape");
  await expect(recent).toHaveCount(0);
  await expect(bubble).toBeFocused();
});

// Only Modern Chat's Speech history closes on a press off it or on Escape
// anywhere: a terminal's list stays open while he works in the terminal,
// whose Escape is the harness's own.
test("a press or Escape in the terminal leaves the bubble's list open", async ({ page }) => {
  // Arrange
  const { bubble } = await openPane(page);
  await bubble.click();
  const recent = page.getByRole("dialog", { name: "Recent messages" });
  await expect(recent).toBeVisible();
  const terminal = page.getByRole("textbox", { name: "Terminal input" });

  // Act
  await terminal.click({ position: { x: 20, y: 20 } });
  await page.keyboard.press("Escape");

  // Assert
  await expect(terminal).toBeFocused();
  await expect(recent).toBeVisible();
});

test("a multiline message pastes as one line, so it never presses Enter, and copies whole", async ({ page }) => {
  const { bubble } = await openPane(page, { dictations: [{ text: "run the tests\nthen commit", at: 1790000700000 }] });
  await bubble.click();
  const recent = page.getByRole("dialog", { name: "Recent messages" });
  await recent.getByRole("button", { name: /^Copy: run the tests/ }).click();
  expect(await page.evaluate(async () => (await navigator.clipboard.readText()).replace(/\r\n/g, "\n"))).toBe("run the tests\nthen commit");
  await recent.getByRole("button", { name: /^Paste into this terminal: run the tests/ }).click();
  await expect(page.locator("output")).toHaveText("pasted: run the tests then commit");
});

test("a hint dismissed in one pane stays dismissed in a pane already open", async ({ page }) => {
  await openPane(page, { hint: true, panes: 2 });
  await expect(page.getByRole("note")).toHaveCount(1);
  await page.getByRole("region", { name: "Goblin terminal" }).getByRole("button", { name: "Dismiss hint" }).click();
  await page.getByRole("button", { name: "Switch pane" }).click();
  await expect(page.getByRole("region", { name: "CEO terminal" }).locator(".voice-bubble")).toBeVisible();
  await expect(page.getByRole("note")).toHaveCount(0);
});

test("the first visit explains the shortcut once, in the voice row beside the bubble and never over the terminal", async ({ page }) => {
  const { bubble, pane } = await openPane(page, { hint: true });
  const hint = page.getByRole("note");
  await expect(hint).toContainText("Speak into this terminal");
  await expect(hint).toContainText("Hold Ctrl+Shift+Space and speak.");
  const said = (await hint.boundingBox())!, screen = (await pane.locator(".terminal-surface").boundingBox())!;
  expect(said.y, "the hint lies below the terminal's screen, not over its last rows").toBeGreaterThanOrEqual(screen.y + screen.height - 0.5);
  await page.getByRole("button", { name: "Dismiss hint" }).click();
  await expect(hint).toHaveCount(0);
  await page.reload();
  await expect(bubble).toBeVisible();
  await expect(page.getByRole("note")).toHaveCount(0);
});

// The Overlord, 2026-12-03, of the hint cut to "Speak into ..." beside a
// phone's touch tools: "speak into shoudl jsut be wavelength not shure what
// it does".
test.describe("on a touch screen", () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test("the first visit shows the microphone with no hint beside it", async ({ page }) => {
    // Arrange and Act
    const { pane } = await openPane(page, { hint: true });

    // Assert
    await expect(pane.getByRole("button", { name: "Dictate", exact: true })).toBeVisible();
    await expect(page.getByRole("note")).toHaveCount(0);
    await expect(page.getByText("Speak into this terminal")).toHaveCount(0);
  });
});

test("holding the shortcut records one capture and its bars follow the voice", async ({ page }) => {
  const { bubble, posts } = await openPane(page);
  // Short fake-device beeps can be weak or missed between meter samples. Give
  // the real analyser and recorder one stream whose loudness this test controls.
  await page.evaluate(() => {
    navigator.mediaDevices.getUserMedia = async () => {
      const context = new AudioContext();
      const tone = context.createOscillator();
      tone.frequency.value = 440;
      const gain = context.createGain();
      gain.gain.value = 0;
      const microphone = context.createMediaStreamDestination();
      tone.connect(gain).connect(microphone);
      tone.start();
      await context.resume();
      window.voiceSignal = { context, gain };
      window.voiceProbe!.captures.push(microphone.stream.getAudioTracks()[0]);
      return microphone.stream;
    };
  });
  await holdShortcut(page, 0);
  await expect(bubble).toHaveClass(/recording/);
  await isListening(page);
  await expect.poll(() => page.evaluate(() => window.voiceSignal?.context.state)).toBe("running");
  const bars = bubble.locator(".voice-bars span");
  await expect(bars).toHaveCount(9);
  const heights = () => bars.evaluateAll((bars) => bars.map((bar) => new DOMMatrix(getComputedStyle(bar).transform).d));
  // Held in silence, the bars are a flat dotted line: each a 3 px square, one
  // eighth of its 24 px bar.
  const flat = async () => { const all = await heights(); return Math.max(...all) - Math.min(...all) < .001 && Math.abs(all[0] - .125) < .001; };
  await expect.poll(flat).toBe(true);
  expect(await bars.first().evaluate((bar) => getComputedStyle(bar).width)).toBe("3px");
  // A quiet room's hum keeps the line flat; only a voice moves it.
  await page.evaluate(() => { window.voiceSignal!.gain.gain.value = .015; });
  await page.waitForTimeout(1000);
  expect(await flat(), `a hum moved the bars to ${(await heights()).join(", ")}`).toBe(true);
  const scales = new Set<number>([13]);
  for (const [volume, minimum] of [[.04, .2], [.12, .4], [.3, .8]]) {
    await page.evaluate((volume) => { window.voiceSignal!.gain.gain.value = volume; }, volume);
    await expect.poll(async () => Math.min(...await heights())).toBeGreaterThan(minimum);
    for (const height of await heights()) scales.add(Math.round(height * 100));
  }
  expect(Math.max(...scales)).toBeGreaterThan(25);
  expect(scales.size).toBeGreaterThan(2);
  await page.evaluate(() => { window.voiceSignal!.gain.gain.value = 0; });
  await expect.poll(flat).toBe(true);
  // One microphone is open, for the bars and the words alike.
  expect(await page.evaluate(() => window.voiceProbe!.captures.length)).toBe(1);

  await releaseShortcut(page);
  await expect(page.locator("output")).toHaveText("ship the voice bubble");
  expect(posts).toHaveLength(1);
  expect(posts[0].peak).toBeGreaterThan(300);
  await expect(bubble).not.toHaveClass(/recording/);
  expect(await microphones(page), "the microphone stays open for the next press").toEqual(["live"]);
  await page.evaluate(() => window.voiceSignal!.context.close());

  // Idle, the bubble asks for no frames and runs no animation.
  const frames = await page.evaluate(() => window.voiceProbe!.frames);
  await page.waitForTimeout(1000);
  expect(await page.evaluate(() => window.voiceProbe!.frames)).toBe(frames);
  expect(await page.evaluate(() => document.getAnimations().filter((animation) => animation.playState === "running" && !animation.id.startsWith("working-")).length)).toBe(0);

  await bubble.click();
  const recent = page.getByRole("dialog", { name: "Recent messages" });
  await expect(recent.locator(".voice-text").first()).toHaveText("ship the voice bubble");
});

// A window that loses the focus closes the microphone; a release that leaves
// the focus in the board leaves it open for the next press.
for (const [stop, kept] of [["release outside the terminal", "live"], ["window blur", "ended"]] as const) {
  test(`during microphone setup, ${stop} ends the hold, and nothing is typed or sent`, async ({ page }) => {
    const { bubble, posts } = await openPane(page, { app: true });
    await page.evaluate(() => {
      const capture = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
      navigator.mediaDevices.getUserMedia = async (constraints) => {
        await new Promise<void>((resolve) => window.addEventListener("allow-microphone", () => resolve(), { once: true }));
        return capture(constraints);
      };
    });
    await holdShortcut(page, 0);
    await expect(bubble, "the bubble listens from the press, while the microphone opens").toHaveClass(/recording/);
    if (stop === "window blur") await page.evaluate(() => window.dispatchEvent(new Event("blur")));
    else {
      await bubble.focus();
      await releaseShortcut(page);
    }
    await expect(bubble).not.toHaveClass(/recording/);
    await page.evaluate(() => window.dispatchEvent(new Event("allow-microphone")));
    await expect.poll(() => microphones(page)).toEqual([kept]);
    await expect(bubble).not.toHaveClass(/recording/);
    await expect(page.locator("output")).toHaveText("");
    expect(posts).toHaveLength(0);
    await releaseShortcut(page);
  });
}

// The desktop app's WebView2 grants the page every permission itself, so a
// microphone it is refused was refused by Windows. A browser tab's refusal is
// stubbed with what Chrome says of it and of the board's permission: denied
// by the browser, its question closed unanswered, or kept from it by Windows.
const WINDOWS_BLOCKED = "The microphone is blocked for Code Goblins by Windows.\n1. Open Windows Settings > Privacy & security > Microphone.\n2. Turn on Microphone access and Let desktop apps access your microphone.\n3. Hold Ctrl+Shift+Space again.";
const BROWSER_BLOCKED = "The microphone is blocked for the board.\n1. Click the site icon at the left of the address bar.\n2. Set Microphone to Allow.\n3. Hold Ctrl+Shift+Space again.";
const BROWSER_UNANSWERED = "The browser's question about the microphone closed before it was answered.\n1. Hold Ctrl+Shift+Space again.\n2. Choose Allow when the browser asks.";
const BROWSER_KEPT_BY_WINDOWS = "Windows keeps the browser from the microphone.\n1. Open Windows Settings > Privacy & security > Microphone.\n2. Turn on Microphone access and Let desktop apps access your microphone.\n3. Hold Ctrl+Shift+Space again.";
for (const [where, app, refusal, permission, expected] of [
  ["the desktop app", true, "Permission denied", "granted", WINDOWS_BLOCKED],
  ["the desktop app", true, "Permission denied by system", "granted", WINDOWS_BLOCKED],
  ["a browser", false, "Permission denied", "denied", BROWSER_BLOCKED],
  ["a browser", false, "Permission dismissed", "prompt", BROWSER_UNANSWERED],
  ["a browser", false, "Permission denied by system", "granted", BROWSER_KEPT_BY_WINDOWS],
] as const) {
  test(`in ${where}, a microphone refused with "${refusal}" says what to do about it`, async ({ page }) => {
    const { pane, posts } = await openPane(page, { app });
    await page.evaluate(({ refusal, permission }) => {
      navigator.mediaDevices.getUserMedia = async () => { throw new DOMException(refusal, "NotAllowedError"); };
      const query = navigator.permissions.query.bind(navigator.permissions);
      navigator.permissions.query = async (descriptor) => descriptor.name === "microphone" ? { name: "microphone", state: permission } as unknown as PermissionStatus : query(descriptor);
    }, { refusal, permission });
    await holdShortcut(page, 0);
    await expect(pane.getByRole("status")).toHaveText(expected);
    await releaseShortcut(page);
    await expect(page.locator("output")).toHaveText("");
    expect(posts).toHaveLength(0);
  });
}

test("a page with no microphone to ask for, as the board reached over plain HTTP from another PC, says so and leaves the bubble idle", async ({ page }) => {
  // Arrange: such a page has no navigator.mediaDevices at all.
  const { bubble, pane, posts } = await openPane(page, { app: true });
  await page.evaluate(() => Object.defineProperty(navigator, "mediaDevices", { configurable: true, value: undefined }));

  // Act
  await holdShortcut(page, 0);

  // Assert: the bubble lit on the press goes idle again with the reason.
  await expect(pane.getByRole("status")).toHaveText("Dictation stopped: the microphone could not be opened.");
  await expect(bubble).not.toHaveClass(/recording/);
  await releaseShortcut(page);
  await expect(page.locator("output")).toHaveText("");
  expect(posts).toHaveLength(0);
});

// The Overlord, 2026-10-09: "there's still some type of random alert, even
// though dictation is working. It'll say nothing was heard when it was in
// fact heard." The tests below hold the real page to that.

// speakAt makes the microphone a tone whose loudness the test sets, from
// silence to a voice, on a track of its own at each press, as a microphone
// gives.
async function speakAt(page: Page, volume: number) {
  await page.evaluate((volume) => {
    if (window.voiceSignal) { window.voiceSignal.gain.gain.value = volume; return; }
    const context = new AudioContext();
    const tone = context.createOscillator();
    tone.frequency.value = 440;
    const gain = context.createGain();
    gain.gain.value = volume;
    tone.connect(gain);
    tone.start();
    window.voiceSignal = { context, gain };
    navigator.mediaDevices.getUserMedia = async () => {
      await context.resume();
      const microphone = context.createMediaStreamDestination();
      gain.connect(microphone);
      window.voiceProbe!.captures.push(microphone.stream.getAudioTracks()[0]);
      return microphone.stream;
    };
  }, volume);
}

// busyPC makes a suspended audio context take ms longer to run again, as the
// Overlord's PC does with the fleet busy: resuming the context dictation
// records through took 0.4 to 0.7 s there, measured in this browser on
// 2026-10-09, and 0.1 to 0.3 s on 2026-10-10. It also keeps each context the
// page makes, for a test to read.
async function busyPC(page: Page, ms: number) {
  await page.addInitScript((ms) => {
    window.voiceContexts = [];
    const Context = window.AudioContext;
    window.AudioContext = class extends Context {
      constructor(options?: AudioContextOptions) { super(options); window.voiceContexts!.push(this); }
    };
    const resume = Context.prototype.resume;
    Context.prototype.resume = function (this: AudioContext) {
      if (this.state !== "suspended") return resume.call(this);
      return new Promise<void>((resolve) => setTimeout(resolve, ms)).then(() => resume.call(this));
    };
  }, ms);
}


test("the first dictation after the page opens, a few words long, is typed and never told as nothing heard", async ({ page }) => {
  // Arrange: the context it records through is made at this very press.
  const { bubble, pane, posts } = await openPane(page, { app: true });
  await speakAt(page, .3);

  // Act: a few words, let go 400 ms after the recording runs.
  await holdShortcut(page, 0);
  await expect(bubble).toHaveClass(/recording/);
  await recording(page);
  await page.waitForTimeout(400);
  await releaseShortcut(page);

  // Assert
  await expect(page.locator("output")).toHaveText("ship the voice bubble");
  await expect(pane.getByRole("status")).toHaveCount(0);
  expect(posts).toHaveLength(1);
  expect(posts[0].peak, "what he said while the bubble listened was recorded").toBeGreaterThan(3000);
});

test("a press half a minute after the last finds the recorder running, so a short dictation on a busy PC is typed whole", async ({ page }) => {
  // Arrange: a first dictation, then more than the half minute after which
  // the recorder used to rest.
  test.setTimeout(60000);
  await page.clock.install();
  await busyPC(page, 700);
  const { pane, posts } = await openPane(page, { app: true, words: (count) => `dictation ${count + 1}` });
  await speakAt(page, .3);
  await dictate(page, 2500);
  await expect(page.locator("output")).toHaveText("dictation 1");
  await page.clock.fastForward(31_000);
  await page.waitForTimeout(500);
  expect(await page.evaluate(() => window.voiceContexts!.map((context) => context.state)), "nothing rests while the board has the focus").not.toContain("suspended");

  // Act: a few words, let go 400 ms after the keys went down.
  await holdShortcut(page, 400);
  await releaseShortcut(page);

  // Assert
  await expect.poll(() => page.locator("output").textContent()).toBe("dictation 1\n dictation 2");
  await expect(pane.getByRole("status")).toHaveCount(0);
  expect(posts).toHaveLength(2);
  expect(posts[1].loud, "every moment of the hold was recorded").toBeGreaterThan(.35);
});

test("a hold let go before its recording runs types nothing and says nothing", async ({ page }) => {
  // Arrange: the recorder, made while the page was idle and resting since,
  // takes far longer to wake at the first press than the hold lasts.
  test.setTimeout(60000);
  await busyPC(page, 8000);
  const { bubble, pane, posts } = await openPane(page, { app: true });
  await speakAt(page, .3);
  await page.waitForFunction(() => window.voiceContexts!.some((context) => context.state === "suspended"));

  // Act: the microphone opens, and nothing records yet.
  await holdShortcut(page, 0);
  await expect.poll(() => microphones(page)).toEqual(["live"]);
  await expect(bubble).toHaveClass(/recording/);
  await page.waitForTimeout(300);
  await releaseShortcut(page);

  // Assert: nothing is told of a hold that recorded nothing, and nothing typed.
  await page.waitForTimeout(1500);
  await expect(pane.getByRole("status")).toHaveCount(0);
  await expect(page.locator("output")).toHaveText("");
  expect(posts).toHaveLength(0);
});

test("a hold with nothing said in it says Nothing was heard", async ({ page }) => {
  // Arrange
  const { pane } = await openPane(page, { app: true, words: () => "" });
  await speakAt(page, 0);

  // Act
  await dictate(page, 800);

  // Assert
  await expect(pane.getByRole("status")).toHaveText("Nothing was heard.");
  await expect(page.locator("output")).toHaveText("");
});

test("a silent hold he has already dictated past is never told as nothing heard over the next dictation", async ({ page }) => {
  // Arrange: a hold with nothing said, whose sound is still with the engine.
  test.setTimeout(60000);
  const replies: Route[] = [];
  const { bubble, pane } = await openPane(page, { app: true, replies });
  await speakAt(page, 0);
  await dictate(page, 800);
  await expect.poll(() => replies.length).toBe(1);

  // Act: he is dictating again when the engine answers that it heard nothing.
  await speakAt(page, .3);
  await holdShortcut(page, 0);
  await expect(bubble).toHaveClass(/recording/);
  await page.waitForTimeout(600);
  await replies[0].fulfill({ json: { text: "" } });
  await expect.poll(() => page.evaluate(() => window.voiceProbe!.replies)).toBe(1);
  await page.waitForTimeout(300);
  await expect(pane.locator(".terminal-float"), "no note while he is being heard").toHaveCount(0);
  await releaseShortcut(page);
  await expect.poll(() => replies.length).toBe(2);
  await replies[1].fulfill({ json: { text: "and merge it" } });

  // Assert
  await expect(page.locator("output")).toHaveText("and merge it");
  await expect(pane.locator(".terminal-float")).toHaveCount(0);
});

test("with the browser's speech recognition, a silence it gives up over while the keys are held shows no note, and the whole hold is typed at the release", async ({ page }) => {
  // Arrange
  const { bubble, pane } = await openPane(page, { browser: true });
  await holdShortcut(page, 0);
  await expect(bubble).toHaveClass(/recording/);
  await expect.poll(() => page.evaluate(() => window.voiceProbe!.recognitions.length)).toBe(1);
  await page.evaluate(() => window.voiceProbe!.recognitions[0].hear("first the board"));

  // Act: past the time a recognizer must have listened to be started again.
  await page.waitForTimeout(1300);
  await page.evaluate(() => window.voiceProbe!.recognitions[0].silence());

  // Assert: the hold goes on, on a recognizer of its own.
  await expect.poll(() => page.evaluate(() => window.voiceProbe!.recognitions.length)).toBe(2);
  await expect(bubble).toHaveClass(/recording/);
  await expect(pane.locator(".terminal-float")).toHaveCount(0);
  await expect(page.locator("output")).toHaveText("");
  await releaseShortcut(page);
  await expect(page.locator("output")).toHaveText("first the board heard by the browser");
  await expect(pane.locator(".terminal-float")).toHaveCount(0);
});

// A long dictation for the fake microphone: a second of near silence, then
// phrases of 3 s, a tone whose pitch moves like a voice, each followed by 0.6 s
// of near silence, for seconds, as a 16 kHz WAV written for this run.
function phrases(seconds: number): Buffer {
  const rate = 16000, count = seconds * rate;
  const wav = Buffer.alloc(44 + count * 2);
  wav.write("RIFF", 0); wav.writeUInt32LE(36 + count * 2, 4); wav.write("WAVEfmt ", 8);
  wav.writeUInt32LE(16, 16); wav.writeUInt16LE(1, 20); wav.writeUInt16LE(1, 22); wav.writeUInt32LE(rate, 24); wav.writeUInt32LE(rate * 2, 28); wav.writeUInt16LE(2, 32); wav.writeUInt16LE(16, 34);
  wav.write("data", 36); wav.writeUInt32LE(count * 2, 40);
  let phase = 0;
  for (let at = 0; at < count; at++) {
    const isSpeech = at >= rate && (at - rate) % (3.6 * rate) < 3 * rate;
    phase += 2 * Math.PI * (180 + 80 * Math.sin(at / rate * 2)) / rate;
    wav.writeInt16LE(Math.round(isSpeech ? 9000 * Math.sin(phase) : 20 * Math.sin(at * 7.3)), 44 + at * 2);
  }
  return wav;
}

// The fake microphone plays a file only to a browser launched with it, so
// this test launches one of its own.
test("a long dictation is recognised in pieces while it is said, through the capture worklet, and typed whole and in order as soon as the keys are let go", async ({ playwright }) => {
  test.setTimeout(90000);
  const sound = path.join(os.tmpdir(), `board-long-dictation-${process.pid}.wav`);
  writeFileSync(sound, phrases(30));
  const browser = await playwright.chromium.launch({ args: ["--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream", "--autoplay-policy=no-user-gesture-required", `--use-file-for-fake-audio-capture=${sound}%noloop`] });
  try {
    const context = await browser.newContext({ baseURL: ORIGIN, viewport: { width: 1440, height: 1200 }, permissions: ["microphone"] });
    await servePages(context);
    const page = await context.newPage();
    const { posts } = await openPane(page, { app: true, words: (count) => `piece ${count + 1}.` });
    await holdShortcut(page, 0);
    await expect.poll(() => page.evaluate(() => window.voiceProbe!.captures.length)).toBe(1);
    await page.waitForTimeout(24000);
    const released = Date.now();
    await releaseShortcut(page);
    await expect(page.locator("output")).not.toHaveText("");
    const typedMs = Date.now() - released;
    const early = posts.filter((post) => post.at < released);
    expect(early.length, "pieces are recognised while the keys are still held").toBeGreaterThanOrEqual(3);
    await expect(page.locator("output")).toHaveText(posts.map((_, count) => `piece ${count + 1}.`).join(" "));
    expect(typedMs, "only the last piece waits for the keys to be let go").toBeLessThan(2000);
    for (const post of posts) {
      expect(post).toMatchObject({ channels: 1, rate: 16000, bits: 16 });
      expect(post.samples).toBeLessThanOrEqual(20 * 16000);
      expect(post.peak).toBeGreaterThan(3000);
    }
    expect(posts.reduce((total, post) => total + post.samples, 0), "every second held reached the supervisor").toBeGreaterThan(22 * 16000);
    expect(posts[0].lead, "the recording ran before the first word, so none of it was lost").toBeGreaterThan(.3);
  } finally {
    await browser.close();
    rmSync(sound, { force: true });
  }
});

// The Overlord, 2026-10-10: "control [shift] space to start the dictation.
// There's a little bit glitchy. It doesn't happen instantly on the key press.
// It takes a second for it to open." The tests below hold the real page to a
// start that shows at once and keeps what is said from the press.

// phraseAtPress makes the microphone a tone that is silent until a press of
// the shortcut while window.voicePhrase is set, and loud for that many seconds
// from the very moment the keys go down, as a phrase begun with the press. The
// microphone takes openMs to open, as a real one does, and each opening hands
// over a track of its own.
async function phraseAtPress(page: Page, openMs: number) {
  await page.evaluate((openMs) => {
    const context = new AudioContext();
    const tone = context.createOscillator();
    tone.frequency.value = 440;
    const gain = context.createGain();
    gain.gain.value = 0;
    tone.connect(gain);
    tone.start();
    window.voiceSignal = { context, gain };
    window.addEventListener("keydown", (event) => {
      if (event.code !== "Space" || !event.ctrlKey || !event.shiftKey || event.repeat || !window.voicePhrase) return;
      const at = context.currentTime;
      gain.gain.setValueAtTime(.3, at);
      gain.gain.setValueAtTime(0, at + window.voicePhrase);
    }, true);
    navigator.mediaDevices.getUserMedia = async () => {
      await new Promise((resolve) => setTimeout(resolve, openMs));
      await context.resume();
      const microphone = context.createMediaStreamDestination();
      gain.connect(microphone);
      window.voiceProbe!.captures.push(microphone.stream.getAudioTracks()[0]);
      return microphone.stream;
    };
  }, openMs);
}

test.describe("at his window's size", () => {
  // The Overlord's window: maximized on a 2560 by 1600 screen at 150 percent.
  test.use({ viewport: { width: 1707, height: 1067 }, deviceScaleFactor: 1.5 });

  for (const [where, app] of [["the desktop app", true], ["a browser", false]] as const) {
    test(`in ${where}, the bubble listens on the frame the keys go down, while the microphone is still opening`, async ({ page }) => {
      // Arrange: a microphone that opens only when the test says, and a note
      // of what the first frame after the press shows.
      const { bubble, posts } = await openPane(page, { app });
      await page.evaluate(() => {
        const capture = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
        navigator.mediaDevices.getUserMedia = async (constraints) => {
          await new Promise<void>((resolve) => window.addEventListener("allow-microphone", () => resolve(), { once: true }));
          return capture(constraints);
        };
        window.addEventListener("keydown", (event) => {
          if (event.code !== "Space" || !event.ctrlKey || !event.shiftKey || event.repeat) return;
          requestAnimationFrame(() => { window.voiceProbe!.firstFrame = document.querySelector(".voice-bubble")!.className; });
        }, true);
      });

      // Act
      await holdShortcut(page, 0);

      // Assert
      await expect.poll(() => page.evaluate(() => window.voiceProbe!.firstFrame)).toMatch(/\brecording\b/);
      await isListening(page);
      await releaseShortcut(page);
      await expect(bubble).not.toHaveClass(/recording/);
      await page.evaluate(() => window.dispatchEvent(new Event("allow-microphone")));
      await page.waitForTimeout(500);
      await expect(page.locator("output"), "a hold let go before the microphone opened types nothing").toHaveText("");
      await expect(page.locator(".terminal-float"), "and says nothing").toHaveCount(0);
      expect(posts).toHaveLength(0);
    });
  }
});

test("from the second press on, a phrase begun as the keys go down is recorded whole", async ({ page }) => {
  // Arrange: a first dictation opens the microphone, which takes 400 ms.
  const { posts } = await openPane(page, { app: true, words: (count) => `dictation ${count + 1}` });
  await phraseAtPress(page, 400);
  await page.evaluate(() => { window.voicePhrase = 1; });
  await dictate(page);
  await expect(page.locator("output")).toHaveText("dictation 1");
  await page.waitForTimeout(1000);

  // Act: a phrase of 0.6 s begun on the press, and the keys held 1.5 s.
  await page.evaluate(() => { window.voicePhrase = .6; });
  await holdShortcut(page, 1500);
  await releaseShortcut(page);

  // Assert
  await expect.poll(() => page.locator("output").textContent()).toBe("dictation 1\n dictation 2");
  expect(posts).toHaveLength(2);
  expect(posts[1].lead, "the recording reaches back to the press").toBeLessThan(.25);
  expect(posts[1].loud, "the whole phrase was recorded").toBeGreaterThan(.55);
  expect(await microphones(page), "both presses used the one microphone").toEqual(["live"]);
});

test("the microphone opens at the first press and stays open for the next while the board has the focus, and closes when the window loses it, the page is hidden or 30 minutes pass without a dictation", async ({ page }) => {
  // Arrange
  test.setTimeout(60000);
  await page.clock.install();
  await openPane(page, { app: true, words: (count) => `dictation ${count + 1}` });
  await speakAt(page, .3);
  await page.waitForTimeout(500);
  expect(await microphones(page), "nothing is opened before the first press").toEqual([]);

  // Act and assert: two presses, one microphone.
  await dictate(page);
  await dictate(page);
  await expect.poll(() => page.locator("output").textContent()).toBe("dictation 1\n dictation 2");
  expect(await microphones(page)).toEqual(["live"]);

  // The window loses the focus.
  await page.evaluate(() => window.dispatchEvent(new Event("blur")));
  await expect.poll(() => microphones(page)).toEqual(["ended"]);

  // The next press opens it again, and the page being hidden closes it.
  await dictate(page);
  await expect.poll(() => page.locator("output").textContent()).toBe("dictation 1\n dictation 2\n dictation 3");
  expect(await microphones(page)).toEqual(["ended", "live"]);
  await page.evaluate(() => {
    Object.defineProperty(document, "hidden", { configurable: true, get: () => true });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect.poll(() => microphones(page)).toEqual(["ended", "ended"]);
  await page.evaluate(() => {
    Object.defineProperty(document, "hidden", { configurable: true, get: () => false });
    document.dispatchEvent(new Event("visibilitychange"));
  });

  // Half an hour with no dictation closes it too.
  await dictate(page);
  await expect.poll(() => page.locator("output").textContent()).toBe("dictation 1\n dictation 2\n dictation 3\n dictation 4");
  await page.clock.fastForward(30 * 60_000 - 5000);
  expect(await microphones(page)).toEqual(["ended", "ended", "live"]);
  await page.clock.fastForward(5000);
  await expect.poll(() => microphones(page)).toEqual(["ended", "ended", "ended"]);
});
