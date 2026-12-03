import assert from "node:assert/strict";
import path from "node:path";
import { test } from "node:test";
import { localRunRefusal } from "../tests/local-run.ts";

const FRONTEND = path.dirname(import.meta.dirname);

// A browser run at a desk names the spec files its change touches; a run of
// the whole suite, or one filtered only by project, grep, last failure or
// changed files, or a UI session, is refused.
for (const { name, args, isRefused } of [
  { name: "the whole suite", args: [], isRefused: true },
  { name: "a project alone", args: ["--project=board"], isRefused: true },
  { name: "a project named after its option", args: ["--project", "board", "tests/afk.spec.ts"], isRefused: true },
  { name: "a grep alone", args: ["--grep", "afk"], isRefused: true },
  { name: "the last failures", args: ["--last-failed"], isRefused: true },
  { name: "the changed files", args: ["--only-changed=origin/main"], isRefused: true },
  { name: "a UI session", args: ["--ui"], isRefused: true },
  { name: "a folder", args: ["tests/"], isRefused: true },
  { name: "a spec that does not exist", args: ["tests/no-such.spec.ts"], isRefused: true },
  { name: "a named spec beside a word that is no spec", args: ["tests/afk.spec.ts", "afk"], isRefused: true },
  { name: "a named spec", args: ["tests/afk.spec.ts"], isRefused: false },
  { name: "a spec named within the tests folder, at a line", args: ["afk.spec.ts:12"], isRefused: false },
  { name: "named specs with a reporter and a project", args: ["--reporter=list,./tests/gate-cases.ts", "--project=board", "tests/afk.spec.ts", "tests/alert-once.spec.ts"], isRefused: false },
  { name: "a named spec after a flag", args: ["--headed", "tests/afk.spec.ts"], isRefused: false },
  { name: "a named spec after a short option with its value", args: ["-j2", "tests/afk.spec.ts"], isRefused: false },
  { name: "a named spec after the end of options", args: ["--", "tests/afk.spec.ts"], isRefused: false },
  { name: "a listing of the whole suite", args: ["--list", "--reporter=json", "--project=board"], isRefused: false },
]) {
  test(`a local browser run of ${name} is ${isRefused ? "refused" : "allowed"}`, () => {
    // Act
    const refusal = localRunRefusal(args, FRONTEND);

    // Assert
    assert.equal(refusal !== "", isRefused, refusal);
    if (isRefused) assert.match(refusal, /runs only in CI/);
  });
}
