import { Icon, type IconName } from "./Icon";

export type HomePanelName = "Tasks" | "Terminal" | "Diagnostics";
export const HOME_PANELS: HomePanelName[] = ["Tasks", "Terminal", "Diagnostics"];
const ICONS: Record<HomePanelName, IconName> = { Tasks: "list", Terminal: "terminal", Diagnostics: "wrench" };

// Home's row of panels under the top bar (#3125), apart from the header that
// switches the views: a press opens or closes a panel. On a phone it shows
// their icons alone, each still named for a screen reader.
export function HomePanelRow({ open, compact, onToggle }: { open: HomePanelName[]; compact: boolean; onToggle: (name: HomePanelName) => void }) {
  return <div className="home-panel-row" role="group" aria-label="Panels">
    {HOME_PANELS.map((name) => <button key={name} className={compact ? "icon-button" : ""} aria-pressed={open.includes(name)} aria-label={compact ? name : undefined} onClick={() => onToggle(name)}>
      <Icon name={ICONS[name]} />{!compact && <span>{name}</span>}
    </button>)}
  </div>;
}
