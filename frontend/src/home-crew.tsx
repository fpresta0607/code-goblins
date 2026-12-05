import type { Snapshot, Task } from "./types";
import { clockText } from "./cards";
import { taskStatus } from "./task-status";
import { goblinName } from "./task-words";
import { HomeCeo } from "./home-ceo";
import type { AfkToggleState } from "./useAfkToggle";
import { isAtWork, personaFor, statusText, WAITING_ON_YOU, type Persona } from "./workflow";
import "./goblin-loop.css";
import "./home.css";

// The goblins with loops of their own; every other kind shows the builder's
// (#3354).
const LOOP_GOBLINS: Persona[] = ["builder", "reviewer", "tester"];
// The phases of a goblin at work, whose light breathes in home.css.
const MOVING_PHASES = ["working", "busy", "active", "started"];

// crewLoop is a goblin's short loop for its status's phase, as Home's row and
// the CEO's drop-down show it: its kind's working loop while it works, its
// still otherwise, and its demon time loop with AFK on, at rest while it does
// not work.
export function crewLoop(task: Task, phase: string, isDemonTime: boolean): string {
  const persona = personaFor(task);
  const kind = LOOP_GOBLINS.includes(persona) ? persona : "builder";
  const isMoving = MOVING_PHASES.includes(phase);
  return "goblin-loop " + kind + (isDemonTime ? "-demon" + (isMoving ? "" : " at-rest") : isMoving ? "-working" : "-still");
}

// Home's row over the conversation wider than a phone (#3053): the CEO at the
// top centre and the goblins at work, the ones the CEO's bar counts, either
// side of it as their pictures with their first names. One whose wait is in his Command
// Center has its name in amber, as its card reads Waiting on you, and a click
// on any opens its conversation in Home's column (#3123), marked as picked
// until the CEO brings its own back. Its card's
// status is a light in the corner of its picture, with no words under its
// name (#3335), amber while it waits on him, and its description says it
// (#3203): Working with how long it has worked, by its card's own clock,
// counting by the minute, or whatever else its card reads. A wait on him has
// no time, since that clock counts from the goblin's start and would read a
// wait begun a minute ago as an hour's. Each goblin is its short loop
// (#3354): its kind's working loop while it works, as its light breathes, and
// its still otherwise. While AFK mode is on the crew is in demon time: each
// goblin shows its demon time loop, whose sheet carries its red glow and
// embers, held at rest while it does not work.
export function HomeCrew({ snapshot, now, picked, isCompact, afkToggle, onCeo, onOpen }: { snapshot: Snapshot; now: number; picked: string; isCompact: boolean; afkToggle: AfkToggleState; onCeo: () => void; onOpen: (task: Task, source: HTMLElement) => void }) {
  const crew = snapshot.tasks.filter(isAtWork);
  const half = isCompact ? crew.length : Math.ceil(crew.length / 2);
  if (isCompact && !crew.length) return null;
  const isDemonTime = snapshot.afk.state === "on";
  const goblin = (task: Task) => {
    const status = taskStatus(task, snapshot);
    const isWaiting = status.text === WAITING_ON_YOU;
    const clock = clockText(task.since, now, "running");
    const state = status.text === statusText("working") && clock && clock !== "just started" ? status.text + " " + clock : status.text;
    return <li key={task.id}>
      <button className={"home-goblin" + (isWaiting ? " waiting" : "")} aria-label={"Open " + goblinName(task) + (isWaiting ? ", waiting on you" : "")} aria-description={isWaiting ? undefined : state} aria-pressed={picked === task.id} data-tip={goblinName(task)} onClick={(event) => onOpen(task, event.currentTarget)}>
        <span className={"home-goblin-picture phase-" + status.phase}><span className={crewLoop(task, status.phase, isDemonTime)} aria-hidden="true" /><span className="status-dot" /></span>
        <span>{task.goblin_name || goblinName(task)}</span>
      </button>
    </li>;
  };
  return <section className={"home-crew" + (isCompact ? " compact" : "") + (isDemonTime ? " demon-time" : "")} aria-label={isCompact ? "The goblins at work" : "The CEO and the goblins at work"}>
    <ul className="home-side">{crew.slice(0, half).map(goblin)}</ul>
    {!isCompact && <><HomeCeo snapshot={snapshot} afkToggle={afkToggle} onOpen={onCeo} />
      <ul className="home-side">{crew.slice(half).map(goblin)}</ul></>}
  </section>;
}
