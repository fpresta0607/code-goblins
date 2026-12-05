import type { Snapshot } from "./types";
import { AfkToggle } from "./afk-toggle";
import { CeoStatePicture, type CeoState } from "./ceo-state";
import { ceoStatus } from "./task-status";
import type { AfkToggleState } from "./useAfkToggle";
import "./goblin-loop.css";

// The goblin's picture for each phase the CEO's status reads, so the picture
// and its name say the same thing: amber eyes while it waits, red while it is
// not running, once its session ended, its registration went stale or no
// fresh evidence says what it does, and calm while it waits for his next
// message.
const PICTURES: Record<string, CeoState> = {
  busy: "working", working: "working", active: "working", started: "thinking",
  idle: "idle", interrupted: "idle", done: "done", settled: "done",
  waiting: "waiting", blocked: "waiting", ended: "failed", stale: "failed", unavailable: "failed", failed: "failed",
};

// The CEO on Home wider than a phone (#3053), at the top centre of the row
// over the conversation, since the header holds it on a phone only (the
// Overlord, 2026-12-04: "on desktop and tablet width we dont need ceo in the
// header it was only on caht and mobile views"): the 3D goblin in its state
// (the Overlord's pick through the CEO, decision 1034006), with its state as
// a light in the picture's corner and in its name, never in words beside it
// (#3335), and the AFK switch under it. While it works it plays its working
// loop, its demon time loop with AFK on (#3354), as its light breathes;
// otherwise it shows the picture of its state, or in demon time its demon
// time loop at rest, though a CEO that waits or is not running keeps its
// amber or red picture, which says so. As on the Board's bar, a CEO that is
// not running keeps the switch only while AFK is not off or a press of it is
// still owed an answer.
export function HomeCeo({ snapshot, afkToggle, onOpen }: { snapshot: Snapshot; afkToggle: AfkToggleState; onOpen: () => void }) {
  const { text, phase } = ceoStatus(snapshot);
  const isRunning = snapshot.ceo_runs && !snapshot.ceo_closed && !snapshot.ceo_opening;
  const shouldShowSwitch = isRunning || snapshot.afk.state !== "off" || afkToggle.pending || !!afkToggle.problem;
  const state = PICTURES[phase] ?? "idle";
  const isWorking = state === "working";
  const picture = snapshot.afk.state === "on" && state !== "waiting" && state !== "failed"
    ? <span className={"goblin-loop ceo-demon" + (isWorking ? "" : " at-rest")} aria-hidden="true" />
    : isWorking ? <span className="goblin-loop ceo-working" aria-hidden="true" />
    : <CeoStatePicture state={state} />;
  return <div className={"home-ceo phase-" + phase} role="group" aria-label={"CEO, " + text}>
    <button className="home-ceo-button" aria-label="Open CEO chat" onClick={onOpen}>
      <span className="home-ceo-picture">{picture}<span className="status-dot" /></span>
      <p><strong>CEO</strong></p>
    </button>
    {shouldShowSwitch && <AfkToggle afk={snapshot.afk} toggle={afkToggle} />}
  </div>;
}
