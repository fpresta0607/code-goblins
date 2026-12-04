import { useState } from "react";
import { createRoot } from "react-dom/client";
import { CommandCenterMenu } from "../../src/command-center-menu";
import type { CommandFocus } from "../../src/CommandCenter";
import { parseSnapshot } from "../../src/types";
import "../../src/styles.css";

// #3035: every question leads with a short title, at most three short lines,
// and its evidence folded. long is a question whose title is the full 80
// characters, which a row cut to two lines used to cut mid-sentence on a
// phone. short is a question of one line.
const LONG_TITLE = "Move the nightly import to 02:00 so it no longer runs into the database backups?";
const LONG = [
  LONG_TITLE,
  "- **Recommended: move it.** The 01:00 slot collides with the backup.",
  "- Move it: the import runs an hour later, after the backup ends.",
  "- Keep 01:00: the import keeps failing about one night in three.",
  "Details:",
  "- backup job `nightly-backup-7f3a` holds the table lock from 00:55 to 01:40.",
  "- the import failed on 2026-11-27, 2026-11-29 and 2026-11-30 with lock timeouts.",
].join("\n");
const SHORT = "Keep the old release notes page?";
// ?untitled seeds one question whose first line is past 80 characters, as an
// AFK step's own words can be, so it has no title and keeps the old clamp.
const UNTITLED ="Approve the step that rewrites the nightly import so it waits for the database backup to finish, retries each locked table three times, and reports every skipped table to the CEO before morning?";
const isUntitled = new URLSearchParams(location.search).has("untitled");
// ?images gives the long question one review image for each of its choices.
const hasImages = new URLSearchParams(location.search).has("images");
// ?offline draws the board with its connection dropped.
const isOffline = new URLSearchParams(location.search).has("offline");
// ?single seeds the long question alone, a card with no other beside it.
const isSingle = new URLSearchParams(location.search).has("single");

const at = "2026-12-01T14:46:19Z";
const snapshot = parseSnapshot({
  healthy: true, instance: "fixture-token", revision: 1, at: "2026-12-01T15:10:19Z", ceo_runs: true, tasks: [], actions: [],
  questions: isUntitled ? [
    { id: "afk-step", identity: "c".repeat(64), text: UNTITLED + "\n- Link: https://example.com/step", options: ["Approve it", "Hold it"], status: "pending", created_at: at },
  ] : [
    { id: "nightly-import-slot", identity: "a".repeat(64), text: LONG, options: ["Move it", "Keep 01:00"], recommended: "Move it", status: "pending", created_at: at, image_count: hasImages ? 2 : 0 },
    { id: "release-notes-page", identity: "b".repeat(64), text: SHORT, options: ["Keep it", "Drop it"], status: "pending", created_at: at },
  ].slice(0, isSingle ? 1 : 2),
});

function QuestionTitles() {
  const [focus, setFocus] = useState<CommandFocus | null>(null);
  return <main>
    <button onClick={() => setFocus({ key: isUntitled ? "question:afk-step" : "question:nightly-import-slot", at: Date.now() })}>Open the long question</button>
    <CommandCenterMenu snapshot={snapshot} connected={!isOffline} presentations={[]} now={Date.parse("2026-12-01T15:10:19Z")} focus={focus} onUnsent={() => {}} />
  </main>;
}

createRoot(document.getElementById("root")!).render(<QuestionTitles />);
