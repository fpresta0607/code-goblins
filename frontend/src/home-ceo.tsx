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

// The CEO on Home (#3053): the 3D goblin in its state (#3054), with its state
// as a light in the picture's corner and in its name, never in words beside
// it (#3335), and the AFK switch under it, at the top centre on a desktop and
// beside it in the one row over the conversation on a phone. As on the
// Board's bar, a CEO that is not running keeps the switch only while AFK is
// not off or a press of it is still owed an answer. While it works it is its
// working loop (#3354). With AFK on it is in demon time, its demon time loop
// held at rest while it does not work, but one that waits or fails keeps its
// amber or red picture, which says so.
export function HomeCeo({ snapshot, afkToggle }: { snapshot: Snapshot; afkToggle: AfkToggleState }) {
  const { text, phase } = ceoStatus(snapshot);
  const state = PICTURES[phase] ?? "idle";
  const isDemonTime = snapshot.afk.state === "on";
  const isRunning = snapshot.ceo_runs && !snapshot.ceo_closed && !snapshot.ceo_opening;
  const shouldShowSwitch = isRunning || snapshot.afk.state !== "off" || afkToggle.pending || !!afkToggle.problem;
  const picture = state === "working" ? <span className={"goblin-loop " + (isDemonTime ? "ceo-demon" : "ceo-working")} aria-hidden="true" />
    : isDemonTime && state !== "waiting" && state !== "failed" ? <span className="goblin-loop ceo-demon at-rest" aria-hidden="true" />
    : <CeoStatePicture state={state} />;
  return <div className={"home-ceo phase-" + phase + (isDemonTime ? " demon-time" : "")} role="group" aria-label={"CEO, " + text}>
    <span className="home-ceo-picture">{picture}<span className="status-dot" /></span>
    <p><strong>CEO</strong></p>
    {shouldShowSwitch && <AfkToggle afk={snapshot.afk} toggle={afkToggle} />}
  </div>;
}
