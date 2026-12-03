import test from "node:test";
import assert from "node:assert/strict";
import { answerMark, answerReason, answeredBy, answeredElsewhere, answeredLabel, canChange, chosenOption, closedElsewhere, doneLine, holdsUnsent, itemFor, newestItemOf, nextOpenKey, notSent, openKeys, outcomeIcon, questionOutcome, questionPage, reviewLine, sendState, settledIcon, settledItems, settledLabel, standingWho, waitingItems, waitReason, waitsOnOverlord, waitTarget, withClosed } from "./commandQueue.ts";
import type { Action, Review } from "./types.ts";
import { parseClosedItems, parseSnapshot, type BoardActivity } from "./types.ts";

const question = (id: string, task: string, created_at: string, status = "pending", extra: Record<string, unknown> = {}) => ({ id, identity: "i-" + id, task, created_at, status, options: ["A", "B"], ...extra });
const review = (id: string, task: string, created_at: string, state = "open", extra: Record<string, unknown> = {}) => ({ id, identity: "r-" + id, task, title: "Look at " + id, created_at, updated_at: created_at, state, ...extra });

test("a goblin's wait on the Overlord is a status card, anything else under review is answered", () => {
  const cases: [string, Partial<Review>, boolean][] = [
    ["a goblin waiting on him", { id: "waiting-billing-7", task: "billing" }, true],
    ["another goblin's wait id", { id: "waiting-billing-7", task: "notes" }, false],
    ["a goblin's review page", { id: "plan-billing", task: "billing" }, false],
    ["the CEO's own item", { id: "waiting--7", task: "" }, false],
  ];
  for (const [name, fields, want] of cases) assert.equal(waitsOnOverlord(fields as Review), want, name);
});

test("a goblin's wait opens what it waits on: its page, a file it delivered, or the link it gave, never its question to the CEO", () => {
  const wait = (title: string, extra: Record<string, unknown> = {}) => review("waiting-billing-7", "billing", "2026-09-27T10:00:00Z", "open", { title: "Waiting on you: " + title, ...extra });
  const target = (item: ReturnType<typeof wait>, others: { questions?: unknown[]; reviews?: unknown[] } = {}) => {
    const snapshot = parseSnapshot({ healthy: true, questions: others.questions || [], reviews: [item, ...(others.reviews || [])] });
    return waitTarget((snapshot.reviews || []).find((candidate) => candidate.id === "waiting-billing-7")!, snapshot);
  };
  const page = "http://127.0.0.1:4387/p/plan";
  assert.deepEqual(target(wait("pick a plan (page " + page + ")", { lavish: page })), { kind: "page", url: page, label: "Open review" });
  assert.equal(target(wait("answer my question"), { questions: [question("notify-billing-5", "billing", "2026-09-27T09:00:00Z"), question("notify-billing-6", "billing", "2026-09-27T09:30:00Z")] }), null, "its own question is the CEO's to answer, so the wait opens nothing");
  assert.deepEqual(target(wait("read the report"), { reviews: [review("report-billing", "billing", "2026-09-27T09:00:00Z", "open", { document: { name: "report.pdf", size: 10, kind: "application/pdf" } }), review("report-notes", "notes", "2026-09-27T09:00:00Z", "open", { document: { name: "notes.pdf", size: 10, kind: "application/pdf" } })] }),
    { kind: "item", key: "review:report-billing", label: "Open the file" });
  assert.deepEqual(target(wait("sign in to Stripe, then tell me", { link: "https://dashboard.stripe.com/login" })), { kind: "page", url: "https://dashboard.stripe.com/login", label: "Open the link" });
  assert.equal(target(wait("log in to Stripe")), null, "a wait that names nothing to open offers nothing");
  // The Overlord, 2026-09-28: a card offered Open the link for a hostname the
  // goblin only named in its prose. Only the link the goblin gave opens.
  assert.equal(target(wait("so https://mcp.precisiondocs.ai serves the connector")), null, "a web address in the prose is not the link");
  assert.equal(target(wait("open it", { link: "file:///C:/secret.txt" })), null, "only a web link opens");
});

test("a wait's card reads the goblin's reason, without the queue's prefix or the page it already opens", () => {
  const page = "http://127.0.0.1:4387/p/plan";
  const reason = (title: string, lavish = "") => waitReason(review("waiting-billing-7", "billing", "2026-09-27T10:00:00Z", "open", { title, lavish }) as unknown as Review);
  assert.equal(reason("Waiting on you: log in to Stripe"), "log in to Stripe");
  assert.equal(reason("Waiting on you: pick a plan (page " + page + ")", page), "pick a plan");
  assert.equal(reason("A title without the prefix"), "A title without the prefix");
  assert.equal(reason("Waiting on you: Add the records\n| Type | Name |\n| --- | --- |\n| CNAME | `mcp` |"), "Add the records\n| Type | Name |\n| --- | --- |\n| CNAME | `mcp` |");
});

// The Overlord, 2026-10-02: "The Command Center should only give me questions
// that the CFO has for the Overlord, for me." A goblin's question is the
// CEO's to answer, so it is never offered to him: it does not wait in the
// stack, is not announced, is not what its goblin has waiting on him, and no
// wait points at it. Once answered it is in History like any other.
test("a goblin's question is the CEO's to answer: it never waits on the Overlord, and is in History once answered", () => {
  const snapshot = parseSnapshot({ healthy: true,
    tasks: [{ id: "billing", phase: "blocked", generation: "g1", verified: false, archived: false, merged: false }],
    questions: [question("g-asks", "billing", "2026-10-02T19:14:14Z"), question("ceo-asks", "", "2026-10-02T19:20:00Z"),
      question("g-answered", "billing", "2026-10-02T19:00:00Z", "succeeded", { answered_by: "ceo", answered_option: "A", answered_at: "2026-10-02T19:01:00Z" }),
      question("g-on-its-page", "billing", "2026-10-02T19:10:00Z")],
    reviews: [review("plan-billing", "billing", "2026-10-02T19:09:00Z"), review("waiting-billing-9", "billing", "2026-10-02T19:15:00Z", "open", { title: "Waiting on you: answer my question" })],
  });
  assert.deepEqual(waitingItems(snapshot).map((item) => item.key), ["question:ceo-asks", "review:plan-billing", "review:waiting-billing-9"], "only what is for him waits");
  assert.deepEqual([...openKeys(snapshot)].sort(), ["question:ceo-asks", "review:plan-billing", "review:waiting-billing-9"], "a goblin's question is never announced; its page made for his eyes is");
  assert.equal(newestItemOf(snapshot, "billing")?.key, "review:waiting-billing-9", "what its goblin has waiting on him is never its question to the CEO");
  assert.equal(waitTarget((snapshot.reviews || []).find((candidate) => candidate.id === "waiting-billing-9")!, snapshot), null, "a wait never opens a question that is the CEO's to answer");
  assert.deepEqual(settledItems(snapshot).map((item) => item.key), ["question:g-answered"], "answered, it is in History; still waiting on the CEO, it is not");
});

// The Overlord, 2026-10-13, at a CEO bar saying a question had waited twenty
// minutes: "the command center is not asking me every question". A goblin's
// question the CEO has left for ten minutes, as long as the bar waits before
// it says so, is his to answer too: it waits in his Command Center and is
// what its goblin has waiting on him, while one the CEO has had for less is
// still only the CEO's.
test("a goblin's question the CEO has left for ten minutes waits on the Overlord too", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, at: "2026-10-13T14:03:01Z",
    tasks: [{ id: "billing", phase: "blocked", generation: "g1", verified: false, archived: false, merged: false }],
    questions: [question("left", "billing", "2026-10-13T13:43:01Z"), question("fresh", "billing", "2026-10-13T13:55:00Z"), question("answered", "billing", "2026-10-13T13:00:00Z", "succeeded")],
  });

  // Act
  const waiting = waitingItems(snapshot).map((item) => item.key);

  // Assert
  assert.deepEqual(waiting, ["question:left"]);
  assert.deepEqual([...openKeys(snapshot)], ["question:left"]);
  assert.equal(newestItemOf(snapshot, "billing")?.key, "question:left");
});

// The Overlord, 2026-10-17, at "Wanda - API Ace is waiting on you" beside the
// decision she waited for, with no decision button: "These follow-ups should
// not be notifications in the Command Center, that can be removed. But the
// initial one is critical, and should still stay." A goblin's wait its goblin
// declared to follow the open decision, by that question's ID, never waits on
// him while that question does; the supervisor closes it when the question is
// answered, so an open wait is never hidden past it.
test("a goblin's follow-up wait never waits on the Overlord beside the open decision it follows", () => {
  const at = "2026-10-17T18:30:00Z";
  const wait = (follows: string) => review("waiting-pd-mcp-only-9", "pd-mcp-only", "2026-10-17T18:16:11Z", "open", { title: "Waiting on you: Waiting for the Overlord's answer on the parity tool sizing", follows });
  const decision = question("pd-connector-parity", "", "2026-10-17T18:16:04Z", "pending", { for_task: "pd-mcp-only" });
  const ownQuestion = question("notify-pd-mcp-only-8", "pd-mcp-only", "2026-10-17T18:15:30Z");
  const cases: [string, unknown[], unknown[], string[]][] = [
    ["the CEO's open question for the goblin shows alone", [decision], [wait(decision.id)], ["question:pd-connector-parity"]],
    ["the goblin's own open question, left to him, shows alone", [ownQuestion], [wait(ownQuestion.id)], ["question:notify-pd-mcp-only-8"]],
    ["a wait that follows no decision is its own card beside one", [decision], [wait("")], ["question:pd-connector-parity", "review:waiting-pd-mcp-only-9"]],
    ["a wait that follows another question is its own card", [decision], [wait("notify-pd-mcp-only-2")], ["question:pd-connector-parity", "review:waiting-pd-mcp-only-9"]],
    ["once its decision is no longer open, a wait still open shows", [{ ...decision, status: "succeeded", answer_id: "a-1", answered_by: "overlord" }], [wait(decision.id)], ["review:waiting-pd-mcp-only-9"]],
    ["the supervisor's close of it with the answer leaves nothing", [{ ...decision, status: "queued", answer_id: "a-1" }], [{ ...wait(decision.id), state: "answered", answered_by: "overlord", answered_in: "question" }], []],
  ];
  for (const [name, questions, reviews, want] of cases) {
    // Arrange
    const snapshot = parseSnapshot({ healthy: true, at, tasks: [{ id: "pd-mcp-only", phase: "waiting", generation: "g1", verified: false, archived: false, merged: false }], questions, reviews });

    // Act
    const waiting = waitingItems(snapshot).map((item) => item.key);

    // Assert
    assert.deepEqual(waiting, want, name);
  }
});

// Answered from his Command Center, the question is no longer pending, and its
// card stays in this sitting to show how the answer went, as the CEO's own
// questions' cards do. One its goblin asked while its review page is open is
// its own card beside the page's, never folded into it.
test("a goblin's question he answers keeps its card in the sitting, and one beside its goblin's open page is its own card", () => {
  // Arrange
  const at = "2026-10-13T14:03:01Z";
  const tasks = [{ id: "billing", phase: "blocked", generation: "g1", verified: false, archived: false, merged: false }];
  const sent = parseSnapshot({ healthy: true, at, tasks, questions: [question("left", "billing", "2026-10-13T13:43:01Z", "queued", { answer_id: "answer-1" })] });
  const besideItsPage = parseSnapshot({ healthy: true, at, tasks,
    questions: [question("beside-page", "billing", "2026-10-13T13:43:01Z")], reviews: [review("plan-billing", "billing", "2026-10-13T13:40:00Z")] });

  // Act
  const kept = waitingItems(sent, new Set(["question:left"])).map((item) => item.key);
  const cards = waitingItems(besideItsPage).map((item) => item.key);

  // Assert
  assert.deepEqual(kept, ["question:left"], "his answered question keeps its card while he is there");
  assert.deepEqual(cards, ["review:plan-billing", "question:beside-page"], "the page and the question each have their own card");
});

test("goblins' items follow the In progress order, then unplaced goblins', each by longest wait", () => {
  const snapshot = parseSnapshot({ healthy: true, attention: ["notes", "billing"],
    tasks: ["notes", "billing", "alpha", "zeta"].map((id) => ({ id, phase: "working", generation: "g1", verified: false, archived: false, merged: false })),
    questions: [question("ceo", "", "2026-09-24T00:40:00Z")],
    reviews: [review("billing-old", "billing", "2026-09-24T00:00:00Z"), review("notes-new", "notes", "2026-09-24T00:30:00Z"), review("gone", "gone", "2026-09-23T00:00:00Z"),
      review("alpha-late", "alpha", "2026-09-24T02:00:00Z"), review("zeta-early", "zeta", "2026-09-24T00:05:00Z"), review("notes-old", "notes", "2026-09-24T00:10:00Z")],
  });
  assert.deepEqual(waitingItems(snapshot).map((item) => item.key), ["question:ceo", "review:notes-old", "review:notes-new", "review:billing-old", "review:gone", "review:zeta-early", "review:alpha-late"]);
});

test("the CEO's questions and open review items share one stack: the CEO first, then goblins by longest wait", () => {
  const snapshot = parseSnapshot({ healthy: true,
    questions: [question("ceo-late", "", "2026-09-24T00:40:00Z"), question("done", "", "2026-09-24T00:00:00Z", "queued")],
    reviews: [review("mockups", "steward", "2026-09-24T00:10:00Z"), review("ceo-report", "", "2026-09-24T00:20:00Z"), review("closed", "steward", "2026-09-24T00:05:00Z", "cleared"), review("g-new", "billing", "2026-09-24T00:30:00Z"), review("g-undated", "notes", "")],
  });
  assert.deepEqual(waitingItems(snapshot).map((item) => item.key), ["review:ceo-report", "question:ceo-late", "review:mockups", "review:g-new", "review:g-undated"]);
  assert.deepEqual(waitingItems(snapshot, new Set(["question:done"])).map((item) => item.key),
    ["question:done", "review:ceo-report", "question:ceo-late", "review:mockups", "review:g-new", "review:g-undated"], "an item answered in this sitting keeps its place");
  assert.deepEqual(waitingItems(parseSnapshot({ healthy: true })), []);
  assert.equal(itemFor(snapshot, "review:mockups")?.kind, "review");
  assert.equal(itemFor(snapshot, "question:mockups"), undefined);
});

test("closed items are listed newest first with what became of them", () => {
  const snapshot = parseSnapshot({ healthy: true,
    questions: [
      question("a", "billing", "2026-09-24T00:10:00Z", "succeeded", { answer_id: "x", answer: "A", answer_kind: "option" }),
      question("b", "", "2026-09-24T00:20:00Z", "queued", { answer_id: "y", answer: "Ship it Friday", answer_kind: "other" }),
      question("c", "steward", "2026-09-24T00:30:00Z", "superseded"),
      question("e", "notes", "2026-09-24T00:00:00Z", "succeeded", { answer_id: "w", answer: "B", answer_kind: "option", answered_at: "2026-09-24T01:00:00Z" }),
      question("d", "notes", "2026-09-24T00:40:00Z"),
    ],
    reviews: [
      review("r1", "steward", "2026-09-24T00:15:00Z", "answered", { answer: "Go with B", answer_id: "z", delivered: true, updated_at: "2026-09-24T00:50:00Z" }),
      review("r2", "steward", "2026-09-24T00:16:00Z", "withdrawn", { reason: "the goblin found the answer", updated_at: "2026-09-24T00:25:00Z" }),
      review("r3", "", "2026-09-24T00:17:00Z", "cleared", { updated_at: "2026-09-24T00:18:00Z" }),
      review("r4", "steward", "2026-09-24T00:18:00Z"),
      review("r5", "steward", "2026-09-24T00:12:00Z", "cleared", { reason: "Cleared by the CEO: Decided: grid ships", updated_at: "2026-09-24T00:13:00Z" }),
    ],
  });
  assert.deepEqual(settledItems(snapshot).map((item) => item.key), ["question:e", "review:r1", "question:c", "review:r2", "question:b", "review:r3", "review:r5", "question:a"],
    "a question asked first but answered after a review was cleared sorts by when it was answered");
  const label = (key: string) => settledLabel(itemFor(snapshot, key)!, snapshot.actions);
  const cases: [string, string][] = [["question:a", "You chose A"], ["question:b", "You wrote: Ship it Friday (not yet delivered to the CEO)"], ["question:c", "Superseded. The asker was replaced."],
    ["review:r1", "You wrote: Go with B"], ["review:r2", "Withdrawn: the goblin found the answer"], ["review:r3", "Cleared"],
    ["review:r5", "Cleared by the CEO: Decided: grid ships"]];
  for (const [key, text] of cases) assert.equal(label(key), text, key);
  assert.equal(parseSnapshot({ healthy: true }).reviews?.length, 0);
  assert.deepEqual(settledIcon(itemFor(snapshot, "review:r1")!, snapshot.actions), { icon: "check-double", tone: "succeeded" });
  assert.deepEqual(settledIcon(itemFor(snapshot, "question:c")!, snapshot.actions), { icon: "close", tone: "superseded" });
  assert.deepEqual(settledIcon(itemFor(snapshot, "question:a")!, snapshot.actions), { icon: "check-double", tone: "succeeded" });
  assert.deepEqual(settledIcon(itemFor(snapshot, "question:b")!, snapshot.actions), { icon: "check", tone: "queued" }, "an answer on its way has one check until it is delivered");
});

test("a closed question says what was chosen, by whom and when", () => {
  const at = "2026-09-24T01:00:00Z";
  const snapshot = parseSnapshot({ healthy: true, questions: [
    question("by-you", "billing", "2026-09-24T00:10:00Z", "succeeded", { answer_id: "x", answer: "B", answer_kind: "option", answered_option: "B", answered_by: "overlord", answered_at: at }),
    question("by-ceo", "billing", "2026-09-24T00:20:00Z", "succeeded", { answer_id: "", answer: "A. Ship it Friday", answer_kind: "option", answered_option: "A", answered_by: "ceo", answered_at: at }),
    question("older", "notes", "2026-09-24T00:30:00Z", "succeeded", { answer_id: "z", answer: "A", answer_kind: "option" }),
    question("by-default", "billing", "2026-09-24T00:40:00Z", "succeeded", { answer_id: "", answer: "B", answer_kind: "option", answered_option: "B", answered_by: "ceo", answered_by_default: true, answered_at: at }),
    question("by-ruling", "billing", "2026-09-24T00:50:00Z", "succeeded", { answer_id: "", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo", answered_ruling: "ruling-0123456789ab", answered_at: at }),
  ] });
  const [byYou, byCeo, older, byDefault, byRuling] = snapshot.questions ?? [];
  const cases: [typeof byYou, string, string, string][] = [
    [byYou, "B", "You chose B", "Answered by you"],
    [byCeo, "A", "The CEO chose A", "Answered by the CEO"],
    [older, "A", "You chose A", "Answered by you"],
    [byDefault, "B", "Taken by default: B", "Taken by default"],
    [byRuling, "A", "By ruling: A", "Taken by ruling ruling-0123456789ab"],
  ];
  for (const [candidate, chosen, label, who] of cases) {
    assert.equal(chosenOption(candidate), chosen, candidate.id);
    assert.equal(settledLabel({ kind: "question", key: "question:" + candidate.id, question: candidate }, []), label, candidate.id);
    assert.equal(answeredBy(candidate), who, candidate.id);
  }
});

test("a change card says who chose the answer it stands on", () => {
  const at = "2026-09-24T01:00:00Z";
  const cases: [string, Record<string, unknown>, string, string][] = [
    ["the CEO's answer", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo", answered_at: at }, "ceo", "The CEO chose this"],
    ["the goblin's own recommendation, taken by default", { status: "succeeded", answer: "B", answer_kind: "option", answered_option: "B", answered_by: "ceo", answered_by_default: true, answered_at: at }, "ceo", "Taken by default for the CEO"],
    ["the choice of the ruling the goblin named", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo", answered_ruling: "ruling-0123456789ab", answered_at: at }, "ceo", "Taken by ruling for the CEO"],
    ["his own answer", { status: "succeeded", answer_id: "x", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "overlord", answered_at: at }, "you", "You chose this"],
  ];
  for (const [name, fields, mark, label] of cases) {
    const [candidate] = parseSnapshot({ healthy: true, questions: [question("q", "billing", "2026-09-24T00:10:00Z", "pending", fields)] }).questions ?? [];
    assert.deepEqual(standingWho(candidate, { submission: null, sending: false, error: "" }, []), { mark, label, at }, name);
  }
});

test("History marks who answered: you, the CEO, or the CEO while you were away", () => {
  const cases: [string, Record<string, unknown>, string][] = [
    ["his board answer", { status: "succeeded", answer_id: "x", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "overlord" }, "you"],
    ["his board answer on its way, which keeps its single check", { status: "queued", answer_id: "x", answer: "A", answer_kind: "option" }, ""],
    ["his answer in chat, recorded by the CEO", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "overlord", answered_in: "chat" }, "you"],
    ["his change to the CEO's answer", { status: "succeeded", answer: "B", answer_kind: "option", answered_option: "B", answered_by: "overlord", replaced_answer: "A" }, "you"],
    ["the CEO's answer", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo" }, "ceo"],
    ["the CEO's answer while he was away", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo", answered_away: true }, "away"],
    ["a failed board answer", { status: "failed", answer_id: "x", answer: "A", answer_kind: "option" }, ""],
    ["a superseded question", { status: "superseded" }, ""],
    ["a question he dismissed", { status: "cleared" }, ""],
  ];
  for (const [name, fields, want] of cases) {
    const [candidate] = parseSnapshot({ healthy: true, questions: [question("q", "billing", "2026-09-24T00:10:00Z", "pending", fields)] }).questions ?? [];
    assert.equal(answerMark(candidate), want, name);
  }
});

test("History gives the CEO's reason, the CEO's answer his change replaced, or why another machine refused his change, on its own line", () => {
  const cases: [string, Record<string, unknown>, string][] = [
    ["the CEO's answer with a reason", { status: "succeeded", answer: "A. Ship it Friday", answer_kind: "option", answered_option: "A", answered_by: "ceo" }, "Reason: Ship it Friday"],
    ["the CEO's answer without one", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo" }, ""],
    ["the goblin's own recommendation, taken by default", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo", answered_by_default: true }, "The goblin's own recommendation, taken once the CEO left it unanswered"],
    ["the choice of the ruling the goblin named", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo", answered_ruling: "ruling-0123456789ab" }, "Ruling ruling-0123456789ab, the earlier answer to the same case that the goblin named"],
    ["his change to the CEO's answer", { status: "succeeded", answer: "B", answer_kind: "option", answered_option: "B", answered_by: "overlord", replaced_answer: "A" }, "Changed from A"],
    ["his written answer that reads like one", { status: "succeeded", answer_id: "x", answer: "A. but slower", answer_kind: "other", answered_by: "overlord" }, ""],
    ["his change another machine refused", { status: "queued", answer_id: "x", answer: "A", answer_kind: "option", machine: "desk", change_id: "change-1", change_refused: "desk did not take your change: select one of its choices" }, "desk did not take your change: select one of its choices"],
  ];
  for (const [name, fields, want] of cases) {
    const [candidate] = parseSnapshot({ healthy: true, questions: [question("q", "billing", "2026-09-24T00:10:00Z", "pending", fields)] }).questions ?? [];
    assert.equal(answerReason(candidate), want, name);
  }
});

test("he can change any answer a question has, whoever gave it, at any time", () => {
  const ceo = { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "ceo", answered_at: "2026-10-06T02:00:00Z", generation: "g1", change_id: "" };
  const cases: [string, Record<string, unknown>, boolean][] = [
    ["the CEO's answer", ceo, true],
    ["the CEO's answer with no one named, as an AFK left question settles", { status: "succeeded", answer: "A", answer_kind: "option", answered_option: "A" }, true],
    ["the CEO's answer while he was away", { ...ceo, answered_away: true }, true],
    ["the CEO's answer closed by its ack, with no choice recorded", { ...ceo, answer: "", answered_option: "" }, true],
    ["his own answer", { ...ceo, answered_by: "overlord", answer_id: "x" }, true],
    ["his own answer on its way", { status: "queued", answer_id: "x", answer: "A", answer_kind: "option" }, true],
    ["his own answer not yet confirmed", { status: "uncertain", answer_id: "x", answer: "A", answer_kind: "option" }, true],
    ["his answer in chat, recorded by the CEO", { ...ceo, answered_by: "overlord", answered_in: "chat" }, true],
    ["his change on its way", { ...ceo, answered_by: "overlord", change_id: "c1" }, true],
    ["a question still waiting", { status: "pending" }, false],
    ["an answer that did not arrive", { status: "failed", answer_id: "x", answer: "A", answer_kind: "option" }, false],
    ["a superseded question", { status: "superseded" }, false],
    ["a dismissed question", { status: "cleared" }, false],
  ];
  for (const [name, fields, want] of cases) {
    const snapshot = parseSnapshot({ healthy: true, questions: [question("q", "billing", "2026-10-06T01:50:00Z", "pending", fields)] });
    assert.equal(canChange(snapshot.questions![0]), want, name);
  }
});

test("only an answer that reached its asker counts as answered", () => {
  const cases: [string, Record<string, unknown>, string, string, string][] = [
    ["a board answer", { status: "succeeded", answer_id: "x", answer: "A", answer_kind: "option", answered_option: "A", answered_by: "overlord" }, "answered", "You chose A", "check-double"],
    ["a board answer on its way", { status: "queued", answer_id: "x", answer: "A", answer_kind: "option" }, "answered", "You chose A (not yet delivered to the goblin)", "check-double"],
    ["a goblins answer with an empty answer_id", { status: "succeeded", answer_id: "", answer: "B", answer_kind: "option", answered_option: "B", answered_by: "ceo" }, "answered", "The CEO chose B", "check-double"],
    ["a failed board answer", { status: "failed", answer_id: "x", answer: "A", answer_kind: "option", message: "the CEO already handled this question; nothing was sent" }, "failed", "Your answer did not reach the goblin", "warning"],
    ["a board answer another machine refused", { status: "failed", answer_id: "x", answer: "A", answer_kind: "option", machine: "desk", message: "desk did not take your answer: select one of the CEO's supplied choices" }, "failed", "desk did not take your answer: select one of the CEO's supplied choices", "warning"],
    ["an unconfirmed board answer", { status: "uncertain", answer_id: "x", answer: "A", answer_kind: "option" }, "uncertain", "Not confirmed: check the goblin's terminal", "warning"],
    ["a question cleared after a failure", { status: "cleared", answer_id: "x", answer: "A", answer_kind: "option" }, "cleared", "Closed without an answer", "close"],
    ["a superseded question without a message", { status: "superseded" }, "superseded", "Superseded. The asker was replaced.", "close"],
    ["the goblin's own recommendation, taken by default", { status: "succeeded", answer: "B", answer_kind: "option", answered_option: "B", answered_by: "ceo", answered_by_default: true }, "answered", "Taken by default: B", "check-double"],
    ["the choice of the ruling the goblin named", { status: "succeeded", answer: "B", answer_kind: "option", answered_option: "B", answered_by: "ceo", answered_ruling: "ruling-0123456789ab" }, "answered", "By ruling: B", "check-double"],
    ["a question the CEO answered and retired with --ack-blocking", { status: "succeeded", answered_by: "ceo", message: "Answered by the CEO." }, "answered", "The CEO answered it", "check-double"],
    ["a pending question", { status: "pending" }, "pending", "Waiting on you", "close"],
    ["an answer he gave in chat, recorded by the CEO", { status: "succeeded", answer: "Stop them", answer_kind: "option", answered_option: "Stop them", answered_by: "overlord", answered_in: "chat" }, "answered", "You answered in chat · recorded by the CEO", "check-double"],
    ["a question he dismissed", { status: "cleared", message: "You dismissed it: answered elsewhere or no longer needed." }, "cleared", "You dismissed it: answered elsewhere or no longer needed.", "close"],
  ];
  for (const [name, fields, outcome, label, icon] of cases) {
    const [candidate] = parseSnapshot({ healthy: true, questions: [question("q", "billing", "2026-09-24T00:10:00Z", "pending", fields)] }).questions ?? [];
    assert.equal(questionOutcome(candidate), outcome, name);
    assert.equal(answeredLabel(candidate), label, name);
    assert.equal(outcomeIcon(questionOutcome(candidate)), icon, name);
  }
});

test("an answer that never arrived reads in History as what to do about it, in the supervisor's words", () => {
  // Arrange
  const advice = "Your answer was typed for the CEO, which has not picked it up. Open its terminal and press Enter if your answer is waiting in its box; if it is not there, type it to the CEO.";
  const snapshot = parseSnapshot({ healthy: true,
    questions: [question("lost", "", "2026-10-01T16:54:00Z", "uncertain", { answer_id: "a-lost", answer: "Lift it", answer_kind: "option" }),
      question("aged", "", "2026-10-01T16:54:00Z", "uncertain", { answer_id: "a-aged", answer: "Lift it", answer_kind: "option" })],
    reviews: [review("plan", "gb-a", "2026-10-01T16:54:00Z", "answered", { answer_id: "a-plan", answer: "Go with B" })],
    actions: [{ id: "a-lost", kind: "ceo_answer", status: "uncertain", message: advice, advice }, { id: "a-plan", kind: "review_answer", status: "uncertain", message: advice, advice }] });

  // Act
  const labels = Object.fromEntries(settledItems(snapshot).map((item) => [item.key, settledLabel(item, snapshot.actions)]));

  // Assert
  assert.equal(labels["question:lost"], advice);
  assert.equal(labels["review:plan"], advice);
  assert.equal(labels["question:aged"], "Not confirmed: check the CEO's terminal", "an answer whose action is no longer recorded keeps the plain warning");
});

test("an answered review item is marked by whether its answer reached the asker", () => {
  const action = (status: string) => ({ id: "z", kind: "review_answer", status });
  const cases: [string, Record<string, unknown>, Record<string, unknown>[], string, string, string, string][] = [
    ["delivered to the goblin", { delivered: true }, [action("succeeded")], "You wrote: Go with B", "check-double", "succeeded", "Complete"],
    ["an undelivered answer whose action aged out", { delivered: false }, [], "You wrote: Go with B (delivery no longer recorded)", "check", "queued", "Delivery no longer recorded"],
    ["sent to the machine whose goblin raised it", { delivered: false, machine: "desk" }, [], "You wrote: Go with B (not yet delivered to the goblin)", "check", "queued", "Not yet delivered to the goblin"],
    ["a delivered answer whose action aged out", { delivered: true }, [], "You wrote: Go with B", "check-double", "succeeded", "Complete"],
    ["queued for the goblin", { delivered: false }, [action("queued")], "You wrote: Go with B (not yet delivered to the goblin)", "check", "queued", "Not yet delivered to the goblin"],
    ["on its way to the goblin", { delivered: false }, [action("running")], "You wrote: Go with B (not yet delivered to the goblin)", "check", "queued", "Not yet delivered to the goblin"],
    ["sent behind the goblin's turn", { delivered: false }, [{ ...action("running"), awaiting: { task: "steward", generation: "g1", since: "2026-10-01T00:00:00Z" } }],
      "You wrote: Go with B (not yet delivered to the goblin)", "check", "queued", "Not yet delivered to the goblin"],
    ["handed to a busy CEO after the goblin was replaced", { delivered: false }, [{ ...action("running"), awaiting: { host: "ceo-host", since: "2026-10-01T00:00:00Z" } }],
      "You wrote: Go with B (not yet delivered to the CEO)", "check", "queued", "Not yet delivered to the CEO"],
    ["an unconfirmed delivery", { delivered: false }, [action("uncertain")], "Not confirmed: check the goblin's terminal before answering again", "warning", "uncertain", "Not confirmed: check the goblin's terminal before answering again"],
    ["handed to the CEO after the goblin was replaced", { delivered: false }, [action("succeeded")], "Sent to the CEO: Go with B", "check", "succeeded", "Sent to the CEO"],
    ["refused with no CEO to take it", { delivered: false }, [action("failed")], "Your answer did not reach the goblin", "warning", "failed", "Your answer did not reach the goblin"],
    ["the CEO's own item, not yet delivered", { task: "", delivered: false }, [action("running")], "You wrote: Go with B (not yet delivered to the CEO)", "check", "queued", "Not yet delivered to the CEO"],
  ];
  for (const [name, fields, actions, label, icon, tone, line] of cases) {
    const snapshot = parseSnapshot({ healthy: true, actions, reviews: [review("r", "steward", "2026-09-24T00:10:00Z", "answered", { answer: "Go with B", answer_id: "z", ...fields })] });
    const item = itemFor(snapshot, "review:r")!;
    assert.equal(settledLabel(item, snapshot.actions), label, name);
    // A finished card's green line never holds his answer (#3113).
    assert.equal(doneLine(item, snapshot.actions), line, name);
    assert.deepEqual(settledIcon(item, snapshot.actions), { icon, tone }, name);
  }
});

test("a review he answered on its own page reads as answered by him there, with a check, never as withdrawn", () => {
  const snapshot = parseSnapshot({ healthy: true, reviews: [
    review("waiting-theme-7", "theme", "2026-09-30T23:20:00Z", "answered", { lavish: "http://127.0.0.1:4387/session/f26e", lavish_page: "C:\\data\\theme\\review.html",
      answered_by: "overlord", answered_in: "page", reason: "You answered on its page; the CEO relays it to the goblin.", updated_at: "2026-09-30T23:29:38Z" }),
    review("ceo-plan", "", "2026-09-30T23:21:00Z", "answered", { answered_by: "overlord", answered_in: "page", reason: "You answered on its page; the CEO has it." }),
    review("canvas-before-after", "canvas", "2026-10-17T18:09:52Z", "answered", { answered_by: "overlord", answered_in: "page", reason: "You answered on its page; the goblin has it.", answer: "Looks right.\nShip it." }),
    review("queued-theme-8", "theme", "2026-09-30T23:22:00Z", "answered", { answered_by: "overlord", answered_in: "page", reason: "You answered on its page; your answer is queued for the goblin's next tool call." }),
    review("waiting-notes-2", "notes", "2026-09-30T23:00:00Z", "withdrawn", { reason: "notes reported again: working: tests" }),
    review("r1", "steward", "2026-09-24T00:15:00Z", "answered", { answer: "Go with B", answer_id: "z", delivered: true }),
  ] });
  // What he wrote there is in History with who has it (the Overlord,
  // 2026-10-17: it "moves to History with what he sent").
  // Its green line says Complete only once whoever asked has his answer.
  const cases: [string, string, boolean, string][] = [
    ["review:waiting-theme-7", "You answered on its page; the CEO relays it to the goblin.", true, "Not yet delivered to the goblin"],
    ["review:queued-theme-8", "You answered on its page; your answer is queued for the goblin's next tool call.", true, "Not yet delivered to the goblin"],
    ["review:ceo-plan", "You answered on its page; the CEO has it.", true, "Complete"],
    ["review:canvas-before-after", "You answered on its page; the goblin has it. You wrote: Looks right.\nShip it.", true, "Complete"],
  ];
  for (const [key, label, elsewhere, line] of cases) {
    const item = itemFor(snapshot, key)!;
    assert.equal(settledLabel(item, snapshot.actions), label, key);
    assert.equal(doneLine(item, snapshot.actions), line, key);
    assert.deepEqual(settledIcon(item, snapshot.actions), { icon: "check-double", tone: "succeeded" }, key);
    assert.equal(answeredElsewhere(item), elsewhere, key);
  }
  assert.equal(answeredElsewhere(itemFor(snapshot, "review:waiting-notes-2")!), false, "a withdrawn item was not answered");
  assert.equal(answeredElsewhere(itemFor(snapshot, "review:r1")!), false, "an answer sent from its card is not an answer given elsewhere");
});

test("a question answered on the page that carried it says so", () => {
  const [onPage, cleared] = parseSnapshot({ healthy: true, questions: [
    question("notify-polish-3585", "polish", "2026-09-30T23:43:02Z", "succeeded", { answer: "Build as drawn", answer_kind: "other", answered_by: "overlord", answered_in: "page", answered_at: "2026-09-30T23:50:00Z" }),
    question("notify-polish-3586", "polish", "2026-09-30T23:43:02Z", "succeeded", { answer: "", answer_kind: "other", answered_by: "overlord", answered_in: "page", answered_at: "2026-09-30T23:50:00Z" }),
  ] }).questions ?? [];
  assert.equal(questionOutcome(onPage), "answered");
  assert.equal(answeredLabel(onPage), "You answered on its page: Build as drawn");
  assert.equal(answeredLabel(cleared), "You answered on its page");
  assert.equal(doneLine({ kind: "question", key: "question:" + onPage.id, question: onPage }, []), "Complete", "its green line leaves his answer to History");
});

test("a goblin's command waits with its goblin's items, after the CEO's own", () => {
  // Arrange
  const run = (id: string, task: string, created_at: string) => ({ id, identity: "i-" + id, task, title: "Run " + id, shell: "powershell", command: "Get-Date", state: "ready", created_at });
  const snapshot = parseSnapshot({ healthy: true, attention: ["notes", "billing"],
    reviews: [review("waiting-notes-3", "notes", "2026-10-02T01:00:00Z")],
    runs: [run("run-billing-7", "billing", "2026-10-02T00:50:00Z"), run("install-main", "", "2026-10-02T01:10:00Z")] });

  // Act
  const order = waitingItems(snapshot).map((item) => item.key);

  // Assert
  assert.deepEqual(order, ["run:install-main", "review:waiting-notes-3", "run:run-billing-7"]);
});

test("a run item waits in the stack while ready or running and settles in History with its exit code", () => {
  const run = (id: string, state: string, extra: Record<string, unknown> = {}) => ({ id, identity: "ceo-1", title: "Run " + id, shell: "powershell", command: "Get-Date", state, created_at: "2026-09-24T00:0" + id.length + ":00Z", ...extra });
  const snapshot = parseSnapshot({ healthy: true,
    reviews: [review("g", "billing", "2026-09-24T00:00:30Z")],
    runs: [run("r", "ready"), run("rr", "running", { ran_at: "2026-09-24T00:10:00Z" }), run("rrr", "succeeded", { exit_code: 0, finished_at: "2026-09-24T00:20:00Z" }),
      run("rrrr", "failed", { exit_code: 3, output: "copying\nAccess is denied.\n", reason: "the CEO could not be told: it restarted", finished_at: "2026-09-24T00:30:00Z" }), run("rrrrr", "expired", { reason: "Nobody ran it within 24 hours.", finished_at: "2026-09-24T00:40:00Z" }),
      run("rrrrrr", "stopped", { reason: "the Overlord stopped it", finished_at: "2026-09-24T00:50:00Z" })],
  });
  assert.deepEqual(waitingItems(snapshot).map((item) => item.key), ["run:r", "run:rr", "review:g"], "the CEO's runs come before a goblin's item");
  const settled = settledItems(snapshot).filter((item) => item.kind === "run");
  assert.deepEqual(settled.map((item) => item.key), ["run:rrrrrr", "run:rrrrr", "run:rrrr", "run:rrr"]);
  const cases: [string, string, string][] = [["run:rrr", "Complete · exit 0", "check"], ["run:rrrr", "Failed: Access is denied. · exit 3: the CEO could not be told: it restarted", "warning"], ["run:rrrrr", "Expired: Nobody ran it within 24 hours.", "close"], ["run:rrrrrr", "Stopped", "stop-circle"]];
  for (const [key, label, icon] of cases) {
    const item = itemFor(snapshot, key)!;
    assert.equal(settledLabel(item, snapshot.actions), label, key);
    assert.equal(settledIcon(item, snapshot.actions).icon, icon, key);
  }
});

test("after a send the stack moves on to the next open item, wrapping, and ends when nothing is left", () => {
  const snapshot = parseSnapshot({ healthy: true,
    questions: [question("a", "", "2026-09-24T00:00:00Z"), question("b", "", "2026-09-24T00:01:00Z"), question("c", "", "2026-09-24T00:02:00Z", "queued", { answer_id: "z" }), question("d", "", "2026-09-24T00:03:00Z")],
  });
  const stack = waitingItems(snapshot, new Set(["question:c"]));
  assert.deepEqual(stack.map((item) => item.key), ["question:a", "question:b", "question:c", "question:d"]);
  assert.equal(nextOpenKey(stack, "question:b"), "question:d", "an item already answered is passed over");
  assert.equal(nextOpenKey(stack, "question:d"), "question:a", "past the end it wraps to the first open item");
  assert.equal(nextOpenKey(stack, "question:d", new Set(["question:a", "question:b"])), null, "items sent in this sitting are done even before the snapshot says so");
  assert.equal(nextOpenKey(stack, "question:gone"), "question:a", "an item that left the stack starts from the top");
  assert.equal(nextOpenKey(stack, "question:c", new Set(["question:a", "question:c"])), "question:d", "from a sent card the next open item still shows, passing over a sent one the snapshot has not caught up with");
  assert.equal(nextOpenKey(waitingItems(parseSnapshot({ healthy: true, questions: [question("a", "", "2026-09-24T00:00:00Z")] })), "question:a"), null, "the only item is never its own next");
});

test("a question opens only its own asker's latest live review page", () => {
  const page = (id: string, extra: Partial<BoardActivity>): BoardActivity => ({ id, kind: "review", task_id: "", generation: "", source: "", target: "", state: "active", url: "http://127.0.0.1:4000/" + id, at: "", until: "", ...extra });
  const presentations = [
    page("old", { task_id: "billing", generation: "g2" }),
    page("walkthrough", { kind: "browser", task_id: "billing", generation: "g2" }),
    page("replaced", { task_id: "billing", generation: "g1" }),
    page("other-task", { task_id: "notes", generation: "g2" }),
    page("new", { task_id: "billing", generation: "g2" }),
    page("ceo-mine", { ceo_identity: "ceo-a" }),
    page("ceo-replaced", { ceo_identity: "ceo-b" }),
  ];
  const snapshot = parseSnapshot({ healthy: true, questions: [question("g", "billing", "2026-09-24T00:00:00Z", "pending", { generation: "g2" }), question("c", "", "2026-09-24T00:00:00Z", "pending", { identity: "ceo-a" })] });
  const [goblin, ceo] = snapshot.questions!;
  assert.equal(questionPage(presentations, goblin)?.id, "new", "the newest page of the same goblin session");
  assert.equal(questionPage(presentations, ceo)?.id, "ceo-mine", "the CEO's page from the registration that asked");
  assert.equal(questionPage(presentations.filter((event) => event.id !== "new" && event.id !== "old"), goblin), undefined, "never a walkthrough, a replaced session's page or another task's");
});

test("a review item says whether the supervisor watches its page for his answer", () => {
  const snapshot = parseSnapshot({ healthy: true, reviews: [
    review("watched", "steward", "2026-09-24T00:00:00Z", "open", { lavish: "http://127.0.0.1:4000/a", lavish_page: "C:/pages/a.html" }),
    review("linked", "steward", "2026-09-24T00:00:00Z", "open", { lavish: "http://127.0.0.1:4000/b" }),
  ] });
  assert.deepEqual(snapshot.reviews!.map((item) => item.watched), [true, false]);
});

test("a delivered file reads its name, its size, how its page shows it and whether it offers a download", () => {
  const snapshot = parseSnapshot({ healthy: true, reviews: [
    review("setbacks-doc", "", "2026-09-24T00:00:00Z", "open", { lavish: "http://127.0.0.1:4387/session/a", lavish_page: "C:/reviews/a/page.html", document: { name: "setbacks 1204 Oak St.pdf", size: 2516582, kind: "application/pdf" } }),
    review("assets-doc", "steward", "2026-09-24T00:00:00Z", "open", { lavish: "http://127.0.0.1:4387/session/b", lavish_page: "C:/reviews/b/page.html", document: { name: "assets.zip", size: 900, download: true } }),
    review("mockups", "steward", "2026-09-24T00:00:00Z"),
  ] });
  const [pdf, zip, noDocument] = snapshot.reviews!;
  assert.deepEqual(pdf.document, { name: "setbacks 1204 Oak St.pdf", size: 2516582, kind: "application/pdf", download: false });
  assert.deepEqual(zip.document, { name: "assets.zip", size: 900, kind: "", download: true });
  assert.equal(pdf.watched, true);
  assert.equal(noDocument.document, null);
});

const action = (id: string, kind: string, status: string) => ({ id, kind, status, question_id: "", answer_kind: "", task_id: "", generation: "", message: "", text: "", file: "", line: 0, side: "", updated_at: "" }) as Action;
const submitted = (id: string, payload: Record<string, unknown>) => ({ id, payload: JSON.stringify(payload) });

test("a send shows as done at once, Sent once delivered, and failed only when refused or not delivered", () => {
  const answer = submitted("a1", { kind: "goblin_answer", text: "SQLite" });
  const cleared = submitted("c2", { kind: "review_clear", review_id: "look" });
  const dismissed = submitted("c3", { kind: "question_clear", question_id: "herdr-strays-20260929" });
  const cases: [string, Parameters<typeof sendState>, ReturnType<typeof sendState>][] = [
    ["nothing sent", [{ submission: null, sending: false, error: "" }, []], undefined],
    ["just clicked, no receipt yet", [{ submission: answer, sending: true, error: "" }, []], { failed: false, heading: "Sending", cleared: false }],
    ["queued behind the goblin's turn", [{ submission: answer, sending: false, error: "", receipt: action("a1", "goblin_answer", "queued") }, []], { failed: false, heading: "Queued", cleared: false }],
    ["delivered", [{ submission: answer, sending: false, error: "" }, [action("a1", "goblin_answer", "succeeded")]], { failed: false, heading: "Sent", cleared: false }],
    ["the request refused", [{ submission: answer, sending: false, error: "that review is not open" }, []], { failed: true, heading: "Sent", cleared: false }],
    ["edited after a refusal", [{ submission: answer, sending: false, error: "" }, []], undefined],
    ["an ambiguous error, then delivered", [{ submission: answer, sending: false, error: "network error" }, [action("a1", "goblin_answer", "succeeded")]], { failed: false, heading: "Sent", cleared: false }],
    ["delivery failed", [{ submission: answer, sending: false, error: "" }, [action("a1", "goblin_answer", "failed")]], { failed: true, heading: "Sent", cleared: false }],
    ["delivery unconfirmed", [{ submission: answer, sending: false, error: "" }, [action("a1", "goblin_answer", "uncertain")]], { failed: true, heading: "Sent", cleared: false }],
    ["an item cleared", [{ submission: cleared, sending: true, error: "" }, []], { failed: false, heading: "Cleared", cleared: true }],
    ["a question dismissed", [{ submission: dismissed, sending: true, error: "" }, []], { failed: false, heading: "Dismissed", cleared: true }],
  ];
  for (const [name, args, want] of cases) assert.deepEqual(sendState(...args), want, name);
});

test("a CEO reply is queued until transport confirms it was submitted", () => {
  // Arrange
  const submission = { id: "answer", payload: JSON.stringify({ kind: "ceo_answer", text: "Reply received" }) };
  const draft = { submission, sending: false, error: "" };
  const queued = parseSnapshot({ healthy: true, actions: [{ id: "answer", kind: "ceo_answer", status: "queued", message: "The CEO is typing. Your answer will wait." }] }).actions;
  const submitting = parseSnapshot({ healthy: true, actions: [{ id: "answer", kind: "ceo_answer", status: "running" }] }).actions;
  const submitted = parseSnapshot({ healthy: true, actions: [{ id: "answer", kind: "ceo_answer", status: "running", awaiting: { host: "ceo", since: "2026-10-03T06:20:00Z" } }] }).actions;

  // Act and assert
  assert.equal(sendState(draft, queued)?.heading, "Queued");
  assert.equal(sendState(draft, submitting)?.heading, "Sending");
  assert.equal(sendState(draft, submitted)?.heading, "Sent");
});

test("every open item of his is one the board has announced, never a goblin's question, and nothing closed", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true,
    questions: [question("beside-its-page", "gb-a", "2026-09-26T10:00:00Z"), question("alone", "", "2026-09-26T10:00:00Z"), question("sent", "", "2026-09-26T10:00:00Z", "uncertain"), question("for-the-ceo", "gb-b", "2026-09-26T10:00:00Z")],
    reviews: [review("plan", "gb-a", "2026-09-26T10:00:00Z"), review("cleared", "gb-a", "2026-09-26T10:00:00Z", "cleared")],
    runs: [{ id: "install", identity: "ceo-1", title: "Install", state: "ready", created_at: "2026-09-26T10:00:00Z" }] });

  // Act
  const open = openKeys(snapshot);

  // Assert
  assert.deepEqual([...open].sort(), ["question:alone", "review:plan", "run:install"]);
  assert.deepEqual(waitingItems(snapshot).map((item) => item.key).sort(), ["question:alone", "review:plan", "run:install"], "a goblin's question beside its open page is never his");
});

test("a choice or written text on an item still waiting stays unsent until its send finishes successfully; one on a closed item does not", () => {
  const blank = { selection: "", written: "", submission: null, sending: false, error: "" };
  const answer = submitted("a1", { kind: "goblin_answer", text: "SQLite" });
  const waiting = parseSnapshot({ healthy: true,
    questions: [question("q", "gb-a", "2026-09-26T10:00:00Z"), question("done", "gb-a", "2026-09-26T10:00:00Z", "superseded")],
    reviews: [review("r", "gb-a", "2026-09-26T10:00:00Z"), review("cleared", "gb-a", "2026-09-26T10:00:00Z", "cleared")] });
  const cases: [string, Parameters<typeof holdsUnsent>[0], Action[], boolean][] = [
    ["no drafts", {}, [], false],
    ["an empty draft", { "question:q": blank }, [], false],
    ["only spaces written", { "review:r": { ...blank, written: "  " } }, [], false],
    ["a choice not sent", { "question:q": { ...blank, selection: "option:A" } }, [], true],
    ["written text not sent", { "review:r": { ...blank, written: "Looks good" } }, [], true],
    ["files kept for a written answer not sent", { "question:q": { ...blank, attached: ["composer/pasted-1.png"] } }, [], true],
    ["a file still being kept for a written answer", { "question:q": { ...blank, adding: 1 } }, [], true],
    ["one unsent draft among sent ones", { "question:q": { ...blank, selection: "option:A", submission: answer, sending: true }, "review:r": { ...blank, written: "Later" } }, [], true],
    ["a send in flight", { "question:q": { ...blank, selection: "option:A", submission: answer, sending: true } }, [], true],
    ["a send delivered", { "question:q": { ...blank, selection: "option:A", submission: answer } }, [action("a1", "goblin_answer", "succeeded")], false],
    ["a send refused", { "question:q": { ...blank, selection: "option:A", submission: answer, error: "that question is not open" } }, [], true],
    ["a delivery that failed", { "question:q": { ...blank, selection: "option:A", submission: answer } }, [action("a1", "goblin_answer", "failed")], true],
    ["a choice on an item that left the snapshot", { "question:gone": { ...blank, selection: "option:A" } }, [], false],
    ["a choice on a question that closed", { "question:done": { ...blank, selection: "option:A" } }, [], false],
    ["written text on a review item that was cleared", { "review:cleared": { ...blank, written: "Looks good" } }, [], false],
    ["a send in flight on an item the board already shows answered", { "question:done": { ...blank, selection: "option:A", submission: answer, sending: true } }, [], true],
  ];
  for (const [name, drafts, actions, want] of cases) assert.equal(holdsUnsent(drafts, { ...waiting, actions }), want, name);
});

test("History's changed-answer drafts protect choices and text until sent or cleared", () => {
  const blank = { selection: "", written: "", submission: null, sending: false, error: "" };
  const change = submitted("change-1", { kind: "answer_change", question_id: "q", text: "Use PostgreSQL", answer_kind: "other" });
  const snapshot = parseSnapshot({ healthy: true, questions: [question("q", "billing", "2026-10-06T14:00:00Z", "succeeded", { answered_by: "ceo", answer: "SQLite" })] });
  const cases: [string, Parameters<typeof holdsUnsent>[0], Action[], boolean][] = [
    ["no change drafted", { "change:q": blank }, [], false],
    ["a changed option", { "change:q": { ...blank, selection: "option:B" } }, [], true],
    ["a written change", { "change:q": { ...blank, selection: "other", written: "Use PostgreSQL" } }, [], true],
    ["still sending", { "change:q": { ...blank, written: "Use PostgreSQL", submission: change, sending: true } }, [], true],
    ["accepted", { "change:q": { ...blank, written: "Use PostgreSQL", submission: change, receipt: action("change-1", "answer_change", "queued") } }, [], false],
    ["delivered", { "change:q": { ...blank, written: "Use PostgreSQL", submission: change } }, [action("change-1", "answer_change", "succeeded")], false],
    ["refused", { "change:q": { ...blank, written: "Use PostgreSQL", submission: change, error: "The board refused it" } }, [], true],
    ["delivery failed", { "change:q": { ...blank, written: "Use PostgreSQL", submission: change } }, [action("change-1", "answer_change", "failed")], true],
    ["delivery unconfirmed", { "change:q": { ...blank, written: "Use PostgreSQL", submission: change } }, [action("change-1", "answer_change", "uncertain")], true],
    ["cleared", { "change:q": blank }, [], false],
  ];
  for (const [name, drafts, actions, want] of cases) assert.equal(holdsUnsent(drafts, { ...snapshot, actions }), want, name);
});

test("a send the board refused leaves its item waiting only while that item is still open", () => {
  // Arrange
  const answer = submitted("a1", { kind: "goblin_answer", text: "SQLite" });
  const snapshot = parseSnapshot({ healthy: true, questions: [question("q", "gb-a", "2026-09-26T10:00:00Z"), question("closed", "gb-a", "2026-09-26T10:00:00Z", "superseded")] });
  const refused = { submission: answer, sending: false, error: "The board restarted; reload it." };
  const cases: [string, Parameters<typeof notSent>[0], string, Action[], boolean][] = [
    ["an accepted send", { submission: answer, sending: false, error: "", receipt: action("a1", "goblin_answer", "queued") }, "question:q", [], false],
    ["a send that failed in the browser yet reached the board", refused, "question:q", [action("a1", "goblin_answer", "running")], false],
    ["a refused send on an item still open", refused, "question:q", [], true],
    ["a refused send on an item since closed", refused, "question:closed", [], false],
    ["a send still on its way", { submission: answer, sending: true, error: "" }, "question:q", [], false],
    ["an unsent draft", { submission: null, sending: false, error: "" }, "question:q", [], false],
  ];

  for (const [name, draft, key, actions, want] of cases) {
    // Act
    const waits = notSent(draft, itemFor(snapshot, key), actions);

    // Assert
    assert.equal(waits, want, name);
  }
});

test("a question he answered elsewhere finishes its open card as answered, like a page answer", () => {
  // Arrange
  const [inChat, onBoard] = parseSnapshot({ healthy: true, questions: [
    question("herdr-strays-20260929", "", "2026-09-29T02:00:00Z", "succeeded", { answer: "Stop them", answer_kind: "option", answered_option: "Stop them", answered_by: "overlord", answered_in: "chat" }),
    question("pick-a-layout", "", "2026-09-29T02:00:00Z", "succeeded", { answer: "Tree", answer_kind: "option", answered_option: "Tree", answered_by: "overlord" }),
  ] }).questions ?? [];

  // Act
  const elsewhere = [inChat, onBoard].map((candidate) => answeredElsewhere({ kind: "question", key: "question:" + candidate.id, question: candidate }));

  // Assert
  assert.deepEqual(elsewhere, [true, false]);
});

test("a card whose item closed without it sending anything finishes as Answered or Closed, and stays for an answer that did not arrive", () => {
  // Arrange
  const at = "2026-10-02T11:00:00Z";
  const snapshot = parseSnapshot({ healthy: true,
    actions: [{ id: "lost", kind: "ceo_answer", status: "uncertain" }, { id: "sent", kind: "review_answer", status: "queued" }],
    questions: [
      question("open", "", at),
      question("on-another-board", "", at, "queued", { answer: "Merge it", answer_kind: "option", answer_id: "a1" }),
      question("by-the-ceo", "billing", at, "succeeded", { answer: "Merge it", answered_by: "ceo" }),
      question("dismissed", "", at, "cleared", { message: "You dismissed it: answered elsewhere or no longer needed." }),
      question("superseded", "billing", at, "superseded"),
      question("not-delivered", "", at, "failed", { answer: "Merge it", answer_id: "a2" }),
      question("not-confirmed", "", at, "uncertain", { answer: "Merge it", answer_id: "lost" }),
    ],
    reviews: [
      review("answered-on-another-board", "", at, "answered", { answer: "They read well", answer_id: "sent" }),
      review("waiting-billing-7", "billing", at, "withdrawn", { reason: "billing reported again" }),
      review("cleared", "", at, "cleared"),
    ],
    runs: [{ id: "install", identity: "c", title: "Install the build", state: "succeeded", created_at: at }],
  });
  const cases: [string, "" | "Answered" | "Closed"][] = [
    ["question:open", ""],
    ["question:on-another-board", "Answered"],
    ["question:by-the-ceo", "Answered"],
    ["question:dismissed", "Closed"],
    ["question:superseded", "Closed"],
    ["question:not-delivered", ""],
    ["question:not-confirmed", ""],
    ["review:answered-on-another-board", "Answered"],
    ["review:waiting-billing-7", "Closed"],
    ["review:cleared", "Closed"],
    ["run:install", ""],
  ];

  for (const [key, want] of cases) {
    // Act
    const finishes = closedElsewhere(itemFor(snapshot, key)!, snapshot.actions);

    // Assert
    assert.equal(finishes, want, key);
  }
});

test("a run item the CEO withdrew leaves the Command Center, and its history says who withdrew it and why", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, runs: [
    { id: "install-main-66714dea", identity: "ceo-1", title: "Install main", shell: "powershell", command: "goblins install", state: "withdrawn", reason: "the candidate binary is gone", created_at: "2026-10-01T03:00:00Z", finished_at: "2026-10-01T05:00:00Z" },
  ] });

  // Act
  const waiting = waitingItems(snapshot);
  const settled = settledItems(snapshot);

  // Assert
  assert.deepEqual(waiting, []);
  assert.deepEqual(settled.map((item) => settledLabel(item, [])), ["Withdrawn by the CEO: the candidate binary is gone"]);
});

test("a wait's one-line row reads the goblin's words alone, and any other review item keeps its title", () => {
  // Arrange
  const page = "http://127.0.0.1:4387/session/f26e";
  const table = "| Type | Name |\n| --- | --- |\n| CNAME | `mcp` |";
  const wait = (title: string, lavish = "") => review("waiting-billing-7", "billing", "2026-09-27T10:00:00Z", "open", { title, lavish }) as unknown as Review;

  // Act
  const endsWithTable = reviewLine(wait("Waiting on you: Add the **records**\n" + table + " (page " + page + ")", page));
  const opensWithTable = reviewLine(wait("Waiting on you: " + table + "\nAdd these records (page " + page + ")", page));
  const other = reviewLine(review("plan-billing", "billing", "2026-09-27T10:00:00Z", "open", { title: "Look at the **plan**" }) as unknown as Review);

  // Assert
  assert.equal(endsWithTable, "Add the records");
  assert.equal(opensWithTable, "Add these records");
  assert.equal(other, "Look at the plan");
});

test("a page he sent a revision on waits on its goblin, so it leaves Waiting on you without settling", () => {
  // Arrange
  const snapshot = parseSnapshot({ healthy: true, reviews: [
    review("waiting-billing-7", "billing", "2026-10-01T05:00:00Z", "open", { lavish: "http://127.0.0.1:4387/session/f26e", lavish_page: "C:\\work\\plan.html", revising_since: "2026-10-01T05:10:00Z" }),
    review("waiting-notes-3", "notes", "2026-10-01T05:01:00Z", "open", { lavish: "http://127.0.0.1:4387/session/a1b2", lavish_page: "C:\\work\\notes.html" }),
  ] });

  // Act
  const waiting = waitingItems(snapshot).map((item) => item.key);
  const settled = settledItems(snapshot).map((item) => item.key);
  const onScreen = waitingItems(snapshot, new Set(["review:waiting-billing-7"]));

  // Assert
  assert.deepEqual(waiting, ["review:waiting-notes-3"]);
  assert.deepEqual(settled, []);
  assert.deepEqual(onScreen.map((item) => item.key), ["review:waiting-billing-7", "review:waiting-notes-3"], "the card on screen when he revised stays, saying so");
  assert.equal(nextOpenKey(onScreen, "review:waiting-notes-3"), null, "moving on never lands on a page that waits on its goblin");
});

// #1611: the snapshot carries the items closed in the last hour, and History
// reads the older ones when it opens.
test("History lists the snapshot's closed items with those it read, the snapshot's copy of each standing", () => {
  // Arrange: an answer the snapshot carries, which History read before it
  // was delivered, beside an older answer and a run only the read holds.
  const snapshot = parseSnapshot({ healthy: true, history_count: 3,
    questions: [question("recent", "", "2026-10-29T08:00:00Z", "succeeded", { answer_id: "a1", answered_at: "2026-10-29T08:30:00Z" }), question("open", "", "2026-10-29T08:40:00Z")] });
  const read = parseClosedItems({ history_count: 0, actions: null, reviews: null, credentials: null, browser_signins: null,
    questions: [question("recent", "", "2026-10-29T08:00:00Z", "queued", { answer_id: "a1", answered_at: "2026-10-29T08:30:00Z" }), question("older", "", "2026-10-28T08:00:00Z", "succeeded", { answer_id: "a0", answered_at: "2026-10-28T09:00:00Z" })],
    runs: [{ id: "build", identity: "run-build", title: "Build", command: "go build", state: "succeeded", exit_code: 0, created_at: "2026-10-28T10:00:00Z", finished_at: "2026-10-28T10:05:00Z" }] });

  // Act
  const history = withClosed(snapshot, read);

  // Assert
  assert.deepEqual(settledItems(history).map((item) => item.key), ["question:recent", "run:build", "question:older"]);
  assert.equal(history.questions?.find((each) => each.id === "recent")?.status, "succeeded", "the snapshot's own copy of an item it carries stands");
  assert.equal(withClosed(snapshot, undefined), snapshot, "before History reads, it lists what the snapshot carries");
});
