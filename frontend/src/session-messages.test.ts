import { test } from "node:test";
import assert from "node:assert/strict";
import { blockOf, callRuns, changeMessages, conversationHead, conversationRows, copyText, DEFAULT_MESSAGE_FONT, fencedParts, MAX_MESSAGE_FONT, messageFontFor, messagesQuery, MIN_MESSAGE_FONT, isPowerShellBlock, olderMessages, pageMessages, parseMessages, parsePage, parseSession, parseWaiting, replyParts, textParts, turnEnds, viewStanding, writtenBlocks, type ConversationRow, type ReplyStep, type SessionMessage } from "./session-messages.ts";
import type { Task } from "./types.ts";

// A message as the supervisor serves it (internal/fleettree/messages.go).
const served = (seq: number, fields: Record<string, unknown> = {}) => ({ id: "m" + seq, seq, kind: "prompt", at: "2026-10-22T09:00:00Z", source: "overlord", text: "prompt " + seq, ...fields });
const held = (...seqs: number[]): SessionMessage[] => parseMessages(seqs.map((seq) => served(seq)));
const seqs = (messages: SessionMessage[]) => messages.map((message) => message.seq);

test("structured tool updates retain full input and ordinary wrapper prose", () => {
  const prose = "The expression text(await ...) is JavaScript.";
  const input = 'text(await tools.exec_command({cmd:"git status"}));\ntext("second line");';
  const call = { kind: "call", tool: "exec", subject: "exec", input, state: "running" };
  const before = parseMessages([served(0, { text: prose }), served(1, { kind: "reply", blocks: [call, { kind: "text", text: prose }] })]);

  const after = changeMessages(before, parseMessages([served(1, { kind: "reply", blocks: [{ ...call, state: "failed", result: "Script failed" }, { kind: "text", text: prose }] })]));

  assert.deepEqual(after.map((message) => [message.id, message.seq]), [["m0", 0], ["m1", 1]]);
  assert.equal(after[0].text, prose);
  assert.deepEqual(after[1].blocks.map((block) => block.kind), ["call", "text"]);
  assert.equal(after[1].blocks[0].input, input);
  assert.equal(after[1].blocks[0].subject, "exec");
  assert.equal(after[1].blocks[0].state, "failed");
  assert.equal(after[1].blocks[0].result, "Script failed");
  assert.equal(after[1].blocks[1].text, prose);
});

test("a reply's blocks keep their text, thinking and calls, with an edit's counts and a sub-agent's node", () => {
  const [reply] = parseMessages([served(3, { kind: "reply", source: undefined, text: undefined, blocks: [
    { kind: "thinking", text: "Look at the reader first" },
    { kind: "text", text: "Reading the file" },
    { kind: "call", call_id: "toolu_1", tool: "Edit", subject: "src/a.ts", state: "done", edit: { added: 2, removed: 1, diff: ["+a", "-b", " c"] } },
    { kind: "call", call_id: "toolu_2", tool: "Agent", subject: "find the handlers", state: "running", agent: { node: "subagent:toolu_2", type: "Explore" } },
    { kind: "call", call_id: "toolu_3", tool: "Read", subject: "shot.png", state: "done", pictures: [{ id: "p1", media_type: "image/png", bytes: 120 }] },
  ] })]);
  assert.equal(reply.kind, "reply");
  assert.deepEqual(reply.blocks.map((block) => block.kind), ["thinking", "text", "call", "call", "call"]);
  assert.deepEqual(reply.blocks[2].edit, { added: 2, removed: 1, diff: ["+a", "-b", " c"] });
  assert.equal(reply.blocks[2].agent, null);
  assert.deepEqual(reply.blocks[3].agent, { node: "subagent:toolu_2", type: "Explore" });
  assert.equal(reply.blocks[3].state, "running");
  assert.deepEqual(reply.blocks[4].pictures, [{ id: "p1", media_type: "image/png", bytes: 120 }]);
});

test("a prompt keeps its source, whether it was queued, and what its command printed", () => {
  const [answer, command, shell] = parseMessages([served(0, { source: "answer", queued: true }), served(1, { source: "slash", text: "/cost", output: "Total cost: $0.12" }), served(2, { source: "shell", text: "git status", output: "clean", errors: "warning" })]);
  assert.equal(answer.source, "answer");
  assert.equal(answer.queued, true);
  assert.deepEqual([command.source, command.text, command.output], ["slash", "/cost", "Total cost: $0.12"]);
  assert.deepEqual([shell.output, shell.errors], ["clean", "warning"]);
});

for (const [what, value] of [["an unknown kind", served(0, { kind: "summary" })], ["an unknown source", served(0, { source: "robot" })], ["an unknown call state", served(0, { kind: "reply", blocks: [{ kind: "call", state: "maybe" }] })], ["a seq that is not a number", served(0, { seq: "1" })]] as const) {
  test(`a message with ${what} is refused`, () => {
    assert.throws(() => parseMessages([value]));
  });
}

test("a page says whether older messages come before it", () => {
  assert.deepEqual(parsePage({ conversation: "a", messages: [served(4)], more: true }).more, true);
  assert.throws(() => parsePage({ conversation: "a", messages: [] }), "more is required");
  for (const conversation of [undefined, "", 4]) assert.throws(() => parsePage({ conversation, messages: [], more: false }));
});

test("a changed message takes the place of the one with its id, and a new one its place by seq", () => {
  const changed = parseMessages([served(1, { text: "edited" }), served(3), served(2)]);
  const next = changeMessages(held(0, 1, 4), changed);
  assert.deepEqual(seqs(next), [0, 1, 2, 3, 4]);
  assert.equal(next[1].text, "edited");
});

test("a page of the same conversation keeps the older messages read before it, and another conversation's replaces them", () => {
  const before = { conversation: "a", messages: held(10, 11, 12, 13), more: true, waiting: [] };
  const renewed = pageMessages(before, { conversation: "a", messages: held(12, 13, 14), more: true, waiting: [] });
  assert.deepEqual(seqs(renewed.messages), [10, 11, 12, 13, 14]);
  assert.equal(renewed.more, true, "the older messages' own more");
  const cleared = parseMessages([served(0, { id: "new0" })]);
  assert.deepEqual(pageMessages(before, { conversation: "b", messages: cleared, more: false, waiting: [] }), { conversation: "b", messages: cleared, more: false, waiting: [] });
  assert.deepEqual(pageMessages(before, { conversation: "b", messages: held(12, 13), more: false, waiting: [] }), { conversation: "b", messages: held(12, 13), more: false, waiting: [] }, "colliding IDs do not mix conversations");
  assert.deepEqual(pageMessages(before, { conversation: "b", messages: [], more: false, waiting: [] }), { conversation: "b", messages: [], more: false, waiting: [] }, "an empty conversation holds nothing");
  assert.deepEqual(pageMessages({ conversation: "", messages: [], more: false, waiting: [] }, { conversation: "a", messages: held(3, 4), more: true, waiting: [] }), { conversation: "a", messages: held(3, 4), more: true, waiting: [] });
});

test("a page says what its harness holds now, and a page of older messages leaves that alone", () => {
  const prompt = { id: "q1", at: "2026-11-05T12:00:00Z", source: "overlord", text: "check the phone too", sending: false, action: "a1" };
  const waiting = parseWaiting([prompt]);
  assert.deepEqual(waiting, [prompt]);
  assert.deepEqual(parsePage({ conversation: "a", messages: [], more: false, waiting: [prompt] }).waiting, waiting);
  assert.deepEqual(parsePage({ conversation: "a", messages: [], more: false }).waiting, [], "a page with none leaves it out");
  assert.deepEqual(parseWaiting([{ ...prompt, source: undefined }])[0].source, "");
  assert.equal(parseWaiting([{ ...prompt, sending: undefined }])[0].sending, false);
  assert.throws(() => parseWaiting([{ ...prompt, source: "elsewhere" }]));
  assert.deepEqual(parseWaiting([{ ...prompt, sending: true }]), [{ ...prompt, sending: true }]);
  assert.throws(() => parseWaiting([{ ...prompt, sending: "yes" }]));
  assert.equal(parseWaiting([{ ...prompt, action: undefined }])[0].action, "", "a prompt typed in the terminal names no board message");
  assert.throws(() => parseWaiting([{ ...prompt, action: 1 }]));
  const before = { conversation: "a", messages: held(10, 11, 12), more: true, waiting };
  assert.deepEqual(pageMessages(before, { conversation: "a", messages: held(11, 12, 13), more: true, waiting: [] }).waiting, [], "a renewed stream's page ends a wait");
  assert.deepEqual(pageMessages({ ...before, waiting: [] }, { conversation: "a", messages: held(11, 12), more: true, waiting }).waiting, waiting, "and starts one");
  assert.deepEqual(olderMessages(before, { conversation: "a", messages: held(8, 9), more: false, waiting: [] }).waiting, waiting);
});

test("an older page goes before the first message held, and what it repeats is dropped", () => {
  const prior = { conversation: "a", messages: held(5, 6), more: true, waiting: [] };
  const next = olderMessages(prior, { conversation: "a", messages: held(2, 3, 4, 5), more: false, waiting: [] });
  assert.deepEqual(seqs(next.messages), [2, 3, 4, 5, 6]);
  assert.equal(next.more, false);
  assert.deepEqual(olderMessages(prior, { conversation: "b", messages: held(2, 3), more: false, waiting: [] }), prior);
});

test("a newest page clears abandoned usage while older pagination keeps current usage", () => {
  const before = parsePage({ conversation: "a", messages: [served(0), served(1, { kind: "reply" })], more: false,
    usage: { input_tokens: 12000, context_tokens: 24000, context_window: 100000 } });
  const reset = parsePage({ conversation: "b", messages: [served(0)], more: false });

  const next = pageMessages(before, reset);

  assert.deepEqual(next.messages, reset.messages);
  assert.equal(next.usage, undefined, "the surviving prompt does not keep the abandoned reply's statistics");
  assert.deepEqual(olderMessages(before, reset).usage, before.usage, "older pagination is not an authoritative usage reset");
});

const task = (fields: Partial<Task>) => ({ id: "cg-one", harness: "claude", backend: "native", generation: "s1", phase: "working", archived: false, ...fields }) as Task;

test("supported native sessions have messages for the current goblin generation and CEO host", () => {
  const ceo = { ceo_terminal: "t-7", ceo_harness: "claude" };
  assert.equal(messagesQuery(ceo, task({})), "task=cg-one&generation=s1");
  assert.equal(messagesQuery(ceo, task({ harness: "pi" })), "task=cg-one&generation=s1", "a pi goblin's conversation reads too");
  assert.equal(messagesQuery(ceo, task({ phase: "paused" })), "task=cg-one&generation=s1", "a paused goblin's conversation still reads");
  assert.equal(messagesQuery(ceo), "ceo=t-7");
  assert.equal(messagesQuery({ ...ceo, ceo_terminal_since: "restart-2" }), "ceo=t-7&since=restart-2");
  assert.equal(messagesQuery({ ceo_terminal: "t-7", ceo_harness: "pi" }), "ceo=t-7", "a pi CEO");
  assert.equal(messagesQuery(ceo, task({ harness: "codex" })), "task=cg-one&generation=s1", "a Codex goblin reads its rollout without hooks");
  for (const [why, other] of [["a goblin in Herdr", task({ backend: "herdr" })], ["a task not started", task({ generation: "" })], ["a stopped goblin", task({ phase: "stopped" })], ["a retired goblin", task({ archived: true })]] as const) {
    assert.equal(messagesQuery(ceo, other), "", why);
  }
  assert.equal(messagesQuery({ ceo_terminal: "", ceo_harness: "claude" }), "", "the CEO in Herdr");
  assert.equal(messagesQuery({ ceo_terminal: "t-7", ceo_harness: "codex" }), "ceo=t-7", "a Codex CEO reads its rollout without hooks");
  assert.equal(messagesQuery({ ceo_terminal: "t-7", ceo_harness: "" }), "", "a CEO that has not registered its harness");
});

test("a reply's code blocks, headings and prose are drawn apart, a code block exactly as written with the language its fence names", () => {
  const text = "## The plan\n\nFirst **read** it:\n\n```go\nfunc a() {\n\n    return\n}\n```\nThen `b`.\n~~~\nopen to the end\n  indented";
  assert.deepEqual(textParts(text), [
    { kind: "heading", text: "The plan" },
    { kind: "prose", text: "\nFirst **read** it:\n" },
    { kind: "code", text: "func a() {\n\n    return\n}", language: "go" },
    { kind: "prose", text: "Then `b`." },
    { kind: "code", text: "open to the end\n  indented", language: "" },
  ]);
  assert.deepEqual(textParts("````\n```\nstill code\n````"), [{ kind: "code", text: "```\nstill code", language: "" }], "a shorter fence inside a longer one is code");
  assert.deepEqual(textParts("``` c++ \nint a;\n```"), [{ kind: "code", text: "int a;", language: "c++" }], "a language with symbols, spaced from its fence");
  assert.deepEqual(textParts(""), []);
  assert.deepEqual(textParts("#hashtag is prose"), [{ kind: "prose", text: "#hashtag is prose" }]);
});

// A question's words are shown as written, markup included, so a block it
// fences is drawn apart (#2524) while a line that starts as a heading stays
// in its words.
test("a text's fenced blocks are told apart from its words, which keep a heading's line as written", () => {
  // Arrange
  const text = "# Which release?\r\n\r\nIt stopped at this prompt:\r\n\r\n```\r\nReplace it?\r\n  1. Yes\r\n```\r\n- **Keep it**";

  // Act
  const parts = fencedParts(text);

  // Assert
  assert.deepEqual(parts, [
    { kind: "prose", text: "# Which release?\n\nIt stopped at this prompt:\n" },
    { kind: "code", text: "Replace it?\n  1. Yes", language: "" },
    { kind: "prose", text: "- **Keep it**" },
  ]);
  assert.deepEqual(fencedParts("no fence"), [{ kind: "prose", text: "no fence" }]);
  assert.deepEqual(fencedParts(" \n"), []);
});

// A fence the view counts is one the server counts (codeFences in
// internal/supervisor/code_run.go), so the fence a Run names is the one the
// server reads back: only spaces and tabs may stand before a fence's mark.
test("only spaces and tabs indent a fence, so the view counts the fences the server counts", () => {
  for (const indent of [" ", "\t", " \t "]) {
    assert.deepEqual(textParts(indent + "```powershell\nGet-Date\n" + indent + "```"), [{ kind: "code", text: "Get-Date", language: "powershell" }], JSON.stringify(indent));
  }
  for (const indent of [" ", "\v", "　", "﻿"]) {
    const text = indent + "```text\nfoo\n```\n```powershell\nA\n```\n```powershell\nB\n```";
    const fences = textParts(text).filter((part) => part.kind === "code");
    assert.deepEqual(fences, [{ kind: "code", text: "```powershell\nA", language: "" }, { kind: "code", text: "B", language: "powershell" }], JSON.stringify(indent));
  }
});

test("a reply draws each run of calls as one stack between its words, and leaves out blocks with no words", () => {
  // Arrange
  const [reply] = parseMessages([served(0, { kind: "reply", blocks: [
    { kind: "thinking", text: "Plan it" }, { kind: "text", text: "Reading." }, { kind: "call", tool: "Read", state: "done" }, { kind: "call", tool: "Grep", state: "done" },
    { kind: "thinking", text: "" }, { kind: "text", text: "\n\n" }, { kind: "text", text: "Found it." }, { kind: "call", tool: "Edit", state: "running" },
  ] })]);
  const [read, grep, , , , edit] = reply.blocks.slice(2);

  // Act
  const parts = replyParts(reply.blocks);

  // Assert
  assert.deepEqual(parts, [
    { kind: "thinking", at: 0, text: "Plan it" }, { kind: "text", at: 1, text: "Reading." }, { kind: "steps", at: 2, steps: [{ at: 2, block: read }, { at: 3, block: grep }] },
    { kind: "text", at: 6, text: "Found it." }, { kind: "steps", at: 7, steps: [{ at: 7, block: edit }] },
  ]);
  assert.deepEqual(replyParts([]), []);
});

test("Copy copies a command with what it printed, and a compaction its summary", () => {
  const [command, compaction] = parseMessages([
    served(1, { source: "shell", text: "git status", output: "clean", errors: "warning" }),
    served(2, { kind: "compaction", source: undefined, text: "The summary", trigger: "auto" }),
  ]);
  assert.equal(copyText(command), "git status\n\nclean\n\nwarning");
  assert.equal(copyText(compaction), "The summary");
});

test("the message text steps a pixel at a time between the terminals' bounds and Ctrl+0 restores it", () => {
  assert.equal(messageFontFor("=", 16), 17);
  assert.equal(messageFontFor("+", 16), 17);
  assert.equal(messageFontFor("-", 16), 15);
  assert.equal(messageFontFor("0", 22), DEFAULT_MESSAGE_FONT);
  assert.equal(messageFontFor("=", MAX_MESSAGE_FONT), MAX_MESSAGE_FONT);
  assert.equal(messageFontFor("-", MIN_MESSAGE_FONT), MIN_MESSAGE_FONT);
  assert.equal(messageFontFor("a", 16), null);
});

test("only the last reply of each turn ends it, and the newest only once the session stops working", () => {
  // Arrange: two turns, the first of three replies with a compaction and a
  // notice inside it, then an interrupted turn, then one he queued into the
  // last turn.
  const reply = (seq: number) => served(seq, { kind: "reply", source: undefined, text: undefined, blocks: [{ kind: "text", text: "reply " + seq }] });
  const messages = parseMessages([
    served(0), reply(1), served(2, { kind: "compaction", source: undefined, text: "summary" }), reply(3), served(4, { source: "notice" }), reply(5),
    served(6), reply(7), served(8, { kind: "interrupt", source: undefined, text: undefined }),
    served(9), reply(10), served(11, { queued: true }), reply(12),
  ]);

  // Act
  const finished = turnEnds(messages, false);
  const working = turnEnds(messages, true);

  // Assert
  assert.deepEqual([...finished].sort(), ["m12", "m5", "m7"]);
  assert.deepEqual([...working].sort(), ["m5", "m7"]);
  assert.deepEqual([...turnEnds([], false)], []);
});

test("a call's plan keeps each step's words and state, and a state the board does not draw is refused", () => {
  // Arrange
  const call = (status: string) => served(4, { kind: "reply", source: undefined, text: undefined, blocks: [
    { kind: "call", tool: "TodoWrite", state: "done", plan: [{ text: "Read the touch handlers", status: "completed" }, { text: "Fix the swipe", status }] },
  ] });

  // Act
  const [reply] = parseMessages([call("in_progress")]);

  // Assert
  assert.deepEqual(reply.blocks[0].plan, [{ text: "Read the touch handlers", status: "completed" }, { text: "Fix the swipe", status: "in_progress" }]);
  assert.deepEqual(parseMessages([served(5, { kind: "reply", source: undefined, blocks: [{ kind: "text", text: "Done." }] })])[0].blocks[0].plan, []);
  assert.throws(() => parseMessages([call("blocked")]));
});

test("a disjoint newest page replaces held history so older pagination can fill the gap", () => {
  const previous = { conversation: "a", messages: held(...Array.from({ length: 50 }, (_, index) => index)), more: false, waiting: [] };
  const newest = { conversation: "a", messages: held(...Array.from({ length: 50 }, (_, index) => index + 100)), more: true, waiting: [] };
  const next = pageMessages(previous, newest);
  assert.deepEqual(next, newest);
  const recovered = olderMessages(next, { conversation: "a", messages: held(...Array.from({ length: 50 }, (_, index) => index + 50)), more: true, waiting: [] });
  assert.deepEqual(seqs(recovered.messages), Array.from({ length: 100 }, (_, index) => index + 50));
});

// What the fleet's stream says of a session, as /api/messages sends it in a
// session event: the newest turn, whether it runs, ended or was never
// reported, and where the head of the stream is.
const reported = (fields: Record<string, unknown> = {}) => ({ conversation: "a", turn: "m0", state: "running", newest: 1, head: 3, ...fields });
// He drew the prompt and its first reply of conversation a.
const drawn = conversationHead({ conversation: "a", messages: held(0, 1) });

for (const { what, report, received, standing } of [
  { what: "a turn the stream says runs, drawn to its end, is working", report: reported(), received: drawn, standing: { isBehind: false, isWorking: true } },
  { what: "a drawn turn the stream says ended never draws a working indicator", report: reported({ state: "ended" }), received: drawn, standing: { isBehind: false, isWorking: false } },
  { what: "a stream whose head is past what the view drew is behind, not working", report: reported({ newest: 4 }), received: drawn, standing: { isBehind: true, isWorking: false } },
  { what: "a newer turn the view holds back while he reads up is behind before any session event names it", report: null, received: { conversation: "a", newest: 3 }, standing: { isBehind: true, isWorking: false } },
  { what: "a newer turn the view holds back is behind, though the stream still says the drawn turn runs", report: reported(), received: { conversation: "a", newest: 3 }, standing: { isBehind: true, isWorking: false } },
  { what: "a newer conversation is behind, though its seqs are lower than those drawn", report: reported({ conversation: "b", newest: 0 }), received: { conversation: "b", newest: 0 }, standing: { isBehind: true, isWorking: false } },
  { what: "a turn no harness reported draws no indicator", report: reported({ state: "unknown", why: "no hooks" }), received: drawn, standing: { isBehind: false, isWorking: false } },
  { what: "a session the board hears nothing of yet is neither behind nor working", report: null, received: drawn, standing: { isBehind: false, isWorking: false } },
]) {
  test(what, () => {
    // Act
    const actual = viewStanding(report && parseSession(report), drawn, received);

    // Assert
    assert.deepEqual(actual, standing);
  });
}

test("a session event carries the conversation it names, and why no harness reported its turn", () => {
  const report = parseSession(reported({ state: "unknown", why: "no hooks" }));
  assert.equal(report.conversation, "a");
  assert.equal(report.why, "no hooks");
});

test("a conversation's head is its newest message, and -1 while it holds none", () => {
  assert.deepEqual(conversationHead({ conversation: "a", messages: held(2, 7) }), { conversation: "a", newest: 7 });
  assert.deepEqual(conversationHead({ conversation: "a", messages: [] }), { conversation: "a", newest: -1 });
});

test("a session event carries why its record is stale or its stream cannot be kept, and says neither when it omits them", () => {
  // Arrange
  const cases = [
    { what: "a stale record", value: reported({ stale: "The record names ceo-9." }), stale: "The record names ceo-9.", problem: "" },
    { what: "a stream that cannot be kept", value: reported({ problem: "disk full" }), stale: "", problem: "disk full" },
    { what: "a current record", value: reported(), stale: "", problem: "" },
  ];
  for (const { what, value, stale, problem } of cases) {
    // Act
    const report = parseSession(value);

    // Assert
    assert.deepEqual({ stale: report.stale, problem: report.problem }, { stale, problem }, what);
  }
  assert.throws(() => parseSession(reported({ stale: 9 })), /Invalid/, "a stale reason that is not words");
});

test("a session event without the fields the board draws is refused", () => {
  for (const [what, value] of [["an unknown turn state", reported({ state: "maybe" })], ["a newest that is not a number", reported({ newest: "4" })]] as const) {
    assert.throws(() => parseSession(value), /Invalid/, what);
  }
});

// A reply's blocks as the supervisor serves them, each call by its tool and
// state, with any other fields it needs.
const reply = (blocks: Record<string, unknown>[]) => parseMessages([served(9, { kind: "reply", blocks })])[0].blocks;
const call = (tool = "Bash", state = "done", fields: Record<string, unknown> = {}) => ({ kind: "call", tool, subject: tool, state, ...fields });
const thinking = (text: string) => ({ kind: "thinking", text });
// A reply's blocks as one stack of steps, each at its place, and how the
// stack shows: a fold by where it starts and how many calls it holds, and
// each other step by its call's state, or as thinking, at its place.
const steps = (blocks: ReturnType<typeof reply>): ReplyStep[] => blocks.map((block, at) => ({ at, block }));
const shape = (stack: ReplyStep[]) => callRuns(stack).map((run) => run.kind === "fold"
  ? "fold " + run.steps[0].at + "+" + run.steps.filter((step) => step.block.kind === "call").length
  : (run.step.block.kind === "call" ? run.step.block.state : run.step.block.kind) + " " + run.step.at);

for (const [name, blocks, want] of [
  ["five finished commands fold into one row", [call(), call(), call(), call(), call()], ["fold 0+5"]],
  ["one finished call stays its own row", [call("Read")], ["done 0"]],
  ["the newest call still running stays a live row beside the folded ones", [call("Read"), call("Read"), call(), call(), call(), call("Bash", "running")], ["fold 0+5", "running 5"]],
  ["a failed call is never folded and splits the run", [call(), call(), call("Bash", "failed"), call(), call()], ["fold 0+2", "failed 2", "fold 3+2"]],
  ["denied and interrupted calls stay rows", [call("Bash", "denied"), call("Bash", "interrupted")], ["denied 0", "interrupted 1"]],
  ["a question, a plan or a baby goblin stays its row", [
    call("AskUserQuestion"), call("request_user_input"),
    call("TodoWrite", "done", { plan: [{ text: "Read", status: "completed" }] }), call("Task", "done", { agent: { node: "subagent:a", type: "Explore" } }),
  ], ["done 0", "done 1", "done 2", "done 3"]],
  ["calls with pictures fold with the calls beside them, as the folded row shows their thumbnails", [
    call("Read", "done", { pictures: [{ id: "p1", media_type: "image/png", bytes: 1 }] }), call(), call("view_image", "done", { pictures: [{ id: "p2", media_type: "image/png", bytes: 1 }] }),
  ], ["fold 0+3"]],
  ["a call whose outcome was never recorded folds with finished ones", [call("Read", "done", { state: undefined }), call("Read")], ["fold 0+2"]],
  ["the thinking before each finished call folds with them, as the CEO thinks before each command", [thinking("First"), call(), thinking("Then"), call(), thinking("Last"), call()], ["fold 0+3"]],
  ["the thinking before a call that is never folded stays a line above it", [call(), call(), thinking("Why"), call("Bash", "failed"), call(), call()], ["fold 0+2", "thinking 2", "failed 3", "fold 4+2"]],
  ["a lone call keeps its thinking as a line of its own", [thinking("One"), call()], ["thinking 0", "done 1"]],
] as const) {
  test("calls: " + name, () => {
    assert.deepEqual(shape(steps(reply([...blocks]))), want);
  });
}

test("reply text breaks a run of calls, and a blank text between calls does not", () => {
  const blocks = reply([call(), call(), { kind: "text", text: "Checked." }, call(), { kind: "text", text: "\n\n" }, call(), call()]);

  const runs = replyParts(blocks).map((part) => part.kind === "steps" ? shape(part.steps) : [part.kind]);

  assert.deepEqual(runs, [["fold 0+2"], ["text"], ["fold 3+3"]]);
});

for (const [name, blocks, want] of [
  ["thinking before a call goes into the call's stack of steps, and thinking before words or at the end stays a line of its own",
    [thinking("Check the branch"), call(), thinking("Then the log"), call(), thinking("Say it"), { kind: "text", text: "Both pass." }, thinking("Done")], ["steps 0,1,2,3", "thinking 4", "text 5", "thinking 6"]],
  ["thinking after a stack's last call is a part of its own after the steps, never a step of them", [call(), call(), thinking("Next")], ["steps 0,1", "thinking 2"]],
] as const) {
  test(name, () => {
    // Act
    const parts = replyParts(reply([...blocks])).map((part) => part.kind === "steps" ? "steps " + part.steps.map((step) => step.at).join(",") : part.kind + " " + part.at);

    // Assert
    assert.deepEqual(parts, want);
  });
}

// The CEO's conversation as the supervisor serves it: his prompt and the
// replies of its model, one message for each answer, each a minute apart.
const said = (seq: number, text: string) => served(seq, { text });
const answered = (seq: number, ...blocks: Record<string, unknown>[]) => served(seq, { kind: "reply", at: "2026-10-22T09:" + String(seq).padStart(2, "0") + ":00Z", source: undefined, text: undefined, blocks });
// rowsOf names each row by the messages it holds.
const rowsOf = (rows: ConversationRow[]) => rows.map((row) => (row.members?.map((member) => member.message.id) ?? [row.id]).join("+"));

test("the CEO's replies that open with no words join the reply before them into one row, so the calls between its texts fold together", () => {
  // Arrange
  const messages = parseMessages([
    said(0, "Check the branch"),
    answered(1, { kind: "text", text: "Checking." }, call()), answered(2, call()), answered(3, thinking("Next"), call()), answered(4),
    answered(5, thinking("Sum it up"), { kind: "text", text: "All pass." }),
    served(6, { kind: "interrupt" }), answered(7, call()), served(8, { source: "notice", text: "Stop hook feedback" }), answered(9, call()),
  ]);

  // Act
  const rows = conversationRows(messages, []);

  // Assert
  assert.deepEqual(rowsOf(rows), ["m0", "m1+m2+m3+m4", "m5", "m6", "m7", "m8", "m9"]);
  const joined = rows[1];
  assert.deepEqual([joined.id, joined.seq, joined.kind, joined.at], ["m1", 1, "reply", messages[4].at]);
  assert.deepEqual(joined.blocks, messages.slice(1, 5).flatMap((message) => message.blocks));
  assert.deepEqual(joined.members?.map((member) => member.at), [0, 2, 3, 5]);
  assert.equal(rows[0], messages[0]);
});

test("a message that began a row keeps beginning one as an older page is read in above it, so the row he reads from stays", () => {
  // Arrange
  const [asked, opening, first, second] = parseMessages([said(0, "Check"), answered(1, { kind: "text", text: "Checking." }, call()), answered(2, call()), answered(3, call())]);
  const drawn = conversationRows([first, second], []);

  // Act
  const rows = conversationRows([asked, opening, first, second], drawn);

  // Assert
  assert.deepEqual(rowsOf(drawn), ["m2+m3"]);
  assert.deepEqual(rowsOf(rows), ["m0", "m1", "m2+m3"]);
  assert.equal(rows[2], drawn[0]);
  assert.deepEqual(rowsOf(conversationRows([asked, opening, first, second], [])), ["m0", "m1+m2+m3"]);
});

test("a joined row is the row drawn before while its messages stay the same, and keeps its id as the next reply with no words joins it", () => {
  // Arrange
  const [opening, first, next] = parseMessages([answered(1, { kind: "text", text: "Checking." }, call()), answered(2, call()), answered(3, call())]);
  const drawn = conversationRows([opening, first], []);

  // Act
  const same = conversationRows([opening, first], drawn);
  const grown = conversationRows([opening, first, next], drawn);

  // Assert
  assert.equal(same[0], drawn[0]);
  assert.deepEqual(rowsOf(grown), ["m1+m2+m3"]);
  assert.equal(grown[0].id, "m1");
});

test("a call keeps the id the supervisor served, and one served without an id has none", () => {
  const blocks = reply([call("Bash", "done", { call_id: "toolu_9" }), call("Read")]);

  const ids = blocks.map((block) => block.call_id);

  assert.deepEqual(ids, ["toolu_9", ""]);
});

for (const [language, text, isPowerShell] of [
  ["powershell", "Get-Date", true],
  ["pwsh", "Get-ChildItem", true],
  ["PS1", "Write-Output ok", true],
  ["powershell", "! Get-Date", true],
  ["", "powershell -NoProfile -Command Get-Date", true],
  ["", "pwsh.exe -c 'Get-Date'", true],
  ["", "! powershell -NoProfile", true],
  ["", "  ! pwsh", true],
  ["", "Get-Date", false],
  ["", "powershellish --help", false],
  ["bash", "powershell -c ls", false],
  ["python", "powershell = 1", false],
  ["powershell", "  ", false],
  ["", "", false],
] as const) {
  test(`a ${language || "untagged"} block holding ${JSON.stringify(text)} ${isPowerShell ? "is" : "is not"} a PowerShell command a reply's Run runs`, () => {
    // Act
    const isRunnable = isPowerShellBlock(language, text);

    // Assert
    assert.equal(isRunnable, isPowerShell);
  });
}

test("only words written whole may run their code blocks: none of the newest message's while the session works, on its own row or joined", () => {
  // Arrange
  const messages = parseMessages([said(0, "Check"), answered(1, { kind: "text", text: "Run this" }, call()), answered(2, call(), { kind: "text", text: "Or this" }), answered(3, { kind: "text", text: "Then this" })]);
  const rows = conversationRows(messages, []);
  const earlier = messages.slice(0, 3);

  // Act
  const working = rows.map((row) => writtenBlocks(row, messages, true));
  const stopped = rows.map((row) => writtenBlocks(row, messages, false));
  const joinedWorking = conversationRows(earlier, []).map((row) => writtenBlocks(row, earlier, true));

  // Assert
  assert.deepEqual(working, [0, 4, 0]);
  assert.deepEqual(stopped, [0, 4, 1]);
  assert.deepEqual(joinedWorking, [0, 2]);
});

test("a code block of a joined row runs by the message it came in and its place there", () => {
  // Arrange
  const [, joined] = conversationRows(parseMessages([said(0, "Check"), answered(1, { kind: "text", text: "Run this" }, call()), answered(2, call(), { kind: "text", text: "Or this" })]), []);

  // Act
  const sources = [0, 1, 2, 3].map((at) => blockOf(joined, at));

  // Assert
  assert.deepEqual(sources, [{ message: "m1", block: 0 }, { message: "m1", block: 1 }, { message: "m2", block: 0 }, { message: "m2", block: 1 }]);
});
