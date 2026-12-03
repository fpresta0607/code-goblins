import { Icon, type IconName } from "./Icon";
import { PanelMore } from "./panel-more";
import type { PanelControl } from "./panel-row";

export type HomePanelName = "Tasks" | "Terminal" | "Diagnostics";
export const HOME_PANELS: HomePanelName[] = ["Tasks", "Terminal", "Diagnostics"];
export const isHomePanel = (tile: string): tile is HomePanelName => HOME_PANELS.some((name) => name === tile);
export const HOME_PANEL_ICONS: Record<HomePanelName, IconName> = { Tasks: "list", Terminal: "terminal", Diagnostics: "wrench" };

// A tile on Home (#3208): one of Home's panels, or a goblin's browser, kept
// as browser:<its task>.
export type HomeTile = HomePanelName | `browser:${string}`;
const BROWSER = "browser:";
export const browserTile = (task: string): HomeTile => `${BROWSER}${task}`;
// tileTask is the task whose browser tile is, or empty for a panel.
export const tileTask = (tile: string) => tile.startsWith(BROWSER) ? tile.slice(BROWSER.length) : "";

// A tile the row offers to add: what it shows and its name in the + menu.
export interface AddableTile { tile: HomeTile; name: string }

// Home's row of tiles under the top bar (#3125), apart from the header that
// switches the views: a press on Tasks, Terminal or Diagnostics opens or
// closes it, each goblin's browser that is open shows pressed by the goblin's
// name and closes on a press, and + is a menu of the tiles it can add (#3208).
export function HomePanelRow({ open, browsers, addable, onToggle }: { open: HomeTile[]; browsers: AddableTile[]; addable: AddableTile[]; onToggle: (tile: HomeTile) => void }) {
  const controls: PanelControl[] = addable.map(({ tile, name }) => ({ id: tile, name, label: name, icon: "screen", importance: 0, onPress: () => onToggle(tile) }));
  return <div className="home-panel-row" role="group" aria-label="Panels">
    {HOME_PANELS.map((name) => <button key={name} aria-pressed={open.includes(name)} onClick={() => onToggle(name)}>
      <Icon name={HOME_PANEL_ICONS[name]} /><span>{name}</span>
    </button>)}
    {browsers.map(({ tile, name }) => <button key={tile} aria-pressed="true" onClick={() => onToggle(tile)}>
      <Icon name="screen" /><span>{name}</span>
    </button>)}
    {controls.length > 0 && <PanelMore name="Add" icon="plus" controls={controls} />}
  </div>;
}
