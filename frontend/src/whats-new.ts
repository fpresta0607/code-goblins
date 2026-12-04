import type { IconName } from "./Icon";

// One major feature of a release as the What's New window shows it: its big
// icon, a picture of it taken on an example board, its title, one sentence,
// and an example of what you type or click and what happens then.
export interface WhatsNewFeature {
  title: string;
  sentence: string;
  icon: IconName;
  // picture is the file's name under src/whats-new, such as
  // "v0.5.23/home.webp"; alt says what the picture shows.
  picture: string;
  alt: string;
  example: { action: string; result: string };
}
// A release's entry: its version, the day it was released, and its features.
export interface WhatsNewRelease { version: string; date: string; features: WhatsNewFeature[] }

// A release's page on GitHub is this and its version.
export const RELEASE_PAGE = "https://github.com/fpresta0607/code-goblins/releases/tag/";

const VERSION = /^v(\d+)\.(\d+)\.(\d+)$/;

// versionParts reads a release version, v and three numbers, or null for
// anything else, such as "dev" on a build from a clone.
export function versionParts(version: string): number[] | null {
  const match = VERSION.exec(version);
  return match ? match.slice(1).map(Number) : null;
}

// compareVersions orders two release versions by their numbers.
export function compareVersions(a: number[], b: number[]): number {
  for (let index = 0; index < 3; index++) if (a[index] !== b[index]) return a[index] - b[index];
  return 0;
}

// shipped is the releases at or before the running version, newest first.
function shipped(releases: WhatsNewRelease[], runs: number[]): WhatsNewRelease[] {
  return releases.filter((release) => {
    const parts = versionParts(release.version);
    return parts !== null && compareVersions(parts, runs) <= 0;
  });
}

// releasesDue is what the What's New window owes a browser on a board that
// runs the version running, given the version it recorded last: every
// release after the recorded one up to the running one, newest first, or,
// with none recorded, only the newest release the board runs. A board that
// runs no release version, or one older than the version recorded, owes
// nothing. releases are the content file's, newest first.
export function releasesDue(releases: WhatsNewRelease[], running: string, recorded: string | null): WhatsNewRelease[] {
  const runs = versionParts(running);
  if (!runs) return [];
  const seen = recorded === null ? null : versionParts(recorded);
  const due = shipped(releases, runs);
  if (!seen) return due.slice(0, 1);
  return due.filter((release) => compareVersions(versionParts(release.version)!, seen) > 0);
}

// releasesShown is what the window shows when it is opened by hand: every
// release the board runs, newest first, or every release on a board that
// runs no release version, such as a build from a clone.
export function releasesShown(releases: WhatsNewRelease[], running: string): WhatsNewRelease[] {
  const runs = versionParts(running);
  return runs ? shipped(releases, runs) : releases;
}

// versionToRecord is the version a browser keeps as the last one it showed:
// the running one, once it is newer than the one recorded or none is, and
// null when the browser keeps what it has.
export function versionToRecord(running: string, recorded: string | null): string | null {
  const runs = versionParts(running);
  if (!runs) return null;
  const seen = recorded === null ? null : versionParts(recorded);
  return !seen || compareVersions(runs, seen) > 0 ? running : null;
}
