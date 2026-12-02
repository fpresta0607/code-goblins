import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import ts from "typescript";

// The board's plain word list (#3043): docs/plain-words.md holds a table of
// the inside words the board never shows and the plain words it shows
// instead, and this finds each listed word in the board's own visible
// strings, so a test can hold the list.

export interface PlainWord { inside: string; plain: string }
export interface Found { file: string; line: number; word: string; text: string }

// The rows of the word table, below its header and divider.
export function plainWords(markdown: string): PlainWord[] {
  return markdown.split(/\r?\n/).filter((line) => /^\|.*\|$/.test(line.trim())).slice(2).map((line) => {
    const [inside, plain] = line.trim().slice(1, -1).split("|").map((cell) => cell.trim());
    return { inside, plain };
  });
}

// Attributes that hold names for code, never words he reads.
const CODE_ATTRIBUTES = new Set(["className", "id", "key", "href", "src", "type", "name", "role", "htmlFor", "rel", "target", "autoComplete", "inputMode", "lang", "kind"]);

// A class list, such as "harness-panel in-chat": lowercase names joined by
// hyphens, one at least, and nothing else.
const isClassList = (text: string) => {
  const names = text.trim().split(/\s+/);
  return names.every((name) => /^[a-z0-9-]*$/.test(name)) && names.some((name) => name.includes("-"));
};

// Words he reads outside tags and labels: a string with a space or a capital
// at its start, which a name for code never has.
const isProse = (text: string) => /[A-Za-z]/.test(text) && (/\s/.test(text.trim()) || /^[A-Z]/.test(text.trim())) && !isClassList(text);

// A string the board never shows: a name for code, words reportToCeo sends
// the CEO, or data it compares a received text against. data-tip is a tip he
// reads, so it is no name for code.
function isCodeString(node: ts.Node, source: ts.SourceFile): boolean {
  const parent = node.parent;
  return !!ts.findAncestor(parent, (ancestor) => ts.isCallExpression(ancestor) && ancestor.expression.getText(source) === "reportToCeo")
    || (ts.isBinaryExpression(parent) && [ts.SyntaxKind.EqualsEqualsEqualsToken, ts.SyntaxKind.ExclamationEqualsEqualsToken].includes(parent.operatorToken.kind))
    || ts.isImportDeclaration(parent) || ts.isExportDeclaration(parent) || ts.isLiteralTypeNode(parent) || ts.isElementAccessExpression(parent)
    || ts.isExternalModuleReference(parent) || (ts.isCallExpression(parent) && parent.expression.getText(source) === "import")
    || (ts.isPropertyAssignment(parent) && parent.name === node)
    || (ts.isJsxAttribute(parent) && (CODE_ATTRIBUTES.has(parent.name.getText(source)) || (parent.name.getText(source).startsWith("data-") && parent.name.getText(source) !== "data-tip")));
}

// A listed word as a whole word, or its plural, in any case: never part of a
// longer word or of a name joined by hyphens, such as ceo-harness-menu.
const matcher = (words: PlainWord[]) => new RegExp("(?<![\\w-])(" + words.map((word) => word.inside.replace(/[.*+?^${}()|[\]\\]/g, "\\$&").replace(/\s+/g, "\\s+")).join("|") + ")(?:e?s)?(?![\\w-])", "i");

// Each listed word in the visible strings of one source file.
export function insideWordsIn(file: string, code: string, words: PlainWord[]): Found[] {
  const source = ts.createSourceFile(file, code, ts.ScriptTarget.Latest, true, file.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  const pattern = matcher(words);
  const found: Found[] = [];
  const visit = (node: ts.Node) => {
    const isText = ts.isJsxText(node) || ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node) || ts.isTemplateHead(node) || ts.isTemplateMiddle(node) || ts.isTemplateTail(node);
    if (isText && (ts.isJsxText(node) || (!isCodeString(node, source) && (ts.isJsxAttribute(node.parent) || isProse(node.text))))) {
      const word = pattern.exec(node.text);
      if (word) found.push({ file, line: source.getLineAndCharacterOfPosition(node.getStart(source)).line + 1, word: word[0], text: node.text.trim() });
    }
    ts.forEachChild(node, visit);
  };
  visit(source);
  return found;
}

// Each listed word in the board's visible strings: every source file in src
// but its tests.
export function insideWordsOnTheBoard(src: string, words: PlainWord[]): Found[] {
  return readdirSync(src).filter((name) => /\.tsx?$/.test(name) && !/\.(test|d)\.ts$/.test(name))
    .flatMap((name) => insideWordsIn(name, readFileSync(path.join(src, name), "utf8"), words));
}
