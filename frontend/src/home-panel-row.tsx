import type { ReactNode } from "react";
import { Icon, type IconName } from "./Icon";
import { PanelMore } from "./panel-more";
import type { PanelControl } from "./panel-row";

export type HomePanelName = "Tasks" | "Terminal" | "Diagnostics";
export const HOME_PANELS: HomePanelName[] = ["Tasks", "Terminal", "Diagnostics"];
export const isHomePanel = (tile: string): tile is HomePanelName => HOME_PANELS.some((name) => name === tile);
export const HOME_PANEL_ICONS: Record<HomePanelName, IconName> = { Tasks: "list", Terminal: "terminal", Diagnostics: "wrench" };

// A tile on Home (#3208): one of Home's panels, a goblin's browser, kept as
// browser:<its task>, a window, tab or screen shared from this PC, as
// share:<its stream>, which a reload ends, or a terminal on another of his
// machines, as machine:<its name>.
export type HomeTile = HomePanelName | `browser:${string}` | `share:${string}` | `machine:${string}`;
const BROWSER = "browser:";
const MACHINE = "machine:";
export const browserTile = (task: string): HomeTile => `${BROWSER}${task}`;
export const shareTile = (stream: string): HomeTile => `share:${stream}`;
export const machineTile = (machine: string): HomeTile => `${MACHINE}${machine}`;
// tileTask is the task whose browser tile is, or empty for any other tile.
export const tileTask = (tile: string) => tile.startsWith(BROWSER) ? tile.slice(BROWSER.length) : "";
// tileMachine is the machine whose terminal tile is, or empty for any other.
export const tileMachine = (tile: string) => tile.startsWith(MACHINE) ? tile.slice(MACHINE.length) : "";
// tileIcon is the icon of a tile other than Home's panels.
export const tileIcon = (tile: HomeTile): IconName => tileMachine(tile) ? "terminal" : "screen";

// A tile the row offers to add: what it shows and its name in the + menu.
export interface AddableTile { tile: HomeTile; name: string }
const SHARE_NAME = "Share a window or screen";

// Home's row of tiles under the top bar (#3125), apart from the header that
// switches the views: a press on Tasks, Terminal or Diagnostics opens or
// closes it, each goblin's browser, shared window or terminal on another
// machine that is open shows pressed by its name and closes on a press, and +
// is a menu of the tiles it can add,
// ending with Share a window or screen where this browser can share one, and
// notice says beside it what a share met (#3208).
export function HomePanelRow({ open, others, addable, onToggle, onShare, notice }: {
  open: HomeTile[]; others: AddableTile[]; addable: AddableTile[]; onToggle: (tile: HomeTile) => void; onShare?: () => void; notice?: ReactNode;
}) {
  const controls: PanelControl[] = addable.map(({ tile, name }) => ({ id: tile, name, label: name, icon: tileIcon(tile), importance: 0, onPress: () => onToggle(tile) }));
  if (onShare) controls.push({ id: "share", name: SHARE_NAME, label: SHARE_NAME, icon: "screen", importance: 0, onPress: onShare });
  return <div className="home-panel-row" role="group" aria-label="Panels">
    {notice}
    {HOME_PANELS.map((name) => <button key={name} aria-pressed={open.includes(name)} onClick={() => onToggle(name)}>
      <Icon name={HOME_PANEL_ICONS[name]} /><span>{name}</span>
    </button>)}
    {others.map(({ tile, name }) => <button key={tile} aria-pressed="true" onClick={() => onToggle(tile)}>
      <Icon name={tileIcon(tile)} /><span>{name}</span>
    </button>)}
    {controls.length > 0 && <PanelMore name="Add" icon="plus" controls={controls} />}
  </div>;
}
