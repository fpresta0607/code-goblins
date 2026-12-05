import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { RELEASES } from "./whats-new-releases.ts";
import { compareVersions, versionParts } from "./whats-new.ts";

// The budget each picture and each release's pictures keep to, so goblins.exe,
// which embeds them, barely grows with each release.
const PICTURE_BUDGET = 40 * 1024;
const RELEASE_BUDGET = 200 * 1024;
const PICTURES = join(import.meta.dirname, "whats-new");
// The icon names Icon.tsx draws: the keys of its PATHS.
const ICONS = new Set([...readFileSync(join(import.meta.dirname, "Icon.tsx"), "utf8").split("const PATHS = {")[1].split("\n};")[0]
  .matchAll(/^ {2}"?([a-z0-9-]+)"?:/gm)].map((match) => match[1]));
// Words a public release must never carry: a path on someone's machine, an
// address, a web or mail address, a key, or a machine on a private network.
const PRIVATE = [/[A-Za-z]:\\/, /\/(Users|home)\//i, /https?:\/\//i, /www\./i, /[\w.+-]+@[\w-]+\.[\w.]+/, /\b\d{1,3}(\.\d{1,3}){3}\b/, /\b(ghp|gho|github_pat|sk|xox[bp])[-_][A-Za-z0-9]/, /\.ts\.net\b/i];

const features = RELEASES.flatMap((release) => release.features.map((feature) => ({ release, feature })));

test("every release names a well-formed version and day, newest first", () => {
  assert.ok(RELEASES.length > 0, "the file holds at least one release");
  for (const release of RELEASES) {
    assert.ok(versionParts(release.version), `${release.version} is v and three numbers`);
    assert.match(release.date, /^\d{4}-\d{2}-\d{2}$/, `${release.version}'s date`);
    assert.equal(new Date(release.date + "T00:00:00Z").toISOString().slice(0, 10), release.date, `${release.version}'s date is a real day`);
    assert.ok(release.features.length > 0, `${release.version} has a feature`);
  }
  for (const [index, release] of RELEASES.slice(1).entries()) {
    const newer = RELEASES[index];
    assert.ok(compareVersions(versionParts(newer.version)!, versionParts(release.version)!) > 0, `${newer.version} comes before ${release.version}`);
    assert.ok(newer.date >= release.date, `${newer.version} is dated no earlier than ${release.version}`);
  }
});

test("every feature has a title, a sentence, an icon the board draws, alt text and a short example", () => {
  for (const { release, feature } of features) {
    const name = release.version + " " + feature.title;
    assert.ok(feature.title.trim() && feature.title.length <= 32, name + ": a title of at most 32 characters");
    assert.match(feature.sentence, /^[A-Z].{19,159}\.$/, name + ": one sentence");
    assert.ok(ICONS.has(feature.icon), name + ": icon " + feature.icon + " is one Icon.tsx draws");
    assert.ok(feature.alt.trim().length >= 20, name + ": alt text that says what the picture shows");
    for (const words of [feature.example.action, feature.example.result]) assert.ok(words.trim() && words.length <= 64, name + `: example "${words}" is at most 64 characters`);
  }
});

test("every picture is present, its release's own webp, and within its budget and its release's", () => {
  for (const release of RELEASES) {
    let total = 0;
    for (const feature of release.features) {
      assert.match(feature.picture, new RegExp("^" + release.version.replace(/\./g, "\\.") + "/[a-z0-9-]+\\.webp$"), feature.title + ": a webp under " + release.version + "/");
      const size = statSync(join(PICTURES, feature.picture)).size;
      assert.ok(size <= PICTURE_BUDGET, `${feature.picture} is ${size} bytes, over ${PICTURE_BUDGET}`);
      total += size;
    }
    assert.ok(total <= RELEASE_BUDGET, `${release.version}'s pictures are ${total} bytes, over ${RELEASE_BUDGET}`);
  }
});

test("no picture ships that no feature shows", () => {
  const shown = new Set(features.map(({ feature }) => feature.picture));
  const kept = readdirSync(PICTURES, { recursive: true, withFileTypes: true }).filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name).slice(PICTURES.length + 1).replaceAll("\\", "/"));
  assert.deepEqual(kept.filter((picture) => !shown.has(picture)), []);
});

test("no words in the file are private", () => {
  for (const { release, feature } of features) {
    for (const words of [feature.title, feature.sentence, feature.alt, feature.example.action, feature.example.result]) {
      for (const pattern of PRIVATE) assert.doesNotMatch(words, pattern, `${release.version} ${feature.title}: "${words}"`);
    }
  }
});
