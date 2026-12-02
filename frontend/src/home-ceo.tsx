import type { Snapshot } from "./types";
import { Avatar } from "./Avatar";
import { ceoStatus } from "./task-status";

// The CEO on Home (#3053): today's CEO picture with its name and the word of
// its state under it, at the top centre on a desktop and in the one row over
// the conversation on a phone. The 3D goblin takes the picture's place once
// it is on main (#3054).
export function HomeCeo({ snapshot }: { snapshot: Snapshot }) {
  const { text, phase } = ceoStatus(snapshot);
  return <div className={"home-ceo phase-" + phase}>
    <Avatar persona="ceo" />
    <p><strong>CEO</strong> <span className="home-ceo-state">{text}</span></p>
  </div>;
}
