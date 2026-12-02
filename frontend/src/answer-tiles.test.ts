import { test } from "node:test";
import assert from "node:assert/strict";
import { answeredItems, type Answered } from "./answer-tiles.ts";

// A question as the board types it in an answer, on one line (oneLine in
// internal/supervisor/ceo.go): its title, its options, its verdict and the
// details a card folds away, each line of the asker's joined by a space.
const QUESTION = "Ship the fold across messages? - A: yes - B: not yet **Recommended: A** Details: It folds the CEO's calls. options: A (Recommended) | B";
const SHIP: Answered = { title: "Ship the fold across messages?", choice: "A (Recommended)", was: "" };
const CHANGE_END = " Act on the new answer: undo or redo what the first answer started.";

// Each answer as the board types it (internal/supervisor) reads as the tile
// the chat draws for it.
for (const [name, text, want] of [
  ["a goblin's question answered on the board", "The Overlord answered your question on the board. Question: " + QUESTION + " Answer: A (Recommended)", [SHIP]],
  ["a goblin's question answered in his own words", "The Overlord answered your question on the board. Question: " + QUESTION + " Answer (Other): Fold them, but keep a failed one", [{ ...SHIP, choice: "Fold them, but keep a failed one" }]],
  ["the CEO's question", "User answer to CEO question q-7. Question: " + QUESTION + " Answer: A (Recommended)", [SHIP]],
  ["the CEO's question answered in his own words", "User answer to CEO question 1031041. Question: " + QUESTION + " Answer (Other): Not before CI", [{ ...SHIP, choice: "Not before CI" }]],
  ["a question whose words hold an answer label", "The Overlord answered your question on the board. Question: Which label reads better, Answer: or Reply:? Answer: Reply:", [{ title: "Which label reads better, Answer: or Reply:?", choice: "Reply:", was: "" }]],
  ["several answers to the CEO's questions", "2 user answers to CEO questions, in the order he gave them. [1/2] User answer to CEO question q-1. Question: " + QUESTION + " Answer: A (Recommended) [2/2] User answer to CEO question q-2. Question: Pick a layout - A: grid - B: list Answer (Other): The grid, then the list",
    [SHIP, { title: "Pick a layout", choice: "The grid, then the list", was: "" }]],
  ["a goblin's changed answer", "The Overlord changed the answer to your question on the board. Question: " + QUESTION + " Was: A (Recommended). Now: B." + CHANGE_END, [{ ...SHIP, choice: "B", was: "A (Recommended)" }]],
  ["the CEO's answer changed to his own words", "The Overlord changed the answer to your question q-2 on the board. Question: Ship it? Was: Yes. Now, in his own words: Wait for CI." + CHANGE_END, [{ title: "Ship it?", choice: "Wait for CI", was: "Yes" }]],
  ["a goblin's changed answer the CEO acts on", "The Overlord changed the answer to cg-docs's question q-3 on the board. cg-docs restarted, ended or cannot be reached, so act on it yourself. Question: Ship it? Was: Yes. Now: No." + CHANGE_END, [{ title: "Ship it?", choice: "No", was: "Yes" }]],
  ["a review item", "The Overlord answered your review item r-4 (Before and after (fold)): Looks right", [{ title: "Before and after (fold)", choice: "Looks right", was: "" }]],
  ["the CEO's review item", "Answer to your review item plan-review-1 (Read the plan): Go with the grid", [{ title: "Read the plan", choice: "Go with the grid", was: "" }]],
  ["a goblin's review item the CEO took over", "Answer to cg-docs's review item r-2 (Read the plan), which came to you because cg-docs restarted or ended: Go with the grid", [{ title: "Read the plan", choice: "Go with the grid", was: "" }]],
  ["a command", "The Overlord answered your command run-5 (Restart the relay) instead of running it: Not now, it is serving", [{ title: "Restart the relay", choice: "Not now, it is serving", was: "" }]],
  ["a card", "The Overlord answered your card cred-6 (Sign in to the registry) instead of taking its step: Use the read-only token", [{ title: "Sign in to the registry", choice: "Use the read-only token", was: "" }]],
  ["a Scrawl page", "The Overlord answered on your review page C:\\pages\\fold-before-after.html: Build it as shown", [{ title: "fold-before-after", choice: "Build it as shown", was: "" }]],
  ["notes on a Scrawl page", "The Overlord answered on your review page C:\\pages\\plan.html: 1. On the whole page: Good 2. On the cell \"A\": Drop it", [{ title: "plan", choice: "1. On the whole page: Good 2. On the cell \"A\": Drop it", was: "" }]],
] as [string, string, Answered[]][]) {
  test(`answeredItems reads ${name}`, () => {
    // Act
    const items = answeredItems(text);

    // Assert
    assert.deepEqual(items, want);
  });
}

// A question's title on its tile is its first sentence, up to its question
// mark within the 80 characters a title holds (docs/contract/decisions.md),
// or else the words before its first option, Details: or options:, its marks
// dropped, in each answer the board types for it.
const answersTo = (question: string) => [
  "The Overlord answered your question on the board. Question: " + question + " Answer: yes",
  "User answer to CEO question q-1. Question: " + question + " Answer: yes",
  "The Overlord changed the answer to your question on the board. Question: " + question + " Was: no. Now: yes." + CHANGE_END,
];
for (const [name, question, title] of [
  ["a bold word before its question mark", "Merge **PR 91** now? - **Recommended: merge** - Merge: it passed CI", "Merge PR 91 now?"],
  ["a spaced hyphen before its question mark", "Land #3036 now - or wait for CI? - Now: it is green - Wait: one more run", "Land #3036 now - or wait for CI?"],
  ["no question mark, up to its first option", "Keep **Classic** one click away - Yes: keep it - No: drop it", "Keep Classic one click away"],
  ["a question mark past the title's 80 characters, up to its details", "Move the **tiles** to his side Details: They sit on the CEO's side, which the Overlord asked about on 1 December. Is that still right?", "Move the tiles to his side"],
  ["no question mark, up to its line of choices", "Which **store** for the queue options: SQLite | Postgres", "Which store for the queue"],
  ["bullets alone, by its first", "- the **fold** - the tiles", "The fold."],
]) {
  test(`answeredItems titles a question with ${name}`, () => {
    // Act
    const titles = answersTo(question).map((text) => answeredItems(text).map((item) => item.title));

    // Assert
    assert.deepEqual(titles, [[title], [title], [title]]);
  });
}

// Words of another shape, such as the CEO's own relay of an answer, keep
// their bubble.
for (const [name, text] of [
  ["no words", ""],
  ["the CEO's own words about a page", "answered on your review page https://example/page: Build it as shown"],
  ["an answer without its question", "The Overlord answered your question on the board. Answer: yes"],
  ["several answers that are fewer than they say", "3 user answers to CEO questions, in the order he gave them. [1/3] User answer to CEO question q-1. Question: Ship it? Answer: Yes [2/3] User answer to CEO question q-2. Question: Which first? Answer: The fold"],
  ["a change without its end", "The Overlord changed the answer to your question on the board. Question: Ship it? Was: Yes. Now: No."],
]) {
  test(`answeredItems leaves ${name} as words`, () => {
    // Act
    const items = answeredItems(text);

    // Assert
    assert.deepEqual(items, []);
  });
}
