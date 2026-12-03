import type { Snapshot } from "./types";
import { CeoStatePicture, type CeoState } from "./ceo-state";
import { ceoStatus } from "./task-status";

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
// it (#3335), at the top centre on a desktop and in the one row over the
// conversation on a phone. With AFK on it glows red, in demon time, and the
// AFK switch is in Home's top bar.
export function HomeCeo({ snapshot }: { snapshot: Snapshot }) {
  const { text, phase } = ceoStatus(snapshot);
  return <div className={"home-ceo phase-" + phase + (snapshot.afk.state === "on" ? " demon-time" : "")} role="group" aria-label={"CEO, " + text}>
    <span className="home-ceo-picture"><CeoStatePicture state={PICTURES[phase] ?? "idle"} /><span className="status-dot" /></span>
    <p><strong>CEO</strong></p>
  </div>;
}
