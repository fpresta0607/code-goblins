import { plainMessage } from "./messageText.ts";

// An answer he gave on the Command Center or on a Scrawl page, which the chat
// draws as a small tile with what was asked and the option he chose, in place
// of the words the board typed for it (#3036). was is the answer a change
// replaced, empty for a first answer.
export interface Answered { title: string; choice: string; was: string }

// The words the board types for each answer (internal/supervisor/questions.go,
// service.go, reviews.go, runs.go, credential_steps.go and page_receipts.go).
// A question runs to its last answer label, which an asker's question is
// likelier to hold than his answer, and an item's title to the first close
// of its parentheses that its words go on from.
const ASKED = /^Question: ([\s\S]*) Answer(?: \(Other\))?: ([\s\S]*)$/;
const TO_GOBLIN = "The Overlord answered your question on the board. ";
const TO_CEO = "User answer to CEO question ";
const SEVERAL = /^(\d+) user answers to CEO questions, in the order he gave them\./;
const NEXT = / \[\d+\/\d+\] (?=User answer to CEO question )/;
const CHANGED = /^The Overlord changed the answer to (?:your question(?: \S+)?|\S+'s question \S+) on the board\. (?:\S+ restarted, ended or cannot be reached, so act on it yourself\. )?Question: ([\s\S]*) Was: ([\s\S]*?)\. Now(?:, in his own words)?: ([\s\S]*)\. Act on the new answer: undo or redo what the first answer started\.$/;
const ITEMS = [
  /^The Overlord answered your review item \S+ \(([\s\S]*?)\): ([\s\S]*)$/,
  /^Answer to (?:your|\S+'s) review item \S+ \(([\s\S]*?)\)(?:, which came to you because \S+ restarted or ended)?: ([\s\S]*)$/,
  /^The Overlord answered your command \S+ \(([\s\S]*?)\) instead of running it: ([\s\S]*)$/,
  /^The Overlord answered your card \S+ \(([\s\S]*?)\) instead of taking its step: ([\s\S]*)$/,
];
const PAGE = /^The Overlord answered on your review page (.+?): ([\s\S]*)$/;

// A question's title, its first sentence up to its question mark, its marks
// dropped. The board types each answer on one line (oneLine in
// internal/supervisor/ceo.go), so the title runs through the first "?" that
// ends a word within the 80 characters a title holds
// (docs/contract/decisions.md), or with none there, up to the first option,
// Details: or options: joined onto that line, or else is all its words.
const TITLE_CHARS = 80;
const QUESTION_MARK = /^.*?\S\?(?= |$)/;
const RUN_ON = /^.*?(?= - | Details:| options:)/;
const titleOf = (question: string) => {
  const sentence = QUESTION_MARK.exec(question)?.[0];
  return plainMessage(sentence && [...sentence].length <= TITLE_CHARS ? sentence : RUN_ON.exec(question)?.[0] ?? question);
};

const asked = (text: string): Answered[] => {
  const match = ASKED.exec(text);
  return match ? [{ title: titleOf(match[1]), choice: match[2].trim(), was: "" }] : [];
};

const toCEO = (text: string): Answered[] => text.startsWith(TO_CEO) ? asked(text.slice(text.indexOf(". ") + 2)) : [];

// answeredItems reads the words of an answer as the tiles the chat draws for
// it, one for each answer they hold, and none for words of another shape,
// such as the CEO's own relay of an answer, which keep their bubble.
export function answeredItems(words: string): Answered[] {
  const text = words.trim();
  if (text.startsWith(TO_GOBLIN)) return asked(text.slice(TO_GOBLIN.length));
  const several = SEVERAL.exec(text);
  if (several) {
    const [before, ...each] = text.slice(several[0].length).split(NEXT);
    const items = each.flatMap(toCEO);
    return !before && each.length === Number(several[1]) && items.length === each.length ? items : [];
  }
  if (text.startsWith(TO_CEO)) return toCEO(text);
  const changed = CHANGED.exec(text);
  if (changed) return [{ title: titleOf(changed[1]), choice: changed[3].trim(), was: changed[2].trim() }];
  for (const item of ITEMS) {
    const match = item.exec(text);
    if (match) return [{ title: plainMessage(match[1]), choice: match[2].trim(), was: "" }];
  }
  const page = PAGE.exec(text);
  return page ? [{ title: page[1].replace(/^.*[\\/]/, "").replace(/\.html?$/i, ""), choice: page[2].trim(), was: "" }] : [];
}
