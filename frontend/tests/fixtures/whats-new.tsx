import { useState } from "react";
import { createRoot } from "react-dom/client";
import { releasesDue, type WhatsNewRelease } from "../../src/whats-new";
import { WhatsNewDialog } from "../../src/whats-new-dialog";
import "../../src/styles.css";

// A board on v9.1.2 whose browser last showed v9.1.0: it missed two
// releases, made up here with the pictures v0.5.23 ships, and v9.2.0 is
// newer than the board, so not due.
const feature = (title: string, picture: string) => ({ title, sentence: "A made-up feature that shows how the window steps through releases.", icon: "home" as const,
  picture: "v0.5.23/" + picture, alt: "A picture of a made-up feature on an example board.", example: { action: "Press Next", result: "The next card shows" } });
const RELEASES: WhatsNewRelease[] = [
  { version: "v9.2.0", date: "2026-12-20", features: [feature("Not out yet", "home.webp")] },
  { version: "v9.1.2", date: "2026-12-10", features: [feature("Newest first", "home.webp"), feature("Second of the newest", "answers.webp")] },
  { version: "v9.1.1", date: "2026-12-01", features: [feature("The release before", "schedule.webp")] },
  { version: "v9.1.0", date: "2026-11-20", features: [feature("Already seen", "connectors.webp")] },
];

function Page() {
  const [isOpen, setIsOpen] = useState(true);
  return <main>{isOpen && <WhatsNewDialog releases={releasesDue(RELEASES, "v9.1.2", "v9.1.0")} onClose={() => setIsOpen(false)} />}</main>;
}

createRoot(document.getElementById("root")!).render(<Page />);
