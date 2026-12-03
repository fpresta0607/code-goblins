import type { Snapshot } from "./types";
import { Avatar } from "./Avatar";
import { CeoStatePicture, type CeoState } from "./ceo-state";
import { ceoStatus } from "./task-status";

// The goblin's picture for each phase the CEO's status reads, so the picture
// and the word under it say the same thing: amber eyes while it waits, red
// while it is not running, once its session ended, its registration went
// stale or no fresh evidence says what it does, and calm while it waits for
// his next message.
const PICTURES: Record<string, CeoState> = {
  busy: "working", working: "working", active: "working", started: "thinking",
  idle: "idle", interrupted: "idle", done: "done", settled: "done",
  waiting: "waiting", blocked: "waiting", ended: "failed", stale: "failed", unavailable: "failed", failed: "failed",
};

// The CEO on Home (#3053): the 3D goblin in its state (#3054) with its name
// and the word of its state under it, at the top centre on a desktop, and
// isFlat, its 2D picture with them in the one row over the conversation on a
// phone (#3208). While a goblin picked on Home fills the column (#3123), a
// press on the CEO brings its conversation back.
export function HomeCeo({ snapshot, isFlat = false, onBack }: { snapshot: Snapshot; isFlat?: boolean; onBack?: () => void }) {
  const { text, phase } = ceoStatus(snapshot);
  const content = <>
    {isFlat ? <Avatar persona="ceo" small /> : <CeoStatePicture state={PICTURES[phase] ?? "idle"} />}
    <p><strong>CEO</strong> <span className="home-ceo-state">{text}</span></p>
  </>;
  return onBack ? <button className={"home-ceo phase-" + phase} aria-label="Open the CEO's conversation" onClick={onBack}>{content}</button>
    : <div className={"home-ceo phase-" + phase}>{content}</div>;
}
