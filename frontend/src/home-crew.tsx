import type { Snapshot, Task } from "./types";
import { Avatar } from "./Avatar";
import { clockText } from "./cards";
import { HomeCeo } from "./home-ceo";
import { taskStatus } from "./task-status";
import { goblinName } from "./task-words";
import { isAtWork, personaFor, statusText, WAITING_ON_YOU } from "./workflow";
import "./home.css";

// Home's row over the conversation (#3053): the CEO at the top centre, and
// the goblins at work, the ones the CEO's bar counts, either side of it as
// their pictures with their first names. One whose wait is in his Command
// Center has its name in amber, as its card reads Waiting on you, and a click
// on any opens its conversation in Home's column (#3123), marked as picked
// until the CEO brings its own back. Under each name is its card's status
// dot and words (#3203): Working with how long it has worked, by its card's
// own clock, counting by the minute, or Waiting in amber, with no time, since
// that clock counts from the goblin's start and would read a wait begun a
// minute ago as an hour's, or whatever else its card reads.
export function HomeCrew({ snapshot, now, picked, onOpen, onCeo }: { snapshot: Snapshot; now: number; picked: string; onOpen: (task: Task, source: HTMLElement) => void; onCeo: () => void }) {
  const crew = snapshot.tasks.filter(isAtWork);
  const half = Math.ceil(crew.length / 2);
  const goblin = (task: Task) => {
    const status = taskStatus(task, snapshot);
    const isWaiting = status.text === WAITING_ON_YOU;
    const clock = clockText(task.since, now, "running");
    const state = isWaiting ? "Waiting" : status.text === statusText("working") && clock && clock !== "just started" ? status.text + " " + clock : status.text;
    return <li key={task.id}>
      <button className={"home-goblin" + (isWaiting ? " waiting" : "")} aria-label={"Open " + goblinName(task) + (isWaiting ? ", waiting on you" : "")} aria-description={isWaiting ? undefined : state} aria-pressed={picked === task.id} data-tip={goblinName(task)} onClick={(event) => onOpen(task, event.currentTarget)}>
        <Avatar persona={personaFor(task)} small />
        <span>{task.goblin_name || goblinName(task)}</span>
        <span className={"home-goblin-state phase-" + status.phase}><span className="status-dot" />{state}</span>
      </button>
    </li>;
  };
  return <section className="home-crew" aria-label="The CEO and the goblins at work">
    <ul className="home-side">{crew.slice(0, half).map(goblin)}</ul>
    <HomeCeo snapshot={snapshot} onBack={picked ? onCeo : undefined} />
    <ul className="home-side">{crew.slice(half).map(goblin)}</ul>
  </section>;
}
