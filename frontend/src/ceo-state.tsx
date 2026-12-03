import "./ceo-state.css";

export type CeoState = "idle" | "thinking" | "working" | "waiting" | "done" | "failed";

// The CEO's picture for his state. He stands still: a change of state only
// swaps the picture, until his 3D loops come (#3354).
export function CeoStatePicture({ state }: { state: CeoState }) {
  return <span className={"ceo-state state-" + state} aria-hidden="true" />;
}
