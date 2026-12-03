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
const LOADING_WORDS = /^(Loading|Connecting|Reading)\b/;

interface Finding { file: string; line: number; what: string }

function findingsIn(file: string, code: string): Finding[] {
  const name = path.basename(file);
  if (name === COMPONENT) return [];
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
    if (ts.isJsxText(node) && name !== GLIMMER && LOADING_WORDS.test(node.getText(source).trim())) at(node, "loading line by hand: " + node.getText(source).trim().slice(0, 60));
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
  const cases: [string, number][] = [
    ['export const A = () => <p className="loading" role="status">Loading History…</p>;', 2],
    ['export const B = () => <p className={"loading " + extra} role="status">x</p>;', 1],
    ['export const C = () => <div role="status"><span className="terminal-spinner" aria-hidden="true" />x</div>;', 1],
    ['export const D = () => <p className="terminal-connecting" role="status">Connecting to the terminal</p>;', 1],
    ['export const E = () => <LoadingLine text="Loading Orchestration" isCentered />;', 0],
    ['export const F = () => <button aria-busy="true"><span className="card-start-spinner" aria-hidden="true" />Quitting…</button>;', 0],
    ['export const G = () => <p className="loading-line padded">No activity yet.</p>;', 0],
  ];
  for (const [code, want] of cases) assert.equal(findingsIn("case.tsx", code).length, want, code);
  assert.equal(findingsIn(COMPONENT, '<p className="loading-line"><span className="loading-spinner" />{text}</p>').length, 0, "the shared line itself");
});
