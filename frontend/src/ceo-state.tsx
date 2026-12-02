import { useState } from "react";
import "./ceo-state.css";

export type CeoState = "idle" | "thinking" | "working" | "waiting" | "done" | "failed";

// The CEO's picture for his state. A change of state plays one short move,
// then he stays still. The picture he first shows does not move.
export function CeoStatePicture({ state }: { state: CeoState }) {
  const [shownState, setShownState] = useState(state);
  const [changeCount, setChangeCount] = useState(0);
  if (state !== shownState) {
    setShownState(state);
    setChangeCount(changeCount + 1);
  }
  // A new key draws the picture afresh, so its move plays again even after
  // a change that used the same move.
  return <span key={changeCount} className={"ceo-state state-" + state + (changeCount > 0 ? " moved" : "")} aria-hidden="true" />;
}
