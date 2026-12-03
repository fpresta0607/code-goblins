import type { Snapshot, Task } from "./types";
import { Avatar } from "./Avatar";
import { clockText } from "./cards";
import { HomeCeo } from "./home-ceo";
import { taskStatus } from "./task-status";
import { goblinName } from "./task-words";
import type { AfkToggleState } from "./useAfkToggle";
import { isAtWork, personaFor, statusText, WAITING_ON_YOU } from "./workflow";
import "./home.css";

// Demon time's embers, each placed and timed by its place in home.css.
const EMBERS = [1, 2, 3, 4, 5, 6];

// Home's row over the conversation (#3053): the CEO at the top centre, and
// the goblins at work, the ones the CEO's bar counts, either side of it as
// their pictures with their first names. One whose wait is in his Command
// Center has its name in amber, as its card reads Waiting on you, and a click
// on any opens its conversation in Home's column (#3123), marked as picked
// until the CEO brings its own back. Its card's status is a light in the
// corner of its picture, with no words under its name (#3335), amber while it
// waits on him, and its description says it (#3203): Working with how long it
// has worked, by its card's own clock, counting by the minute, or whatever
// else its card reads. A wait on him has no time, since that clock counts
// from the goblin's start and would read a wait begun a minute ago as an
// hour's. While AFK mode is on the crew is in demon time: the CEO and each
// goblin glow red off their own edges and embers rise over them.
export function HomeCrew({ snapshot, now, afkToggle, picked, onOpen, onCeo }: { snapshot: Snapshot; now: number; afkToggle: AfkToggleState; picked: string; onOpen: (task: Task, source: HTMLElement) => void; onCeo: () => void }) {
  const crew = snapshot.tasks.filter(isAtWork);
  const half = Math.ceil(crew.length / 2);
  const goblin = (task: Task) => {
    const status = taskStatus(task, snapshot);
    const isWaiting = status.text === WAITING_ON_YOU;
    const clock = clockText(task.since, now, "running");
    const state = status.text === statusText("working") && clock && clock !== "just started" ? status.text + " " + clock : status.text;
    return <li key={task.id}>
      <button className={"home-goblin" + (isWaiting ? " waiting" : "")} aria-label={"Open " + goblinName(task) + (isWaiting ? ", waiting on you" : "")} aria-description={isWaiting ? undefined : state} aria-pressed={picked === task.id} data-tip={goblinName(task)} onClick={(event) => onOpen(task, event.currentTarget)}>
        <span className={"home-goblin-picture phase-" + status.phase}><Avatar persona={personaFor(task)} small /><span className="status-dot" /></span>
        <span>{task.goblin_name || goblinName(task)}</span>
      </button>
    </li>;
  };
  const isDemonTime = snapshot.afk.state === "on";
  return <section className={"home-crew" + (isDemonTime ? " demon-time" : "")} aria-label="The CEO and the goblins at work">
    <ul className="home-side">{crew.slice(0, half).map(goblin)}</ul>
    <HomeCeo snapshot={snapshot} afkToggle={afkToggle} onBack={picked ? onCeo : undefined} />
    <ul className="home-side">{crew.slice(half).map(goblin)}</ul>
    {isDemonTime && <span className="home-embers" aria-hidden="true">{EMBERS.map((ember) => <span key={ember} />)}</span>}
  </section>;
}
