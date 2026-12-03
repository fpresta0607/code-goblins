import type { ReactNode } from "react";
import type { Task } from "./types";
import { Icon } from "./Icon";
import { ScreenView } from "./screen-view";
import { goblinName } from "./task-words";

// HomeBrowserTile is a goblin's browser as a tile on Home (#3208): its Screen
// view under a browser's own toolbar, with the goblin's steps under the page,
// and the tile's tools: Full screen, which gives the page all of Home with
// the steps in a column at its side until the same button or Escape brings
// it back, Open on the Board and Close. On a phone it covers the chat, with
// a back arrow to the chat in place of Full screen. A browser that is not
// open says so under the same toolbar.
export function HomeBrowserTile({ task, instance, connected, isFull, onFull, onBoard, onClose, back }: {
  task: Task; instance: string; connected: boolean; isFull: boolean; onFull: () => void; onBoard: (source: HTMLElement) => void; onClose: () => void; back?: ReactNode;
}) {
  const name = task.goblin_name || goblinName(task);
  const tools = <>
    {!back && <button type="button" className="tile-tool" aria-label="Full screen" aria-pressed={isFull} data-tip="Full screen" onClick={onFull}><Icon name={isFull ? "restore" : "maximize"} /></button>}
    <button type="button" className="tile-tool" aria-label={"Open " + name + "'s browser on the Board"} data-tip="Open on the Board" onClick={(event) => onBoard(event.currentTarget)}><Icon name="kanban" /></button>
    {!back && <button type="button" className="tile-tool" aria-label={"Close " + name + "'s browser"} data-tip="Close" onClick={onClose}><Icon name="close" /></button>}
  </>;
  return task.browser && task.generation
    ? <ScreenView key={task.generation} task={task.id} generation={task.generation} name={name} instance={instance} connected={connected} isFull={isFull} isTile lead={back} tools={tools} />
    : <section className="screen-view tile" aria-label={name + "'s browser"}>
      <div className="screen-bar">
        {back}
        <p className="screen-owner"><span className="screen-dot" aria-hidden="true" /><strong>{name}</strong></p>
        <p className="screen-address">Not open</p>
        {tools}
      </div>
      <p className="screen-closed" role="status">{name}'s browser is not open. It opens when {name} uses its browser.</p>
    </section>;
}
