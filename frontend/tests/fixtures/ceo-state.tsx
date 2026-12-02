import { useState } from "react";
import { createRoot } from "react-dom/client";
import { CeoStatePicture, type CeoState } from "../../src/ceo-state";
import "../../src/styles.css";

const STATES: CeoState[] = ["idle", "thinking", "working", "waiting", "done", "failed"];

// The CEO's picture in the state the address names, or idle, with a button
// for each state to change it to.
function CeoStateExample() {
  const opening = new URLSearchParams(location.search).get("state");
  const [state, setState] = useState<CeoState>(STATES.find((name) => name === opening) ?? "idle");
  return <main>
    <CeoStatePicture state={state} />
    {STATES.map((name) => <button key={name} onClick={() => setState(name)}>{name}</button>)}
  </main>;
}

createRoot(document.getElementById("root")!).render(<CeoStateExample />);
