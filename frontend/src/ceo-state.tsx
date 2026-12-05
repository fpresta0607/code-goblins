import "./ceo-state.css";

export type CeoState = "idle" | "thinking" | "working" | "waiting" | "done" | "failed";

// The CEO's picture for his state. He stands still: a change of state only
// swaps the picture. In Home's row his loops (#3354) take its place while he
// works and in demon time (home-ceo.tsx).
export function CeoStatePicture({ state }: { state: CeoState }) {
  return <span className={"ceo-state state-" + state} aria-hidden="true" />;
}
