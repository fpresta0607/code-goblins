import assert from "node:assert/strict";
import test from "node:test";
import { readTime, timeUntil } from "./schedule-words.ts";

// A time typed in his words, the way the Dots app and ChatGPT's scheduled
// tasks set one from a prompt (#3427), read in the browser's own time zone
// against a stand-in clock: Thursday 3 Dec 2026, 9:00 AM.
const NOW = new Date(2026, 11, 3, 9, 0);
const at = (month: number, day: number, hour: number, minute = 0, year = 2026) => new Date(year, month, day, hour, minute);

test("reads a time typed in words as the next such moment ahead", () => {
  for (const [words, expected] of [
    ["tomorrow 9am", at(11, 4, 9)],
    ["Tomorrow at 9:30 pm", at(11, 4, 21, 30)],
    ["Friday at 8", at(11, 4, 8)],
    ["friday 8pm", at(11, 4, 20)],
    ["next monday 9am", at(11, 7, 9)],
    ["Thursday 10am", at(11, 3, 10)],
    ["thursday 8am", at(11, 10, 8)],
    ["Dec 6 2pm", at(11, 6, 14)],
    ["December 6th at 14:00", at(11, 6, 14)],
    ["6 December 9:15", at(11, 6, 9, 15)],
    ["Jan 2", at(0, 2, 9, 0, 2027)],
    ["2026-12-24 18:00", at(11, 24, 18)],
    ["12/24 at noon", at(11, 24, 12)],
    ["today at 5", at(11, 3, 17)],
    ["tonight", at(11, 3, 20)],
    ["tonight at 9", at(11, 3, 21)],
    ["tonight 11:30", at(11, 3, 23, 30)],
    ["at 8am", at(11, 4, 8)],
    ["midnight", at(11, 4, 0)],
    ["tomorrow", at(11, 4, 9)],
    ["in 2 hours", at(11, 3, 11)],
    ["in 90 minutes", at(11, 3, 10, 30)],
    ["in 3 days", at(11, 6, 9)],
  ] as const) {
    // Act
    const read = readTime(words, NOW);

    // Assert
    assert.ok("at" in read, `${words}: ${JSON.stringify(read)}`);
    assert.equal(read.at.getTime(), expected.getTime(), `${words}: ${read.at.toString()}`);
  }
});

test("refuses words it cannot read, in plain words", () => {
  for (const words of ["whenever the moon is blue", "", "   ", "Friday at 25", "Feb 30", "13/40", "tomorrow at 9 maybe"]) {
    // Act
    const read = readTime(words, NOW);

    // Assert
    assert.deepEqual(read, { problem: `I could not read "${words.trim()}" as a time. Try "tomorrow 9am", "Friday at 8" or "Dec 6 2pm".` }, words);
  }
});

test("refuses a time that has passed", () => {
  for (const words of ["today at 8am", "2026-12-01 10:00", "Dec 3 8am", "in 0 minutes"]) {
    // Act
    const read = readTime(words, NOW);

    // Assert
    assert.deepEqual(read, { problem: "That time has passed. Choose a time ahead." }, words);
  }
});

test("refuses a time too far ahead to be a date", () => {
  // Act
  const read = readTime("in 99999999 days", NOW);

  // Assert
  assert.deepEqual(read, { problem: `I could not read "in 99999999 days" as a time. Try "tomorrow 9am", "Friday at 8" or "Dec 6 2pm".` });
});

test("says how long until a time in its two largest units", () => {
  for (const [then, words] of [
    [at(11, 4, 23), "in 1 day 14 hours"],
    [at(11, 3, 12, 20), "in 3 hours 20 minutes"],
    [at(11, 3, 11), "in 2 hours"],
    [at(11, 3, 9, 5), "in 5 minutes"],
    [at(11, 3, 9, 0, 2026), "now"],
    [at(11, 10, 9), "in 7 days"],
  ] as const) {
    // Act
    const said = timeUntil(then, NOW);

    // Assert
    assert.equal(said, words);
  }
});
