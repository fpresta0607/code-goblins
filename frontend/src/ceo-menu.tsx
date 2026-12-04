import { useEffect, useId, useRef, useState } from "react";
import type { Snapshot, Task } from "./types";
import { AfkToggle } from "./afk-toggle";
import { CeoStatePicture, type CeoState } from "./ceo-state";
import { Chevron } from "./Chevron";
import { ceoStatus, taskStatus } from "./task-status";
import { goblinName } from "./task-words";
import type { AfkToggleState } from "./useAfkToggle";
import { isAtWork, personaFor } from "./workflow";
import "./goblin-loop.css";
import "./ceo-menu.css";

const WORKING_PHASES = new Set(["working", "busy", "active", "started"]);
// The goblins with loops of their own; every other kind shows the builder's.
const LOOPED_GOBLINS = new Set(["builder", "reviewer", "tester"]);

// The goblin's picture for each phase the CEO's status reads, so the picture
// and its name say the same thing: amber eyes while it waits, red while it is
// not running, once its session ended, its registration went stale or no
// fresh evidence says what it does, and calm while it waits for his next
// message.
const CEO_PICTURES: Record<string, CeoState> = {
  busy: "working", working: "working", active: "working", started: "thinking",
  idle: "idle", interrupted: "idle", done: "done", settled: "done",
  waiting: "waiting", blocked: "waiting", ended: "failed", stale: "failed", unavailable: "failed", failed: "failed",
};

// As on the Board's bar, a CEO that is not running keeps the AFK switch only
// while AFK is not off or a press of it is still owed an answer.
function isAfkSwitchShown(snapshot: Snapshot, afkToggle: AfkToggleState): boolean {
  const isRunning = snapshot.ceo_runs && !snapshot.ceo_closed && !snapshot.ceo_opening;
  return isRunning || snapshot.afk.state !== "off" || afkToggle.pending || !!afkToggle.problem;
}

// The CEO in the middle of the top bar, the same on Home, the Board and
// Orchestration (#3391, the Overlord, 2026-12-03: "the 3D characters centered
// inside that banner"): its 3D picture with its name under it and its state as
// the light in the picture's corner. While it works it plays its working
// loop, its demon time loop with AFK on (#3354), and otherwise shows the
// picture of its state. Pressing it opens the goblins: the CEO first with the
// AFK switch beside it, its one place on a phone ("that's where the toggle
// exists for the AFK. That way it doesn't have to appear and be redundant"),
// then every goblin at work in its own loop, or its still while it waits, is
// paused or sits idle. The CEO opens Home, where its chat is, and a goblin
// its panel on the Board.
export function CeoMenu({ snapshot, afkToggle, onHome, onOpen }: { snapshot: Snapshot; afkToggle: AfkToggleState; onHome: () => void; onOpen: (task: Task, source: HTMLElement) => void }) {
  const [isOpen, setIsOpen] = useState(false);
  const crewId = useId();
  const root = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!isOpen) return;
    const closeOutside = (event: PointerEvent) => { if (!(event.target instanceof Node && root.current?.contains(event.target))) setIsOpen(false); };
    document.addEventListener("pointerdown", closeOutside);
    return () => document.removeEventListener("pointerdown", closeOutside);
  }, [isOpen]);
  const { text, phase } = ceoStatus(snapshot);
  const isDemonTime = snapshot.afk.state === "on";
  const crew = snapshot.tasks.filter(isAtWork);
  const ceoPicture = CEO_PICTURES[phase] === "working"
    ? <span className={"goblin-loop " + (isDemonTime ? "ceo-demon" : "ceo-working")} aria-hidden="true" />
    : <CeoStatePicture state={CEO_PICTURES[phase] ?? "idle"} />;
  const goblin = (task: Task) => {
    const status = taskStatus(task, snapshot);
    const persona = personaFor(task);
    const kind = LOOPED_GOBLINS.has(persona) ? persona : "builder";
    const isWorking = WORKING_PHASES.has(status.phase);
    const look = isDemonTime ? kind + "-demon" + (isWorking ? "" : " at-rest") : isWorking ? kind + "-working" : kind + "-still";
    return <li key={task.id}>
      <button className={"ceo-menu-goblin phase-" + status.phase} onClick={() => { setIsOpen(false); if (button.current) onOpen(task, button.current); }}>
        <span className={"ceo-menu-picture home-goblin-picture phase-" + status.phase}><span className={"goblin-loop " + look} aria-hidden="true" /><span className="status-dot" /></span>
        <span className="ceo-menu-words"><strong>{goblinName(task)}</strong><span>{status.text}</span></span>
      </button>
    </li>;
  };
  return <div ref={root} className={"ceo-menu" + (isDemonTime ? " demon-time" : "")} onKeyDown={(event) => {
    if (event.key !== "Escape" || !isOpen) return;
    event.preventDefault();
    setIsOpen(false);
    button.current?.focus();
  }}>
    <button ref={button} className={"ceo-menu-button phase-" + phase} aria-expanded={isOpen} aria-controls={isOpen ? crewId : undefined} aria-label={"CEO, " + text + ". The goblins"} onClick={() => setIsOpen(!isOpen)}>
      <span className={"ceo-menu-picture home-goblin-picture phase-" + phase}>{ceoPicture}<span className="status-dot" /></span>
      <span className="ceo-menu-name">CEO<Chevron collapsed={false} /></span>
    </button>
    {isOpen && <div id={crewId} className="ceo-menu-crew" role="group" aria-label="The goblins">
      <div className="ceo-menu-ceo">
        <button className={"ceo-menu-goblin phase-" + phase} onClick={() => { setIsOpen(false); onHome(); }}>
          <span className={"ceo-menu-picture home-goblin-picture phase-" + phase}>{ceoPicture}<span className="status-dot" /></span>
          <span className="ceo-menu-words"><strong>CEO</strong><span>{text}</span></span>
        </button>
        {isAfkSwitchShown(snapshot, afkToggle) && <AfkToggle afk={snapshot.afk} toggle={afkToggle} />}
      </div>
      {crew.length > 0 && <ul>{crew.map(goblin)}</ul>}
    </div>}
  </div>;
}
