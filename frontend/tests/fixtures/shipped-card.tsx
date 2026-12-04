import { createRoot } from "react-dom/client";
import { CommandCenterMenu } from "../../src/command-center-menu";
import { parseSnapshot } from "../../src/types";
import "../../src/styles.css";

// The Command Center of 3 Dec 2026, 20:00 in Chicago, with one question that
// waits on him and the three shapes of shipped card the Overlord approved: the
// Code Goblins train of that evening, which is not on his PC yet, a
// PrecisionDocs train that is live with its address, and the card that follows
// the first once the update is installed, and one he has seen already.
const NOW = Date.parse("2026-12-04T02:00:00Z");
const question = {
  id: "store-layout", identity: "c".repeat(64), task: "", status: "pending", created_at: "2026-12-04T01:55:00Z", options: ["The grid", "The list"], recommended: "The grid",
  text: "Which layout should the store page use?",
};
const lines = [
  "On a Scrawl page you answer right on the page's own option cards.",
  "On a phone each terminal has a row of the keys a phone lacks, Escape first.",
  "The microphone help on a phone gives a phone's steps, numbered.",
  "The Code Goblins window opens fully inside your screen.",
  "Chat shows which mode it is in beside the message box, and the model list is tidier.",
  "Copied shows centered above the message box.",
  "Cleanup leaves a paused goblin's work alone.",
  "A merge train judges each check by its newest run, so a check that passed on a retry no longer holds it.",
];
const numbers = [3292, 3301, 3306, 3326, 3328, 3331, 3348, 3330, 3347, 3343];
const goblinsPull = (number: number) => "https://github.com/fpresta0607/code-goblins/pull/" + number;
const train = {
  id: "train:code-goblins-20261203-190132", identity: "1796331180000000001", repository: "fpresta0607/code-goblins", project: "Code Goblins",
  train: "code-goblins-20261203-190132", commit: "7244d9f93".padEnd(40, "0"), kind: "install", live: "not-live",
  title: "10 changes merged into Code Goblins", status: "Not on your PC yet", tone: "wait",
  why: "They reach your PC with the next Code Goblins update. A card follows when it is installed.",
  changes: numbers.map((number, at) => at < lines.length
    ? { line: lines[at], behind: false, number, url: goblinsPull(number) }
    : { line: "A change to the checks.", behind: true, number, url: goblinsPull(number) }),
  details: ["Merge train code-goblins-20261203-190132", "Merge commit 7244d9f", "Live means installed by goblins update. Newest release 0.5.22 does not hold it."],
  state: "open", created_at: "2026-12-04T01:29:00Z", updated_at: "2026-12-04T01:29:00Z",
};
const live = {
  id: "train:PrecisionDocs-AI-20261127-122654", identity: "1795890780000000002", repository: "fpresta0607/PrecisionDocs-AI", project: "PrecisionDocs AI",
  train: "PrecisionDocs-AI-20261127-122654", commit: "3edd726".padEnd(40, "0"), kind: "on-merge", live: "live",
  title: "Site planning can lay out an office building", status: "Live at precisiondocs.ai", tone: "on", address: "https://precisiondocs.ai",
  changes: [
    { line: "Site planning can lay out an office building.", behind: false, number: 3247, url: "https://github.com/fpresta0607/PrecisionDocs-AI/pull/3247" },
    { line: "A cleanup.", behind: true, number: 3248, url: "https://github.com/fpresta0607/PrecisionDocs-AI/pull/3248" },
  ],
  details: ["Merge train PrecisionDocs-AI-20261127-122654", "Merge commit 3edd726", "Vercel Production deploy"],
  state: "open", created_at: "2026-11-27T18:33:00Z", updated_at: "2026-11-27T18:34:00Z",
};
const follow = {
  ...train, id: "live:" + train.id, identity: "1796337900000000003", follows: train.id, live: "live",
  title: "8 changes are now on your PC", status: "Live with Code Goblins 0.5.23", tone: "on", why: "",
  changes: numbers.slice(0, lines.length).map((number, at) => ({ line: lines[at], behind: false, number, url: goblinsPull(number) })),
  details: ["Installed 0.5.23, which holds merge train code-goblins-20261203-190132"],
  state: "open", created_at: "2026-12-04T03:05:00Z", updated_at: "2026-12-04T03:05:00Z",
};
const seen = {
  ...live, id: "pr:fpresta0607/PrecisionDocs-AI#3251", identity: "1795800000000000004", train: "", title: "The sign-in page loads faster",
  changes: [{ line: "The sign-in page loads faster.", behind: false, number: 3251, url: "https://github.com/fpresta0607/PrecisionDocs-AI/pull/3251" }],
  details: ["Merge commit 5a1c0de"], state: "seen", created_at: "2026-11-26T15:00:00Z", updated_at: "2026-11-26T15:10:00Z", seen_at: "2026-11-26T15:10:00Z",
};
const snapshot = parseSnapshot({
  healthy: true, instance: "fixture", revision: 1, at: new Date(NOW).toISOString(), actions: [], tasks: [],
  questions: [question], shipped: [train, live, follow, seen],
});

createRoot(document.getElementById("root")!).render(<main><CommandCenterMenu snapshot={snapshot} connected presentations={[]} now={NOW} focus={null} onUnsent={() => {}} /></main>);
