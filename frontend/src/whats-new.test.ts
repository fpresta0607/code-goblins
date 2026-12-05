import { test } from "node:test";
import assert from "node:assert/strict";
import { releasesDue, releasesShown, versionToRecord, type WhatsNewRelease } from "./whats-new.ts";

const release = (version: string): WhatsNewRelease => ({ version, date: "2026-12-01", features: [] });
// The content file's order, newest first.
const RELEASES = ["v0.5.25", "v0.5.24", "v0.5.23", "v0.4.9"].map(release);
const versions = (due: WhatsNewRelease[]) => due.map((each) => each.version);

test("a browser that saw the version before the running one is due the running one's release", () => {
  assert.deepEqual(versions(releasesDue(RELEASES, "v0.5.24", "v0.5.23")), ["v0.5.24"]);
});

test("a browser that already saw the running version is due nothing", () => {
  assert.deepEqual(versions(releasesDue(RELEASES, "v0.5.24", "v0.5.24")), []);
});

test("a browser that skipped versions is due every release it missed, newest first", () => {
  const cases: [string, string, string, string[]][] = [
    ["two missed", "v0.5.25", "v0.5.23", ["v0.5.25", "v0.5.24"]],
    ["across a minor version", "v0.5.25", "v0.4.9", ["v0.5.25", "v0.5.24", "v0.5.23"]],
    ["from a version with no release entry", "v0.5.24", "v0.5.10", ["v0.5.24", "v0.5.23"]],
    ["ten compared as a number, not as text", "v0.5.25", "v0.5.9", ["v0.5.25", "v0.5.24", "v0.5.23"]],
  ];
  for (const [name, running, recorded, want] of cases) assert.deepEqual(versions(releasesDue(RELEASES, running, recorded)), want, name);
});

test("a browser that never recorded a version is due only the newest release it runs", () => {
  assert.deepEqual(versions(releasesDue(RELEASES, "v0.5.24", null)), ["v0.5.24"]);
  assert.deepEqual(versions(releasesDue(RELEASES, "v0.5.30", null)), ["v0.5.25"], "a version newer than every entry");
});

test("a release newer than the running version is never due", () => {
  assert.deepEqual(versions(releasesDue(RELEASES, "v0.5.23", "v0.4.9")), ["v0.5.23"]);
  assert.deepEqual(versions(releasesDue(RELEASES, "v0.4.1", null)), [], "older than every entry");
});

test("a board that names no release version, or a version older than the one recorded, is due nothing", () => {
  const cases: [string, string, string | null][] = [
    ["no version", "", null],
    ["a build from a clone", "dev", "v0.5.23"],
    ["a version with no v", "0.5.24", "v0.5.23"],
    ["a recorded version newer than the running one", "v0.5.23", "v0.5.25"],
  ];
  for (const [name, running, recorded] of cases) assert.deepEqual(releasesDue(RELEASES, running, recorded), [], name);
});

test("a recorded value that is no version counts as none recorded", () => {
  assert.deepEqual(versions(releasesDue(RELEASES, "v0.5.25", "seen")), ["v0.5.25"]);
});

test("the menu shows every release the board runs, newest first, or every release on a board that names no release version", () => {
  const cases: [string, string, string[]][] = [
    ["a released board", "v0.5.24", ["v0.5.24", "v0.5.23", "v0.4.9"]],
    ["a board newer than every entry", "v0.6.0", ["v0.5.25", "v0.5.24", "v0.5.23", "v0.4.9"]],
    ["a build from a clone", "dev", ["v0.5.25", "v0.5.24", "v0.5.23", "v0.4.9"]],
    ["a supervisor that names no version", "", ["v0.5.25", "v0.5.24", "v0.5.23", "v0.4.9"]],
  ];
  for (const [name, running, want] of cases) assert.deepEqual(versions(releasesShown(RELEASES, running)), want, name);
});

test("a browser records the running version once it is newer than the one recorded, and never a version older or none", () => {
  const cases: [string, string, string | null, string | null][] = [
    ["none recorded", "v0.5.24", null, "v0.5.24"],
    ["an older one recorded", "v0.5.24", "v0.5.23", "v0.5.24"],
    ["something not a version recorded", "v0.5.24", "seen", "v0.5.24"],
    ["the same one recorded", "v0.5.24", "v0.5.24", null],
    ["a newer one recorded", "v0.5.23", "v0.5.24", null],
    ["a build from a clone", "dev", null, null],
  ];
  for (const [name, running, recorded, want] of cases) assert.equal(versionToRecord(running, recorded), want, name);
});
