import { useEffect, useState } from "react";
import { request } from "./api";
import { Avatar } from "./Avatar";
import { CallPictures } from "./call-pictures";
import { Chevron } from "./Chevron";
import { highlightGroups, parseHighlights, type Highlights } from "./goblin-highlights";
import { Icon } from "./Icon";
import { PictureOpener } from "./picture-opener";
import { PictureViewer } from "./picture-viewer";
import type { Snapshot } from "./types";
import { personaFor } from "./workflow";
import "./goblin-highlights.css";

// How often the shelf reads the goblins' pictures again while it shows.
const READ_EVERY_MS = 15_000;
const FOLDED_KEY = "goblin-highlights-folded";

// What the goblins made and looked at as they work, above the CEO's
// conversation and out of its scroll (#3409): one group per goblin, with its
// name and title, its task, its status as its card reads it, its newest
// pictures drawn as its own chat draws a row's, and a line on the newest.
// It is for looking: it raises no card, asks nothing and types nothing into
// the CEO's session. A click opens the chat's viewer, stepping through every
// picture the shelf showed when it opened, which a later read never takes
// from under it. A read that fails keeps what the shelf last showed, and the
// next read, or the tab coming back into view, tries again. isShown says the
// pane shows, which alone reads. A fold this browser cannot keep still
// applies to this view.
export function GoblinHighlightsShelf({ snapshot, isShown }: { snapshot: Snapshot; isShown: boolean }) {
  const [listed, setListed] = useState<Highlights[]>([]);
  const [isFolded, setFolded] = useState(() => {
    try { return localStorage.getItem(FOLDED_KEY) === "true"; } catch { return false; }
  });
  const [viewing, setViewing] = useState<{ sources: string[]; source: string } | null>(null);
  const instance = snapshot.instance;
  useEffect(() => {
    if (!isShown) return;
    const controller = new AbortController();
    const read = () => {
      if (document.hidden) return;
      request("/api/highlights?" + new URLSearchParams({ token: instance }).toString(), controller.signal).then((value) => setListed(parseHighlights(value)), () => {});
    };
    read();
    const every = setInterval(read, READ_EVERY_MS);
    document.addEventListener("visibilitychange", read);
    return () => { clearInterval(every); document.removeEventListener("visibilitychange", read); controller.abort(); };
  }, [isShown, instance]);
  const groups = highlightGroups(listed, snapshot);
  const viewer = viewing && <PictureViewer sources={viewing.sources} source={viewing.source} onSource={(source) => setViewing({ ...viewing, source })} onClose={() => setViewing(null)} />;
  if (!groups.length) return viewer;
  const sources = groups.flatMap((group) => group.pictures.map((picture) => picture.src));
  const fold = () => {
    try { localStorage.setItem(FOLDED_KEY, String(!isFolded)); } catch { /* kept for this view alone */ }
    setFolded(!isFolded);
  };
  return <section className="goblin-highlights" aria-label="Pictures from the goblins">
    <button type="button" className="highlights-head" aria-expanded={!isFolded} onClick={fold}>
      <Chevron collapsed={isFolded} /><Icon name="images" /><span>Pictures from <span className="highlights-count">{groups.length}</span> {groups.length === 1 ? "goblin" : "goblins"}</span>
    </button>
    {!isFolded && <PictureOpener value={(source) => setViewing({ sources, source })}><ul className="highlights-groups">
      {groups.map((group) => <li key={group.task.id} className="highlight-group" aria-label={group.name}>
        <div className="highlight-who">
          <span className={"highlight-picture phase-" + group.status.phase}><Avatar persona={personaFor(group.task)} small /><span className="status-dot" /></span>
          <p><strong>{group.name}</strong><span className="highlight-doing" title={group.status.text + " · " + group.title}><span className={"plain-status phase-" + group.status.phase}>{group.status.text}</span> · <span className="highlight-title">{group.title}</span></span></p>
        </div>
        <CallPictures pictures={group.pictures} />
        <p className="highlight-line" title={group.line}>{group.line}</p>
      </li>)}
    </ul></PictureOpener>}
    {viewer}
  </section>;
}
