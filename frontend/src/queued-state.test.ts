import { test } from "node:test";
import assert from "node:assert/strict";
import type { QueuedPress } from "./queued-presses.ts";
import { isStacked, queuedState, stackSendNowOf, stackWord, type HarnessState, type QueuedLine } from "./queued-state.ts";
import { parseAction, type Action } from "./types.ts";

const message = (id: string, fields: Record<string, unknown> = {}): Action => parseAction({ id, kind: "message", task_id: "goblin-one", status: "queued", text: "use staging", message: "Queued for goblin-one.", can_send_now: true, created_at: "2026-12-03T09:00:00Z", updated_at: "2026-12-03T09:00:00Z", ...fields })!;
const HELD = { status: "running", awaiting: { task: "goblin-one", since: "2026-12-03T09:00:00Z", is_held: true } };
const onBoard = (action: Action): QueuedLine => ({ key: action.id, action, live: action });

// The Overlord, 2026-12-03: "claud stacks them all together as one card"
// (#3339). His own words waiting to go, or on their way from his Send now,
// stack; a command, a line the CEO or the fleet typed, and a message out of
// his hands keep cards of their own.
const stackCases: { name: string; line: QueuedLine; pressed?: QueuedPress; isWanted: boolean }[] = [
  { name: "his words the board holds", line: onBoard(message("q1")), isWanted: true },
  { name: "his words while their session starts for them", line: onBoard(message("q1", { message: "Starting goblin-one's session for it." })), isWanted: true },
  { name: "his words he sent now", line: onBoard(message("q1")), pressed: { kind: "now", updatedAt: "2026-12-03T09:00:00Z", isAnswered: true, isSettling: false }, isWanted: true },
  { name: "his words its harness holds", line: { key: "q1", action: message("q1", HELD), live: message("q1", HELD), harnessState: "Queued" }, isWanted: true },
  { name: "his words its harness hands to a turn", line: { key: "q1", action: message("q1", HELD), live: message("q1", HELD), harnessState: "Sending" }, isWanted: true },
  { name: "his words typed in its terminal", line: { key: "w1", prompt: { id: "w1", at: "", source: "overlord", text: "use staging", sending: false, action: "" } }, isWanted: true },
  { name: "a slash command", line: onBoard(message("q1", { text: "/compact" })), isWanted: false },
  { name: "a shell command", line: onBoard(message("q1", { text: "  !npm test" })), isWanted: false },
  { name: "a command typed in its terminal", line: { key: "w1", prompt: { id: "w1", at: "", source: "overlord", text: "/compact", sending: false, action: "" } }, isWanted: false },
  { name: "a line the CEO sent", line: { key: "w1", prompt: { id: "w1", at: "", source: "ceo", text: "rebase first", sending: false, action: "" } }, isWanted: false },
  { name: "a message typed into a turn that has it", line: onBoard(message("q1", { status: "running", awaiting: { task: "goblin-one", since: "2026-12-03T09:00:00Z" } })), isWanted: false },
  { name: "a message that was not sent", line: onBoard(message("q1", { status: "failed", message: "Not sent." })), isWanted: false },
];
for (const { name, line, pressed, isWanted } of stackCases) {
  test(`${name} ${isWanted ? "stacks" : "keeps a card of its own"}`, () => {
    // Arrange
    const presses = new Map<string, QueuedPress>(pressed && "action" in line ? [[line.action.id, pressed]] : []);

    // Act
    const isStackedLine = isStacked(line, presses);

    // Assert
    assert.equal(isStackedLine, isWanted);
  });
}

for (const { states, word } of [
  { states: ["Queued", "Queued"], word: "Queued" },
  { states: ["Sending", "Sending"], word: "Sending" },
  { states: ["Sending", "Queued"], word: "Queued" },
  { states: ["Queued", "Starting"], word: "Starting" },
]) {
  test(`a stack of ${states.join(" and ")} reads ${word} at its corner`, () => {
    // Act
    const shown = stackWord(states);

    // Assert
    assert.equal(shown, word);
  });
}

// The CEO, 2026-12-03: the stack's one Send now delivers every queued line as
// one message, in order. The board joins those it holds into the first of
// them, and the harness's key takes those its queue holds, so each of those
// reads Sending from his press; while the board cannot send its first now,
// the harness's key still takes what its queue holds.
const GATE = { can_send_now: false, send_now_why: "Its gate holds the branch." };
const sendCases: { name: string; lines: [Action, HarnessState | undefined][]; target: string; joined: string[]; going: string[] }[] = [
  { name: "three the board holds go from the first, the others joined to it", lines: [[message("q1"), undefined], [message("q2"), undefined], [message("q3"), undefined]], target: "q1", joined: ["q2", "q3"], going: ["q2", "q3"] },
  { name: "one its harness holds and one the board holds go from the board's", lines: [[message("h1", HELD), "Queued"], [message("q2"), undefined]], target: "q2", joined: [], going: ["h1"] },
  { name: "two its harness holds go from the first, by its harness's key", lines: [[message("h1", HELD), "Queued"], [message("h2", HELD), "Queued"]], target: "h1", joined: [], going: ["h2"] },
  { name: "one he sent now and two he queued since go from the first queued since", lines: [[message("q1", { sent_now: true }), undefined], [message("q2"), undefined], [message("q3"), undefined]], target: "q2", joined: ["q3"], going: ["q3"] },
  { name: "one its harness holds goes by its key while the board cannot send its own now", lines: [[message("h1", HELD), "Queued"], [message("q2", GATE), undefined]], target: "h1", joined: [], going: [] },
];
for (const { name, lines, target, joined, going } of sendCases) {
  test(`his stacked messages: ${name}`, () => {
    // Arrange
    const states = lines.map(([action, harnessState]) => queuedState(action, action, harnessState, undefined));

    // Act
    const sent = stackSendNowOf(states);

    // Assert
    assert.deepEqual(typeof sent === "string" ? sent : { target: sent.target.id, with: sent.with, going: sent.going.map((action) => action.id) }, { target, with: joined, going });
  });
}

test("the stack's Send now skips a message still reaching the board, which neither joins the first the board holds nor goes with it", () => {
  // Arrange
  const reaching = message("local-1", { status: "running", created_at: "", message: "Reaching the board.", send_now_why: "It is still reaching the board." });
  const states = [queuedState(reaching, null, undefined, undefined), queuedState(message("q2"), message("q2"), undefined, undefined)];

  // Act
  const sent = stackSendNowOf(states);

  // Assert
  assert.deepEqual(typeof sent === "string" ? sent : { target: sent.target.id, with: sent.with, going: sent.going.map((action) => action.id) }, { target: "q2", with: [], going: [] });
});

for (const { name, lines, why } of [
  { name: "the board cannot type them now", lines: [message("q1", GATE), message("q2", GATE)], why: "Its gate holds the branch." },
  { name: "every one is still reaching the board", lines: [message("local-1", { status: "running", created_at: "", send_now_why: "It is still reaching the board." })], why: "It is still reaching the board." },
]) {
  test(`the stack's Send now says why it cannot go when ${name}`, () => {
    // Arrange
    const states = lines.map((action) => queuedState(action, action.created_at ? action : null, undefined, undefined));

    // Act
    const sent = stackSendNowOf(states);

    // Assert
    assert.equal(sent, why);
  });
}
