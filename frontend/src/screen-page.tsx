import { useEffect } from "react";
import { useRuntimeStream } from "./stream";
import { goblinName } from "./task-words";
import { ScreenView } from "./screen-view";
import { LoadingLine } from "./loading-line";
import goblinApp from "/assets/goblin-app.png";

// ScreenPage is a goblin's Screen view at full size in a tab of its own, at
// /?screen=<task> (screenTaskOf): the same view as the panel's, with the
// board's live record saying whose browser it is and whether it still runs.
export function ScreenPage({ task: id }: { task: string }) {
  const { snapshot, connection } = useRuntimeStream();
  const task = snapshot?.tasks.find((candidate) => candidate.id === id);
  const name = task ? goblinName(task) : id;
  useEffect(() => { document.title = name + "'s browser · Code Goblins"; }, [name]);
  return <div className="screen-page-shell">
    <header>
      <a className="brand-mark" href="/" aria-label="Code Goblins board"><img src={goblinApp} width="32" height="32" alt="" /></a>
      <h1>{name}'s browser</h1>
    </header>
    <main aria-label={name + "'s browser"}>
      {!snapshot ? <LoadingLine text="Connecting to the board" isCentered />
        : !task ? <p role="status">No goblin on the board has the task {id}.</p>
        : !task.browser ? <p role="status">{name}'s browser is not open. It opens when {name} uses its browser.</p>
        : <ScreenView key={task.generation} task={task.id} generation={task.generation} name={name} instance={snapshot.instance} connected={connection === "Live"} isFull />}
    </main>
  </div>;
}
