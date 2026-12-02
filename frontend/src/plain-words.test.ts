import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { insideWordsIn, insideWordsOnTheBoard, plainWords } from "../tests/plain-words.ts";

// #3043: the board shows plain words, never the inside words that
// docs/plain-words.md lists, whose table this test reads.
const WORDS = plainWords(readFileSync(new URL("../../docs/plain-words.md", import.meta.url), "utf8"));

test("the word table lists each inside word with its plain word and keeps the fleet's own names", () => {
  // Assert
  assert.ok(WORDS.length >= 5, "the table has its rows");
  for (const { inside, plain } of WORDS) assert.ok(inside && plain, `a row names both words: ${inside} | ${plain}`);
  for (const name of ["goblin", "CEO", "Command Center", "Scrawl", "Supreme Overlord", "harness"]) {
    assert.ok(!WORDS.some(({ inside }) => inside.toLowerCase() === name.toLowerCase()), `${name} stays`);
  }
});

test("no string the board shows holds a listed word", () => {
  // Act
  const found = insideWordsOnTheBoard(fileURLToPath(new URL(".", import.meta.url)), WORDS);

  // Assert
  assert.deepEqual(found.map(({ file, line, word }) => `${file}:${line}: ${word}`), []);
});

for (const { name, code, word } of [
  { name: "text between tags", code: "export const Row = () => <p>Open the worktree</p>;", word: "worktree" },
  { name: "a label", code: "export const Row = () => <button aria-label=\"Worktree\" />;", word: "Worktree" },
  { name: "a tip", code: "export const Row = () => <button data-tip=\"Open the worktree\" />;", word: "worktree" },
  { name: "a single word between tags", code: "export const Row = () => <span>worktrees</span>;", word: "worktrees" },
  { name: "a single word in a label", code: "export const Row = () => <button aria-label=\"repo\" />;", word: "repo" },
  { name: "a sentence in a string", code: "export const WHY = \"The kernel's pools hold it\";", word: "kernel" },
  { name: "a plural in a template", code: "export const why = (n: number) => `${n} snapshots kept`;", word: "snapshots" },
]) {
  test(`a listed word planted in ${name} is found`, () => {
    // Act
    const found = insideWordsIn("planted.tsx", code, WORDS);

    // Assert
    assert.deepEqual(found.map((item) => item.word), [word]);
  });
}

for (const { name, code } of [
  { name: "a class list", code: "export const Row = () => <div className=\"harness-panel in-chat\">{\"ceo-harness-menu in-chat\"}</div>;" },
  { name: "a name for code", code: "export const isHarness = (kind: string) => kind === \"harness\" || kind === \"worktree\";" },
  { name: "a comment", code: "// the harness's worktree\nexport const LABEL = \"Working copy\";" },
  { name: "a longer word", code: "export const LABEL = \"Webhooks and reposts\";" },
  { name: "a report to the CEO", code: "reportToCeo(\"the board's snapshot stream\", text);" },
  { name: "a received text it compares against", code: "export const isNote = (text: string) => text !== \"Stop hook feedback\";" },
]) {
  test(`${name} is not a string the board shows`, () => {
    // Act
    const found = insideWordsIn("code.tsx", code, WORDS);

    // Assert
    assert.deepEqual(found, []);
  });
}
