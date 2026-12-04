import { createRoot } from "react-dom/client";
import { CeoStatePicture } from "../../src/ceo-state";
import "../../src/goblin-loop.css";
import "../../src/styles.css";

const GOBLINS = ["ceo", "builder", "reviewer", "tester"];

// The loop the address names, as ?loop=builder-working, held on its first
// picture with &rest. With no loop named, each goblin's still, working loop,
// demon time loop and demon time held still side by side, the CEO's still
// being his state picture.
function GoblinLoopExample() {
  const search = new URLSearchParams(location.search);
  const loop = search.get("loop");
  if (loop) return <main><span className={"goblin-loop " + loop + (search.has("rest") ? " at-rest" : "")} aria-hidden="true" /></main>;
  return <main style={{ display: "grid", gap: 24, padding: 24 }}>
    {GOBLINS.map((goblin) => <section key={goblin} aria-label={goblin} style={{ display: "flex", flexWrap: "wrap", alignItems: "end", gap: 24 }}>
      <h2 style={{ width: 96, margin: 0 }}>{goblin}</h2>
      {goblin === "ceo" ? <CeoStatePicture state="idle" /> : <span className={"goblin-loop " + goblin + "-still"} aria-hidden="true" />}
      <span className={"goblin-loop " + goblin + "-working"} aria-hidden="true" />
      <span className={"goblin-loop " + goblin + "-demon"} aria-hidden="true" />
      <span className={"goblin-loop " + goblin + "-demon at-rest"} aria-hidden="true" />
    </section>)}
  </main>;
}

createRoot(document.getElementById("root")!).render(<GoblinLoopExample />);
