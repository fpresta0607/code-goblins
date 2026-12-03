import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { test } from "node:test";
import ts from "typescript";

// The Overlord, 2026-12-02: "amtch connecting messages keeping loads uniform
// across teh app" (#3219). Every loading state is LoadingLine
// (loading-line.tsx), so this reads the board's source for a plain loading
// paragraph, a spinner of its own, or a loading line drawn by hand.
const SOURCE = path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1"));
const COMPONENT = "loading-line.tsx";
// A Scrawl page's preview keeps the glimmer he chose for it on 2026-10-14
// ("use a cool glimmer animation not the goblin").
const GLIMMER = "page-preview.tsx";
// A pressed button's busy mark says the press is being carried out, not that
// something is loading.
const BUSY_BUTTON = "card-start-spinner";
// A sign-in card waits on him, not on a load, with the key card's ring.
const SIGN_IN = "browser-signin-card.tsx";
const LOADING_WORDS = /^(Loading|Connecting|Reading|Opening|Starting)\b/;

interface Finding { file: string; line: number; what: string }

// Whether a string is what a JSX child expression shows: the expression
// itself, a branch of a condition or the right side of && and ||, never an
// operand compared against, nor an attribute such as LoadingLine's own text.
function isShownText(node: ts.Node): boolean {
  let child: ts.Node = node;
  for (let at = node.parent; at; child = at, at = at.parent) {
    if (ts.isJsxExpression(at)) return ts.isJsxElement(at.parent) || ts.isJsxFragment(at.parent);
    if (ts.isParenthesizedExpression(at)) continue;
    if (ts.isConditionalExpression(at) && child !== at.condition) continue;
    if (ts.isBinaryExpression(at) && child === at.right && [ts.SyntaxKind.AmpersandAmpersandToken, ts.SyntaxKind.BarBarToken, ts.SyntaxKind.QuestionQuestionToken].includes(at.operatorToken.kind)) continue;
    return false;
  }
  return false;
}

// Whether a node sits in a button, whose busy label says a press is being
// carried out rather than that something loads.
function isInButton(node: ts.Node): boolean {
  for (let at = node.parent; at; at = at.parent) {
    if (ts.isJsxElement(at)) return at.openingElement.tagName.getText() === "button";
  }
  return false;
}

function findingsIn(file: string, code: string): Finding[] {
  const name = path.basename(file);
  if (name === COMPONENT || name === SIGN_IN) return [];
  const source = ts.createSourceFile(file, code, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const found: Finding[] = [];
  const at = (node: ts.Node, what: string) => found.push({ file: name, line: source.getLineAndCharacterOfPosition(node.getStart(source)).line + 1, what });
  const visitClasses = (node: ts.Node) => {
    if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) {
      for (const token of node.text.split(/\s+/)) {
        if (token === "loading") at(node, "plain loading class");
        else if (/spinner/.test(token) && token !== BUSY_BUTTON) at(node, "spinner of its own: " + token);
      }
    }
    ts.forEachChild(node, visitClasses);
  };
  const visit = (node: ts.Node) => {
    if (ts.isJsxAttribute(node) && node.name.getText(source) === "className" && node.initializer) visitClasses(node.initializer);
    const text = ts.isJsxText(node) ? node.getText(source).trim()
      : (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) && isShownText(node) ? node.text.trim() : "";
    // A one-word state such as a queued message's Starting is a label, not a
    // loading line.
    const isLine = text.split(/\s+/).length > 1;
    if (isLine && name !== GLIMMER && LOADING_WORDS.test(text) && !isInButton(node)) at(node, "loading line by hand: " + text.slice(0, 60));
    ts.forEachChild(node, visit);
  };
  visit(source);
  return found;
}

test("every loading state on the board is the shared loading line", () => {
  // Arrange
  const files = readdirSync(SOURCE).filter((name) => name.endsWith(".tsx")).map((name) => path.join(SOURCE, name));

  // Act
  const found = files.flatMap((file) => findingsIn(file, readFileSync(file, "utf8"))).map(({ file, line, what }) => `${file}:${line}: ${what}`);

  // Assert
  assert.ok(files.length > 80, "the board's components were read");
  assert.deepEqual(found, []);
});

test("the check finds a plain loading paragraph, a spinner of its own and a loading line by hand, and leaves the shared line and busy buttons alone", () => {
  // Arrange
  const cases: [string, number][] = [
    ['export const A = () => <p className="loading" role="status">Loading History…</p>;', 2],
    ['export const B = () => <p className={"loading " + extra} role="status">x</p>;', 1],
    ['export const C = () => <div role="status"><span className="terminal-spinner" aria-hidden="true" />x</div>;', 1],
    ['export const D = () => <p className="terminal-connecting" role="status">Connecting to the terminal</p>;', 1],
    ['export const E = () => <LoadingLine text="Loading Orchestration" isCentered />;', 0],
    ['export const F = () => <button aria-busy="true"><span className="card-start-spinner" aria-hidden="true" />Quitting…</button>;', 0],
    ['export const G = () => <p className="loading-line padded">No activity yet.</p>;', 0],
    ['export const H = () => <p>{isGone ? "This paste is no longer available." : "Reading the paste…"}</p>;', 1],
    ['export const I = () => <p role="status">Opening Actions spend...</p>;', 1],
    ['export const J = () => <LoadingLine text={"Connecting to " + name + "\'s browser"} />;', 0],
    ['export const K = () => <p>{status === "Connecting to it" && <Notice>x</Notice>}</p>;', 0],
    ['export const L = () => <button disabled={busy}>{busy ? "Starting the CEO…" : "Start the CEO"}</button>;', 0],
    ['export const M = () => <span>{isAsked ? "Starting" : "Kept for resume"}</span>;', 0],
  ];
  const shared = '<p className="loading-line"><span className="loading-spinner" />{text}</p>';

  // Act
  const found = cases.map(([code]) => findingsIn("case.tsx", code).length);
  const inComponent = findingsIn(COMPONENT, shared).length;

  // Assert
  assert.deepEqual(found, cases.map(([, want]) => want));
  assert.equal(inComponent, 0, "the shared line itself");
});
