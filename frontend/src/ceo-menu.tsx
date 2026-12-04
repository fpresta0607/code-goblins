import { useEffect, useId, useRef, useState } from "react";
import type { Snapshot, Task } from "./types";
import { AfkToggle } from "./afk-toggle";
import { Avatar } from "./Avatar";
import { Chevron } from "./Chevron";
import { ceoStatus, taskStatus } from "./task-status";
import { goblinName } from "./task-words";
import type { AfkToggleState } from "./useAfkToggle";
import { isAtWork, personaFor } from "./workflow";
import "./home.css";
import "./ceo-menu.css";

// The CEO in the middle of the top bar, the same on Home, the Board and
// Orchestration (#3391, the Overlord, 2026-12-03: "the 3D characters centered
// inside that banner"), as the 2D goblin the Board's CEO card shows, with its
// name under it and its state as the light in the picture's corner: the 3D
// goblins are Home's, in its row under the bar (the Overlord, 2026-12-04:
// "In header banner use 2d goblins on in home chat 3d should be use"). While
// it works on Home its light breathes; on the Board and Orchestration, which
// move nothing at rest, it stands steady.
// Pressing it opens the goblins: the CEO first with the AFK switch beside it,
// its one place on a phone ("that's where the toggle exists for the AFK. That
// way it doesn't have to appear and be redundant"),
// then every goblin at work as its card's 2D goblin. The CEO opens Home,
// where its chat is, and a goblin its panel on the Board.
export function CeoMenu({ snapshot, afkToggle, isMoving, onHome, onOpen }: { snapshot: Snapshot; afkToggle: AfkToggleState; isMoving: boolean; onHome: () => void; onOpen: (task: Task, source: HTMLElement) => void }) {
  const [isOpen, setIsOpen] = useState(false);
  const crewId = useId();
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  // What stays inside it: the drop-down itself, and an AFK dialog its switch
  // or his first press back opened, so he is back at the switch after it.
  const isInside = (target: EventTarget | null) => target instanceof Element && (!!root.current?.contains(target) || !!target.closest(".afk-dialog"));
  useEffect(() => {
    if (!isOpen) return;
    const closeOutside = (event: PointerEvent) => { if (!isInside(event.target)) setIsOpen(false); };
    document.addEventListener("pointerdown", closeOutside);
    return () => document.removeEventListener("pointerdown", closeOutside);
  }, [isOpen]);
  const { text, phase } = ceoStatus(snapshot);
  // As on the Board's bar, a CEO that is not running keeps the AFK switch
  // only while AFK is not off or a press of it is still owed an answer.
  const isRunning = snapshot.ceo_runs && !snapshot.ceo_closed && !snapshot.ceo_opening;
  const shouldShowSwitch = isRunning || snapshot.afk.state !== "off" || afkToggle.pending || !!afkToggle.problem;
  const crew = snapshot.tasks.filter(isAtWork);
  const ceoPicture = <Avatar persona="ceo" />;
  const goblin = (task: Task) => {
    const status = taskStatus(task, snapshot);
    return <li key={task.id}>
      <button className={"ceo-menu-goblin phase-" + status.phase} onClick={() => { setIsOpen(false); if (button.current) onOpen(task, button.current); }}>
        <span className={"ceo-menu-picture home-goblin-picture phase-" + status.phase}><Avatar persona={personaFor(task)} /><span className="status-dot" /></span>
        <span className="ceo-menu-words"><strong>{goblinName(task)}</strong><span>{status.text}</span></span>
      </button>
    </li>;
  };
  // It closes when the keyboard leaves it for anything outside it, as a
  // press outside closes it.
  return <div ref={root} className="ceo-menu" onBlur={(event) => { if (event.relatedTarget && !isInside(event.relatedTarget)) setIsOpen(false); }} onKeyDown={(event) => {
    if (event.key !== "Escape" || !isOpen) return;
    event.preventDefault();
    setIsOpen(false);
    button.current?.focus();
  }}>
    <button ref={button} className={"ceo-menu-button phase-" + phase + (isMoving ? "" : " at-rest")} aria-expanded={isOpen} aria-controls={isOpen ? crewId : undefined} aria-label={"CEO, " + text + ". The goblins"} onClick={() => setIsOpen(!isOpen)}>
      <span className={"ceo-menu-picture home-goblin-picture phase-" + phase}>{ceoPicture}<span className="status-dot" /></span>
      <span className="ceo-menu-name">CEO<Chevron collapsed={false} /></span>
    </button>
    {isOpen && <div id={crewId} className="ceo-menu-crew" role="group" aria-label="The goblins">
      <div className="ceo-menu-ceo">
        <button className={"ceo-menu-goblin phase-" + phase} onClick={() => { setIsOpen(false); onHome(); }}>
          <span className={"ceo-menu-picture home-goblin-picture phase-" + phase}>{ceoPicture}<span className="status-dot" /></span>
          <span className="ceo-menu-words"><strong>CEO</strong><span>{text}</span></span>
        </button>
        {shouldShowSwitch && <AfkToggle afk={snapshot.afk} toggle={afkToggle} />}
      </div>
      {crew.length > 0 && <ul>{crew.map(goblin)}</ul>}
    </div>}
  </div>;
}
