import type { Snapshot, Task } from "./types";
import { Avatar } from "./Avatar";
import { HomeCeo } from "./home-ceo";
import { taskStatus } from "./task-status";
import { goblinName } from "./task-words";
import { isAtWork, personaFor, WAITING_ON_YOU } from "./workflow";
import "./home.css";

// Home's row over the conversation (#3053): the CEO at the top centre, and
// the goblins at work, the ones the CEO's bar counts, either side of it as
// their pictures with their first names. One whose wait is in his Command
// Center has its name in amber, as its card reads Waiting on you, and a click
// on any opens its panel on the Board.
export function HomeCrew({ snapshot, onOpen }: { snapshot: Snapshot; onOpen: (task: Task, source: HTMLElement) => void }) {
  const crew = snapshot.tasks.filter(isAtWork);
  const half = Math.ceil(crew.length / 2);
  const goblin = (task: Task) => {
    const isWaiting = taskStatus(task, snapshot).text === WAITING_ON_YOU;
    return <li key={task.id}>
      <button className={"home-goblin" + (isWaiting ? " waiting" : "")} aria-label={"Open " + goblinName(task) + (isWaiting ? ", waiting on you" : "")} data-tip={goblinName(task)} onClick={(event) => onOpen(task, event.currentTarget)}>
        <Avatar persona={personaFor(task)} small />
        <span>{task.goblin_name || goblinName(task)}</span>
      </button>
    </li>;
  };
  return <section className="home-crew" aria-label="The CEO and the goblins at work">
    <ul className="home-side">{crew.slice(0, half).map(goblin)}</ul>
    <HomeCeo snapshot={snapshot} />
    <ul className="home-side">{crew.slice(half).map(goblin)}</ul>
  </section>;
}
